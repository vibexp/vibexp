package services

import (
	"context"
	stderrors "errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const testOverrideTeamID = "team-456"

func teamOverrides(allowed ...models.OrganizationSettingGroup) models.TeamOverridePolicy {
	policy := models.TeamOverridePolicy{}
	for _, group := range allowed {
		policy[group] = true
	}
	return policy.Normalized()
}

// newTeamOverrides returns the service over a repository mock. A role makes the
// caller a member with that role; an empty role makes them an outsider.
func newTeamOverrides(
	t *testing.T, role models.OrganizationRole,
) (*TeamOverridePolicyService, *mocks.MockOrganizationRepository, *auditEvents) {
	t.Helper()
	repo := mocks.NewMockOrganizationRepository(t)
	if role == "" {
		repo.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(nil, repositories.ErrOrganizationMemberNotFound).Maybe()
	} else {
		repo.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}, nil).
			Maybe()
	}
	events := &auditEvents{}
	// Denials go to their own recorder, so events holds policy changes only.
	authorizer := NewOrganizationAuthorizationService(repo, &auditEvents{})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewTeamOverridePolicyService(repo, authorizer, events, logger), repo, events
}

func TestTeamOverridePolicy_GetNeedsOrganizationSettingsUpdate(t *testing.T) {
	stored := &models.Organization{ID: testAuthzOrgID, AllowTeamOverrides: []byte(`{"search": true, "email": false}`)}

	for _, role := range []models.OrganizationRole{models.OrganizationRoleOwner, models.OrganizationRoleAdmin} {
		t.Run(string(role), func(t *testing.T) {
			svc, repo, _ := newTeamOverrides(t, role)
			repo.EXPECT().GetByID(mock.Anything, testAuthzOrgID).Return(stored, nil).Once()

			policy, err := svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)

			require.NoError(t, err)
			assert.Equal(t, teamOverrides(models.OrganizationSettingGroupSearch), policy)
		})
	}

	t.Run("a member is denied", func(t *testing.T) {
		svc, _, _ := newTeamOverrides(t, models.OrganizationRoleMember)

		_, err := svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)

		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.NotErrorIs(t, err, ErrOrganizationNotFound)
	})

	t.Run("an outsider cannot tell the organization exists", func(t *testing.T) {
		svc, _, _ := newTeamOverrides(t, "")

		_, err := svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)

		assert.ErrorIs(t, err, ErrOrganizationNotFound)
	})
}

func TestTeamOverridePolicy_GetErrors(t *testing.T) {
	t.Run("the organization is gone after the permission check", func(t *testing.T) {
		svc, repo, _ := newTeamOverrides(t, models.OrganizationRoleOwner)
		repo.EXPECT().GetByID(mock.Anything, testAuthzOrgID).Return(nil, repositories.ErrOrganizationNotFound).Once()

		_, err := svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)

		assert.ErrorIs(t, err, ErrOrganizationNotFound)
	})

	t.Run("a failed read", func(t *testing.T) {
		svc, repo, _ := newTeamOverrides(t, models.OrganizationRoleOwner)
		boom := stderrors.New("boom")
		repo.EXPECT().GetByID(mock.Anything, testAuthzOrgID).Return(nil, boom).Once()

		_, err := svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)

		assert.ErrorIs(t, err, boom)
	})

	t.Run("a stored value that is not an object", func(t *testing.T) {
		svc, repo, _ := newTeamOverrides(t, models.OrganizationRoleOwner)
		repo.EXPECT().GetByID(mock.Anything, testAuthzOrgID).
			Return(&models.Organization{ID: testAuthzOrgID, AllowTeamOverrides: []byte(`[]`)}, nil).Once()

		_, err := svc.Get(context.Background(), testAuthzUserID, testAuthzOrgID)

		assert.Error(t, err)
	})
}

