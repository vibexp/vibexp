//go:build integration

package postgres

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// The custom statuses and types an organization defines (#1760), against the
// migrated schema: what its teams inherit, which slugs collide, what a delete
// moves, and that none of it can be raced.

// orgDefinitionFixture is one organization with two normal teams and a private
// workspace, and a second organization with one team.
type orgDefinitionFixture struct {
	userID, org, otherOrg              string
	teamA, teamB, workspace, elsewhere string

	orgStatuses  repositories.OrganizationStatusRepository
	teamStatuses repositories.TeamStatusRepository
	orgTypes     repositories.OrganizationTypeRepository
	teamTypes    repositories.TypeRepository
}

func newOrgDefinitionFixture(t *testing.T) orgDefinitionFixture {
	t.Helper()
	f := orgDefinitionFixture{
		userID:       refScopeInsertUser(t, integrationDB.DB),
		orgStatuses:  NewOrganizationStatusRepository(integrationDB),
		teamStatuses: NewTeamStatusRepository(integrationDB),
		orgTypes:     NewOrganizationTypeRepository(integrationDB),
		teamTypes:    NewTypeRepository(integrationDB),
	}
	f.org, f.otherOrg = f.organization(t), f.organization(t)
	f.teamA = f.team(t, f.org, "Alpha", false)
	f.teamB = f.team(t, f.org, "Beta", false)
	f.workspace = f.team(t, f.org, "Private workspace", true)
	f.elsewhere = f.team(t, f.otherOrg, "Elsewhere", false)
	// Other tests count the organizations. The next reset only clears the users'
	// own rows, so these go with everything their teams hold.
	t.Cleanup(func() {
		for _, table := range []string{"teams", "organization_members", "organizations"} {
			column := "organization_id"
			if table == "organizations" {
				column = "id"
			}
			_, err := integrationDB.Exec(
				"DELETE FROM "+table+" WHERE "+column+" IN ($1, $2)", f.org, f.otherOrg)
			assert.NoError(t, err)
		}
	})
	return f
}

func (f orgDefinitionFixture) organization(t *testing.T) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(
		"INSERT INTO organizations (name, slug) VALUES ('Org', $1) RETURNING id", uuid.NewString()).Scan(&id))
	return id
}

