package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services/audit"
)

type captureCopyAuditRecorder struct {
	events []audit.Event
}

func (c *captureCopyAuditRecorder) Record(_ context.Context, event audit.Event) {
	c.events = append(c.events, event)
}

func TestResolveCopySourceTeam(t *testing.T) {
	const (
		orgA    = "11111111-1111-4111-8111-111111111111"
		orgB    = "22222222-2222-4222-8222-222222222222"
		userID  = "33333333-3333-4333-8333-333333333333"
		userID2 = "55555555-5555-4555-8555-555555555555"
		teamID  = "44444444-4444-4444-8444-444444444444"
	)

	t.Run("accepts shared team in organization", func(t *testing.T) {
		authzSvc := &stubOrgSettingsAuthorizer{}
		teamRepo := repomocks.NewMockTeamRepository(t)
		teamRepo.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, Name: "Core", OrganizationID: orgA, IsPersonal: false,
		}, nil).Once()

		team, err := resolveCopySourceTeam(context.Background(), authzSvc, teamRepo, userID, orgA, teamID)
		require.NoError(t, err)
		assert.Equal(t, userID, authzSvc.lastUser)
		assert.Equal(t, orgA, authzSvc.lastOrgID)
		assert.Equal(t, authz.OrganizationSettingsUpdate, authzSvc.lastPerm)
		assert.Equal(t, teamID, team.ID)
		assert.Equal(t, "Core", team.Name)
	})

	t.Run("refuses private workspace", func(t *testing.T) {
		authzSvc := &stubOrgSettingsAuthorizer{}
		teamRepo := repomocks.NewMockTeamRepository(t)
		teamRepo.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, Name: "Private Workspace", OrganizationID: orgA, IsPersonal: true,
		}, nil).Once()

		team, err := resolveCopySourceTeam(context.Background(), authzSvc, teamRepo, userID, orgA, teamID)
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)
		assert.Nil(t, team)
	})

	t.Run("refuses team of another organization", func(t *testing.T) {
		authzSvc := &stubOrgSettingsAuthorizer{}
		teamRepo := repomocks.NewMockTeamRepository(t)
		teamRepo.EXPECT().GetByID(mock.Anything, teamID).Return(&models.Team{
			ID: teamID, Name: "Other Org Team", OrganizationID: orgB, IsPersonal: false,
		}, nil).Once()

		team, err := resolveCopySourceTeam(context.Background(), authzSvc, teamRepo, userID, orgA, teamID)
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)
		assert.Nil(t, team)
	})

	t.Run("refuses unknown team", func(t *testing.T) {
		authzSvc := &stubOrgSettingsAuthorizer{}
		teamRepo := repomocks.NewMockTeamRepository(t)
		teamRepo.EXPECT().GetByID(mock.Anything, teamID).Return(nil, repositories.ErrTeamNotFound).Once()

		team, err := resolveCopySourceTeam(context.Background(), authzSvc, teamRepo, userID, orgB, teamID)
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)
		assert.Nil(t, team)
	})

	t.Run("refuses empty source team id", func(t *testing.T) {
		authzSvc := &stubOrgSettingsAuthorizer{}
		teamRepo := repomocks.NewMockTeamRepository(t)

		team, err := resolveCopySourceTeam(context.Background(), authzSvc, teamRepo, userID, orgA, "")
		require.ErrorIs(t, err, ErrOrganizationCopySourceTeamNotFound)
		assert.Nil(t, team)
	})

	t.Run("refuses unauthorized caller before reading team", func(t *testing.T) {
		authzSvc := &stubOrgSettingsAuthorizer{err: ErrPermissionDenied}
		teamRepo := repomocks.NewMockTeamRepository(t)

		team, err := resolveCopySourceTeam(context.Background(), authzSvc, teamRepo, userID2, orgA, teamID)
		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.Nil(t, team)
	})
}

func TestRequireReplaceIfExists(t *testing.T) {
	assert.NoError(t, requireReplaceIfExists(false, false, "search settings"))
	assert.NoError(t, requireReplaceIfExists(false, true, "email provider"))
	assert.NoError(t, requireReplaceIfExists(true, true, "search settings"))

	err := requireReplaceIfExists(true, false, "email provider")
	require.ErrorIs(t, err, ErrOrganizationSettingAlreadyExists)
	var existsErr *OrganizationSettingAlreadyExistsError
	require.ErrorAs(t, err, &existsErr)
	assert.Equal(t, "email provider", existsErr.Setting)
}

func TestRecordOrganizationSettingsCopy(t *testing.T) {
	const (
		orgID  = "11111111-1111-4111-8111-111111111111"
		userID = "22222222-2222-4222-8222-222222222222"
		teamID = "33333333-3333-4333-8333-333333333333"
	)

	rec := &captureCopyAuditRecorder{}
	recordOrganizationSettingsCopy(context.Background(), rec, organizationSettingsCopyAudit{
		OrganizationID: orgID,
		ActorID:        userID,
		Surface:        teamSettingsSurfaceSearch,
		SourceTeam:     &models.Team{ID: teamID, Name: "Core"},
		Replaced:       true,
		Before:         map[string]any{"rank_half_life_days": 30},
		BeforeSource:   teamSettingsSourceInstanceDefault,
		After:          map[string]any{"rank_half_life_days": 14},
		Withheld:       []string{"api_key"},
		ExtraDetails:   map[string]any{"provider_mapped": true},
	})

	require.Len(t, rec.events, 1)
	ev := rec.events[0]
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, ev.Operation)
	assert.Equal(t, auditActorID(userID), ev.Actor)
	assert.Equal(t, orgID, ev.OrganizationID)
	assert.Equal(t, models.AuditResourceTypeOrganizationSettings, ev.ResourceType)
	assert.Equal(t, "Search settings", ev.ResourceName)
	assert.Equal(t, teamSettingsSurfaceSearch, ev.Metadata[teamSettingsMetaSurface])
	assert.Equal(t, teamSettingsActionCopy, ev.Metadata[teamSettingsMetaAction])
	assert.Equal(t, teamSettingsSourceInstanceDefault, ev.Metadata[teamSettingsMetaBeforeSource])
	assert.Equal(t, teamID, ev.Metadata[orgSettingsCopyMetaSourceTeamID])
	assert.Equal(t, "Core", ev.Metadata[orgSettingsCopyMetaSourceTeamName])
	assert.Equal(t, true, ev.Metadata[orgSettingsCopyMetaReplaced])
	assert.Equal(t, true, ev.Metadata["provider_mapped"])
	assert.ElementsMatch(t, []string{"api_key", "rank_half_life_days"}, ev.Metadata[teamSettingsMetaChangedFields])
	assert.Equal(t, map[string]any{"old": 30, "new": 14}, ev.Metadata["rank_half_life_days"])
	assert.NotContains(t, ev.Metadata, "api_key")
}
