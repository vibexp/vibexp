package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestOrganizationTeamSharingService_Get(t *testing.T) {
	ctx := context.Background()
	const teamID = "team-1"

	for _, role := range []models.OrganizationRole{models.OrganizationRoleOwner, models.OrganizationRoleAdmin} {
		t.Run("allowed for "+string(role), func(t *testing.T) {
			shares := repomocks.NewMockTeamShareRepository(t)
			want := &models.TeamSharing{
				TeamID:        teamID,
				Mode:          models.TeamSharingModeSelected,
				TargetTeamIDs: models.JSONArray[string]{"team-2"},
			}
			shares.EXPECT().GetForTeam(mock.Anything, testAuthzOrgID, teamID).Return(want, nil).Once()

			svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, role), &auditEvents{})
			got, err := svc.Get(ctx, testAuthzUserID, testAuthzOrgID, teamID)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}

	t.Run("denied for regular organization member", func(t *testing.T) {
		shares := repomocks.NewMockTeamShareRepository(t)
		svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, models.OrganizationRoleMember), &auditEvents{})
		_, err := svc.Get(ctx, testAuthzUserID, testAuthzOrgID, teamID)
		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.NotErrorIs(t, err, ErrOrganizationNotFound)
	})

	t.Run("denied for non-member and bound credential", func(t *testing.T) {
		orgs := repomocks.NewMockOrganizationRepository(t)
		orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(nil, repositories.ErrOrganizationMemberNotFound).Once()
		svc := NewOrganizationTeamSharingService(
			repomocks.NewMockTeamShareRepository(t),
			NewOrganizationAuthorizationService(orgs, &auditEvents{}),
			&auditEvents{},
		)
		_, err := svc.Get(ctx, testAuthzUserID, testAuthzOrgID, teamID)
		require.ErrorIs(t, err, ErrOrganizationNotFound)

		boundCtx := contextkeys.WithCredentialOrganization(ctx, "other-org")
		_, err = svc.Get(boundCtx, testAuthzUserID, testAuthzOrgID, teamID)
		require.ErrorIs(t, err, ErrOrganizationNotFound)
	})

	t.Run("denied for suspended organization", func(t *testing.T) {
		orgs := repomocks.NewMockOrganizationRepository(t)
		orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(&models.OrganizationMember{
				OrganizationID:     testAuthzOrgID,
				UserID:             testAuthzUserID,
				Role:               models.OrganizationRoleOwner,
				OrganizationStatus: models.OrganizationStatusSuspended,
			}, nil).Once()
		svc := NewOrganizationTeamSharingService(
			repomocks.NewMockTeamShareRepository(t),
			NewOrganizationAuthorizationService(orgs, &auditEvents{}),
			&auditEvents{},
		)
		_, err := svc.Get(ctx, testAuthzUserID, testAuthzOrgID, teamID)
		require.ErrorIs(t, err, ErrOrganizationNotFound)
	})

	t.Run("team not found passes through", func(t *testing.T) {
		shares := repomocks.NewMockTeamShareRepository(t)
		shares.EXPECT().GetForTeam(mock.Anything, testAuthzOrgID, teamID).Return(nil, repositories.ErrTeamNotFound).Once()

		svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, models.OrganizationRoleAdmin), &auditEvents{})
		_, err := svc.Get(ctx, testAuthzUserID, testAuthzOrgID, teamID)
		require.ErrorIs(t, err, repositories.ErrTeamNotFound)
	})
}

