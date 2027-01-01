//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

type shareReadFixture struct {
	orgA, orgB                        string
	ownerA                            string
	selectedReader                    string
	otherTeamMember                   string
	privateOnlyReader                 string
	orgBUser                          string
	sourceTeamA                       string
	personalSourceA                   string
	targetTeamA                       string
	untargetedTeamA                   string
	privateWorkspaceA                 string
	teamB                             string
	projectID, projectSlug, gitURL    string
	promptID, promptSlug              string
	blueprintID, blueprintSlug, bPath string
	memoryID                          string
	artifactID, artifactSlug          string
	attachmentID                      string
	statusID, statusSlug              string
	typeSlug                          string
	feedID, feedItemID                string
	agentID                           string
	personalPromptID                  string
	orgBPromptID                      string
}

func newShareReadFixture(t *testing.T) *shareReadFixture {
	t.Helper()
	dropOrganizationsAfter(t)
	ctx := context.Background()

	f := &shareReadFixture{
		ownerA:            createOrgTestUser(t, "share-read-owner-a").ID,
		selectedReader:    createOrgTestUser(t, "share-read-selected").ID,
		otherTeamMember:   createOrgTestUser(t, "share-read-other").ID,
		privateOnlyReader: createOrgTestUser(t, "share-read-private").ID,
		orgBUser:          createOrgTestUser(t, "share-read-org-b").ID,
	}

	f.orgA = f.insertID(t, `INSERT INTO organizations (name, slug) VALUES ('Share Read Org A', 'share-read-org-a') RETURNING id`)
	f.orgB = f.insertID(t, `INSERT INTO organizations (name, slug) VALUES ('Share Read Org B', 'share-read-org-b') RETURNING id`)

	addOrgMember := func(orgID, userID string, role models.OrganizationRole) {
		mustExec(t, `INSERT INTO organization_members (organization_id, user_id, role) VALUES ($1, $2, $3)`,
			orgID, userID, role)
	}
	addOrgMember(f.orgA, f.ownerA, models.OrganizationRoleOwner)
	addOrgMember(f.orgA, f.selectedReader, models.OrganizationRoleMember)
	addOrgMember(f.orgA, f.otherTeamMember, models.OrganizationRoleMember)
	addOrgMember(f.orgA, f.privateOnlyReader, models.OrganizationRoleMember)
	addOrgMember(f.orgB, f.orgBUser, models.OrganizationRoleOwner)

	teamRepo := NewTeamRepository(integrationDB)
	createTeam := func(orgID, ownerID, name, slug string, personal bool) string {
		now := time.Now().UTC()
		team := &models.Team{
			OrganizationID: orgID, OwnerID: ownerID, Name: name, Slug: slug, IsPersonal: personal,
			CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, teamRepo.Create(ctx, team))
		return team.ID
	}

	f.sourceTeamA = createTeam(f.orgA, f.ownerA, "Platform Brain", "platform-brain", false)
	f.personalSourceA = createTeam(f.orgA, f.ownerA, "Owner Private", "owner-private", true)
	f.targetTeamA = createTeam(f.orgA, f.selectedReader, "Product Team", "product-team", false)
	f.untargetedTeamA = createTeam(f.orgA, f.otherTeamMember, "Finance Team", "finance-team", false)
	f.privateWorkspaceA = createTeam(f.orgA, f.privateOnlyReader, "Solo Private", "solo-private", true)
	f.teamB = createTeam(f.orgB, f.orgBUser, "Foreign Team", "foreign-team", false)

	f.seedSourceResources(t)
	f.seedOtherTeamResources(t)
	return f
}

func (f *shareReadFixture) insertID(t *testing.T, query string, args ...any) string {
	t.Helper()
	var id string
	require.NoError(t, integrationDB.QueryRow(query, args...).Scan(&id))
	return id
}

