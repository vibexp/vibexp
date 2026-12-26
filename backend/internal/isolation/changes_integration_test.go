//go:build integration

package isolation

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// change is one row that was inserted, updated or deleted.
type change struct {
	table  string
	action string
	before string
	after  string
}

func (c change) String() string {
	return fmt.Sprintf("%s %s\n  before: %s\n  after:  %s", c.action, c.table, c.before, c.after)
}

// changesOfB returns the changes of rows that belong to B or refer to something
// of B, without what the server is meant to write down about a request: that it
// was refused, which goes into the audit log of the organization it was aimed
// at, and in A's records the identifiers the caller sent. Audit events are
// written late, so any identifier the suite sends counts. Nor is it a change of B
// when A writes down a name of B that the caller sent.
func (w *world) changesOfB(changes []change) []change {
	sent := slices.Collect(maps.Values(w.b.ids))
	names := []string{w.b.ids[teamSlug], w.b.ids[promptSlug], w.b.ids[statusSlug], w.b.ids[typeSlug]}
	var found []change
	for _, c := range changes {
		if c.action == "INSERT" {
			refusal := c.table == "audit_events" && strings.Contains(c.after, `"outcome": "denied"`) &&
				strings.Contains(c.after, `"operation": "authz.denied"`)
			ownRecord := (c.table == "audit_events" || c.table == "activities") && !belongsToB(c.after) &&
				!isFromB(removeSent(c.after, sent))
			namedByCaller := slices.Contains(takesNames, c.table) && !belongsToB(c.after) &&
				!isFromB(removeSent(c.after, names))
			if refusal || ownRecord || namedByCaller {
				continue
			}
		}
		if isFromB(c.before) || isFromB(c.after) {
			found = append(found, c)
		}
	}
	return found
}

// takesNames are the tables of the records a caller can give a name of B, and of
// what the server derives from them.
var takesNames = []string{"teams", "prompts", "artifacts", "embedding_jobs"}

// belongsToB reports whether the row itself is in B, whatever its metadata says.
func belongsToB(row string) bool {
	var owner struct {
		OrganizationID string `json:"organization_id"`
		TeamID         string `json:"team_id"`
	}
	if err := json.Unmarshal([]byte(row), &owner); err != nil {
		return true
	}
	return strings.HasPrefix(owner.OrganizationID, bIDPrefix) || strings.HasPrefix(owner.TeamID, bIDPrefix)
}

// watchChanges records every later change to any table, and keeps a copy of
// each table for restore. Triggers see every write, including one that a
// request makes and undoes, or that a cascade makes.
func watchChanges(t *testing.T) {
	t.Helper()
	exec(t, `DROP SCHEMA IF EXISTS isolation CASCADE; CREATE SCHEMA isolation;
		CREATE TABLE isolation.changes (
			id bigserial PRIMARY KEY, table_name text NOT NULL, action text NOT NULL,
			before text NOT NULL, after text NOT NULL);
		CREATE FUNCTION isolation.record_change() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO isolation.changes (table_name, action, before, after)
			VALUES (TG_TABLE_NAME, TG_OP,
				CASE WHEN TG_OP = 'INSERT' THEN '' ELSE to_jsonb(OLD)::text END,
				CASE WHEN TG_OP = 'DELETE' THEN '' ELSE to_jsonb(NEW)::text END);
			RETURN NULL;
		END $$`)
	for _, table := range tables(t) {
		exec(t, fmt.Sprintf(`CREATE TABLE isolation.%[1]s AS TABLE public.%[1]s;
			CREATE TRIGGER isolation_record_change AFTER INSERT OR UPDATE OR DELETE ON public.%[1]s
			FOR EACH ROW EXECUTE FUNCTION isolation.record_change()`, table))
	}
}

func tables(t *testing.T) []string {
	t.Helper()
	return queryStrings(t, `SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename`)
}

func queryStrings(t *testing.T, query string, args ...any) []string {
	t.Helper()
	rows, err := integrationDB.Query(query, args...)
	require.NoError(t, err, query)
	defer func() { require.NoError(t, rows.Close()) }()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		out = append(out, s)
	}
	require.NoError(t, rows.Err())
	return out
}