func TestOrganizationTeamSharingService_Update_Authorization(t *testing.T) {
	ctx := context.Background()
	const teamID = "team-1"

	t.Run("denied for regular organization member", func(t *testing.T) {
		events := &auditEvents{}
		svc := NewOrganizationTeamSharingService(
			repomocks.NewMockTeamShareRepository(t),
			organizationAuthorizer(t, models.OrganizationRoleMember),
			events,
		)
		_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeAll, nil)
		require.ErrorIs(t, err, ErrPermissionDenied)
		assert.NotErrorIs(t, err, ErrOrganizationNotFound)
		assert.Empty(t, events.got)
	})

	t.Run("denied for non-member and bound credential", func(t *testing.T) {
		orgs := repomocks.NewMockOrganizationRepository(t)
		orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(nil, repositories.ErrOrganizationMemberNotFound).Once()
		events := &auditEvents{}
		svc := NewOrganizationTeamSharingService(
			repomocks.NewMockTeamShareRepository(t),
			NewOrganizationAuthorizationService(orgs, &auditEvents{}),
			events,
		)
		_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeAll, nil)
		require.ErrorIs(t, err, ErrOrganizationNotFound)

		boundCtx := contextkeys.WithCredentialOrganization(ctx, "other-org")
		_, err = svc.Update(boundCtx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeAll, nil)
		require.ErrorIs(t, err, ErrOrganizationNotFound)
		assert.Empty(t, events.got)
	})

	t.Run("denied for suspended organization", func(t *testing.T) {
		orgs := repomocks.NewMockOrganizationRepository(t)
		orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(&models.OrganizationMember{
				OrganizationID:     testAuthzOrgID,
				UserID:             testAuthzUserID,
				Role:               models.OrganizationRoleOwner,
				OrganizationStatus: models.OrganizationStatusSuspended,
			}, nil).Once()
		events := &auditEvents{}
		svc := NewOrganizationTeamSharingService(
			repomocks.NewMockTeamShareRepository(t),
			NewOrganizationAuthorizationService(orgs, &auditEvents{}),
			events,
		)
		_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeAll, nil)
		require.ErrorIs(t, err, ErrOrganizationNotFound)
		assert.Empty(t, events.got)
	})
}

func TestOrganizationTeamSharingService_Update_Validation(t *testing.T) {
	ctx := context.Background()
	const teamID = "team-1"

	tests := []struct {
		name    string
		mode    models.TeamSharingMode
		targets []string
		wantErr error
	}{
		{"invalid mode", models.TeamSharingMode("everyone"), nil, ErrTeamSharingInvalidMode},
		{"off with targets", models.TeamSharingModeOff, []string{"team-2"}, ErrTeamSharingTargetsNotAllowed},
		{"all with targets", models.TeamSharingModeAll, []string{"team-2"}, ErrTeamSharingTargetsNotAllowed},
		{"selected without targets", models.TeamSharingModeSelected, nil, ErrTeamSharingTargetsRequired},
		{"selected with empty targets", models.TeamSharingModeSelected, []string{}, ErrTeamSharingTargetsRequired},
		{"selected targeting self", models.TeamSharingModeSelected, []string{teamID}, ErrTeamSharingSelfTarget},
		{"selected with duplicate targets", models.TeamSharingModeSelected, []string{"team-2", "team-2"}, ErrTeamSharingDuplicateTargets},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			shares := repomocks.NewMockTeamShareRepository(t)
			events := &auditEvents{}

			svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, models.OrganizationRoleAdmin), events)
			_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, tc.mode, tc.targets)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Empty(t, events.got)
		})
	}
}

