//go:build integration

package postgres

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/storage"
)

// guardScope is a project of one team (own) that may hold records of another
// team (theirs), as records stored before the project check existed can.
type guardScope struct {
	own, theirs lockScope
	ownSlug     string
}

func newGuardScope(t *testing.T) guardScope {
	t.Helper()
	s := guardScope{own: newLockScope(t), theirs: newLockScope(t)}
	s.ownSlug = columnOf(t, "projects", "slug", s.own.projectID)
	return s
}

// guardRecords inserts one record per type that is deleted with its project,
// written by the scope's user, in the scope's team and project.
func guardRecords() map[string]func(t *testing.T, s lockScope) string {
	records := map[string]func(t *testing.T, s lockScope) string{
		"memories": func(t *testing.T, s lockScope) string {
			return insertTestMemory(t, s.userID, s.teamID, s.projectID, "a memory")
		},
	}
	for _, target := range lockTargets() {
		records[target.table] = func(t *testing.T, s lockScope) string { return target.insert(t, s).id }
	}
	return records
}

// guardTypeNames are the names the guard logs for the tables.
var guardTypeNames = map[string]string{
	"prompts": "prompt", "artifacts": "artifact", "blueprints": "blueprint", "memories": "memory",
}

// misplaced is the scope of a record of the other team in this team's project.
func (s guardScope) misplaced() lockScope {
	at := s.theirs
	at.projectID = s.own.projectID
	return at
}

// guardDeletes are the ways a project goes away.
func guardDeletes() map[string]func(ctx context.Context, s guardScope) error {
	return map[string]func(ctx context.Context, s guardScope) error{
		"project": func(ctx context.Context, s guardScope) error {
			return NewProjectRepository(integrationDB).Delete(ctx, s.own.teamID, s.own.userID, s.ownSlug)
		},
		"team": func(ctx context.Context, s guardScope) error {
			return NewTeamRepository(integrationDB).Delete(ctx, s.own.userID, s.own.teamID)
		},
		"user": func(ctx context.Context, s guardScope) error {
			_, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, s.own.userID)
			return err
		},
	}
}

func rowExists(t *testing.T, table, id string) bool {
	t.Helper()
	return countRows(t, integrationDB.DB, "SELECT count(*) FROM "+table+" WHERE id = $1", id) == 1
}

// No delete takes a record of another team along, whichever way the project
// would go; with only its own records the same delete works.
func TestIntegrationProjectGuard_KeepsRecordsOfAnotherTeam(t *testing.T) {
	ctx := context.Background()
	for way, remove := range guardDeletes() {
		for table, insert := range guardRecords() {
			t.Run(way+"/"+table, func(t *testing.T) {
				s := newGuardScope(t)
				own, theirs := insert(t, s.own), insert(t, s.misplaced())

				err := remove(ctx, s)
				var foreign *repositories.ForeignRecordsError
				require.ErrorAs(t, err, &foreign)
				assert.Equal(t, 1, foreign.Count)
				require.Len(t, foreign.Records, 1)
				assert.Equal(t, repositories.ForeignRecord{
					Type: guardTypeNames[table], ID: theirs,
					TeamID: s.theirs.teamID, ProjectID: s.own.projectID,
				}, foreign.Records[0])
				assert.Contains(t, err.Error(), theirs, "the log names the record")
				assert.True(t, rowExists(t, table, theirs))
				assert.True(t, rowExists(t, table, own), "a refused delete removes nothing")
				assert.True(t, rowExists(t, "projects", s.own.projectID))
				assert.Equal(t, 1, countRows(t, integrationDB.DB,
					"SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2", s.own.teamID, s.own.userID))

				setColumn(t, table, "project_id", theirs, s.theirs.projectID)
				require.NoError(t, remove(ctx, s))
				assert.False(t, rowExists(t, "projects", s.own.projectID))
				assert.False(t, rowExists(t, table, own))
				assert.True(t, rowExists(t, table, theirs))
			})
		}
	}
}

// A locked record of the other team is protected too, and the refusal does not
// name it: only locks of the project's own team are listed.
func TestIntegrationProjectGuard_LockedRecordOfAnotherTeam(t *testing.T) {
	ctx := context.Background()
	for _, target := range lockTargets() {
		t.Run(target.resourceType, func(t *testing.T) {
			s := newGuardScope(t)
			insertTestProject(t, s.own.userID, s.own.teamID) // not the last project
			row := target.insert(t, s.misplaced())
			require.NoError(t, target.setLock(ctx, s.theirs.teamID, row.id, s.theirs.userID, "keep"))

			err := newIntegrationProjectService().DeleteProject(ctx, s.own.teamID, s.own.userID, s.ownSlug)
			var foreign *repositories.ForeignRecordsError
			require.ErrorAs(t, err, &foreign)
			assert.True(t, lockIsHeld(t, target.table, row.id))
		})
	}
}