// takeChanges returns the changes since the last call and puts the changed
// tables back into the seeded state, so no request depends on an earlier one.
func (w *world) takeChanges(t *testing.T) []change {
	t.Helper()
	// Deleting what it returns, a change recorded meanwhile stays for the next call.
	rows, err := integrationDB.Query(`WITH taken AS (DELETE FROM isolation.changes RETURNING *)
		SELECT table_name, action, before, after FROM taken ORDER BY id`)
	require.NoError(t, err)
	var changes []change
	var changed []string
	for rows.Next() {
		var c change
		require.NoError(t, rows.Scan(&c.table, &c.action, &c.before, &c.after))
		changes = append(changes, c)
		if !slices.Contains(changed, c.table) {
			changed = append(changed, c.table)
		}
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	if len(changes) == 0 {
		return nil
	}
	slices.Sort(changed)
	// The lock waits for writes the server still makes, and holds new ones back.
	statements := []string{`LOCK TABLE public.` + strings.Join(changed, ", public.") + ` IN EXCLUSIVE MODE`}
	for _, table := range changed {
		statements = append(statements,
			fmt.Sprintf(`DELETE FROM public.%s`, table),
			fmt.Sprintf(`INSERT INTO public.%[1]s SELECT * FROM isolation.%[1]s`, table))
	}
	execAsReplica(t, statements)
	if slices.Contains(changed, "attachments") {
		w.writeFiles(t)
	}
	return changes
}

// removeB deletes every row that is in B or names something of B, from the
// tables and from their copies.
func removeB(t *testing.T) {
	t.Helper()
	var statements []string
	for _, table := range tables(t) {
		for _, schema := range []string{"public", "isolation"} {
			statements = append(statements, fmt.Sprintf(
				`DELETE FROM %s.%s r WHERE strpos(to_jsonb(r)::text, '%s') > 0 OR strpos(lower(to_jsonb(r)::text), '%s') > 0`,
				schema, table, bIDPrefix, bMarker))
		}
	}
	execAsReplica(t, statements)
}

// makeDefault makes o the default organization of the instance.
func makeDefault(t *testing.T, o *organization) {
	t.Helper()
	var statements []string
	for _, schema := range []string{"public", "isolation"} {
		statements = append(statements,
			fmt.Sprintf(`UPDATE %s.organizations SET is_default = false`, schema),
			fmt.Sprintf(`UPDATE %s.organizations SET is_default = true WHERE id = '%s'`, schema, o.ids[organizationID]))
	}
	execAsReplica(t, statements)
}

// inBothCopies runs a statement on a table and on its copy, so the change stays
// after takeChanges. The statement has %s in place of the schema.
func inBothCopies(t *testing.T, statement string) {
	t.Helper()
	execAsReplica(t, []string{
		strings.ReplaceAll(statement, "%s", "public"), strings.ReplaceAll(statement, "%s", "isolation"),
	})
}

// withoutChoices runs f while A and its team have no settings of their own and
// name no provider for their summaries, and w.both was last in B.
// The server then has to choose by itself, and may not choose something of B.
func (w *world) withoutChoices(t *testing.T, f func()) {
	t.Helper()
	settings := map[string]string{"organization_ai_summary_settings": "organization_id"}
	for _, name := range []string{"search_settings", "freshness_settings", "email_providers"} {
		settings["organization_"+name], settings["team_"+name] = "organization_id", "team_id"
	}
	for table, column := range settings {
		owner := w.a.ids[map[string]kind{"organization_id": organizationID, "team_id": teamID}[column]]
		rows := queryStrings(t, `SELECT to_jsonb(r)::text FROM public.`+table+` r WHERE `+column+` = $1`, owner)
		require.NotEmpty(t, rows, table)
		inBothCopies(t, `DELETE FROM %s.`+table+` WHERE `+column+` = '`+owner+`'`)
		defer func() {
			for _, row := range rows {
				inBothCopies(t, `INSERT INTO %s.`+table+` SELECT * FROM jsonb_populate_record(NULL::public.`+table+`, `+
					pq.QuoteLiteral(row)+`)`)
			}
		}()
	}
	set := func(provider string) {
		inBothCopies(t, `UPDATE %s.team_ai_summary_settings SET model_provider_id = `+provider+
			` WHERE team_id = '`+w.a.ids[teamID]+`'`)
	}
	set("NULL")
	defer set("'" + w.a.ids[modelProviderID] + "'")

	defer w.lastInB(t)()
	f()
}

// lastInB makes B the organization w.both was last in, with its team as their
// default one there. It returns what undoes that.
func (w *world) lastInB(t *testing.T) (undo func()) {
	t.Helper()
	orgB := w.b.ids[organizationID]
	set := func(team, organization string) {
		inBothCopies(t, `UPDATE %s.organization_members SET default_team_id = `+team+
			` WHERE user_id = '`+w.both.id+`' AND organization_id = '`+orgB+`'`)
		inBothCopies(t, `UPDATE %s.users SET last_organization_id = `+organization+` WHERE id = '`+w.both.id+`'`)
	}
	team := queryStrings(t, `SELECT quote_nullable(default_team_id) FROM organization_members
		WHERE user_id = $1 AND organization_id = $2`, w.both.id, orgB)
	if len(team) == 0 { // B is gone, and what the user row says about it is stale
		team = []string{"NULL"}
	}
	last := queryStrings(t, `SELECT quote_nullable(last_organization_id) FROM users WHERE id = $1`, w.both.id)
	set(pq.QuoteLiteral(w.b.ids[teamID]), pq.QuoteLiteral(orgB))
	return func() { set(team[0], last[0]) }
}

// execAsReplica runs the statements in one transaction and as a replica, which
// turns off the triggers, those of the foreign keys included.
func execAsReplica(t *testing.T, statements []string) {
	t.Helper()
	tx, err := integrationDB.Begin()
	require.NoError(t, err)
	_, err = tx.Exec(`SET LOCAL session_replication_role = replica;` + strings.Join(statements, ";"))
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
}