func (f orgDefinitionFixture) team(t *testing.T, organizationID, name string, personal bool) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(
		`INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		 VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		organizationID, f.userID, name, "team-"+uuid.NewString()[:8], personal).Scan(&id))
	return id
}

func (f orgDefinitionFixture) orgStatus(t *testing.T, resourceType, slug string) *models.TeamStatus {
	t.Helper()
	status := &models.TeamStatus{
		OrganizationID: f.org, ResourceType: resourceType, Slug: slug, Name: "Org " + slug, CreatedBy: &f.userID,
	}
	require.NoError(t, f.orgStatuses.Create(context.Background(), status))
	return status
}

func (f orgDefinitionFixture) newTeamStatus(teamID, slug string) *models.TeamStatus {
	return &models.TeamStatus{TeamID: teamID, ResourceType: models.StatusResourceTypeArtifact, Slug: slug, Name: "Team " + slug}
}

func (f orgDefinitionFixture) teamStatus(t *testing.T, teamID, slug string) *models.TeamStatus {
	t.Helper()
	status := f.newTeamStatus(teamID, slug)
	require.NoError(t, f.teamStatuses.Create(context.Background(), status, testStatusAudit))
	return status
}

func (f orgDefinitionFixture) newOrgType(slug string) *models.Type {
	return &models.Type{OrganizationID: f.org, ResourceType: "artifacts", Slug: slug, Name: "Org " + slug, CreatedBy: f.userID}
}

func (f orgDefinitionFixture) newTeamType(teamID, slug string) *models.Type {
	return &models.Type{TeamID: teamID, ResourceType: "artifacts", Slug: slug, Name: "Team " + slug, CreatedBy: f.userID}
}

// artifact stores an artifact with a status and returns its id.
func (f orgDefinitionFixture) artifact(t *testing.T, teamID, status string) string {
	t.Helper()
	return insertTestArtifact(t, f.userID, teamID, insertTestProject(t, f.userID, teamID), "Title", "Body", status)
}

// typedArtifact stores an artifact with a type and returns its id.
func (f orgDefinitionFixture) typedArtifact(t *testing.T, teamID, slug string) string {
	t.Helper()
	id := f.artifact(t, teamID, models.StatusActive)
	setColumn(t, "artifacts", "type", id, slug)
	return id
}

func (f orgDefinitionFixture) lock(t *testing.T, id string) {
	t.Helper()
	require.NoError(t, NewArtifactRepository(integrationDB).SetLock(
		context.Background(), lockedStatusTeam(t, id), id, f.userID, ""))
}

// lockedStatusTeam reads the team of an artifact.
func lockedStatusTeam(t *testing.T, id string) string {
	t.Helper()
	return columnOf(t, "artifacts", "team_id::text", id)
}

func statusSources(statuses []models.TeamStatus) map[string]models.DefinitionSource {
	out := map[string]models.DefinitionSource{}
	for i := range statuses {
		out[statuses[i].Slug] = statuses[i].Source()
	}
	return out
}

func TestIntegrationOrganizationStatus_InheritedByEveryTeam(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()
	created := f.orgStatus(t, models.StatusResourceTypeArtifact, "in-review")
	require.NotEmpty(t, created.ID)
	f.teamStatus(t, f.teamA, "a-first")

	list, err := f.teamStatuses.List(ctx, f.teamA, models.StatusResourceTypeArtifact)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "in-review", list[0].Slug, "the organization's come before the team's own, whatever their names")
	assert.Equal(t, models.DefinitionSourceOrganization, list[0].Source())
	assert.Empty(t, list[0].TeamID)
	assert.Equal(t, models.DefinitionSourceTeam, list[1].Source())

	for name, teamID := range map[string]string{"team": f.teamB, "private workspace": f.workspace} {
		list, err = f.teamStatuses.List(ctx, teamID, models.StatusResourceTypeArtifact)
		require.NoError(t, err)
		assert.Equal(t, map[string]models.DefinitionSource{"in-review": models.DefinitionSourceOrganization},
			statusSources(list), name)
		confirmed, err := f.teamStatuses.ConfirmSlug(ctx, teamID, models.StatusResourceTypeArtifact, "in-review")
		require.NoError(t, err)
		assert.True(t, confirmed, name)
	}

	list, err = f.teamStatuses.List(ctx, f.elsewhere, models.StatusResourceTypeArtifact)
	require.NoError(t, err)
	assert.Empty(t, list, "another organization's team inherits nothing")
	confirmed, err := f.teamStatuses.ConfirmSlug(ctx, f.elsewhere, models.StatusResourceTypeArtifact, "in-review")
	require.NoError(t, err)
	assert.False(t, confirmed)

	list, err = f.teamStatuses.List(ctx, f.teamB, models.StatusResourceTypeMemory)
	require.NoError(t, err)
	assert.Empty(t, list, "only for the resource type it was defined for")

	count, err := f.teamStatuses.Count(ctx, f.teamA, models.StatusResourceTypeArtifact)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "an inherited status does not use up the team's own limit")

	// The team can neither read it by id, rename it nor delete it.
	_, err = f.teamStatuses.GetByID(ctx, f.teamA, created.ID)
	require.ErrorIs(t, err, repositories.ErrTeamStatusNotFound)
	_, err = f.teamStatuses.UpdateName(ctx, f.teamA, created.ID, "Mine", testStatusAudit)
	require.ErrorIs(t, err, repositories.ErrTeamStatusNotFound)
	_, _, err = f.teamStatuses.DeleteAndReassign(ctx, f.teamA, created.ID, models.StatusActive, testStatusAudit)
	require.ErrorIs(t, err, repositories.ErrTeamStatusNotFound)
}

func TestIntegrationOrganizationStatus_Management(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()
	created := f.orgStatus(t, models.StatusResourceTypeArtifact, "in-review")

	renamed, err := f.orgStatuses.UpdateName(ctx, f.org, created.ID, "Under review")
	require.NoError(t, err)
	assert.Equal(t, "Org in-review", renamed.PreviousName)
	assert.Equal(t, "Under review", renamed.Status.Name)
	assert.Equal(t, f.org, renamed.Status.OrganizationID)

	got, err := f.orgStatuses.GetByID(ctx, f.org, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "Under review", got.Name)

	// Another organization's id is not found, and a team's row is not the organization's.
	teamOwned := f.teamStatus(t, f.teamA, "shipped")
	for name, id := range map[string][2]string{
		"another organization": {f.otherOrg, created.ID},
		"a team's status":      {f.org, teamOwned.ID},
	} {
		_, err = f.orgStatuses.GetByID(ctx, id[0], id[1])
		require.ErrorIs(t, err, repositories.ErrTeamStatusNotFound, name)
		_, err = f.orgStatuses.UpdateName(ctx, id[0], id[1], "X")
		require.ErrorIs(t, err, repositories.ErrTeamStatusNotFound, name)
		_, err = f.orgStatuses.DeleteAndReassign(ctx, id[0], id[1], models.StatusActive)
		require.ErrorIs(t, err, repositories.ErrTeamStatusNotFound, name)
	}

	list, err := f.orgStatuses.List(ctx, f.org, models.StatusResourceTypeArtifact)
	require.NoError(t, err)
	assert.Equal(t, map[string]models.DefinitionSource{"in-review": models.DefinitionSourceOrganization}, statusSources(list))

	missing := &models.TeamStatus{OrganizationID: uuid.NewString(), ResourceType: "artifact", Slug: "x", Name: "X"}
	require.ErrorIs(t, f.orgStatuses.Create(ctx, missing), repositories.ErrOrganizationNotFound)
	assert.Empty(t, missing.ID)
}

func TestIntegrationOrganizationStatus_Collisions(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()
	f.orgStatus(t, models.StatusResourceTypeArtifact, "in-review")

	duplicate := &models.TeamStatus{OrganizationID: f.org, ResourceType: "artifact", Slug: "in-review", Name: "Again"}
	require.ErrorIs(t, f.orgStatuses.Create(ctx, duplicate), repositories.ErrTeamStatusExists)

	for name, teamID := range map[string]string{"team": f.teamA, "private workspace": f.workspace} {
		status := f.newTeamStatus(teamID, "in-review")
		require.ErrorIs(t, f.teamStatuses.Create(ctx, status, testStatusAudit),
			repositories.ErrTeamStatusInOrganization, name)
		assert.Empty(t, status.ID, name)
	}
	f.teamStatus(t, f.elsewhere, "in-review") // another organization is free to

	f.teamStatus(t, f.teamA, "shipped")
	f.teamStatus(t, f.teamB, "shipped")
	f.teamStatus(t, f.workspace, "shipped")
	taken := &models.TeamStatus{OrganizationID: f.org, ResourceType: "artifact", Slug: "shipped", Name: "Shipped"}
	var conflict *repositories.SlugUsedByTeamsError
	require.ErrorAs(t, f.orgStatuses.Create(ctx, taken), &conflict)
	assert.Equal(t, []string{"Alpha", "Beta"}, conflict.TeamNames, "a private workspace is never named")
	assert.Equal(t, 2, conflict.TeamCount, "nor counted")

	// The same slug for another resource type is another status.
	f.orgStatus(t, models.StatusResourceTypeMemory, "shipped")
}

// Deleting an organization status moves the resources of every team that inherits
// it, on every resource type, and nothing else.
func TestIntegrationOrganizationStatus_DeleteReassignsInEveryTeam(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()

	inA, inB := f.artifact(t, f.teamA, "in-review"), f.artifact(t, f.teamB, "in-review")
	inWorkspace, other := f.artifact(t, f.workspace, "in-review"), f.artifact(t, f.teamA, models.StatusDraft)
	elsewhere := f.artifact(t, f.elsewhere, "in-review")
	before := columnOf(t, "artifacts", "updated_at::text", inA)
	status := f.orgStatus(t, models.StatusResourceTypeArtifact, "in-review")

	counts, err := f.orgStatuses.UsageCounts(ctx, f.org, models.StatusResourceTypeArtifact)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"in-review": 3, models.StatusDraft: 1}, counts)

	deleted, err := f.orgStatuses.DeleteAndReassign(ctx, f.org, status.ID, models.StatusActive)
	require.NoError(t, err)
	assert.Equal(t, 3, deleted.ReassignedCount)
	assert.Equal(t, "in-review", deleted.Status.Slug)
	for _, id := range []string{inA, inB, inWorkspace} {
		assert.Equal(t, models.StatusActive, columnOf(t, "artifacts", "status", id))
	}
	assert.Equal(t, models.StatusDraft, columnOf(t, "artifacts", "status", other))
	assert.Equal(t, "in-review", columnOf(t, "artifacts", "status", elsewhere), "another organization")
	assert.Equal(t, before, columnOf(t, "artifacts", "updated_at::text", inA), "not an edit")

	project := insertTestProject(t, f.userID, f.teamA)
	for resourceType, insert := range map[string]struct {
		table string
		id    string
	}{
		models.StatusResourceTypePrompt: {"prompts", insertTestPrompt(t, f.userID, f.teamA, project, "P", "B", "draft")},
		models.StatusResourceTypeMemory: {"memories", insertTestMemory(t, f.userID, f.teamA, project, "M")},
	} {
		status := f.orgStatus(t, resourceType, "legal-hold")
		setColumn(t, insert.table, "status", insert.id, "legal-hold")
		stamp := columnOf(t, insert.table, "updated_at::text", insert.id)
		want := models.DefaultStatusFor(resourceType)
		counts, err := f.orgStatuses.UsageCounts(ctx, f.org, resourceType)
		require.NoError(t, err, resourceType)
		assert.Equal(t, 1, counts["legal-hold"], resourceType)

		deleted, err := f.orgStatuses.DeleteAndReassign(ctx, f.org, status.ID, want)
		require.NoError(t, err, resourceType)
		assert.Equal(t, 1, deleted.ReassignedCount, resourceType)
		assert.Equal(t, want, columnOf(t, insert.table, "status", insert.id), resourceType)
		assert.Equal(t, stamp, columnOf(t, insert.table, "updated_at::text", insert.id), resourceType)
	}
	blueprint := f.orgStatus(t, models.StatusResourceTypeBlueprint, "legal-hold")
	_, err = f.orgStatuses.UsageCounts(ctx, f.org, models.StatusResourceTypeBlueprint)
	require.NoError(t, err)
	_, err = f.orgStatuses.DeleteAndReassign(ctx, f.org, blueprint.ID, models.StatusActive)
	require.NoError(t, err)
}

func TestIntegrationOrganizationStatus_LockedResourceBlocksTheDelete(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()
	status := f.orgStatus(t, models.StatusResourceTypeArtifact, "in-review")
	locked, free := f.artifact(t, f.teamB, "in-review"), f.artifact(t, f.teamA, "in-review")
	f.lock(t, locked)

	_, err := f.orgStatuses.DeleteAndReassign(ctx, f.org, status.ID, models.StatusActive)

	var refused *repositories.LockedResourcesCountError
	require.ErrorAs(t, err, &refused)
	require.ErrorIs(t, err, repositories.ErrTeamStatusUsedByLockedResource)
	assert.Equal(t, 1, refused.Count)
	assert.Equal(t, "in-review", columnOf(t, "artifacts", "status", free), "nothing moved")
	_, err = f.orgStatuses.GetByID(ctx, f.org, status.ID)
	require.NoError(t, err, "and the status is still there")
}

// A private workspace does not stop its organization from taking a slug. Its own
// row applies there, and its resources are the workspace's alone.
func TestIntegrationOrganizationStatus_WorkspaceKeepsItsOwn(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (f orgDefinitionFixture, own, org *models.TeamStatus, mine, teams string) {
		f = newOrgDefinitionFixture(t)
		own = f.teamStatus(t, f.workspace, "in-review")
		org = f.orgStatus(t, models.StatusResourceTypeArtifact, "in-review")
		return f, own, org, f.artifact(t, f.workspace, "in-review"), f.artifact(t, f.teamA, "in-review")
	}

	t.Run("its own definition wins and is listed once", func(t *testing.T) {
		f, own, _, _, _ := setup(t)
		list, err := f.teamStatuses.List(ctx, f.workspace, models.StatusResourceTypeArtifact)
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.Equal(t, own.ID, list[0].ID)
		assert.Equal(t, models.DefinitionSourceTeam, list[0].Source())
		counts, err := f.orgStatuses.UsageCounts(ctx, f.org, models.StatusResourceTypeArtifact)
		require.NoError(t, err)
		assert.Equal(t, 1, counts["in-review"], "the workspace's resource does not use the organization's status")
	})

	t.Run("deleting the organization's leaves the workspace alone, a lock included", func(t *testing.T) {
		f, _, org, mine, teams := setup(t)
		f.lock(t, mine)
		deleted, err := f.orgStatuses.DeleteAndReassign(ctx, f.org, org.ID, models.StatusActive)
		require.NoError(t, err)
		assert.Equal(t, 1, deleted.ReassignedCount)
		assert.Equal(t, "in-review", columnOf(t, "artifacts", "status", mine))
		assert.Equal(t, models.StatusActive, columnOf(t, "artifacts", "status", teams))
	})

	t.Run("deleting its own leaves its resources on the organization's", func(t *testing.T) {
		f, own, org, mine, _ := setup(t)
		f.lock(t, mine)
		_, moved, err := f.teamStatuses.DeleteAndReassign(ctx, f.workspace, own.ID, models.StatusActive, testStatusAudit)
		require.NoError(t, err, "nothing is rewritten, so a lock is no obstacle")
		assert.Zero(t, moved)
		assert.Equal(t, "in-review", columnOf(t, "artifacts", "status", mine))
		list, err := f.teamStatuses.List(ctx, f.workspace, models.StatusResourceTypeArtifact)
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.Equal(t, org.ID, list[0].ID)
	})
}

// afterLock runs write while hold keeps a lock on the organization row, checks it
// is waiting, and returns its error once hold has committed.
func afterLock(t *testing.T, hold func(tx *sql.Tx), write func() error) error {
	t.Helper()
	tx, err := integrationDB.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	hold(tx)

	done := make(chan error, 1)
	go func() { done <- write() }()
	select {
	case err := <-done:
		t.Fatalf("the write did not wait for the other level: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	require.NoError(t, tx.Commit())
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the write is still waiting after the commit")
		return nil
	}
}

// The other level may be writing the same slug at the same moment. Whichever comes
// second waits, and then sees the row the first one committed.
func TestIntegrationOrganizationDefinitions_ConcurrentCreates(t *testing.T) {
	ctx := context.Background()
	var usedByTeams *repositories.SlugUsedByTeamsError
	exec := func(t *testing.T, tx *sql.Tx, query string, args ...any) {
		t.Helper()
		_, err := tx.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}

	t.Run("statuses: a team after its organization", func(t *testing.T) {
		f := newOrgDefinitionFixture(t)
		err := afterLock(t, func(tx *sql.Tx) {
			require.NoError(t, lockOrganizationDefinitions(ctx, tx, f.org))
			exec(t, tx, orgStatusInsertSQL, f.org, "artifact", "in-review", "In review", nil)
		}, func() error {
			return f.teamStatuses.Create(ctx, f.newTeamStatus(f.teamA, "in-review"), testStatusAudit)
		})
		require.ErrorIs(t, err, repositories.ErrTeamStatusInOrganization)
	})
	t.Run("statuses: an organization after its team", func(t *testing.T) {
		f := newOrgDefinitionFixture(t)
		err := afterLock(t, func(tx *sql.Tx) {
			_, err := lockOrganizationOfTeam(ctx, tx, f.teamA, repositories.ErrTeamNotFound)
			require.NoError(t, err)
			exec(t, tx, teamStatusInsertSQL, f.teamA, "artifact", "in-review", "In review", nil)
		}, func() error {
			return f.orgStatuses.Create(ctx, &models.TeamStatus{
				OrganizationID: f.org, ResourceType: "artifact", Slug: "in-review", Name: "In review",
			})
		})
		require.ErrorAs(t, err, &usedByTeams)
	})
	t.Run("types: a team after its organization", func(t *testing.T) {
		f := newOrgDefinitionFixture(t)
		err := afterLock(t, func(tx *sql.Tx) {
			require.NoError(t, lockOrganizationDefinitions(ctx, tx, f.org))
			exec(t, tx, orgTypeInsertSQL, f.org, "artifacts", "runbook", "Runbook", nil)
		}, func() error { return f.teamTypes.Create(ctx, f.newTeamType(f.teamA, "runbook")) })
		require.ErrorIs(t, err, repositories.ErrTypeInOrganization)
	})
	t.Run("types: an organization after its team", func(t *testing.T) {
		f := newOrgDefinitionFixture(t)
		err := afterLock(t, func(tx *sql.Tx) {
			_, err := lockOrganizationOfTeam(ctx, tx, f.teamA, repositories.ErrTeamNotFound)
			require.NoError(t, err)
			exec(t, tx, "INSERT INTO types (team_id, resource_type, slug, name) VALUES ($1, 'artifacts', 'runbook', 'R')", f.teamA)
		}, func() error { return f.orgTypes.Create(ctx, f.newOrgType("runbook")) })
		require.ErrorAs(t, err, &usedByTeams)
	})
}

// Both levels delete a slug they share at the same moment. Each leaves the
// resources to the other while the other's row exists, so without the lock both
// could, and the resources would keep a status nobody defines.
func TestIntegrationOrganizationStatus_ConcurrentDeletesLeaveNoOrphan(t *testing.T) {
	ctx := context.Background()
	f := newOrgDefinitionFixture(t)
	own := f.teamStatus(t, f.workspace, "in-review")
	org := f.orgStatus(t, models.StatusResourceTypeArtifact, "in-review")
	id := f.artifact(t, f.workspace, "in-review")

	err := afterLock(t, func(tx *sql.Tx) {
		_, err := deleteAndReassignTeamStatus(ctx, tx, f.workspace, own.ID, models.StatusActive)
		require.NoError(t, err)
	}, func() error {
		_, err := f.orgStatuses.DeleteAndReassign(ctx, f.org, org.ID, models.StatusActive)
		return err
	})

	require.NoError(t, err)
	assert.Equal(t, models.StatusActive, columnOf(t, "artifacts", "status", id))
}

// The same for types: the workspace's own is deleted after the organization's.
func TestIntegrationOrganizationType_ConcurrentDeletesLeaveNoOrphan(t *testing.T) {
	ctx := context.Background()
	f := newOrgDefinitionFixture(t)
	own, org := f.newTeamType(f.workspace, "runbook"), f.newOrgType("runbook")
	require.NoError(t, f.teamTypes.Create(ctx, own))
	require.NoError(t, f.orgTypes.Create(ctx, org))
	id := f.typedArtifact(t, f.workspace, "runbook")

	err := afterLock(t, func(tx *sql.Tx) {
		require.NoError(t, lockOrganizationDefinitions(ctx, tx, f.org))
		_, err := tx.ExecContext(ctx, "DELETE FROM types WHERE id = $1", org.ID)
		require.NoError(t, err)
	}, func() error { return f.teamTypes.DeleteCustom(ctx, f.workspace, own.ID, "general") })

	require.NoError(t, err)
	assert.Equal(t, "general", columnOf(t, "artifacts", "type", id))
}

// Deleting a user locks their organizations and then clears created_by on the
// definitions they made. A team's delete has to lock in the same order, or the
// two end in a deadlock.
func TestIntegrationTeamDefinitions_DeleteDoesNotDeadlockWithUserDelete(t *testing.T) {
	ctx := context.Background()
	f := newOrgDefinitionFixture(t)
	status, typ := f.newTeamStatus(f.teamA, "in-review"), f.newTeamType(f.teamA, "runbook")
	status.CreatedBy = &f.userID
	require.NoError(t, f.teamStatuses.Create(ctx, status, testStatusAudit))
	require.NoError(t, f.teamTypes.Create(ctx, typ))

	for table, tc := range map[string]struct {
		id     string
		remove func() error
	}{
		"team_statuses": {status.ID, func() error {
			_, _, err := f.teamStatuses.DeleteAndReassign(ctx, f.teamA, status.ID, models.StatusActive, testStatusAudit)
			return err
		}},
		"types": {typ.ID, func() error { return f.teamTypes.DeleteCustom(ctx, f.teamA, typ.ID, "general") }},
	} {
		tx, err := integrationDB.BeginTx(ctx, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = tx.Rollback() })
		require.NoError(t, lockOrganizationDefinitions(ctx, tx, f.org))

		done := make(chan error, 1)
		go func() { done <- tc.remove() }()
		// Long enough for the delete to be waiting for the organization.
		time.Sleep(200 * time.Millisecond)
		_, err = tx.ExecContext(ctx, "UPDATE "+table+" SET created_by = NULL WHERE id = $1", tc.id)
		require.NoError(t, err, table)
		require.NoError(t, tx.Commit(), table)
		require.NoError(t, <-done, table)
	}
}

func TestIntegrationOrganizationType_InheritedAndCollisions(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()
	// Migrations seed it, but a test that truncates teams takes the types along.
	_, err := integrationDB.Exec(`INSERT INTO types (resource_type, slug, name, is_system)
		SELECT 'artifacts', 'general', 'General', TRUE
		 WHERE NOT EXISTS (SELECT 1 FROM types WHERE is_system AND resource_type = 'artifacts' AND slug = 'general')`)
	require.NoError(t, err)
	created := f.newOrgType("runbook")
	require.NoError(t, f.orgTypes.Create(ctx, created))
	require.NotEmpty(t, created.ID)
	require.NoError(t, f.teamTypes.Create(ctx, f.newTeamType(f.teamA, "adr")))

	sources := func(teamID string) map[string]models.DefinitionSource {
		types, err := f.teamTypes.List(ctx, teamID, "artifacts")
		require.NoError(t, err)
		out := map[string]models.DefinitionSource{}
		for i := range types {
			if !types[i].IsSystem {
				out[types[i].Slug] = types[i].Source()
			}
		}
		assert.True(t, types[0].IsSystem, "system types come first")
		return out
	}
	assert.Equal(t, map[string]models.DefinitionSource{
		"runbook": models.DefinitionSourceOrganization, "adr": models.DefinitionSourceTeam,
	}, sources(f.teamA))
	assert.Equal(t, map[string]models.DefinitionSource{"runbook": models.DefinitionSourceOrganization}, sources(f.teamB))
	assert.Empty(t, sources(f.elsewhere))

	got, err := f.teamTypes.GetBySlug(ctx, f.teamB, "artifacts", "runbook")
	require.NoError(t, err)
	assert.Equal(t, f.org, got.OrganizationID)
	_, err = f.teamTypes.GetBySlug(ctx, f.elsewhere, "artifacts", "runbook")
	require.ErrorIs(t, err, repositories.ErrTypeNotFound)
	require.ErrorIs(t, f.teamTypes.DeleteCustom(ctx, f.teamA, created.ID, "general"), repositories.ErrTypeNotFound)

	require.ErrorIs(t, f.teamTypes.Create(ctx, f.newTeamType(f.teamA, "runbook")), repositories.ErrTypeInOrganization)
	require.ErrorIs(t, f.orgTypes.Create(ctx, f.newOrgType("runbook")), repositories.ErrTypeAlreadyExists)
	require.ErrorIs(t, f.orgTypes.Create(ctx, f.newOrgType("general")), repositories.ErrTypeAlreadyExists, "a system slug")
	var conflict *repositories.SlugUsedByTeamsError
	require.ErrorAs(t, f.orgTypes.Create(ctx, f.newOrgType("adr")), &conflict)
	assert.Equal(t, []string{"Alpha"}, conflict.TeamNames)

	// Another organization may use the same slug.
	other := f.newOrgType("runbook")
	other.OrganizationID = f.otherOrg
	require.NoError(t, f.orgTypes.Create(ctx, other))
	missing := f.newOrgType("x")
	missing.OrganizationID = uuid.NewString()
	require.ErrorIs(t, f.orgTypes.Create(ctx, missing), repositories.ErrOrganizationNotFound)

	list, err := f.orgTypes.List(ctx, f.org, "artifacts")
	require.NoError(t, err)
	assert.Equal(t, created.ID, list[len(list)-1].ID)
	assert.True(t, list[0].IsSystem)
}

func TestIntegrationOrganizationType_Delete(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()
	require.NoError(t, f.teamTypes.Create(ctx, f.newTeamType(f.workspace, "runbook")))
	runbook := f.newOrgType("runbook")
	require.NoError(t, f.orgTypes.Create(ctx, runbook), "a private workspace does not block the slug")
	inA, inB := f.typedArtifact(t, f.teamA, "runbook"), f.typedArtifact(t, f.teamB, "runbook")
	mine, elsewhere := f.typedArtifact(t, f.workspace, "runbook"), f.typedArtifact(t, f.elsewhere, "runbook")
	f.lock(t, mine)

	got, err := f.teamTypes.GetBySlug(ctx, f.workspace, "artifacts", "runbook")
	require.NoError(t, err)
	assert.Equal(t, models.DefinitionSourceTeam, got.Source(), "the workspace's own applies there")

	f.lock(t, inB)
	_, _, err = f.orgTypes.DeleteCustom(ctx, f.org, runbook.ID, "general")
	var refused *repositories.LockedResourcesCountError
	require.ErrorAs(t, err, &refused)
	require.ErrorIs(t, err, repositories.ErrTypeUsedByLockedResource)
	assert.Equal(t, 1, refused.Count, "the workspace's locked artifact is not in the way")
	assert.Equal(t, "runbook", columnOf(t, "artifacts", "type", inA))

	_, err = integrationDB.Exec("UPDATE artifacts SET locked_by = NULL, locked_at = NULL WHERE id = $1", inB)
	require.NoError(t, err)
	_, _, err = f.orgTypes.DeleteCustom(ctx, f.otherOrg, runbook.ID, "general")
	require.ErrorIs(t, err, repositories.ErrTypeNotFound)
	deleted, moved, err := f.orgTypes.DeleteCustom(ctx, f.org, runbook.ID, "general")
	require.NoError(t, err)
	assert.Equal(t, "runbook", deleted.Slug)
	assert.Equal(t, 2, moved)
	assert.Equal(t, "general", columnOf(t, "artifacts", "type", inA))
	assert.Equal(t, "general", columnOf(t, "artifacts", "type", inB))
	assert.Equal(t, "runbook", columnOf(t, "artifacts", "type", mine))
	assert.Equal(t, "runbook", columnOf(t, "artifacts", "type", elsewhere))
}

func TestIntegrationOrganizationType_WorkspaceDeletesItsOwn(t *testing.T) {
	f := newOrgDefinitionFixture(t)
	ctx := context.Background()
	own := f.newTeamType(f.workspace, "runbook")
	require.NoError(t, f.teamTypes.Create(ctx, own))
	require.NoError(t, f.orgTypes.Create(ctx, f.newOrgType("runbook")))
	mine := f.typedArtifact(t, f.workspace, "runbook")

	require.NoError(t, f.teamTypes.DeleteCustom(ctx, f.workspace, own.ID, "general"))

	assert.Equal(t, "runbook", columnOf(t, "artifacts", "type", mine), "the organization's type applies now")
}
