//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// newRelationParams bundles the fields of an edge row. The endpoint identifiers
// and the type/origin/status triple are all plain strings, so naming them at the
// call site is what stops two of them being silently transposed (go:S107).
type newRelationParams struct {
	at        accessTeam
	createdBy string
	fromType  string
	fromID    string
	toType    string
	toID      string
	relType   string
	origin    string
	status    string
}

// newRelation builds an edge row for the repository (which persists status and
// origin verbatim; the tiered-trust rule lives in the service layer).
func newRelation(p newRelationParams) *models.Relation {
	return &models.Relation{
		TeamID:       p.at.teamID,
		ProjectID:    p.at.projectID,
		FromType:     p.fromType,
		FromID:       p.fromID,
		ToType:       p.toType,
		ToID:         p.toID,
		RelationType: p.relType,
		Origin:       p.origin,
		Status:       p.status,
		CreatedBy:    &p.createdBy,
	}
}

func TestIntegrationRelation_CreateIsIdempotent(t *testing.T) {
	resetIntegrationTables(t)
	at := seedAccessTeam(t)
	artifactID := insertAccessArtifact(t, at, at.ownerID, "rel-artifact")
	blueprintID := insertAccessBlueprint(t, at, at.ownerID, "rel-blueprint")
	repo := NewRelationRepository(integrationDB)
	ctx := context.Background()

	first, created, err := repo.Create(ctx, newRelation(newRelationParams{
		at: at, createdBy: at.ownerID,
		fromType: models.RelationResourceTypeArtifact, fromID: artifactID,
		toType: models.RelationResourceTypeBlueprint, toID: blueprintID,
		relType: models.RelationTypeGovernedBy,
		origin:  models.RelationOriginHuman, status: models.RelationStatusConfirmed,
	}))
	require.NoError(t, err)
	assert.True(t, created, "the first insert reports created=true")
	require.NotEmpty(t, first.ID)
	require.False(t, first.CreatedAt.IsZero())

	// Same endpoint tuple, different origin/status: the unique index makes this a
	// no-op that returns the PRE-EXISTING row unchanged.
	second, created, err := repo.Create(ctx, newRelation(newRelationParams{
		at: at, createdBy: at.memberID,
		fromType: models.RelationResourceTypeArtifact, fromID: artifactID,
		toType: models.RelationResourceTypeBlueprint, toID: blueprintID,
		relType: models.RelationTypeGovernedBy,
		origin:  models.RelationOriginAI, status: models.RelationStatusSuggested,
	}))
	require.NoError(t, err)
	assert.False(t, created, "the duplicate reports created=false")
	assert.Equal(t, first.ID, second.ID, "duplicate create must return the existing row")
	assert.Equal(t, models.RelationStatusConfirmed, second.Status, "existing status is preserved")
	assert.Equal(t, models.RelationOriginHuman, second.Origin)
}

func TestIntegrationRelation_ListBothDirectionsAndDeleteEitherSide(t *testing.T) {
	resetIntegrationTables(t)
	at := seedAccessTeam(t)
	mainID := insertAccessArtifact(t, at, at.ownerID, "rel-main")
	otherArtifactID := insertAccessArtifact(t, at, at.ownerID, "rel-successor")
	blueprintID := insertAccessBlueprint(t, at, at.ownerID, "rel-governor")
	repo := NewRelationRepository(integrationDB)
	ctx := context.Background()

	// Outgoing: main --governed-by--> blueprint.
	_, _, err := repo.Create(ctx, newRelation(newRelationParams{
		at: at, createdBy: at.ownerID,
		fromType: models.RelationResourceTypeArtifact, fromID: mainID,
		toType: models.RelationResourceTypeBlueprint, toID: blueprintID,
		relType: models.RelationTypeGovernedBy,
		origin:  models.RelationOriginHuman, status: models.RelationStatusConfirmed,
	}))
	require.NoError(t, err)

	// Incoming: successor --supersedes--> main.
	_, _, err = repo.Create(ctx, newRelation(newRelationParams{
		at: at, createdBy: at.ownerID,
		fromType: models.RelationResourceTypeArtifact, fromID: otherArtifactID,
		toType: models.RelationResourceTypeArtifact, toID: mainID,
		relType: models.RelationTypeSupersedes,
		origin:  models.RelationOriginHuman, status: models.RelationStatusConfirmed,
	}))
	require.NoError(t, err)

	related, total, err := repo.ListByResource(ctx, at.teamID, models.RelationResourceTypeArtifact, mainID, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, related, 2)

	byDir := map[string]models.RelatedResource{}
	for _, r := range related {
		byDir[r.Direction] = r
	}
	require.Contains(t, byDir, models.RelationDirectionOutgoing)
	require.Contains(t, byDir, models.RelationDirectionIncoming)
	assert.Equal(t, models.RelationResourceTypeBlueprint, byDir[models.RelationDirectionOutgoing].ResourceType)
	assert.Equal(t, "Blueprint Title", byDir[models.RelationDirectionOutgoing].Title)
	assert.Equal(t, otherArtifactID, byDir[models.RelationDirectionIncoming].ResourceID)
	assert.Equal(t, "Artifact Title", byDir[models.RelationDirectionIncoming].Title)

	// Deleting the main artifact's edges must remove BOTH — the one where it is
	// the subject and the one where it is the object.
	n, err := repo.DeleteByResource(ctx, at.teamID, models.RelationResourceTypeArtifact, mainID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)

	_, total, err = repo.ListByResource(ctx, at.teamID, models.RelationResourceTypeArtifact, mainID, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, 0, total)
}