func (f *shareReadFixture) seedSourceResources(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()

	f.projectSlug = "shared-proj"
	f.gitURL = "https://github.com/org-a/shared-proj"
	proj := &models.Project{
		UserID: f.ownerA, TeamID: f.sourceTeamA, Name: "Shared Project", Slug: f.projectSlug,
		Description: "Shared project description", GitURL: f.gitURL, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, NewProjectRepository(integrationDB).Create(ctx, proj))
	f.projectID = proj.ID

	f.promptSlug = "shared-prompt"
	prompt := &models.Prompt{
		Name: "Shared Prompt", Slug: f.promptSlug, Description: "Shared prompt desc", Body: "Hello",
		UserID: f.ownerA, TeamID: f.sourceTeamA, ProjectID: f.projectID, Status: "published",
		Labels: []string{"org-guideline"}, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, NewPromptRepository(integrationDB).Create(ctx, prompt))
	f.promptID = prompt.ID

	f.blueprintSlug = "shared-blueprint"
	f.bPath = "rules/shared.md"
	bp := &models.Blueprint{
		ProjectID: f.projectID, Slug: f.blueprintSlug, UserID: f.ownerA, TeamID: f.sourceTeamA,
		Title: "Shared Blueprint", Description: "Shared bp desc", Content: "# Rule", Status: "active",
		Type: "general", Path: f.bPath, Metadata: map[string]interface{}{"env": "shared-prod"},
		CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, NewBlueprintRepository(integrationDB).Create(ctx, bp))
	f.blueprintID = bp.ID

	mem := &models.Memory{
		UserID: f.ownerA, TeamID: f.sourceTeamA, ProjectID: f.projectID, Text: "Shared org fact",
		Status: models.MemoryStatusActive, Metadata: map[string]interface{}{"env": "shared-prod"},
		CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, NewMemoryRepository(integrationDB).Create(ctx, mem))
	f.memoryID = mem.ID

	f.artifactSlug = "shared-artifact"
	art := &models.Artifact{
		ProjectID: f.projectID, Slug: f.artifactSlug, UserID: f.ownerA, TeamID: f.sourceTeamA,
		Title: "Shared Artifact", Description: "Shared art desc", Content: "Report body",
		Status: models.ArtifactStatusActive, Type: "general", Metadata: map[string]interface{}{"env": "shared-prod"},
		CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, NewArtifactRepository(integrationDB).Create(ctx, art))
	f.artifactID = art.ID

	att := &models.Attachment{
		TeamID: f.sourceTeamA, UserID: f.ownerA, OwnerType: models.RelationResourceTypeArtifact,
		OwnerID: f.artifactID, FileName: "diagram.png", ContentType: "image/png", SizeBytes: 42,
		GCSObjectKey: "teams/" + f.sourceTeamA + "/diagram.png",
	}
	require.NoError(t, NewAttachmentRepository(integrationDB).Create(ctx, att))
	f.attachmentID = att.ID

	f.statusSlug = "in-review"
	f.statusID = f.insertID(t,
		`INSERT INTO team_statuses (team_id, resource_type, slug, name, created_by)
		 VALUES ($1, $2, $3, 'In Review', $4) RETURNING id`,
		f.sourceTeamA, models.StatusResourceTypePrompt, f.statusSlug, f.ownerA)

	f.typeSlug = "architecture-adr"
	customType := &models.Type{
		TeamID: f.sourceTeamA, ResourceType: typeResourceArtifacts, Slug: f.typeSlug,
		Name: "Architecture ADR", CreatedBy: f.ownerA,
	}
	require.NoError(t, NewTypeRepository(integrationDB).Create(ctx, customType))

	f.feedID = f.insertID(t,
		`INSERT INTO feeds (team_id, name, description, created_by_user_id)
		 VALUES ($1, 'General', 'Team feed', $2) RETURNING id`,
		f.sourceTeamA, f.ownerA)
	f.feedItemID = f.insertID(t,
		`INSERT INTO feed_items (feed_id, team_id, title, content, excerpt, ai_assistant_name, posted_by_user_id)
		 VALUES ($1, $2, 'Internal Update', 'Members only', 'Members only', 'claude', $3) RETURNING id`,
		f.feedID, f.sourceTeamA, f.ownerA)

	f.agentID = f.insertID(t,
		`INSERT INTO agents (user_id, team_id, name, description, status, card_url, agent_card)
		 VALUES ($1, $2, 'Private Agent', 'Members only', 'active', 'https://agent.example.com', '{}'::jsonb)
		 RETURNING id`,
		f.ownerA, f.sourceTeamA)
}