func TestOrganizationTeamSharingService_Update_RepoErrorsAndAudit(t *testing.T) {
	ctx := context.Background()
	const teamID = "team-1"

	t.Run("writes one audit event when sharing changes", func(t *testing.T) {
		shares := repomocks.NewMockTeamShareRepository(t)
		events := &auditEvents{}
		shares.EXPECT().Replace(mock.Anything, testAuthzOrgID, teamID, testAuthzUserID, models.TeamSharingModeSelected, []string{"team-2"}).
			Return(&models.TeamSharingChange{
				SourceTeamName: "Platform",
				Previous:       models.TeamSharing{TeamID: teamID, Mode: models.TeamSharingModeOff, TargetTeamIDs: models.JSONArray[string]{}},
				Current:        models.TeamSharing{TeamID: teamID, Mode: models.TeamSharingModeSelected, TargetTeamIDs: models.JSONArray[string]{"team-2"}},
				Changed:        true,
			}, nil).Once()

		svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, models.OrganizationRoleOwner), events)
		got, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeSelected, []string{"team-2"})
		require.NoError(t, err)
		assert.Equal(t, models.TeamSharingModeSelected, got.Mode)
		assert.Equal(t, models.JSONArray[string]{"team-2"}, got.TargetTeamIDs)

		require.Len(t, events.got, 1)
		ev := events.got[0]
		assert.Equal(t, models.AuditOpOrganizationTeamSharingUpdated, ev.Operation)
		assert.Equal(t, testAuthzOrgID, ev.OrganizationID)
		assert.Equal(t, teamID, ev.TeamID)
		assert.Equal(t, "Platform", ev.TeamName)
		assert.Equal(t, models.AuditResourceTypeTeam, ev.ResourceType)
		assert.Equal(t, teamID, ev.ResourceID)
		assert.Equal(t, "Platform", ev.ResourceName)
		require.NotNil(t, ev.Actor)
		require.NotNil(t, ev.Actor.UserID)
		assert.Equal(t, testAuthzUserID, *ev.Actor.UserID)
		assert.Equal(t, map[string]any{
			auditMetaSharingMode:            "selected",
			auditMetaSharingTargets:         []string{"team-2"},
			auditMetaSharingPreviousMode:    "off",
			auditMetaSharingPreviousTargets: []string{},
		}, ev.Metadata)
	})

	t.Run("skips audit event when sharing is unchanged", func(t *testing.T) {
		shares := repomocks.NewMockTeamShareRepository(t)
		events := &auditEvents{}
		shares.EXPECT().Replace(mock.Anything, testAuthzOrgID, teamID, testAuthzUserID, models.TeamSharingModeAll, []string(nil)).
			Return(&models.TeamSharingChange{
				SourceTeamName: "Platform",
				Previous:       models.TeamSharing{TeamID: teamID, Mode: models.TeamSharingModeAll, TargetTeamIDs: models.JSONArray[string]{}},
				Current:        models.TeamSharing{TeamID: teamID, Mode: models.TeamSharingModeAll, TargetTeamIDs: models.JSONArray[string]{}},
				Changed:        false,
			}, nil).Once()

		svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, models.OrganizationRoleAdmin), events)
		got, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeAll, nil)
		require.NoError(t, err)
		assert.Equal(t, models.TeamSharingModeAll, got.Mode)
		assert.Empty(t, events.got)
	})

	repoMappings := []struct {
		name    string
		repoErr error
		wantErr error
	}{
		{"org not found", repositories.ErrOrganizationNotFound, ErrOrganizationNotFound},
		{"team not found", repositories.ErrTeamNotFound, repositories.ErrTeamNotFound},
		{"personal source", repositories.ErrTeamSharePersonalSource, ErrTeamSharingPersonalSource},
		{"personal target", repositories.ErrTeamSharePersonalTarget, ErrTeamSharingPersonalTarget},
		{"self target", repositories.ErrTeamShareSelfTarget, ErrTeamSharingSelfTarget},
		{"targets required", repositories.ErrTeamShareTargetsRequired, ErrTeamSharingTargetsRequired},
		{"target not found", repositories.ErrTeamShareTargetNotFound, ErrTeamSharingTargetNotFound},
		{"legacy embedding provider", repositories.ErrTeamShareLegacyEmbeddingProvider, ErrTeamSharingLegacyEmbeddingProv},
	}

	for _, tc := range repoMappings {
		t.Run("maps "+tc.name, func(t *testing.T) {
			shares := repomocks.NewMockTeamShareRepository(t)
			events := &auditEvents{}
			shares.EXPECT().Replace(mock.Anything, testAuthzOrgID, teamID, testAuthzUserID, models.TeamSharingModeAll, []string(nil)).
				Return(nil, tc.repoErr).Once()

			svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, models.OrganizationRoleAdmin), events)
			_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeAll, nil)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Empty(t, events.got)
		})
	}

	t.Run("wraps unexpected repo error", func(t *testing.T) {
		shares := repomocks.NewMockTeamShareRepository(t)
		boom := errors.New("connection reset")
		shares.EXPECT().Replace(mock.Anything, testAuthzOrgID, teamID, testAuthzUserID, models.TeamSharingModeOff, []string(nil)).
			Return(nil, boom).Once()

		svc := NewOrganizationTeamSharingService(shares, organizationAuthorizer(t, models.OrganizationRoleAdmin), &auditEvents{})
		_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, teamID, models.TeamSharingModeOff, nil)
		require.ErrorIs(t, err, boom)
	})
}