// The user's projects in teams of other people go with the account as well.
func TestIntegrationProjectGuard_UserDeleteCoversProjectsInOtherTeams(t *testing.T) {
	s := newGuardScope(t)
	elsewhere := newLockScope(t)
	created := insertTestProject(t, s.own.userID, elsewhere.teamID)
	id := insertTestMemory(t, s.theirs.userID, s.theirs.teamID, created, "misplaced")

	err := guardDeletes()["user"](context.Background(), s)
	var foreign *repositories.ForeignRecordsError
	require.ErrorAs(t, err, &foreign)
	assert.True(t, rowExists(t, "memories", id))
}

// What the user wrote, and what is in the teams they own, goes with the account
// wherever it sits: it does not block the delete. A colleague's record does.
func TestIntegrationProjectGuard_UserDeleteIgnoresWhatGoesWithTheAccount(t *testing.T) {
	ctx := context.Background()
	for table, insert := range guardRecords() {
		t.Run(table, func(t *testing.T) {
			s := newGuardScope(t)
			ownTeam2 := insertTestTeam(t, s.own.userID)
			at := func(userID, teamID string) string {
				return insert(t, lockScope{userID: userID, teamID: teamID, projectID: s.own.projectID})
			}
			inOwnTeam := at(s.own.userID, ownTeam2)
			elsewhere := at(s.own.userID, s.theirs.teamID)
			byOther := at(s.theirs.userID, ownTeam2)
			colleague := at(s.theirs.userID, s.theirs.teamID)

			_, _, err := NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, s.own.userID)
			var foreign *repositories.ForeignRecordsError
			require.ErrorAs(t, err, &foreign)
			require.Len(t, foreign.Records, 1)
			assert.Equal(t, colleague, foreign.Records[0].ID)

			setColumn(t, table, "project_id", colleague, s.theirs.projectID)
			_, _, err = NewAdminRepository(integrationDB).DeleteUserIfUnblocked(ctx, s.own.userID)
			require.NoError(t, err)
			for _, id := range []string{inOwnTeam, elsewhere, byOther} {
				assert.False(t, rowExists(t, table, id))
			}
			assert.True(t, rowExists(t, table, colleague))
		})
	}
}

// The list of records is capped, the total is not.
func TestIntegrationProjectGuard_ListIsCapped(t *testing.T) {
	s := newGuardScope(t)
	const total = repositories.MaxForeignRecordsListed + 2
	for range total {
		insertTestMemory(t, s.theirs.userID, s.theirs.teamID, s.own.projectID, "m")
	}
	err := guardDeletes()["project"](context.Background(), s)
	var foreign *repositories.ForeignRecordsError
	require.ErrorAs(t, err, &foreign)
	assert.Equal(t, total, foreign.Count)
	assert.Len(t, foreign.Records, repositories.MaxForeignRecordsListed)
}

// The repository checks for locked records itself, in the transaction of the
// delete: a lock set after the service's own check still holds.
func TestIntegrationProjectGuard_DeleteChecksLocksItself(t *testing.T) {
	ctx := context.Background()
	for _, target := range lockTargets() {
		t.Run(target.resourceType, func(t *testing.T) {
			s := newGuardScope(t)
			row := target.insert(t, s.own)
			require.NoError(t, target.setLock(ctx, s.own.teamID, row.id, s.own.userID, "keep"))

			var locked *repositories.LockedResourcesError
			require.ErrorAs(t, guardDeletes()["project"](ctx, s), &locked)
			assert.True(t, rowExists(t, target.table, row.id))
		})
	}
}