func (f *shareReadFixture) seedOtherTeamResources(t *testing.T) {
	t.Helper()
	personalProject := insertTestProject(t, f.ownerA, f.personalSourceA)
	f.personalPromptID = insertTestPrompt(t, f.ownerA, f.personalSourceA, personalProject, "personal-only", "secret", "published")

	orgBProject := insertTestProject(t, f.orgBUser, f.teamB)
	f.orgBPromptID = insertTestPrompt(t, f.orgBUser, f.teamB, orgBProject, "org-b-prompt", "foreign", "published")
}

func (f *shareReadFixture) setSharing(t *testing.T, orgID, teamID, actorID string, mode models.TeamSharingMode, targets []string) {
	t.Helper()
	_, err := NewTeamShareRepository(integrationDB).Replace(context.Background(), orgID, teamID, actorID, mode, targets)
	require.NoError(t, err)
}

func (f *shareReadFixture) assertCanReadAllSurfaces(t *testing.T, readerID string) {
	t.Helper()
	ctx := context.Background()

	f.assertPromptReads(t, ctx, readerID, true)
	f.assertBlueprintReads(t, ctx, readerID, true)
	f.assertMemoryReads(t, ctx, readerID, true)
	f.assertArtifactReads(t, ctx, readerID, true)
	f.assertMetadataCatalogReads(t, ctx, readerID, true)
	f.assertProjectReads(t, ctx, readerID, true)

	// Members, attachments, statuses, and artifact types are tenancy-only reads
	// keyed by team/owner and return the shared team's rows.
	members, err := NewTeamMemberRepository(integrationDB).GetByTeamID(ctx, f.sourceTeamA)
	require.NoError(t, err)
	require.Len(t, members, 1)
	assert.Equal(t, f.ownerA, members[0].UserID)

	attRepo := NewAttachmentRepository(integrationDB)
	atts, err := attRepo.ListByOwner(ctx, models.RelationResourceTypeArtifact, f.artifactID)
	require.NoError(t, err)
	require.Len(t, atts, 1)
	gotAtt, err := attRepo.GetByID(ctx, models.RelationResourceTypeArtifact, f.artifactID, f.attachmentID)
	require.NoError(t, err)
	assert.Equal(t, f.attachmentID, gotAtt.ID)
	gotAttTeam, err := attRepo.GetByIDInTeam(ctx, f.sourceTeamA, f.attachmentID)
	require.NoError(t, err)
	assert.Equal(t, f.attachmentID, gotAttTeam.ID)

	statusRepo := NewTeamStatusRepository(integrationDB)
	statuses, err := statusRepo.List(ctx, f.sourceTeamA, models.StatusResourceTypePrompt)
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	assert.Equal(t, f.statusSlug, statuses[0].Slug)
	gotStatus, err := statusRepo.GetByID(ctx, f.sourceTeamA, f.statusID)
	require.NoError(t, err)
	assert.Equal(t, f.statusID, gotStatus.ID)

	typeRepo := NewTypeRepository(integrationDB)
	types, err := typeRepo.List(ctx, f.sourceTeamA, typeResourceArtifacts)
	require.NoError(t, err)
	assert.NotEmpty(t, types)
	gotType, err := typeRepo.GetBySlug(ctx, f.sourceTeamA, typeResourceArtifacts, f.typeSlug)
	require.NoError(t, err)
	assert.Equal(t, f.typeSlug, gotType.Slug)
}