func TestTeamOverridePolicy_UpdateRecordsOneEventForTheChange(t *testing.T) {
	svc, repo, events := newTeamOverrides(t, models.OrganizationRoleAdmin)
	previous := teamOverrides(models.OrganizationSettingGroupSearch, models.OrganizationSettingGroupEmail)
	// The caller names two groups only; the rest is stored as off.
	requested := models.TeamOverridePolicy{
		models.OrganizationSettingGroupEmail: true, models.OrganizationSettingGroupAISummary: true,
	}
	want := teamOverrides(models.OrganizationSettingGroupEmail, models.OrganizationSettingGroupAISummary)
	repo.EXPECT().ReplaceTeamOverridePolicy(mock.Anything, testAuthzOrgID, want).Return(previous, nil).Once()

	got, err := svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID, requested)

	require.NoError(t, err)
	assert.Equal(t, want, got)

	event := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
	assert.Equal(t, testAuthzOrgID, event.OrganizationID)
	assert.Empty(t, event.TeamID)
	assert.Equal(t, models.AuditResourceTypeOrganizationSettings, event.ResourceType)
	assert.Equal(t, "Team override policy", event.ResourceName)
	require.NotNil(t, event.Actor)
	require.NotNil(t, event.Actor.UserID)
	assert.Equal(t, testAuthzUserID, *event.Actor.UserID)
	// Only what changed, old and new. changed_fields is sorted by name, as in
	// team.settings.updated: the published order has search before ai_summary.
	assert.Equal(t, map[string]any{
		"surface":        "team_overrides",
		"action":         "update",
		"changed_fields": []string{"ai_summary", "search"},
		"ai_summary":     map[string]any{"old": false, "new": true},
		"search":         map[string]any{"old": true, "new": false},
	}, event.Metadata)
}

func TestTeamOverridePolicy_UpdateThatChangesNothingRecordsNothing(t *testing.T) {
	svc, repo, events := newTeamOverrides(t, models.OrganizationRoleOwner)
	same := teamOverrides(models.OrganizationSettingGroupFreshness)
	repo.EXPECT().ReplaceTeamOverridePolicy(mock.Anything, testAuthzOrgID, same).Return(same, nil).Once()

	got, err := svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID, same)

	require.NoError(t, err)
	assert.Equal(t, same, got)
	assert.Empty(t, events.got)
}

func TestTeamOverridePolicy_UpdateErrors(t *testing.T) {
	t.Run("a member is denied and nothing is written", func(t *testing.T) {
		svc, _, events := newTeamOverrides(t, models.OrganizationRoleMember)

		_, err := svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID, teamOverrides())

		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.Empty(t, events.got)
	})

	t.Run("the organization is gone", func(t *testing.T) {
		svc, repo, events := newTeamOverrides(t, models.OrganizationRoleOwner)
		repo.EXPECT().ReplaceTeamOverridePolicy(mock.Anything, testAuthzOrgID, mock.Anything).
			Return(nil, repositories.ErrOrganizationNotFound).Once()

		_, err := svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID, teamOverrides())

		require.ErrorIs(t, err, ErrOrganizationNotFound)
		assert.Empty(t, events.got)
	})

	t.Run("turning a switched-off group back on is refused and records nothing", func(t *testing.T) {
		svc, repo, events := newTeamOverrides(t, models.OrganizationRoleOwner)
		repo.EXPECT().ReplaceTeamOverridePolicy(mock.Anything, testAuthzOrgID, mock.Anything).
			Return(nil, &repositories.TeamOverrideReenableError{
				Groups: []models.OrganizationSettingGroup{models.OrganizationSettingGroupSearch},
			}).Once()

		_, err := svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID,
			teamOverrides(models.OrganizationSettingGroupSearch))

		require.ErrorIs(t, err, ErrTeamOverrideReenableNotAllowed)
		var reenable *TeamOverrideReenableError
		require.ErrorAs(t, err, &reenable)
		assert.Equal(t, []models.OrganizationSettingGroup{models.OrganizationSettingGroupSearch}, reenable.Groups)
		assert.Empty(t, events.got)
	})

	t.Run("a failed write", func(t *testing.T) {
		svc, repo, events := newTeamOverrides(t, models.OrganizationRoleOwner)
		boom := stderrors.New("boom")
		repo.EXPECT().ReplaceTeamOverridePolicy(mock.Anything, testAuthzOrgID, mock.Anything).Return(nil, boom).Once()

		_, err := svc.Update(context.Background(), testAuthzUserID, testAuthzOrgID, teamOverrides())

		require.ErrorIs(t, err, boom)
		assert.Empty(t, events.got)
	})
}

