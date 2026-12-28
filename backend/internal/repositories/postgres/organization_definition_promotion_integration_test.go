//go:build integration

package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

func newPromoteTestOrg(t *testing.T) string {
	t.Helper()
	var orgID string
	slug := fmt.Sprintf("promote-org-%d", time.Now().UnixNano())
	require.NoError(t, integrationDB.QueryRow(
		`INSERT INTO organizations (name, slug) VALUES ($1, $2) RETURNING id`, slug, slug,
	).Scan(&orgID))
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM teams WHERE organization_id = $1`, orgID)
		assert.NoError(t, err)
		_, err = integrationDB.Exec(`DELETE FROM organization_members WHERE organization_id = $1`, orgID)
		assert.NoError(t, err)
		_, err = integrationDB.Exec(`DELETE FROM organizations WHERE id = $1`, orgID)
		assert.NoError(t, err)
	})
	return orgID
}

func insertNamedOrgTeam(t *testing.T, orgID, ownerID, name, slug string, personal bool) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(`
		INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		orgID, ownerID, name, slug, personal).Scan(&id))
	return id
}

// AC1, AC2, AC3: Promoting a status used by multiple shared teams with
// differing names takes over all shared team rows with the chosen name, leaves
// resource rows untouched, excludes private workspaces, and makes the status
// usable by other teams immediately.
func TestIntegrationOrganizationPromoteStatus_MultiTeamAndPrivateWorkspace(t *testing.T) {
	ctx := context.Background()
	orgID := newPromoteTestOrg(t)
	owner := createOrgTestUser(t, "promote-status-owner")
	mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, 'owner')`,
		orgID, owner.ID)

	teamA := insertNamedOrgTeam(t, orgID, owner.ID, "Alpha", "alpha-st", false)
	teamB := insertNamedOrgTeam(t, orgID, owner.ID, "Beta", "beta-st", false)
	teamC := insertNamedOrgTeam(t, orgID, owner.ID, "Gamma", "gamma-st", false)
	privateWS := insertNamedOrgTeam(t, orgID, owner.ID, "Private WS", "private-st", true)

	projA := insertTestProject(t, owner.ID, teamA)
	projB := insertTestProject(t, owner.ID, teamB)
	projP := insertTestProject(t, owner.ID, privateWS)

	teamStatusRepo := NewTeamStatusRepository(integrationDB)
	orgStatusRepo := NewOrganizationStatusRepository(integrationDB)

	require.NoError(t, teamStatusRepo.Create(ctx, &models.TeamStatus{
		TeamID: teamA, ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: "In Review",
	}, testStatusAudit))
	require.NoError(t, teamStatusRepo.Create(ctx, &models.TeamStatus{
		TeamID: teamB, ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: "Needs Review",
	}, testStatusAudit))
	require.NoError(t, teamStatusRepo.Create(ctx, &models.TeamStatus{
		TeamID: privateWS, ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: "My Private Review",
	}, testStatusAudit))

	pA1 := insertTestPrompt(t, owner.ID, teamA, projA, "a1", "body", "in-review")
	pA2 := insertTestPrompt(t, owner.ID, teamA, projA, "a2", "body", "in-review")
	pB1 := insertTestPrompt(t, owner.ID, teamB, projB, "b1", "body", "in-review")
	pP1 := insertTestPrompt(t, owner.ID, privateWS, projP, "p1", "body", "in-review")

	var beforeUpdated time.Time
	require.NoError(t, integrationDB.QueryRow(`SELECT updated_at FROM prompts WHERE id = $1`, pA1).Scan(&beforeUpdated))

	// Preview lists only shared teams Alpha and Beta, shows name conflict, excludes Private WS.
	preview, err := orgStatusRepo.PreviewPromote(ctx, orgID, models.StatusResourceTypePrompt, "in-review")
	require.NoError(t, err)
	assert.True(t, preview.HasNameConflict)
	assert.Equal(t, models.JSONArray[string]{"In Review", "Needs Review"}, preview.DistinctNames)
	assert.Equal(t, 3, preview.TotalResourceCount)
	require.Len(t, preview.AffectedTeams, 2)
	assert.Equal(t, "Alpha", preview.AffectedTeams[0].TeamName)
	assert.Equal(t, 2, preview.AffectedTeams[0].ResourceCount)
	assert.Equal(t, "Beta", preview.AffectedTeams[1].TeamName)
	assert.Equal(t, 1, preview.AffectedTeams[1].ResourceCount)

	// Promoting without choosing a name fails when names conflict.
	_, err = orgStatusRepo.Promote(ctx, &models.TeamStatus{
		OrganizationID: orgID, ResourceType: models.StatusResourceTypePrompt, Slug: "in-review",
	}, services.MaxCustomStatusesPerResourceType)
	require.ErrorIs(t, err, repositories.ErrDefinitionPromotionNameRequired)

	// Promote with chosen name.
	chosen := &models.TeamStatus{
		OrganizationID: orgID, ResourceType: models.StatusResourceTypePrompt,
		Slug: "in-review", Name: "Org Review", CreatedBy: &owner.ID,
	}
	res, err := orgStatusRepo.Promote(ctx, chosen, services.MaxCustomStatusesPerResourceType)
	require.NoError(t, err)
	assert.Equal(t, 2, res.PromotedTeamsCount)
	assert.Equal(t, []string{teamA, teamB}, res.PromotedTeamIDs)
	assert.Equal(t, 3, res.AffectedResourceCount)
	assert.Equal(t, "Org Review", res.Status.Name)

	// AC1: Resources are untouched (same slug, same updated_at).
	for _, id := range []string{pA1, pA2, pB1, pP1} {
		var status string
		require.NoError(t, integrationDB.QueryRow(`SELECT status FROM prompts WHERE id = $1`, id).Scan(&status))
		assert.Equal(t, "in-review", status)
	}
	var afterUpdated time.Time
	require.NoError(t, integrationDB.QueryRow(`SELECT updated_at FROM prompts WHERE id = $1`, pA1).Scan(&afterUpdated))
	assert.True(t, beforeUpdated.Equal(afterUpdated), "promotion must not touch resource rows")

	// Shared team rows are removed; private workspace keeps its own row.
	var sharedTeamRows int
	require.NoError(t, integrationDB.QueryRow(`
		SELECT COUNT(*) FROM team_statuses WHERE team_id IN ($1, $2) AND slug = 'in-review'`,
		teamA, teamB).Scan(&sharedTeamRows))
	assert.Equal(t, 0, sharedTeamRows)

	var privateName string
	require.NoError(t, integrationDB.QueryRow(`
		SELECT name FROM team_statuses WHERE team_id = $1 AND slug = 'in-review'`,
		privateWS).Scan(&privateName))
	assert.Equal(t, "My Private Review", privateName)

	// AC2 & AC3: Team A, Team B, and Team C all resolve "Org Review" from the organization.
	catalog := services.NewStatusCatalogService(teamStatusRepo)
	for _, teamID := range []string{teamA, teamB, teamC} {
		list, listErr := catalog.List(ctx, teamID, models.StatusResourceTypePrompt)
		require.NoError(t, listErr)
		var found *services.CatalogStatus
		for i := range list {
			if list[i].Slug == "in-review" {
				found = &list[i]
				break
			}
		}
		require.NotNil(t, found, "team %s should inherit promoted status", teamID)
		assert.Equal(t, "Org Review", found.Name)
		assert.Equal(t, models.DefinitionSourceOrganization, found.Source)
	}

	// Promoting again fails with ErrTeamStatusExists.
	_, err = orgStatusRepo.PreviewPromote(ctx, orgID, models.StatusResourceTypePrompt, "in-review")
	require.ErrorIs(t, err, repositories.ErrTeamStatusExists)
}

// AC4: The per-organization custom status cap still holds on promote.
func TestIntegrationOrganizationPromoteStatus_EnforcesOrganizationLimit(t *testing.T) {
	ctx := context.Background()
	orgID := newPromoteTestOrg(t)
	owner := createOrgTestUser(t, "promote-limit-owner")
	teamID := insertNamedOrgTeam(t, orgID, owner.ID, "Alpha", "alpha-lim", false)

	orgStatusRepo := NewOrganizationStatusRepository(integrationDB)
	teamStatusRepo := NewTeamStatusRepository(integrationDB)

	for i := range services.MaxCustomStatusesPerResourceType {
		require.NoError(t, orgStatusRepo.Create(ctx, &models.TeamStatus{
			OrganizationID: orgID, ResourceType: models.StatusResourceTypePrompt,
			Slug: fmt.Sprintf("org-status-%02d", i), Name: fmt.Sprintf("Org Status %02d", i),
		}))
	}
	require.NoError(t, teamStatusRepo.Create(ctx, &models.TeamStatus{
		TeamID: teamID, ResourceType: models.StatusResourceTypePrompt,
		Slug: "legacy-overflow", Name: "Legacy Overflow",
	}, testStatusAudit))

	_, err := orgStatusRepo.Promote(ctx, &models.TeamStatus{
		OrganizationID: orgID, ResourceType: models.StatusResourceTypePrompt, Slug: "legacy-overflow",
	}, services.MaxCustomStatusesPerResourceType)
	require.ErrorIs(t, err, repositories.ErrTeamStatusLimitReached)

	// Team row must remain untouched after failed promote.
	var remaining int
	require.NoError(t, integrationDB.QueryRow(`
		SELECT COUNT(*) FROM team_statuses WHERE team_id = $1 AND slug = 'legacy-overflow'`, teamID).Scan(&remaining))
	assert.Equal(t, 1, remaining)
}

// AC1, AC2, AC3 for artifact types + single-team default name + private-only 404.
func TestIntegrationOrganizationPromoteType_MultiTeamAndPrivateWorkspace(t *testing.T) {
	ctx := context.Background()
	orgID := newPromoteTestOrg(t)
	owner := createOrgTestUser(t, "promote-type-owner")

	teamA := insertNamedOrgTeam(t, orgID, owner.ID, "Alpha", "alpha-ty", false)
	teamB := insertNamedOrgTeam(t, orgID, owner.ID, "Beta", "beta-ty", false)
	teamC := insertNamedOrgTeam(t, orgID, owner.ID, "Gamma", "gamma-ty", false)
	privateWS := insertNamedOrgTeam(t, orgID, owner.ID, "Private WS", "private-ty", true)

	projA := insertTestProject(t, owner.ID, teamA)
	projB := insertTestProject(t, owner.ID, teamB)

	typeRepo := NewTypeRepository(integrationDB)
	orgTypeRepo := NewOrganizationTypeRepository(integrationDB)

	require.NoError(t, typeRepo.Create(ctx, &models.Type{
		TeamID: teamA, ResourceType: "artifacts", Slug: "rfc", Name: "RFC Doc",
	}))
	require.NoError(t, typeRepo.Create(ctx, &models.Type{
		TeamID: teamB, ResourceType: "artifacts", Slug: "rfc", Name: "Request for Comments",
	}))
	require.NoError(t, typeRepo.Create(ctx, &models.Type{
		TeamID: privateWS, ResourceType: "artifacts", Slug: "rfc", Name: "Private RFC",
	}))
	require.NoError(t, typeRepo.Create(ctx, &models.Type{
		TeamID: privateWS, ResourceType: "artifacts", Slug: "private-only", Name: "Private Only",
	}))

	mustExec(t, `INSERT INTO artifacts (title, user_id, slug, project_id, team_id, content, status, type) VALUES
		('A1', $1, 'a1', $2, $3, 'c', 'published', 'rfc'),
		('A2', $1, 'a2', $2, $3, 'c', 'published', 'rfc'),
		('B1', $1, 'b1', $4, $5, 'c', 'published', 'rfc')`, owner.ID, projA, teamA, projB, teamB)

	// Private-workspace-only slug is not visible for promotion.
	_, err := orgTypeRepo.PreviewPromote(ctx, orgID, "artifacts", "private-only")
	require.ErrorIs(t, err, repositories.ErrTypeNotFound)

	preview, err := orgTypeRepo.PreviewPromote(ctx, orgID, "artifacts", "rfc")
	require.NoError(t, err)
	assert.True(t, preview.HasNameConflict)
	assert.Equal(t, 3, preview.TotalResourceCount)
	require.Len(t, preview.AffectedTeams, 2)

	// Empty name rejected on conflict.
	_, err = orgTypeRepo.Promote(ctx, &models.Type{OrganizationID: orgID, ResourceType: "artifacts", Slug: "rfc"})
	require.ErrorIs(t, err, repositories.ErrDefinitionPromotionNameRequired)

	// Promote with chosen name.
	res, err := orgTypeRepo.Promote(ctx, &models.Type{
		OrganizationID: orgID, ResourceType: "artifacts", Slug: "rfc", Name: "RFC", CreatedBy: owner.ID,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, res.PromotedTeamsCount)
	assert.Equal(t, 3, res.AffectedResourceCount)
	assert.Equal(t, "RFC", res.Type.Name)

	// Team C can now use `rfc` with the chosen organization display name.
	gotC, err := typeRepo.GetBySlug(ctx, teamC, "artifacts", "rfc")
	require.NoError(t, err)
	assert.Equal(t, "RFC", gotC.Name)
	assert.Equal(t, models.DefinitionSourceOrganization, gotC.Source())

	// Private workspace keeps its own row.
	gotP, err := typeRepo.GetBySlug(ctx, privateWS, "artifacts", "rfc")
	require.NoError(t, err)
	assert.Equal(t, "Private RFC", gotP.Name)
	assert.Equal(t, models.DefinitionSourceTeam, gotP.Source())

	// Single-team legacy type promotes with omitted name (defaults to team's name).
	require.NoError(t, typeRepo.Create(ctx, &models.Type{
		TeamID: teamA, ResourceType: "artifacts", Slug: "runbook", Name: "Runbook",
	}))
	singleRes, err := orgTypeRepo.Promote(ctx, &models.Type{
		OrganizationID: orgID, ResourceType: "artifacts", Slug: "runbook", CreatedBy: owner.ID,
	})
	require.NoError(t, err)
	assert.Equal(t, "Runbook", singleRes.Type.Name)
	assert.Equal(t, 1, singleRes.PromotedTeamsCount)
}

// AC5: A legacy status or type that is not promoted keeps working in its team
// even after the organization switches off team overrides.
func TestIntegrationOrganizationPromote_UnpromotedLegacyKeepsWorkingAfterSwitch(t *testing.T) {
	ctx := context.Background()
	orgID := newPromoteTestOrg(t)
	owner := createOrgTestUser(t, "legacy-after-switch-owner")
	teamID := insertNamedOrgTeam(t, orgID, owner.ID, "Legacy Team", "legacy-team-sw", false)

	teamStatusRepo := NewTeamStatusRepository(integrationDB)
	typeRepo := NewTypeRepository(integrationDB)
	require.NoError(t, teamStatusRepo.Create(ctx, &models.TeamStatus{
		TeamID: teamID, ResourceType: models.StatusResourceTypePrompt, Slug: "legacy-only", Name: "Legacy Only",
	}, testStatusAudit))
	require.NoError(t, typeRepo.Create(ctx, &models.Type{
		TeamID: teamID, ResourceType: "artifacts", Slug: "legacy-doc", Name: "Legacy Doc",
	}))

	// Switch off team overrides for both statuses and artifact types.
	seedTeamOverridePolicy(t, orgID, models.TeamOverridePolicy{
		models.OrganizationSettingGroupStatuses:      false,
		models.OrganizationSettingGroupArtifactTypes: false,
	})

	// Unpromoted legacy status still resolves and validates in its team.
	catalog := services.NewStatusCatalogService(teamStatusRepo)
	slugs, err := catalog.AllowedSlugs(ctx, teamID, models.StatusResourceTypePrompt)
	require.NoError(t, err)
	assert.Contains(t, slugs, "legacy-only", "unpromoted legacy status must remain usable after switch")

	// Unpromoted legacy artifact type still resolves and validates in its team.
	orgRepo := NewOrganizationRepository(integrationDB)
	orgAuthz := services.NewOrganizationAuthorizationService(orgRepo, nil)
	overrides := services.NewTeamOverridePolicyService(orgRepo, orgAuthz, nil, slog.New(slog.DiscardHandler))
	typeSvc := services.NewTypeService(
		typeRepo, NewTeamRepository(integrationDB), nil, overrides, nil, slog.New(slog.DiscardHandler),
	)
	validType, err := typeSvc.ValidateType(ctx, teamID, "artifacts", "legacy-doc")
	require.NoError(t, err)
	assert.True(t, validType, "unpromoted legacy artifact type must remain usable after switch")

	// Meanwhile creating a brand new team-level type is refused after the switch.
	var refused *services.TeamOverrideRefusedError
	_, err = typeSvc.CreateCustom(ctx, services.CreateTypeParams{
		TeamID: teamID, UserID: owner.ID, ResourceType: "artifacts", Slug: "new-blocked", Name: "Blocked",
	})
	require.ErrorAs(t, err, &refused)
}

// Concurrent resource writes racing a status promotion must NOT be reassigned
// to the system default (#2000 AC1).
func TestIntegrationOrganizationPromoteStatus_ConfirmSlugSurvivesConcurrentPromote(t *testing.T) {
	ctx := context.Background()
	orgID := newPromoteTestOrg(t)
	owner := createOrgTestUser(t, "promote-confirm-owner")
	teamID := insertNamedOrgTeam(t, orgID, owner.ID, "Race Team", "race-team", false)
	projID := insertTestProject(t, owner.ID, teamID)

	teamStatusRepo := NewTeamStatusRepository(integrationDB)
	require.NoError(t, teamStatusRepo.Create(ctx, &models.TeamStatus{
		TeamID: teamID, ResourceType: models.StatusResourceTypePrompt, Slug: "in-review", Name: "In Review",
	}, testStatusAudit))
	promptID := insertTestPrompt(t, owner.ID, teamID, projID, "race-prompt", "body", "in-review")

	// Hold Promote's DELETE + INSERT transaction open before COMMIT.
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	require.NoError(t, lockOrganizationDefinitions(ctx, tx, orgID))
	_, err = tx.ExecContext(ctx, orgStatusDeleteSharedTeamRowsSQL, orgID, models.StatusResourceTypePrompt, "in-review")
	require.NoError(t, err)
	var orgStatusID string
	var createdAt, updatedAt time.Time
	require.NoError(t, tx.QueryRowContext(
		ctx, orgStatusInsertSQL, orgID, models.StatusResourceTypePrompt, "in-review", "Org Review", &owner.ID,
	).Scan(&orgStatusID, &createdAt, &updatedAt))

	// Concurrent ConfirmSlug blocks FOR KEY SHARE on the deleted team row.
	done := confirmSlugAsync(ctx, teamID, models.StatusResourceTypePrompt, "in-review")
	select {
	case res := <-done:
		t.Fatalf("ConfirmSlug returned before promote committed: confirmed=%v err=%v", res.confirmed, res.err)
	case <-time.After(100 * time.Millisecond):
	}

	require.NoError(t, tx.Commit())

	select {
	case res := <-done:
		require.NoError(t, res.err)
		assert.True(t, res.confirmed, "ConfirmSlug must see the newly committed organization status")
	case <-time.After(5 * time.Second):
		t.Fatal("ConfirmSlug did not finish after promote committed")
	}

	var status string
	require.NoError(t, integrationDB.QueryRow(`SELECT status FROM prompts WHERE id = $1`, promptID).Scan(&status))
	assert.Equal(t, "in-review", status)
}