func (f *shareReadFixture) assertCannotReadSharedContent(t *testing.T, userID string) {
	t.Helper()
	ctx := context.Background()

	f.assertPromptReads(t, ctx, userID, false)
	f.assertBlueprintReads(t, ctx, userID, false)
	f.assertMemoryReads(t, ctx, userID, false)
	f.assertArtifactReads(t, ctx, userID, false)
	f.assertMetadataCatalogReads(t, ctx, userID, false)
	f.assertProjectReads(t, ctx, userID, false)
}

func (f *shareReadFixture) assertPromptReads(t *testing.T, ctx context.Context, userID string, wantAllowed bool) {
	t.Helper()
	repo := NewPromptRepository(integrationDB)

	gotByID, err := repo.GetByID(ctx, userID, f.sourceTeamA, f.promptID)
	gotBySlug, slugErr := repo.GetBySlug(ctx, userID, f.sourceTeamA, f.promptSlug)
	list, total, listErr := repo.List(ctx, userID, repositories.PromptFilters{TeamID: f.sourceTeamA, Page: 1, Limit: 20})
	labels, labelErr := repo.GetLabels(ctx, f.sourceTeamA, userID)
	names, namesErr := repo.GetNamesByIDsCrossTeam(ctx, userID, []string{f.promptID})

	require.NoError(t, listErr)
	require.NoError(t, labelErr)
	require.NoError(t, namesErr)
	if wantAllowed {
		require.NoError(t, err)
		assert.Equal(t, f.promptID, gotByID.ID)
		require.NoError(t, slugErr)
		assert.Equal(t, f.promptID, gotBySlug.ID)
		assert.Equal(t, 1, total)
		require.Len(t, list, 1)
		assert.Equal(t, []string{"org-guideline"}, labels)
		assert.Equal(t, map[string]string{f.promptID: "Shared Prompt"}, names)
		return
	}
	assert.ErrorIs(t, err, repositories.ErrPromptNotFound)
	assert.ErrorIs(t, slugErr, repositories.ErrPromptNotFound)
	assert.Zero(t, total)
	assert.Empty(t, list)
	assert.Empty(t, labels)
	assert.Empty(t, names)
}

func (f *shareReadFixture) assertBlueprintReads(t *testing.T, ctx context.Context, userID string, wantAllowed bool) {
	t.Helper()
	repo := NewBlueprintRepository(integrationDB)

	gotByID, err := repo.GetByID(ctx, userID, f.sourceTeamA, f.blueprintID)
	gotByPath, pathErr := repo.GetByProjectIDAndPath(ctx, userID, f.sourceTeamA, f.projectID, f.bPath)
	gotBySlug, slugErr := repo.GetByProjectIDAndSlug(ctx, userID, f.sourceTeamA, f.projectID, f.blueprintSlug)
	list, total, listErr := repo.List(ctx, userID, repositories.BlueprintFilters{TeamID: f.sourceTeamA, Page: 1, Limit: 20})
	names, namesErr := repo.GetNamesByIDsCrossTeam(ctx, userID, []string{f.blueprintID})

	require.NoError(t, listErr)
	require.NoError(t, namesErr)
	if wantAllowed {
		require.NoError(t, err)
		assert.Equal(t, f.blueprintID, gotByID.ID)
		require.NoError(t, pathErr)
		assert.Equal(t, f.blueprintID, gotByPath.ID)
		require.NoError(t, slugErr)
		assert.Equal(t, f.blueprintID, gotBySlug.ID)
		assert.Equal(t, 1, total)
		require.Len(t, list, 1)
		assert.Equal(t, map[string]string{f.blueprintID: "Shared Blueprint"}, names)
		return
	}
	assert.ErrorIs(t, err, repositories.ErrBlueprintNotFound)
	assert.ErrorIs(t, pathErr, repositories.ErrBlueprintNotFound)
	assert.ErrorIs(t, slugErr, repositories.ErrBlueprintNotFound)
	assert.Zero(t, total)
	assert.Empty(t, list)
	assert.Empty(t, names)
}