func TestTeamOverridePolicy_AuthorizeTeamWrite(t *testing.T) {
	scope := &models.OrganizationTeamOverridePolicy{
		OrganizationID: testAuthzOrgID, Policy: teamOverrides(models.OrganizationSettingGroupSearch),
	}

	t.Run("refused even when the group is still on in the policy", func(t *testing.T) {
		svc, repo, _ := newTeamOverrides(t, "")
		repo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, testOverrideTeamID).Return(scope, nil).Once()

		err := svc.AuthorizeTeamWrite(context.Background(), testOverrideTeamID, models.OrganizationSettingGroupSearch)

		require.ErrorIs(t, err, ErrTeamOverrideNotAllowed)
		var refused *TeamOverrideRefusedError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, models.OrganizationSettingGroupSearch, refused.Group)
		assert.Equal(t, testAuthzOrgID, refused.OrganizationID)
	})

	t.Run("refused when the group is off, naming the group and the organization", func(t *testing.T) {
		svc, repo, _ := newTeamOverrides(t, "")
		repo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, testOverrideTeamID).Return(scope, nil).Once()

		err := svc.AuthorizeTeamWrite(
			context.Background(), testOverrideTeamID, models.OrganizationSettingGroupModelProviders)

		require.ErrorIs(t, err, ErrTeamOverrideNotAllowed)
		var refused *TeamOverrideRefusedError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, models.OrganizationSettingGroupModelProviders, refused.Group)
		assert.Equal(t, testAuthzOrgID, refused.OrganizationID)
		assert.Equal(t,
			`team-level "model_providers" settings are locked; manage them in organization org-789 settings`,
			err.Error())
	})

	t.Run("refused for private workspaces and legacy statuses/artifact types", func(t *testing.T) {
		privateScope := &models.OrganizationTeamOverridePolicy{
			OrganizationID: testAuthzOrgID, PrivateWorkspace: true,
			Policy: teamOverrides(models.AllOrganizationSettingGroups()...),
		}
		for _, group := range []models.OrganizationSettingGroup{
			models.OrganizationSettingGroupStatuses,
			models.OrganizationSettingGroupArtifactTypes,
			"embedding",
		} {
			svc, repo, _ := newTeamOverrides(t, "")
			repo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, testOverrideTeamID).Return(privateScope, nil).Once()

			err := svc.AuthorizeTeamWrite(context.Background(), testOverrideTeamID, group)

			require.ErrorIs(t, err, ErrTeamOverrideNotAllowed)
			var refused *TeamOverrideRefusedError
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, group, refused.Group)
			assert.Equal(t, testAuthzOrgID, refused.OrganizationID)
		}
	})

	t.Run("a policy that cannot be read is an error, not a yes", func(t *testing.T) {
		svc, repo, _ := newTeamOverrides(t, "")
		boom := stderrors.New("boom")
		repo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, testOverrideTeamID).Return(nil, boom).Once()

		err := svc.AuthorizeTeamWrite(context.Background(), testOverrideTeamID, models.OrganizationSettingGroupSearch)

		require.ErrorIs(t, err, boom)
		assert.NotErrorIs(t, err, ErrTeamOverrideNotAllowed)
	})

	t.Run("an unknown team", func(t *testing.T) {
		svc, repo, _ := newTeamOverrides(t, "")
		repo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, testOverrideTeamID).
			Return(nil, repositories.ErrTeamNotFound).Once()

		err := svc.AuthorizeTeamWrite(context.Background(), testOverrideTeamID, models.OrganizationSettingGroupSearch)

		assert.ErrorIs(t, err, repositories.ErrTeamNotFound)
	})
}

func TestTeamOverridePolicy_ForTeam(t *testing.T) {
	svc, repo, _ := newTeamOverrides(t, "")
	scope := &models.OrganizationTeamOverridePolicy{OrganizationID: testAuthzOrgID, Policy: teamOverrides()}
	repo.EXPECT().GetTeamOverridePolicyForTeam(mock.Anything, testOverrideTeamID).Return(scope, nil).Once()

	got, err := svc.ForTeam(context.Background(), testOverrideTeamID)

	require.NoError(t, err)
	assert.Same(t, scope, got)
}
