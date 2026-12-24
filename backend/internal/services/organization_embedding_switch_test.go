package services

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func switchTeam(id string, personal bool, status models.EmbeddingSwitchStatus) models.EmbeddingSwitchTeam {
	team := models.EmbeddingSwitchTeam{TeamID: id, IsPersonal: personal, Documents: 4, Missing: 3}
	if status != "" {
		team.Status = &status
	}
	return team
}

func TestOrganizationEmbeddingProvider_GetSwitchOver(t *testing.T) {
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleOwner)
	provider := &models.EmbeddingProvider{ID: "p", Model: "new"}
	switched := switchTeam("w3", true, "")
	switched.Switched, switched.Missing = true, 0
	f.repo.EXPECT().GetForOrganization(mock.Anything, testAuthzOrgID).Return(provider, nil)
	f.switches.EXPECT().ListTeams(mock.Anything, provider).Return([]models.EmbeddingSwitchTeam{
		switchTeam("t1", false, ""), switchTeam("w1", true, models.EmbeddingSwitchRunning),
		switchTeam("w2", true, models.EmbeddingSwitchFailed), switched,
	}, nil)

	over, err := f.svc.GetSwitchOver(t.Context(), testAuthzUserID, testAuthzOrgID)

	require.NoError(t, err)
	assert.Equal(t, &models.EmbeddingSwitchOver{
		ProviderID: "p", ModelID: "new", Teams: []models.EmbeddingSwitchTeam{switchTeam("t1", false, "")},
		PrivateWorkspaces: models.EmbeddingSwitchWorkspaces{
			Total: 3, Switched: 1, InProgress: 1, Failed: 1, Startable: 1, Documents: 12, Missing: 6,
		},
	}, over)
	assert.Empty(t, f.events.got)
}

func TestOrganizationEmbeddingProvider_StartSwitchOver(t *testing.T) {
	provider := &models.EmbeddingProvider{ID: "p", Model: "new"}
	f := newOrgEmbeddingFixture(t, models.OrganizationRoleAdmin)
	f.switches.EXPECT().ListTeams(mock.Anything, provider).Return(nil, nil)
	f.switches.EXPECT().Start(mock.Anything, testAuthzOrgID, testAuthzUserID, []string(nil)).Return(
		provider, []models.EmbeddingSwitchTeam{switchTeam("t1", false, ""), switchTeam("w1", true, "")}, nil).Once()

	over, err := f.svc.StartSwitchOver(t.Context(), testAuthzUserID, testAuthzOrgID, nil)

	require.NoError(t, err)
	assert.NotNil(t, over.Teams)
	require.Len(t, f.events.got, 1)
	event := f.events.got[0]
	assert.Equal(t, models.AuditOpOrganizationEmbeddingSwitchStarted, event.Operation)
	assert.Equal(t, testAuthzOrgID, event.OrganizationID)
	assert.Equal(t, map[string]any{
		"provider_id": "p", "model": "new", "team_ids": []string{"t1"}, "private_workspace_count": 1,
	}, event.Metadata, "a private workspace is counted, not named")

	f.switches.EXPECT().Start(mock.Anything, testAuthzOrgID, testAuthzUserID, []string{"t1"}).Return(provider, nil, nil)
	_, err = f.svc.StartSwitchOver(t.Context(), testAuthzUserID, testAuthzOrgID, []string{"t1"})
	require.NoError(t, err)
	assert.Len(t, f.events.got, 1, "nothing queued, nothing recorded")
}

func TestOrganizationEmbeddingProvider_SwitchOverErrors(t *testing.T) {
	broken := errors.New("connection reset")
	for name, tt := range map[string]struct{ stored, want error }{
		"no provider":     {repositories.ErrEmbeddingProviderNotFound, ErrProviderNotFound},
		"no organization": {repositories.ErrOrganizationNotFound, ErrOrganizationNotFound},
		"unknown team":    {repositories.ErrTeamNotFound, repositories.ErrTeamNotFound},
		"anything else":   {broken, broken},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOrgEmbeddingFixture(t, models.OrganizationRoleOwner)
			f.repo.EXPECT().GetForOrganization(mock.Anything, testAuthzOrgID).Return(nil, tt.stored)
			f.switches.EXPECT().Start(mock.Anything, testAuthzOrgID, testAuthzUserID, []string{"t"}).Return(nil, nil, tt.stored)

			_, err := f.svc.GetSwitchOver(t.Context(), testAuthzUserID, testAuthzOrgID)
			require.ErrorIs(t, err, tt.want)
			_, err = f.svc.StartSwitchOver(t.Context(), testAuthzUserID, testAuthzOrgID, []string{"t"})
			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, f.events.got)
		})
	}
}

func TestOrganizationEmbeddingProvider_SwitchOverNeedsThePermission(t *testing.T) {
	for role, want := range map[models.OrganizationRole]error{
		models.OrganizationRoleMember: ErrPermissionDenied, "": ErrOrganizationNotFound,
	} {
		f := newOrgEmbeddingFixture(t, role)
		_, err := f.svc.GetSwitchOver(t.Context(), testAuthzUserID, testAuthzOrgID)
		require.ErrorIs(t, err, want)
		_, err = f.svc.StartSwitchOver(t.Context(), testAuthzUserID, testAuthzOrgID, nil)
		require.ErrorIs(t, err, want)
	}
}