func (f *shareReadFixture) assertMemoryReads(t *testing.T, ctx context.Context, userID string, wantAllowed bool) {
	t.Helper()
	repo := NewMemoryRepository(integrationDB)

	gotByID, err := repo.GetByID(ctx, userID, f.sourceTeamA, f.memoryID)
	list, total, listErr := repo.List(ctx, userID, repositories.MemoryFilters{TeamID: f.sourceTeamA, Page: 1, Limit: 20})
	names, namesErr := repo.GetNamesByIDsCrossTeam(ctx, userID, []string{f.memoryID})

	require.NoError(t, listErr)
	require.NoError(t, namesErr)
	if wantAllowed {
		require.NoError(t, err)
		assert.Equal(t, f.memoryID, gotByID.ID)
		assert.Equal(t, 1, total)
		require.Len(t, list, 1)
		assert.Equal(t, map[string]string{f.memoryID: "Shared org fact"}, names)
		return
	}
	assert.ErrorIs(t, err, repositories.ErrMemoryNotFound)
	assert.Zero(t, total)
	assert.Empty(t, list)
	assert.Empty(t, names)
}

func (f *shareReadFixture) assertArtifactReads(t *testing.T, ctx context.Context, userID string, wantAllowed bool) {
	t.Helper()
	repo := NewArtifactRepository(integrationDB)

	gotByID, err := repo.GetByID(ctx, userID, f.sourceTeamA, f.artifactID)
	gotBySlug, slugErr := repo.GetByProjectIDAndSlug(ctx, userID, f.sourceTeamA, f.projectID, f.artifactSlug)
	list, total, listErr := repo.List(ctx, userID, repositories.ArtifactFilters{TeamID: f.sourceTeamA, Page: 1, Limit: 20})
	names, namesErr := repo.GetNamesByIDsCrossTeam(ctx, userID, []string{f.artifactID})

	require.NoError(t, listErr)
	require.NoError(t, namesErr)
	if wantAllowed {
		require.NoError(t, err)
		assert.Equal(t, f.artifactID, gotByID.ID)
		require.NoError(t, slugErr)
		assert.Equal(t, f.artifactID, gotBySlug.ID)
		assert.Equal(t, 1, total)
		require.Len(t, list, 1)
		assert.Equal(t, map[string]string{f.artifactID: "Shared Artifact"}, names)
		return
	}
	assert.ErrorIs(t, err, repositories.ErrArtifactNotFound)
	assert.ErrorIs(t, slugErr, repositories.ErrArtifactNotFound)
	assert.Zero(t, total)
	assert.Empty(t, list)
	assert.Empty(t, names)
}

func (f *shareReadFixture) assertMetadataCatalogReads(t *testing.T, ctx context.Context, userID string, wantAllowed bool) {
	t.Helper()
	repo := NewMetadataCatalogRepository(integrationDB)
	for _, rt := range []repositories.MetadataResourceType{
		repositories.MetadataResourceArtifacts,
		repositories.MetadataResourceBlueprints,
		repositories.MetadataResourceMemories,
	} {
		keys, err := repo.Keys(ctx, repositories.MetadataCatalogQuery{
			UserID: userID, TeamID: f.sourceTeamA, ResourceType: rt, Limit: 20,
		})
		require.NoError(t, err)
		vals, err := repo.Values(ctx, repositories.MetadataCatalogQuery{
			UserID: userID, TeamID: f.sourceTeamA, ResourceType: rt, Key: "env", Limit: 20,
		})
		require.NoError(t, err)
		if wantAllowed {
			assert.Equal(t, []string{"env"}, keys.Entries, "keys for %s", rt)
			assert.Equal(t, []string{"shared-prod"}, vals.Entries, "values for %s", rt)
		} else {
			assert.Empty(t, keys.Entries, "keys for %s", rt)
			assert.Empty(t, vals.Entries, "values for %s", rt)
		}
	}
}