func TestIntegrationRelation_ConfirmFlipsOnce(t *testing.T) {
	resetIntegrationTables(t)
	at := seedAccessTeam(t)
	artifactID := insertAccessArtifact(t, at, at.ownerID, "rel-confirm-art")
	blueprintID := insertAccessBlueprint(t, at, at.ownerID, "rel-confirm-bp")
	repo := NewRelationRepository(integrationDB)
	ctx := context.Background()

	created, wasCreated, err := repo.Create(ctx, newRelation(newRelationParams{
		at: at, createdBy: at.ownerID,
		fromType: models.RelationResourceTypeArtifact, fromID: artifactID,
		toType: models.RelationResourceTypeBlueprint, toID: blueprintID,
		relType: models.RelationTypeGovernedBy,
		origin:  models.RelationOriginAI, status: models.RelationStatusSuggested,
	}))
	require.NoError(t, err)
	require.True(t, wasCreated)
	require.Equal(t, models.RelationStatusSuggested, created.Status)

	confirmed, err := repo.Confirm(ctx, at.teamID, created.ID, at.adminID)
	require.NoError(t, err)
	assert.Equal(t, models.RelationStatusConfirmed, confirmed.Status)
	require.NotNil(t, confirmed.ConfirmedBy)
	assert.Equal(t, at.adminID, *confirmed.ConfirmedBy)

	// A second confirm finds no suggested row and reports not-found.
	_, err = repo.Confirm(ctx, at.teamID, created.ID, at.adminID)
	assert.ErrorIs(t, err, repositories.ErrRelationNotFound)
}

