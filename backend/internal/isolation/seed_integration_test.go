//go:build integration

package isolation

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/services"
)

const (
	// Every ID seeded for B starts with bIDPrefix and every text contains
	// bMarker, so whatever comes from B is recognizable wherever it turns up.
	bIDPrefix = "bbbbbbbb-"
	bMarker   = "zebra"
	// sharedTerm is in the texts of both organizations: a search for it finds the
	// records of both unless something keeps them apart.
	sharedTerm = "lantern"
	// sharedLabel is a label and a metadata key in both organizations.
	sharedLabel = "shared"
)

// organization is one seeded organization.
type organization struct {
	marker string
	prefix string
	rows   []row
	// ids are the identifiers a request can name, by kind.
	ids map[kind]string
}

type row struct {
	table  string
	values map[string]any
}

// kind is what an identifier in a request refers to.
type kind string

const (
	organizationID       kind = "organization"
	teamID               kind = "team"
	teamSlug             kind = "team slug"
	userID               kind = "user"
	secondUserID         kind = "second user"
	teamlessUserID       kind = "user without a team"
	otherTeamID          kind = "other team"
	emptyTeamID          kind = "team without members"
	lockedArtifactSlug   kind = "locked artifact slug"
	lockedBlueprintSlug  kind = "locked blueprint slug"
	lockedPromptSlug     kind = "locked prompt slug"
	lockedProjectID      kind = "project with locked resources"
	archivedFeedItemID   kind = "archived feed item"
	projectID            kind = "project"
	otherProjectID       kind = "other project"
	projectSlug          kind = "project slug"
	artifactID           kind = "artifact"
	artifactSlug         kind = "artifact slug"
	blueprintID          kind = "blueprint"
	blueprintSlug        kind = "blueprint slug"
	promptID             kind = "prompt"
	promptSlug           kind = "prompt slug"
	memoryID             kind = "memory"
	attachmentID         kind = "attachment"
	feedID               kind = "feed"
	feedItemID           kind = "feed item"
	agentID              kind = "agent"
	executionID          kind = "agent execution"
	conversationID       kind = "conversation"
	commentID            kind = "comment"
	relationID           kind = "relation"
	freshnessRuleID      kind = "freshness rule"
	typeID               kind = "type"
	statusID             kind = "status"
	statusSlug           kind = "status slug"
	typeSlug             kind = "type slug"
	modelProviderID      kind = "model provider"
	embeddingProviderID  kind = "embedding provider"
	orgFreshnessRuleID   kind = "organization freshness rule"
	orgTypeID            kind = "organization type"
	orgStatusID          kind = "organization status"
	orgModelProviderID   kind = "organization model provider"
	orgInvitationID      kind = "organization invitation"
	installationID       kind = "GitHub installation"
	workspaceOwnerID     kind = "owner of a private workspace"
	activityID           kind = "activity"
	apiKeyID             kind = "API key"
	notificationID       kind = "notification"
	shareToken           kind = "share token"
	orgInvitationToken   kind = "organization invitation token"
	invitedToken         kind = "token of the invitation to somebody in A"
	githubWebhookToken   kind = "GitHub webhook token"
	personalTeamID       kind = "private workspace"
	orgEmbeddingProvider kind = "organization embedding provider"
)

// id returns the n-th ID of the organization.
func (o *organization) id(n int) string { return fmt.Sprintf("%s0000-4000-8000-%012d", o.prefix, n) }

// text returns a text that is unique to the organization and name.
func (o *organization) text(name string) string { return o.marker + " " + name + " " + sharedTerm }

// slug returns a slug that is unique to the organization and name.
func (o *organization) slug(name string) string { return o.marker + "-" + name }

func (o *organization) add(table string, values map[string]any) {
	o.rows = append(o.rows, row{table: table, values: values})
}