func (f *shareReadFixture) assertProjectReads(t *testing.T, ctx context.Context, userID string, wantAllowed bool) {
	t.Helper()
	repo := NewProjectRepository(integrationDB)

	gotByID, idErr := repo.GetByID(ctx, userID, f.projectID)
	gotBySlug, slugErr := repo.GetBySlug(ctx, f.sourceTeamA, userID, f.projectSlug)
	gotByGit, gitErr := repo.GetByGitURL(ctx, f.sourceTeamA, userID, f.gitURL)
	list, total, listErr := repo.List(ctx, userID, repositories.ProjectListFilters{
		TeamID: f.sourceTeamA, Page: 1, Limit: 20,
	})
	names, namesErr := repo.GetNamesByIDs(ctx, userID, []string{f.projectID})

	require.NoError(t, listErr)
	require.NoError(t, namesErr)
	if wantAllowed {
		require.NoError(t, idErr)
		assert.Equal(t, f.projectID, gotByID.ID)
		require.NoError(t, slugErr)
		assert.Equal(t, f.projectID, gotBySlug.ID)
		require.NoError(t, gitErr)
		assert.Equal(t, f.projectID, gotByGit.ID)
		assert.Equal(t, 1, total)
		require.Len(t, list, 1)
		assert.Equal(t, map[string]string{f.projectID: "Shared Project"}, names)
		return
	}
	assert.ErrorIs(t, idErr, repositories.ErrProjectNotFoundForRepo)
	assert.ErrorIs(t, slugErr, repositories.ErrProjectNotFoundForRepo)
	assert.ErrorIs(t, gitErr, repositories.ErrProjectNotFoundForRepo)
	assert.Zero(t, total)
	assert.Empty(t, list)
	assert.Empty(t, names)
}

func (f *shareReadFixture) assertCannotMutate(t *testing.T, readerID string) {
	t.Helper()
	ctx := context.Background()

	assert.ErrorIs(t, NewPromptRepository(integrationDB).Delete(ctx, readerID, f.sourceTeamA, f.promptID),
		repositories.ErrPromptNotFound)
	assert.ErrorIs(t, NewBlueprintRepository(integrationDB).Delete(ctx, readerID, f.sourceTeamA, f.blueprintID),
		repositories.ErrBlueprintNotFound)
	assert.ErrorIs(t, NewMemoryRepository(integrationDB).Delete(ctx, readerID, f.sourceTeamA, f.memoryID),
		repositories.ErrMemoryNotFound)
	assert.ErrorIs(t, NewArtifactRepository(integrationDB).Delete(ctx, readerID, f.sourceTeamA, f.artifactID),
		repositories.ErrArtifactNotFound)

	projectRepo := NewProjectRepository(integrationDB)
	err := projectRepo.Update(ctx, &models.Project{
		ID: f.projectID, UserID: readerID, TeamID: f.sourceTeamA, Name: "Hijacked",
		Slug: f.projectSlug, UpdatedAt: time.Now().UTC(), Version: 1,
	})
	assert.ErrorIs(t, err, repositories.ErrProjectNotFoundForRepo)
	assert.ErrorIs(t, projectRepo.Delete(ctx, f.sourceTeamA, readerID, f.projectSlug),
		repositories.ErrProjectNotFoundForRepo)

	// Confirm every row survived untouched.
	f.assertCanReadAllSurfaces(t, f.ownerA)
	proj, err := projectRepo.GetByID(ctx, f.ownerA, f.projectID)
	require.NoError(t, err)
	assert.Equal(t, "Shared Project", proj.Name)
}