func TestIntegrationRelation_ResourceProjectID(t *testing.T) {
	resetIntegrationTables(t)
	at := seedAccessTeam(t)
	artifactID := insertAccessArtifact(t, at, at.ownerID, "rel-proj-art")
	repo := NewRelationRepository(integrationDB)
	ctx := context.Background()

	proj, exists, err := repo.ResourceProjectID(ctx, at.teamID, models.RelationResourceTypeArtifact, artifactID)
	require.NoError(t, err)
	assert.True(t, exists)
	assert.Equal(t, at.projectID, proj)

	_, exists, err = repo.ResourceProjectID(ctx, at.teamID, models.RelationResourceTypeArtifact, uuid.New().String())
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestIntegrationRelation_CrossTeamSharedLifecycle(t *testing.T) {
	resetIntegrationTables(t)
	ctx := context.Background()
	repo := NewRelationRepository(integrationDB)

	at := seedAccessTeam(t) // Team A (linking team) in default org
	var orgID string
	require.NoError(t, integrationDB.QueryRow(`SELECT organization_id FROM teams WHERE id = $1`, at.teamID).Scan(&orgID))

	// Create Team B (shared source team) in the same organization with a blueprint.
	var teamB string
	require.NoError(t, integrationDB.QueryRow(`
		INSERT INTO teams (organization_id, owner_id, name, slug, is_personal)
		VALUES ($1, $2, 'Org Brain', 'org-brain', false) RETURNING id`,
		orgID, at.ownerID).Scan(&teamB))
	mustExec(t, `INSERT INTO team_members (team_id, organization_id, user_id, role) VALUES ($1, $2, $3, 'owner')`,
		teamB, orgID, at.ownerID)
	var projB string
	require.NoError(t, integrationDB.QueryRow(`
		INSERT INTO projects (user_id, team_id, name, slug, description)
		VALUES ($1, $2, 'Shared Proj', 'shared-proj', 'desc') RETURNING id`,
		at.ownerID, teamB).Scan(&projB))
	var bpB string
	require.NoError(t, integrationDB.QueryRow(`
		INSERT INTO blueprints (user_id, team_id, project_id, title, slug, path, content)
		VALUES ($1, $2, $3, 'Org Go Standards', 'org-go-standards', 'CLAUDE.md', 'rules') RETURNING id`,
		at.ownerID, teamB, projB).Scan(&bpB))

	// Share Team B with Team A.
	mustExec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		VALUES ($1, $2, $3, $4)`, orgID, teamB, at.teamID, at.ownerID)

	artA := insertAccessArtifact(t, at, at.ownerID, "team-a-art")
	targetTeam := teamB
	created, wasCreated, err := repo.Create(ctx, &models.Relation{
		TeamID:       at.teamID,
		ProjectID:    at.projectID,
		FromType:     models.RelationResourceTypeArtifact,
		FromID:       artA,
		ToType:       models.RelationResourceTypeBlueprint,
		ToID:         bpB,
		TargetTeamID: &targetTeam,
		RelationType: models.RelationTypeGovernedBy,
		Origin:       models.RelationOriginHuman,
		Status:       models.RelationStatusConfirmed,
		CreatedBy:    &at.ownerID,
	})
	require.NoError(t, err)
	require.True(t, wasCreated)
	require.NotNil(t, created.TargetTeamID)
	assert.Equal(t, teamB, *created.TargetTeamID)

	// 1. Linking team sees the target resolved with source team name.
	related, total, err := repo.ListByResource(ctx, at.teamID, models.RelationResourceTypeArtifact, artA, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	require.Len(t, related, 1)
	assert.False(t, related[0].Unavailable)
	assert.Equal(t, "Org Go Standards", related[0].Title)
	require.NotNil(t, related[0].ProjectID)
	assert.Equal(t, projB, *related[0].ProjectID)
	require.NotNil(t, related[0].Slug)
	assert.Equal(t, "org-go-standards", *related[0].Slug)
	require.NotNil(t, related[0].TargetTeamID)
	assert.Equal(t, teamB, *related[0].TargetTeamID)
	require.NotNil(t, related[0].TargetTeamName)
	assert.Equal(t, "Org Brain", *related[0].TargetTeamName)

	// 2. Shared team's own relation reads never return another team's link.
	sharedSide, sharedTotal, err := repo.ListByResource(ctx, teamB, models.RelationResourceTypeBlueprint, bpB, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, 0, sharedTotal)
	assert.Empty(t, sharedSide)

	// Querying Team A with Team B's target resource ID also returns nothing (cross-team target is not an incoming edge of Team A).
	wrongEnd, wrongTotal, err := repo.ListByResource(ctx, at.teamID, models.RelationResourceTypeBlueprint, bpB, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, 0, wrongTotal)
	assert.Empty(t, wrongEnd)

	// 3. Removing the share keeps the link and renders it unavailable with no target title/slug/project/team exposed.
	mustExec(t, `DELETE FROM team_shares WHERE organization_id = $1 AND source_team_id = $2`, orgID, teamB)
	afterUnshare, total, err := repo.ListByResource(ctx, at.teamID, models.RelationResourceTypeArtifact, artA, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	require.Len(t, afterUnshare, 1)
	assert.True(t, afterUnshare[0].Unavailable)
	assert.Empty(t, afterUnshare[0].Title)
	assert.Nil(t, afterUnshare[0].ProjectID)
	assert.Nil(t, afterUnshare[0].Slug)
	assert.Nil(t, afterUnshare[0].TargetTeamID)
	assert.Nil(t, afterUnshare[0].TargetTeamName)

	// 4. Re-sharing restores availability; deleting the target resource leaves the link unavailable.
	mustExec(t, `INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		VALUES ($1, $2, NULL, $3)`, orgID, teamB, at.ownerID)
	restored, _, err := repo.ListByResource(ctx, at.teamID, models.RelationResourceTypeArtifact, artA, 1, 10)
	require.NoError(t, err)
	require.Len(t, restored, 1)
	assert.False(t, restored[0].Unavailable)
	assert.Equal(t, "Org Go Standards", restored[0].Title)

	mustExec(t, `DELETE FROM blueprints WHERE id = $1`, bpB)
	afterTargetDelete, total, err := repo.ListByResource(ctx, at.teamID, models.RelationResourceTypeArtifact, artA, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	require.Len(t, afterTargetDelete, 1)
	assert.True(t, afterTargetDelete[0].Unavailable)
	assert.Empty(t, afterTargetDelete[0].Title)
	assert.Nil(t, afterTargetDelete[0].ProjectID)
	assert.Nil(t, afterTargetDelete[0].Slug)
}