// seedOrganizations fills the default organization, A, and a second one, B, with
// the same records. No API creates a second organization, so all of it goes
// straight into the database.
func seedOrganizations(t *testing.T, w *world, cfg *config.Config) (a, b *organization) {
	t.Helper()
	encryption, err := services.NewEncryptionService(cfg.Security.EncryptionKey)
	require.NoError(t, err)

	a = &organization{marker: "aardvark", prefix: "aaaaaaaa-", ids: map[kind]string{}}
	require.NoError(t, integrationDB.QueryRow(`SELECT id FROM organizations WHERE is_default`).
		Scan(newString(a.ids, organizationID)))
	b = &organization{marker: bMarker, prefix: bIDPrefix, ids: map[kind]string{}}
	b.ids[organizationID] = b.id(1)
	b.add("organizations", map[string]any{"id": b.id(1), "name": b.text("organization"), "slug": b.slug("organization")})

	exec(t, `UPDATE organization_members SET role = 'owner' WHERE user_id = $1`, w.both.id)
	exec(t, `UPDATE organization_members SET role = 'admin' WHERE user_id = $1`, w.anna.id)
	// Let the teams have settings of their own, so those operations do something.
	const allOverrides = `{"model_providers": true, "search": true, "ai_summary": true, "email": true, "github": true,
		"freshness": true}`
	exec(t, `UPDATE organizations SET allow_team_overrides = $1`, allOverrides)
	b.rows[0].values["allow_team_overrides"] = allOverrides
	b.add("organization_members", map[string]any{
		"organization_id": b.id(1), "user_id": w.both.id, "role": "owner",
	})
	// Leaving keeps the row, so everything that reads it has to look at removed_at.
	b.add("organization_members", map[string]any{
		"organization_id": b.id(1), "user_id": w.former.id, "role": "admin", "removed_at": time.Now().Add(-time.Hour),
	})
	exec(t, `UPDATE users SET email_verified_at = now() WHERE id = $1`, w.invited.id)
	b.ids[invitedToken] = b.slug("to-somebody-in-a")
	b.add("organization_invitations", map[string]any{
		"id": b.id(89), "organization_id": b.id(1), "inviter_id": w.both.id, "invitee_email": w.invited.email,
		"role": "member", "token": b.ids[invitedToken], "status": "pending", "expires_at": time.Now().Add(time.Hour),
	})

	for i, o := range []*organization{a, b} {
		secret, err := encryption.Encrypt(o.text("secret"))
		require.NoError(t, err)
		seedPeople(o, w.both.id)
		if o == a {
			for user, role := range map[string]string{w.anna.id: "admin", w.former.id: "member"} {
				o.add("team_members", map[string]any{
					"team_id": o.ids[teamID], "user_id": user, "role": role, "organization_id": o.ids[organizationID],
				})
			}
		}
		seedResources(o, w.both.id)
		if o == b {
			seedWorkOfFormerMember(o, w.former.id)
		}
		seedResourceRecords(o, w.both.id)
		o.add("prompt_share_access", map[string]any{"id": o.id(90), "share_id": o.id(18), "email": w.both.email})
		seedAgents(t, o, w.both.id, secret, w.externalURL)
		seedProviders(o, w.both.id, secret, w.externalURL, i)
		seedSettings(o, w.both.id, i)
		seedHistory(o, w.both.id)
		for _, r := range o.rows {
			insert(t, r)
		}
	}
	return a, b
}

// writeFiles stores the attached file of each organization.
func (w *world) writeFiles(t *testing.T) {
	t.Helper()
	for _, o := range []*organization{w.a, w.b} {
		file := filepath.Join(w.filesDir, o.slug("object"))
		require.NoError(t, os.WriteFile(file, []byte(o.text("file")), 0o600))
	}
}

// newString lets Scan fill a map entry.
func newString(ids map[kind]string, k kind) scanFunc {
	return func(src any) error {
		switch v := src.(type) {
		case []byte:
			ids[k] = string(v)
		case string:
			ids[k] = v
		default:
			return fmt.Errorf("unexpected %T", src)
		}
		return nil
	}
}

type scanFunc func(src any) error

func (f scanFunc) Scan(src any) error { return f(src) }

func exec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := integrationDB.Exec(query, args...)
	require.NoError(t, err, query)
}