func (f *shareReadFixture) assertNonSharedSurfacesStayDenied(t *testing.T, readerID string) {
	t.Helper()
	ctx := context.Background()

	feedRepo := NewFeedRepository(integrationDB)
	_, err := feedRepo.GetByID(ctx, readerID, f.sourceTeamA, f.feedID)
	assert.ErrorIs(t, err, repositories.ErrFeedNotFound)
	feeds, total, err := feedRepo.List(ctx, readerID, repositories.FeedFilters{TeamID: f.sourceTeamA, Page: 1, Limit: 20})
	require.NoError(t, err)
	assert.Zero(t, total)
	assert.Empty(t, feeds)

	feedItemRepo := NewFeedItemRepository(integrationDB)
	_, err = feedItemRepo.GetByID(ctx, readerID, f.sourceTeamA, f.feedItemID)
	assert.ErrorIs(t, err, repositories.ErrFeedItemNotFound)
	items, total, err := feedItemRepo.List(ctx, readerID, repositories.FeedItemFilters{
		TeamID: f.sourceTeamA, Page: 1, Limit: 20,
	})
	require.NoError(t, err)
	assert.Zero(t, total)
	assert.Empty(t, items)

	agentRepo := NewAgentRepository(integrationDB)
	_, err = agentRepo.GetByID(ctx, readerID, f.sourceTeamA, f.agentID)
	assert.ErrorIs(t, err, repositories.ErrAgentNotFound)
	agents, total, err := agentRepo.List(ctx, readerID, repositories.AgentFilters{
		TeamID: f.sourceTeamA, Page: 1, Limit: 20,
	})
	require.NoError(t, err)
	assert.Zero(t, total)
	assert.Empty(t, agents)

	projectRepo := NewProjectRepository(integrationDB)
	_, err = projectRepo.GetProjectStats(ctx, f.sourceTeamA, readerID, f.projectSlug)
	assert.ErrorIs(t, err, repositories.ErrProjectNotFoundForRepo)
	_, err = projectRepo.GetProjectResourceCreationMetrics(ctx, f.sourceTeamA, readerID, f.projectSlug, time.Now().Add(-24*time.Hour))
	assert.ErrorIs(t, err, repositories.ErrProjectNotFoundForRepo)
	gitMap, err := projectRepo.ListGitURLToSlugByTeam(ctx, f.sourceTeamA, readerID)
	require.NoError(t, err)
	assert.Empty(t, gitMap)
}

func TestIntegrationTeamShareRead_AllSelectedNoneAndRemoved(t *testing.T) {
	f := newShareReadFixture(t)

	// No share: owner reads everything; non-members see nothing.
	f.assertCanReadAllSurfaces(t, f.ownerA)
	f.assertCannotReadSharedContent(t, f.selectedReader)
	f.assertCannotReadSharedContent(t, f.otherTeamMember)
	f.assertCannotReadSharedContent(t, f.privateOnlyReader)

	// Selected share to targetTeamA: only selectedReader gains read access.
	f.setSharing(t, f.orgA, f.sourceTeamA, f.ownerA, models.TeamSharingModeSelected, []string{f.targetTeamA})
	f.assertCanReadAllSurfaces(t, f.selectedReader)
	f.assertCannotMutate(t, f.selectedReader)
	f.assertNonSharedSurfacesStayDenied(t, f.selectedReader)
	f.assertCannotReadSharedContent(t, f.otherTeamMember)
	f.assertCannotReadSharedContent(t, f.privateOnlyReader)

	// Org-wide all share: every member in orgA — including a user whose only
	// team in orgA is their private workspace — gains read access, never write.
	f.setSharing(t, f.orgA, f.sourceTeamA, f.ownerA, models.TeamSharingModeAll, nil)
	f.assertCanReadAllSurfaces(t, f.selectedReader)
	f.assertCanReadAllSurfaces(t, f.otherTeamMember)
	f.assertCanReadAllSurfaces(t, f.privateOnlyReader)
	f.assertCannotMutate(t, f.privateOnlyReader)
	f.assertNonSharedSurfacesStayDenied(t, f.privateOnlyReader)

	// Share removed: all readers immediately lose access; owner keeps it.
	f.setSharing(t, f.orgA, f.sourceTeamA, f.ownerA, models.TeamSharingModeOff, nil)
	f.assertCannotReadSharedContent(t, f.selectedReader)
	f.assertCannotReadSharedContent(t, f.otherTeamMember)
	f.assertCannotReadSharedContent(t, f.privateOnlyReader)
	f.assertCanReadAllSurfaces(t, f.ownerA)
}