// A project created while its team is being deleted waits and then fails, so it
// can't slip past the check.
func TestIntegrationProjectGuard_NewProjectWaitsForTheTeamDelete(t *testing.T) {
	ctx := context.Background()
	s := newGuardScope(t)
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	require.NoError(t, guardTeamDelete(ctx, tx, s.own.teamID))

	created := make(chan error, 1)
	go func() {
		_, err := integrationDB.ExecContext(ctx,
			`INSERT INTO projects (user_id, team_id, name, slug) VALUES ($1, $2, 'late', 'late')`,
			s.own.userID, s.own.teamID)
		created <- err
	}()
	select {
	case err := <-created:
		t.Fatalf("the project was created during the delete: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM teams WHERE id = $1`, s.own.teamID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	require.True(t, isPQCode(<-created, "23503"))
}

// The purge skips a workspace that holds a record of another team, deletes
// nothing of it, its stored objects included, and still purges the others.
func TestIntegrationProjectGuard_WorkspacePurge(t *testing.T) {
	ctx := context.Background()
	kept := newRemovalFixture(t)
	other := *kept // the same organization, another leaver
	purged := &other
	purged.member = createOrgTestUser(t, "leaver2").ID
	purged.workspace = purged.teamOf(t, purged.member, "workspace2", true)
	purged.workspacePromptID = insertTestPrompt(t, purged.member, purged.workspace,
		insertTestProject(t, purged.member, purged.workspace), "secret", "body", "published")
	keptKey, purgedKey := kept.addWorkspaceContent(t), purged.addWorkspaceContent(t)
	theirs := newLockScope(t)
	project := insertTestProject(t, kept.member, kept.workspace)
	id := insertTestArtifact(t, theirs.userID, theirs.teamID, project, "misplaced", "c", "active")
	for _, f := range []*removalFixture{kept, purged} {
		f.remove(t)
		f.expire(t)
	}

	store := &recordingStore{}
	service := services.NewWorkspacePurgeService(kept.orgs, store, nil, slog.New(slog.DiscardHandler))
	_, failed, skipped, err := service.Purge(ctx)
	require.NoError(t, err)
	assert.False(t, skipped)
	assert.Equal(t, 1, failed)

	assert.True(t, rowExists(t, "teams", kept.workspace))
	assert.True(t, rowExists(t, "artifacts", id))
	assert.NotContains(t, store.deleted, keptKey)
	assert.False(t, rowExists(t, "teams", purged.workspace))
	assert.Contains(t, store.deleted, purgedKey)
}

// Search names the project of a result only when it belongs to the result's
// team, by keyword and by embedding.
func TestIntegrationSearch_NamesOnlyProjectsOfTheTeam(t *testing.T) {
	ctx := context.Background()
	resetIntegrationTables(t)
	s := newGuardScope(t)
	repo := NewSearchRepository(integrationDB)
	name := columnOf(t, "projects", "name", s.theirs.projectID)
	want := map[string]string{
		insertTestMemory(t, s.theirs.userID, s.theirs.teamID, s.theirs.projectID, "needle at home"): name,
		insertTestMemory(t, s.theirs.userID, s.theirs.teamID, s.own.projectID, "needle misplaced"):  "",
	}
	vec := make([]float32, 1024)
	vec[0] = 1
	for id := range want {
		insertTestEmbedding(t, testEmbedding{
			userID: s.theirs.userID, teamID: s.theirs.teamID, entityType: "memory", entityID: id,
			modelID: "m", content: "needle", vec: vec,
		})
	}

	page := repositories.Page{Limit: 10}
	keyword, _, err := repo.SearchKeyword(ctx, s.theirs.teamID, "needle", []string{"memory"}, "", page)
	require.NoError(t, err)
	similar, _, err := repo.SearchSimilar(ctx, s.theirs.teamID, vec, "m", []string{"memory"}, "", page)
	require.NoError(t, err)
	for _, rows := range [][]models.SearchResultRow{keyword, similar} {
		got := map[string]string{}
		for _, row := range rows {
			got[row.EntityID] = row.ProjectName
		}
		assert.Equal(t, want, got)
	}
}

// moveSQL is a move as releases without the project check made it.
const moveSQL = `UPDATE artifacts SET project_id = $2 WHERE id = $1`

// A move that is under way when the delete starts: the delete waits for it and
// then sees the record.
func TestIntegrationProjectGuard_DeleteWaitsForAMoveUnderWay(t *testing.T) {
	ctx := context.Background()
	for way, remove := range guardDeletes() {
		t.Run(way, func(t *testing.T) {
			s := newGuardScope(t)
			id := insertTestArtifact(t, s.theirs.userID, s.theirs.teamID, s.theirs.projectID, "a", "c", "active")
			move, err := integrationDB.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer move.Rollback() //nolint:errcheck
			_, err = move.ExecContext(ctx, moveSQL, id, s.own.projectID)
			require.NoError(t, err)

			done := make(chan error, 1)
			go func() { done <- remove(ctx, s) }()
			requireStillWaiting(t, done)
			require.NoError(t, move.Commit())

			// The delete of a user is serializable: it may fail with a
			// serialization error instead, and a retry then sees the record.
			err = <-done
			var foreign *repositories.ForeignRecordsError
			if !errors.As(err, &foreign) {
				require.True(t, way == "user" && isPQCode(err, "40001"), "%v", err)
			}
			assert.True(t, rowExists(t, "artifacts", id))
			require.ErrorAs(t, remove(ctx, s), &foreign)
		})
	}
}

// The delete of an account reads one snapshot, so a move that commits after it
// is invisible to the check. The delete then fails rather than take the record.
func TestIntegrationProjectGuard_UserDeleteMissesNoMoveAfterItsSnapshot(t *testing.T) {
	ctx := context.Background()
	s := newGuardScope(t)
	id := insertTestArtifact(t, s.theirs.userID, s.theirs.teamID, s.theirs.projectID, "a", "c", "active")

	tx, err := integrationDB.BeginTx(ctx, adminDeleteTxOptions)
	require.NoError(t, err)
	defer tx.Rollback()                                        //nolint:errcheck
	blockers, err := scanDeleteBlockers(ctx, tx, s.own.userID) // takes the snapshot
	require.NoError(t, err)
	require.Empty(t, blockers)
	_, err = integrationDB.ExecContext(ctx, moveSQL, id, s.own.projectID)
	require.NoError(t, err)

	require.NoError(t, guardUserDelete(ctx, tx, s.own.userID), "the snapshot does not show the move")
	_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, s.own.userID)
	require.True(t, isPQCode(err, "40001"), "%v", err)
	require.NoError(t, tx.Rollback())
	assert.True(t, rowExists(t, "artifacts", id))
}

// A team handed to someone else after the delete took its snapshot survives, so
// its records don't go with the account: the delete fails instead.
func TestIntegrationProjectGuard_UserDeleteMissesNoTeamHandover(t *testing.T) {
	ctx := context.Background()
	s := newGuardScope(t)
	team := insertTestTeam(t, s.own.userID)
	id := insertTestMemory(t, s.theirs.userID, team, s.own.projectID, "in a team of the user")

	tx, err := integrationDB.BeginTx(ctx, adminDeleteTxOptions)
	require.NoError(t, err)
	defer tx.Rollback()                                //nolint:errcheck
	_, err = scanDeleteBlockers(ctx, tx, s.own.userID) // takes the snapshot
	require.NoError(t, err)
	setColumn(t, "teams", "owner_id", team, s.theirs.userID)

	err = guardUserDelete(ctx, tx, s.own.userID)
	require.True(t, isPQCode(err, "40001"), "%v", err)
	require.NoError(t, tx.Rollback())
	assert.True(t, rowExists(t, "memories", id))
}

// A move that starts after the check waits for the delete and then fails: the
// record stays where it was.
func TestIntegrationProjectGuard_MoveWaitsForTheDelete(t *testing.T) {
	ctx := context.Background()
	s := newGuardScope(t)
	id := insertTestArtifact(t, s.theirs.userID, s.theirs.teamID, s.theirs.projectID, "a", "c", "active")

	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback() //nolint:errcheck
	require.NoError(t, guardTeamDelete(ctx, tx, s.own.teamID))

	done := make(chan error, 1)
	go func() {
		_, moveErr := integrationDB.ExecContext(ctx, moveSQL, id, s.own.projectID)
		done <- moveErr
	}()
	requireStillWaiting(t, done)
	_, err = tx.ExecContext(ctx, `DELETE FROM teams WHERE id = $1`, s.own.teamID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())

	require.True(t, isPQCode(<-done, "23503"), "the project is gone, so its foreign key check fails")
	assert.Equal(t, s.theirs.projectID, columnOf(t, "artifacts", "project_id", id))
}

// Moves and deletes at the same moment never deadlock and never lose a record.
func TestIntegrationProjectGuard_ConcurrentMovesAndDeletes(t *testing.T) {
	ctx := context.Background()
	const rounds, moves = 25, 4
	for way, remove := range guardDeletes() {
		t.Run(way, func(t *testing.T) {
			for range rounds {
				s := newGuardScope(t)
				ids := make([]string, moves)
				for i := range ids {
					ids[i] = insertTestArtifact(t, s.theirs.userID, s.theirs.teamID, s.theirs.projectID, "a", "c", "active")
				}

				start, errs := make(chan struct{}), make([]error, moves+1)
				var wg sync.WaitGroup
				for i, id := range ids {
					wg.Go(func() {
						<-start
						_, errs[i] = integrationDB.ExecContext(ctx, moveSQL, id, s.own.projectID)
					})
				}
				wg.Go(func() {
					<-start
					errs[moves] = remove(ctx, s)
				})
				close(start)
				wg.Wait()

				for _, err := range errs {
					require.False(t, isPQCode(err, "40P01"), "deadlock: %v", err)
				}
				for _, id := range ids {
					require.True(t, rowExists(t, "artifacts", id), "a record of the other team was deleted")
				}
			}
		})
	}
}

func requireStillWaiting(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		require.Fail(t, "did not wait for the other transaction", "%v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

func isPQCode(err error, code pq.ErrorCode) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == code
}

// recordingStore records what a purge deletes.
type recordingStore struct {
	storage.ObjectStore
	deleted []string
}

func (s *recordingStore) Delete(_ context.Context, key string) error {
	s.deleted = append(s.deleted, key)
	return nil
}