func insert(t *testing.T, r row) {
	t.Helper()
	columns := slices.Sorted(maps.Keys(r.values))
	placeholders := make([]string, len(columns))
	args := make([]any, len(columns))
	for i, column := range columns {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = r.values[column]
	}
	exec(t, fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`,
		r.table, strings.Join(columns, ", "), strings.Join(placeholders, ", ")), args...)
}

// seedPeople adds a team and a private workspace, and users who are only in
// this organization.
func seedPeople(o *organization, owner string) {
	org := o.ids[organizationID]
	o.ids[teamID], o.ids[personalTeamID] = o.id(2), o.id(3)
	o.ids[teamSlug] = o.slug("team")
	o.ids[userID], o.ids[workspaceOwnerID], o.ids[secondUserID] = o.id(4), o.id(5), o.id(8)
	o.ids[teamlessUserID], o.ids[otherTeamID], o.ids[emptyTeamID] = o.id(9), o.id(80), o.id(81)

	addUser := func(id, name string, removedAt, purgeAfter any) {
		o.add("users", map[string]any{
			"id": id, "email": o.slug(name) + "@example.com", "name": o.text(name), "onboarding_completed": true,
		})
		o.add("organization_members", map[string]any{
			"organization_id": org, "user_id": id, "role": "member", "removed_at": removedAt,
			"purge_after": purgeAfter,
		})
	}
	addUser(o.ids[userID], "member", nil, nil)
	addUser(o.ids[secondUserID], "second-member", nil, nil)
	addUser(o.ids[teamlessUserID], "teamless", nil, nil)
	addUser(o.ids[workspaceOwnerID], "leaver", time.Now().Add(-time.Hour), time.Now().Add(time.Hour))

	addTeam := func(id, name, ownerID string, personal bool) {
		o.add("teams", map[string]any{
			"id": id, "owner_id": ownerID, "name": o.text(name), "slug": o.slug(name),
			"description": o.text(name + " description"), "is_personal": personal, "organization_id": org,
		})
	}
	addMember := func(team, user, role string) {
		o.add("team_members", map[string]any{
			"team_id": team, "user_id": user, "role": role, "organization_id": org,
		})
	}
	addTeam(o.ids[teamID], "team", owner, false)
	addTeam(o.ids[personalTeamID], "workspace", o.ids[workspaceOwnerID], true)
	addTeam(o.ids[otherTeamID], "other-team", owner, false)
	addTeam(o.ids[emptyTeamID], "empty-team", owner, false)
	addMember(o.ids[teamID], owner, "owner")
	addMember(o.ids[otherTeamID], owner, "owner")
	addMember(o.ids[emptyTeamID], owner, "owner")
	addMember(o.ids[teamID], o.ids[userID], "member")
	addMember(o.ids[teamID], o.ids[secondUserID], "member")

	// Share between two teams without legacy team embedding providers so both
	// GET and PUT /organizations/{org}/teams/{team}/sharing succeed on B.
	o.add("team_shares", map[string]any{
		"id": o.id(74), "organization_id": org, "source_team_id": o.ids[otherTeamID],
		"target_team_id": o.ids[emptyTeamID], "created_by": owner,
	})

	o.add("team_invitations", map[string]any{
		"id": o.id(6), "team_id": o.ids[teamID], "inviter_id": owner, "invitee_email": o.slug("invitee") + "@example.com",
		"role": "member", "token": o.slug("team-invitation"), "status": "pending", "expires_at": time.Now().Add(time.Hour),
	})
	o.ids[orgInvitationID], o.ids[orgInvitationToken] = o.id(7), o.slug("organization-invitation")
	o.add("organization_invitations", map[string]any{
		"id": o.id(7), "organization_id": org, "inviter_id": owner, "invitee_email": o.slug("invitee") + "@example.com",
		"role": "member", "token": o.ids[orgInvitationToken], "status": "pending", "expires_at": time.Now().Add(time.Hour),
		"team_assignments": fmt.Sprintf(`[{"team_id": %q, "role": "member"}]`, o.ids[teamID]),
	})
}

// seedResources adds two projects and a prompt, artifact, blueprint and memory.
func seedResources(o *organization, owner string) {
	team := o.ids[teamID]
	o.ids[projectID], o.ids[otherProjectID], o.ids[projectSlug] = o.id(10), o.id(11), o.slug("project")
	for _, p := range []struct{ id, name string }{
		{o.id(10), "project"}, {o.id(11), "other-project"}, {o.id(87), "locked-project"},
	} {
		o.add("projects", map[string]any{
			"id": p.id, "user_id": owner, "team_id": team, "name": o.text(p.name), "slug": o.slug(p.name),
			"description": o.text("project description"), "git_url": "https://example.com/" + o.slug(p.name),
		})
	}

	o.ids[lockedProjectID] = o.id(87)
	o.ids[promptID], o.ids[promptSlug] = o.id(12), o.slug("prompt")
	o.ids[artifactID], o.ids[artifactSlug] = o.id(13), o.slug("artifact")
	o.ids[blueprintID], o.ids[blueprintSlug] = o.id(14), o.slug("blueprint")
	o.ids[memoryID] = o.id(15)
	labels := pq.StringArray{o.slug("label"), sharedLabel}
	metadata := fmt.Sprintf(`{%q: %q, %q: %q}`, o.slug("key"), o.text("metadata"), sharedLabel, o.text("metadata"))
	o.add("prompts", map[string]any{
		"id": o.id(12), "user_id": owner, "team_id": team, "project_id": o.id(10), "name": o.text("prompt"),
		"slug": o.slug("prompt"), "body": o.text("prompt body") + " {{" + o.marker + "}}",
		"description": o.text("prompt description"),
		"status":      "published", "labels": labels, "mcp_expose": true,
	})
	o.add("prompts", map[string]any{
		"id": o.id(16), "user_id": owner, "team_id": team, "project_id": o.id(10), "name": o.text("referenced prompt"),
		"slug": o.slug("referenced-prompt"), "body": o.text("referenced prompt body"), "status": "published",
	})
	// The same slug in both organizations.
	o.add("prompts", map[string]any{
		"id": o.id(88), "user_id": owner, "team_id": team, "project_id": o.id(10), "name": o.text("shared prompt"),
		"slug": "shared-prompt", "body": o.text("shared prompt body"), "status": "published", "mcp_expose": true,
	})
	o.add("artifacts", map[string]any{
		"id": o.id(13), "user_id": owner, "team_id": team, "project_id": o.id(10), "title": o.text("artifact"),
		"slug": o.slug("artifact"), "content": o.text("artifact content"), "status": "active", "type": "general",
		"labels": labels, "metadata": metadata,
	})
	o.add("blueprints", map[string]any{
		"id": o.id(14), "user_id": owner, "team_id": team, "project_id": o.id(10), "title": o.text("blueprint"),
		"slug": o.slug("blueprint"), "content": o.text("blueprint content"), "status": "active", "type": "general",
		"path": o.slug("blueprint") + ".md", "labels": labels, "metadata": metadata,
	})
	o.add("memories", map[string]any{
		"id": o.id(15), "user_id": owner, "team_id": team, "project_id": o.id(10), "title": o.text("memory"),
		"text": o.text("memory text"), "status": "active", "labels": labels, "metadata": metadata,
	})
	seedLockedResources(o, owner)
	for i, entity := range []struct{ kind, id string }{
		{"prompt", o.id(12)}, {"artifact", o.id(13)}, {"blueprint", o.id(14)}, {"memory", o.id(15)},
	} {
		o.add("embeddings", map[string]any{
			"id": o.id(100 + i), "entity_type": entity.kind, "entity_id": entity.id, "team_id": team, "user_id": owner,
			"vector_embeddings": pgvector.NewVector(vectorNear(i)), "model_id": "isolation-model", "content": o.text(entity.kind + " chunk"),
		})
		o.add("content_versions", map[string]any{
			"id": o.id(110 + i), "team_id": team, "resource_type": entity.kind, "resource_id": entity.id,
			"version_number": 1, "content": o.text(entity.kind + " version"), "created_by": owner,
			"change_summary": o.text("change"),
		})
	}
}

// seedWorkOfFormerMember adds what a former member wrote in the team, with a type
// and a status nothing else has.
func seedWorkOfFormerMember(o *organization, author string) {
	for i, table := range []string{"prompts", "artifacts", "blueprints", "memories"} {
		values := map[string]any{
			"id": o.id(120 + i), "user_id": author, "team_id": o.ids[teamID], "project_id": o.ids[projectID],
			"slug": o.slug("former"), "status": o.slug("status"),
		}
		switch table {
		case "prompts":
			values["name"], values["body"], values["mcp_expose"] = o.text("former"), o.text("former body"), true
		case "memories":
			delete(values, "slug")
			values["title"], values["text"] = o.text("former"), o.text("former text")
		default:
			values["title"], values["content"], values["type"] = o.text("former"), o.text("former content"), o.slug("type")
		}
		if table == "blueprints" {
			values["path"], values["type"] = o.slug("former")+".md", "codex" // the types are fixed
		}
		o.add(table, values)
	}
}

// seedLockedResources adds a locked prompt, artifact and blueprint.
func seedLockedResources(o *organization, owner string) {
	locked := func(id, name string, values map[string]any) map[string]any {
		values["id"], values["slug"], values["user_id"], values["team_id"] = id, o.slug(name), owner, o.ids[teamID]
		values["project_id"], values["locked_by"], values["locked_at"] = o.ids[lockedProjectID], owner, time.Now()
		values["lock_comment"] = o.text("lock comment")
		return values
	}
	o.ids[lockedPromptSlug], o.ids[lockedArtifactSlug] = o.slug("locked-prompt"), o.slug("locked-artifact")
	o.ids[lockedBlueprintSlug] = o.slug("locked-blueprint")
	o.add("prompts", locked(o.id(82), "locked-prompt", map[string]any{
		"name": o.text("locked prompt"), "body": o.text("locked prompt body"), "status": "published",
	}))
	o.add("artifacts", locked(o.id(83), "locked-artifact", map[string]any{
		"title": o.text("locked artifact"), "content": o.text("locked artifact content"), "status": "active",
		"type": "general",
	}))
	o.add("blueprints", locked(o.id(84), "locked-blueprint", map[string]any{
		"title": o.text("locked blueprint"), "content": o.text("locked blueprint content"), "status": "active",
		"type": "general", "path": o.slug("locked-blueprint") + ".md",
	}))
}

// seedResourceRecords adds what hangs off the resources.
func seedResourceRecords(o *organization, owner string) {
	team, project, artifact := o.ids[teamID], o.ids[projectID], o.ids[artifactID]
	o.add("prompt_references", map[string]any{
		"id": o.id(17), "prompt_id": o.ids[promptID], "referenced_prompt_id": o.id(16),
	})
	o.ids[shareToken] = o.slug("share")
	o.add("prompt_shares", map[string]any{
		"id": o.id(18), "prompt_id": o.ids[promptID], "share_token": o.slug("share"), "share_type": "restricted",
		"created_by": owner,
	})
	o.add("prompt_share_access", map[string]any{
		"id": o.id(19), "share_id": o.id(18), "email": o.slug("reader") + "@example.com",
	})
	o.ids[attachmentID] = o.id(20)
	o.add("attachments", map[string]any{
		"id": o.id(20), "team_id": team, "user_id": owner, "owner_type": "artifact", "owner_id": artifact,
		"file_name": o.slug("file") + ".txt", "content_type": "text/plain", "size_bytes": 1,
		"gcs_object_key": o.slug("object"),
	})
	o.ids[commentID] = o.id(21)
	o.add("comments", map[string]any{
		"id": o.id(21), "team_id": team, "resource_type": "artifact", "resource_id": artifact, "user_id": owner,
		"content": o.text("comment"),
	})
	for i, other := range []struct{ kind, id string }{
		{"prompt", o.ids[promptID]}, {"blueprint", o.ids[blueprintID]}, {"memory", o.ids[memoryID]},
	} {
		o.add("comments", map[string]any{
			"id": o.id(130 + i), "team_id": team, "resource_type": other.kind, "resource_id": other.id,
			"user_id": o.ids[userID], "content": o.text(other.kind + " comment"),
		})
		if other.kind == "memory" {
			continue // cannot have files or a lock, and has a relation below
		}
		o.add("attachments", map[string]any{
			"id": o.id(140 + i), "team_id": team, "user_id": owner, "owner_type": other.kind, "owner_id": other.id,
			"file_name": o.slug(other.kind+"-file") + ".txt", "content_type": "text/plain", "size_bytes": 1,
			"gcs_object_key": o.slug("object"),
		})
		o.add("resource_lock_events", map[string]any{
			"id": o.id(150 + i), "team_id": team, "resource_type": other.kind, "resource_id": other.id,
			"action": "locked", "actor_user_id": owner, "comment": o.text(other.kind + " lock comment"),
		})
	}
	o.add("resource_relations", map[string]any{
		"id": o.id(160), "team_id": team, "project_id": project, "from_type": "prompt", "from_id": o.ids[promptID],
		"to_type": "blueprint", "to_id": o.ids[blueprintID], "relation_type": "governed-by", "origin": "human",
		"status": "confirmed", "created_by": owner,
	})
	o.ids[relationID] = o.id(22)
	o.add("resource_relations", map[string]any{
		"id": o.id(22), "team_id": team, "project_id": project, "from_type": "artifact", "from_id": artifact,
		"to_type": "memory", "to_id": o.ids[memoryID], "relation_type": "explained-by", "origin": "ai",
		"status": "suggested", "created_by": owner,
	})
	o.ids[feedID], o.ids[feedItemID] = o.id(23), o.id(24)
	o.add("feeds", map[string]any{
		"id": o.id(23), "team_id": team, "name": o.text("feed"), "description": o.text("feed description"),
		"created_by_user_id": owner,
	})
	o.add("feed_items", map[string]any{
		"id": o.id(24), "team_id": team, "feed_id": o.id(23), "project_id": project, "title": o.text("feed item"),
		"content": o.text("feed item content"), "excerpt": o.text("feed item excerpt"),
		"ai_assistant_name": o.slug("assistant"), "posted_by_user_id": owner,
	})
	o.ids[archivedFeedItemID] = o.id(85)
	o.add("feed_items", map[string]any{
		"id": o.id(85), "team_id": team, "feed_id": o.id(23), "title": o.text("archived feed item"),
		"content": o.text("archived feed item content"), "excerpt": o.text("archived feed item excerpt"),
		"ai_assistant_name": o.slug("assistant"), "posted_by_user_id": owner, "archived_at": time.Now(),
	})
	o.add("feed_item_replies", map[string]any{
		"id": o.id(25), "team_id": team, "feed_item_id": o.id(24), "content": o.text("reply"), "posted_by_user_id": owner,
	})
	o.ids[freshnessRuleID] = o.id(26)
	o.add("freshness_rules", map[string]any{
		"id": o.id(26), "team_id": team, "project_id": project, "resource_types": pq.StringArray{"artifact"},
		"threshold_days": 30, "mediums": pq.StringArray{"cli"},
	})
	// The rules only watch the CLI, which the suite does not use. Otherwise every
	// read would clear the state in the background, sometimes before the server puts
	// it into the answer to that read.
	o.add("resource_freshness", map[string]any{
		"id": o.id(27), "team_id": team, "project_id": project, "resource_type": "artifact", "resource_id": artifact,
		"status": "stale", "reason": o.text("freshness reason"), "since": time.Now(),
		"matched_rule_ids": pq.StringArray{o.id(26), o.id(54)},
	})
}

// seedAgents adds an agent with one execution.
func seedAgents(t *testing.T, o *organization, owner, secret, externalURL string) {
	o.ids[agentID], o.ids[executionID], o.ids[conversationID] = o.id(30), o.id(31), o.id(32)
	name := "isolation" // the card at card_url, so that fetching it again changes nothing
	if o.marker == bMarker {
		name = o.slug("agent")
	}
	card, err := json.Marshal(agentCard(externalURL, name))
	require.NoError(t, err)
	o.add("agents", map[string]any{
		"id": o.id(30), "user_id": owner, "team_id": o.ids[teamID], "name": o.text("agent"),
		"description": o.text("agent description"), "status": "active", "credentials": fmt.Sprintf(`{"token": {"type": "http", "value": %q}}`, secret),
		"card_url":   externalURL + agentCardPath,
		"agent_card": string(card),
		// Reading an agent with an old card fetches it again in the background,
		// which could change the agent while a later request updates it.
		"last_synced_at": time.Now(),
	})
	o.add("agent_executions", map[string]any{
		"id": o.id(31), "agent_id": o.id(30), "user_id": owner, "status": "running", "conversation_id": o.id(32),
		"input":  fmt.Sprintf(`{"message": %q}`, o.text("execution input")),
		"output": fmt.Sprintf(`{"message": %q}`, o.text("execution output")), "task_id": o.slug("task"),
	})
	o.add("agent_execution_events", map[string]any{
		"id": o.id(33), "execution_id": o.id(31), "event_type": "task", "sequence_number": 1,
		"event_data": fmt.Sprintf(`{"message": %q}`, o.text("event")),
	})
}

// seedProviders adds the model, embedding, email and GitHub providers of the
// team and of the organization, with their secrets.
func seedProviders(o *organization, owner, secret, externalURL string, n int) {
	team, org := o.ids[teamID], o.ids[organizationID]
	o.ids[modelProviderID], o.ids[orgModelProviderID] = o.id(40), o.id(41)
	o.ids[embeddingProviderID], o.ids[orgEmbeddingProvider] = o.id(42), o.id(43)
	provider := func(id, name string) map[string]any {
		return map[string]any{
			"id": id, "name": o.text(name), "provider_type": "openai_compatible", "api_key_encrypted": secret,
			"base_url": externalURL, "model": "isolation-model", "is_default": true,
		}
	}
	forTeam := func(values map[string]any) map[string]any {
		values["team_id"], values["user_id"] = team, owner
		return values
	}
	forOrganization := func(values map[string]any) map[string]any {
		values["organization_id"] = org
		return values
	}
	o.add("model_providers", forTeam(provider(o.id(40), "model provider")))
	organizationProvider := forOrganization(provider(o.id(41), "organization model provider"))
	organizationProvider["user_id"] = owner
	o.add("model_providers", organizationProvider)
	o.add("embedding_providers", forTeam(provider(o.id(42), "embedding provider")))
	o.add("embedding_providers", forOrganization(provider(o.id(43), "organization embedding provider")))

	email := func(owner, id string) map[string]any {
		return map[string]any{
			owner: id, "provider_type": "smtp", "secret_encrypted": secret, "from_name": o.text("sender"),
			"from_address": o.slug("sender") + "@example.com",
			"settings":     fmt.Sprintf(`{"host": "127.0.0.1", "port": "1", "username": %q}`, o.slug("smtp")),
		}
	}
	o.add("team_email_providers", email("team_id", team))
	o.add("organization_email_providers", email("organization_id", org))

	o.ids[githubWebhookToken] = o.slug("webhook")
	o.ids[installationID] = fmt.Sprint(990001 + n)
	app := func(id, token string) map[string]any {
		return map[string]any{
			"id": id, "app_id": o.slug(token), "app_slug": o.slug(token), "client_id": o.slug(token),
			"private_key_encrypted": secret, "client_secret_encrypted": secret, "webhook_secret_encrypted": secret,
			"webhook_token": o.slug(token),
		}
	}
	installation := func(id, app string) map[string]any {
		return map[string]any{
			"id": id, "installation_id": 990001 + n, "account_login": o.slug("account"), "account_type": "Organization",
			"target_type": "Organization", "encrypted_access_token": secret, "app_config_id": app,
			"token_expires_at": time.Now().Add(time.Hour),
		}
	}
	o.add("github_app_configs", forTeam(app(o.id(44), "webhook")))
	o.add("github_app_configs", forOrganization(app(o.id(45), "organization-webhook")))
	teamInstallation := installation(o.id(46), o.id(44))
	teamInstallation["team_id"] = team
	o.add("github_installations", teamInstallation)
	o.add("github_installations", forOrganization(installation(o.id(47), o.id(45))))
}

// seedSettings adds the settings, types and statuses of the team and of the
// organization.
func seedSettings(o *organization, owner string, n int) {
	team, org := o.ids[teamID], o.ids[organizationID]
	o.ids[typeID], o.ids[orgTypeID], o.ids[statusID], o.ids[orgStatusID] = o.id(50), o.id(51), o.id(52), o.id(53)
	o.ids[typeSlug], o.ids[statusSlug] = o.slug("type"), o.slug("status")
	custom := func(id, name, column, owning string, values map[string]any) map[string]any {
		values["id"], values["slug"], values["name"], values[column] = id, o.slug(name), o.text(name), owning
		values["created_by"] = owner
		return values
	}
	o.add("types", custom(o.id(50), "type", "team_id", team, map[string]any{"resource_type": "artifacts"}))
	o.add("types", custom(o.id(51), "org-type", "organization_id", org, map[string]any{"resource_type": "artifacts"}))
	o.add("team_statuses", custom(o.id(52), "status", "team_id", team, map[string]any{"resource_type": "artifact"}))
	o.add("team_statuses", custom(o.id(53), "org-status", "organization_id", org,
		map[string]any{"resource_type": "artifact"}))

	o.ids[orgFreshnessRuleID] = o.id(54)
	o.add("organization_freshness_rules", map[string]any{
		"id": o.id(54), "organization_id": org, "resource_types": pq.StringArray{"artifact"}, "threshold_days": 30 + n,
		"mediums": pq.StringArray{"cli"},
	})
	for column, id := range map[string]string{"team_id": team, "organization_id": org} {
		scope, provider := strings.TrimSuffix(column, "_id"), o.ids[modelProviderID]
		if id == org {
			provider = o.ids[orgModelProviderID]
		}
		o.add(scope+"_search_settings", map[string]any{
			column: id, "recency_ranking_enabled": true, "rank_weight_relevance": 1, "rank_weight_created": n,
			"rank_weight_updated": 0, "rank_half_life_days": 30 + n,
		})
		o.add(scope+"_ai_summary_settings", map[string]any{
			column: id, "enabled": true, "model_provider_id": provider, "top_n": 3 + n, "style": "concise",
			"max_output_tokens": 100 + n,
		})
		o.add(scope+"_freshness_settings", map[string]any{
			// Where it is enabled, reading a stale resource changes it a moment later.
			column: id, "interval_seconds": 86400 + n*3600, "reversibility_enabled": n == 1,
		})
	}
	o.add("schedules", map[string]any{
		"id": o.id(55), "team_id": team, "job_type": "freshness_evaluate", "interval_seconds": 86400,
		"next_run_at": time.Now().Add(24 * time.Hour),
	})
}

// seedHistory adds what the system records about people's work.
func seedHistory(o *organization, owner string) {
	team, org, project, artifact := o.ids[teamID], o.ids[organizationID], o.ids[projectID], o.ids[artifactID]
	o.ids[activityID], o.ids[notificationID], o.ids[apiKeyID] = o.id(60), o.id(61), o.id(62)
	o.add("activities", map[string]any{
		"id": o.id(60), "user_id": owner, "activity_type": o.slug("activity"), "entity_type": o.slug("entity"),
		"entity_id": artifact, "description": o.text("activity"), "organization_id": org,
	})
	o.add("notifications", map[string]any{
		"id": o.id(61), "recipient_user_id": owner, "team_id": team, "type": "isolation", "category": "team",
		"title": o.text("notification"), "body": o.text("notification body"),
	})
	o.add("notification_deliveries", map[string]any{
		"id": o.id(63), "notification_id": o.id(61), "channel": "in_app", "status": "delivered",
	})
	o.add("notification_digest_queue", map[string]any{
		"id": o.id(64), "user_id": owner, "notification_id": o.id(61), "scheduled_for": time.Now().Add(24 * time.Hour),
	})
	o.add("api_keys", map[string]any{
		"id": o.id(62), "user_id": owner, "name": o.text("key"), "key_hash": o.slug("key-hash"),
		"key_prefix": o.slug("key"), "organization_id": org,
	})
	o.add("api_key_integration_permissions", map[string]any{
		"id": o.id(65), "api_key_id": o.id(62), "integration_code": "cli",
	})
	o.add("audit_events", map[string]any{
		"id": o.id(66), "actor_user_id": o.ids[userID], "actor_email": o.slug("member") + "@example.com",
		"actor_name": o.text("member"), "actor_type": "user", "team_id": team, "team_name": o.text("team"),
		"project_id": project, "project_name": o.text("project"), "operation": o.slug("operation"),
		"resource_type": "artifact", "resource_id": artifact, "resource_name": o.text("artifact"), "source": "web",
		"outcome": "success", "organization_id": org,
	})
	o.add("resource_access_events", map[string]any{
		"id": o.id(67), "team_id": team, "user_id": owner, "resource_type": "artifact", "resource_id": artifact,
		"source": "web",
	})
	o.add("resource_write_events", map[string]any{
		"id": o.id(68), "team_id": team, "project_id": project, "user_id": owner, "resource_type": "artifact",
		"resource_id": artifact, "action": "create", "source": "web",
	})
	o.add("resource_lock_events", map[string]any{
		"id": o.id(69), "team_id": team, "resource_type": "artifact", "resource_id": artifact, "action": "locked",
		"actor_user_id": owner, "comment": o.text("lock comment"),
	})
	o.add("resource_freshness_audit", map[string]any{
		"id": o.id(70), "team_id": team, "resource_type": "artifact", "resource_id": artifact, "action": "flagged",
		"rule_id": o.ids[freshnessRuleID], "reason": o.text("freshness audit"),
	})
	o.add("team_settings_audit", map[string]any{
		"id": o.id(71), "team_id": team, "actor_user_id": owner, "surface": "types", "source_team_id": team,
		"detail": fmt.Sprintf(`{"name": %q}`, o.text("settings")),
	})
	o.add("embedding_jobs", map[string]any{
		"id": o.id(72), "entity_type": "artifact", "entity_id": artifact, "user_id": owner, "state": "done",
		"payload": fmt.Sprintf(`{"team_id": %q}`, team),
	})
	o.add("embedding_switches", map[string]any{
		"team_id": team, "organization_id": org, "provider_id": o.ids[orgEmbeddingProvider], "model_id": "isolation-model",
		"status": "done",
	})
	o.add("oauth_pkce_sessions", map[string]any{
		"signature": o.slug("pkce"), "request_id": o.slug("pkce-request"), "client_id": o.slug("client"),
		"subject": owner, "organization_id": org,
	})
	o.add("webhook_events", map[string]any{
		"id": o.id(73), "event_id": o.slug("event"), "event_type": "installation", "team_id": team,
	})
}