func TestIntegrationTeamShareRead_CrossOrganizationIsolation(t *testing.T) {
	f := newShareReadFixture(t)
	ctx := context.Background()

	// Org B shares teamB with all teams in Org B: grants nothing in Org A.
	f.setSharing(t, f.orgB, f.teamB, f.orgBUser, models.TeamSharingModeAll, nil)
	f.assertCannotReadSharedContent(t, f.orgBUser)

	// Org A shares sourceTeamA with all teams in Org A: Org B user still gets
	// nothing, and Org A users still get nothing from Org B's all-shared team.
	f.setSharing(t, f.orgA, f.sourceTeamA, f.ownerA, models.TeamSharingModeAll, nil)
	f.assertCannotReadSharedContent(t, f.orgBUser)

	_, err := NewPromptRepository(integrationDB).GetByID(ctx, f.selectedReader, f.teamB, f.orgBPromptID)
	assert.ErrorIs(t, err, repositories.ErrPromptNotFound)
}

func TestIntegrationTeamShareRead_SuspendedOrganizationDenied(t *testing.T) {
	f := newShareReadFixture(t)

	f.setSharing(t, f.orgA, f.sourceTeamA, f.ownerA, models.TeamSharingModeAll, nil)
	f.assertCanReadAllSurfaces(t, f.selectedReader)
	f.assertCanReadAllSurfaces(t, f.privateOnlyReader)

	mustExec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, f.orgA)
	f.assertCannotReadSharedContent(t, f.selectedReader)
	f.assertCannotReadSharedContent(t, f.privateOnlyReader)

	// Also verified for selected shares while suspended.
	mustExec(t, `UPDATE organizations SET status = 'active' WHERE id = $1`, f.orgA)
	f.setSharing(t, f.orgA, f.sourceTeamA, f.ownerA, models.TeamSharingModeSelected, []string{f.targetTeamA})
	f.assertCanReadAllSurfaces(t, f.selectedReader)

	mustExec(t, `UPDATE organizations SET status = 'suspended' WHERE id = $1`, f.orgA)
	f.assertCannotReadSharedContent(t, f.selectedReader)
}

func TestIntegrationTeamShareRead_RemovedOrganizationMemberDenied(t *testing.T) {
	f := newShareReadFixture(t)
	ctx := context.Background()

	f.setSharing(t, f.orgA, f.sourceTeamA, f.ownerA, models.TeamSharingModeAll, nil)
	f.assertCanReadAllSurfaces(t, f.privateOnlyReader)
	f.assertCanReadAllSurfaces(t, f.selectedReader)

	orgRepo := NewOrganizationRepository(integrationDB)
	_, err := orgRepo.RemoveMember(ctx, repositories.OrganizationMemberRemoval{
		OrganizationID: f.orgA, ActorID: f.ownerA, UserID: f.privateOnlyReader,
		TeamOwnerID: f.ownerA, RetentionDays: 30,
	}, allowRemoval)
	require.NoError(t, err)
	f.assertCannotReadSharedContent(t, f.privateOnlyReader)

	_, err = orgRepo.RemoveMember(ctx, repositories.OrganizationMemberRemoval{
		OrganizationID: f.orgA, ActorID: f.ownerA, UserID: f.selectedReader,
		TeamOwnerID: f.ownerA, RetentionDays: 30,
	}, allowRemoval)
	require.NoError(t, err)
	f.assertCannotReadSharedContent(t, f.selectedReader)
}

func TestIntegrationTeamShareRead_PersonalSourceTeamDenied(t *testing.T) {
	f := newShareReadFixture(t)
	ctx := context.Background()

	// Defense-in-depth: even if a raw team_shares row existed for a personal
	// source team, the share-reader predicate's NOT st.is_personal guard denies it.
	mustExec(t,
		`INSERT INTO team_shares (organization_id, source_team_id, target_team_id, created_by)
		 VALUES ($1, $2, NULL, $3)`,
		f.orgA, f.personalSourceA, f.ownerA)

	_, err := NewPromptRepository(integrationDB).GetByID(ctx, f.selectedReader, f.personalSourceA, f.personalPromptID)
	assert.ErrorIs(t, err, repositories.ErrPromptNotFound)
}
