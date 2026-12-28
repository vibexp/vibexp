package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func organizationAuthorizer(t *testing.T, role models.OrganizationRole) OrganizationAuthorizationServiceInterface {
	t.Helper()
	orgs := mocks.NewMockOrganizationRepository(t)
	orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
		Return(&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}, nil).Maybe()
	return NewOrganizationAuthorizationService(orgs, &auditEvents{})
}

func newOrganizationSearch(
	t *testing.T, role models.OrganizationRole,
) (*OrganizationSearchSettingsService, *mocks.MockOrganizationSearchSettingsRepository, *auditEvents) {
	t.Helper()
	repo, events := mocks.NewMockOrganizationSearchSettingsRepository(t), &auditEvents{}
	return NewOrganizationSearchSettingsService(
		repo, mocks.NewMockTeamSearchSettingsRepository(t), mocks.NewMockTeamRepository(t),
		instanceSearchDefaults{}, organizationAuthorizer(t, role), events,
	), repo, events
}

func newOrganizationAISummary(t *testing.T, role models.OrganizationRole) (
	*OrganizationAISummarySettingsService, *mocks.MockOrganizationAISummarySettingsRepository,
	*mocks.MockModelProviderRepository, *auditEvents,
) {
	t.Helper()
	repo, providers := mocks.NewMockOrganizationAISummarySettingsRepository(t), mocks.NewMockModelProviderRepository(t)
	events := &auditEvents{}
	return NewOrganizationAISummarySettingsService(
		repo, mocks.NewMockTeamAISummarySettingsRepository(t), mocks.NewMockTeamRepository(t),
		providers, instanceAISummaryDefaults{}, organizationAuthorizer(t, role), events,
	), repo, providers, events
}

func organizationSummaryProfile(providerID *string) models.TeamAISummarySettingsValues {
	return models.TeamAISummarySettingsValues{
		Enabled: true, ModelProviderID: providerID, TopN: 4, Style: models.AISummaryStyleConcise, MaxOutputTokens: 321,
	}
}

// The strict mocks fail the test when a member reaches the store.
func TestOrganizationProfiles_NeedSettingsUpdate(t *testing.T) {
	ctx := context.Background()
	search, _, searchEvents := newOrganizationSearch(t, models.OrganizationRoleMember)
	summary, _, _, summaryEvents := newOrganizationAISummary(t, models.OrganizationRoleMember)
	_, err := search.Get(ctx, testAuthzUserID, testAuthzOrgID)
	require.ErrorIs(t, err, ErrPermissionDenied)
	_, err = search.Update(ctx, testAuthzUserID, testAuthzOrgID, searchAuditProfile())
	require.ErrorIs(t, err, ErrPermissionDenied)
	require.ErrorIs(t, search.Reset(ctx, testAuthzUserID, testAuthzOrgID), ErrPermissionDenied)
	_, err = summary.Get(ctx, testAuthzUserID, testAuthzOrgID)
	require.ErrorIs(t, err, ErrPermissionDenied)
	_, err = summary.Update(ctx, testAuthzUserID, testAuthzOrgID, organizationSummaryProfile(nil))
	require.ErrorIs(t, err, ErrPermissionDenied)
	require.ErrorIs(t, summary.Reset(ctx, testAuthzUserID, testAuthzOrgID), ErrPermissionDenied)
	assert.Empty(t, searchEvents.got)
	assert.Empty(t, summaryEvents.got)
}

func TestOrganizationSearchSettings_Lifecycle(t *testing.T) {
	ctx := context.Background()
	svc, repo, events := newOrganizationSearch(t, models.OrganizationRoleAdmin)
	var stored *models.OrganizationSearchSettings
	repo.EXPECT().Get(mock.Anything, testAuthzOrgID).RunAndReturn(
		func(context.Context, string) (*models.OrganizationSearchSettings, error) { return stored, nil })
	repo.EXPECT().Upsert(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, s *models.OrganizationSearchSettings) error { stored = s; return nil })

	view, err := svc.Get(ctx, testAuthzUserID, testAuthzOrgID)
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceInstance, view.Source)
	assert.Equal(t, view.InstanceDefaults, view.Values)
	require.NoError(t, svc.Reset(ctx, testAuthzUserID, testAuthzOrgID), "nothing to remove")
	assert.Empty(t, events.got)

	view, err = svc.Update(ctx, testAuthzUserID, testAuthzOrgID, searchAuditProfile())
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceOrganization, view.Source)
	assert.Equal(t, searchAuditProfile(), stored.Values)
	assert.Equal(t, testAuthzOrgID, stored.OrganizationID)
	event := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
	assert.Equal(t, testAuthzOrgID, event.OrganizationID)
	assert.Empty(t, event.TeamID)
	assert.Equal(t, teamSettingsSurfaceSearch, event.Metadata["surface"])
	assert.Equal(t, teamSettingsActionUpdate, event.Metadata["action"])
	assert.Equal(t, "instance_default", event.Metadata["before_source"])

	events.got = nil
	repo.EXPECT().Delete(mock.Anything, testAuthzOrgID).Return(nil).Once()
	require.NoError(t, svc.Reset(ctx, testAuthzUserID, testAuthzOrgID))
	event = events.only(t)
	assert.Equal(t, teamSettingsActionReset, event.Metadata["action"])
	assert.Equal(t, "instance_default", event.Metadata["after_source"])
	assert.NotContains(t, event.Metadata, "before_source")
}

func TestOrganizationSearchSettings_RejectsAndFails(t *testing.T) {
	ctx := context.Background()
	svc, repo, events := newOrganizationSearch(t, models.OrganizationRoleOwner)
	_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, models.TeamSearchSettingsValues{RankHalfLifeDays: 1})
	require.ErrorIs(t, err, ErrInvalidSearchSettings)

	down := errors.New("database is down")
	repo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, down).Times(3)
	_, err = svc.Get(ctx, testAuthzUserID, testAuthzOrgID)
	require.ErrorIs(t, err, down)
	_, err = svc.Update(ctx, testAuthzUserID, testAuthzOrgID, searchAuditProfile())
	require.ErrorIs(t, err, down)
	require.ErrorIs(t, svc.Reset(ctx, testAuthzUserID, testAuthzOrgID), down)

	repo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(organizationSearchRow(), nil)
	repo.EXPECT().Upsert(mock.Anything, mock.Anything).Return(down)
	repo.EXPECT().Delete(mock.Anything, testAuthzOrgID).Return(down)
	_, err = svc.Update(ctx, testAuthzUserID, testAuthzOrgID, searchAuditProfile())
	require.ErrorIs(t, err, down)
	require.ErrorIs(t, svc.Reset(ctx, testAuthzUserID, testAuthzOrgID), down)
	assert.Empty(t, events.got)

	unreadable := NewOrganizationSearchSettingsService(
		repo, mocks.NewMockTeamSearchSettingsRepository(t), mocks.NewMockTeamRepository(t),
		unreadableInstanceSearch{}, organizationAuthorizer(t, models.OrganizationRoleOwner), events,
	)
	_, err = unreadable.Get(ctx, testAuthzUserID, testAuthzOrgID)
	require.Error(t, err, "guessed instance defaults are not reported")
}

func TestOrganizationAISummarySettings_ProviderMustBeTheOrganizations(t *testing.T) {
	ctx := context.Background()
	providerID := "33333333-4444-4555-8666-777777777777"
	svc, repo, providers, events := newOrganizationAISummary(t, models.OrganizationRoleAdmin)

	providers.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, providerID).
		Return(nil, repositories.ErrModelProviderNotFound).Once()
	_, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, organizationSummaryProfile(&providerID))
	require.ErrorIs(t, err, ErrInvalidAISummarySettings)

	down := errors.New("database is down")
	providers.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, providerID).Return(nil, down).Once()
	_, err = svc.Update(ctx, testAuthzUserID, testAuthzOrgID, organizationSummaryProfile(&providerID))
	require.ErrorIs(t, err, down)
	assert.NotErrorIs(t, err, ErrInvalidAISummarySettings)
	_, err = svc.Update(ctx, testAuthzUserID, testAuthzOrgID, models.TeamAISummarySettingsValues{TopN: 99})
	require.ErrorIs(t, err, ErrInvalidAISummarySettings)
	assert.Empty(t, events.got)

	providers.EXPECT().GetByIDForOrganization(mock.Anything, testAuthzOrgID, providerID).
		Return(&models.ModelProvider{ID: providerID}, nil).Once()
	repo.EXPECT().Get(mock.Anything, testAuthzOrgID).Return(nil, nil)
	repo.EXPECT().Upsert(mock.Anything, &models.OrganizationAISummarySettings{
		OrganizationID: testAuthzOrgID, Values: organizationSummaryProfile(&providerID),
	}).Return(nil).Once()
	view, err := svc.Update(ctx, testAuthzUserID, testAuthzOrgID, organizationSummaryProfile(&providerID))
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceOrganization, view.Source)
	assert.Equal(t, teamSettingsSurfaceAISummary, events.only(t).Metadata["surface"])

	view, err = svc.Get(ctx, testAuthzUserID, testAuthzOrgID)
	require.NoError(t, err)
	assert.Equal(t, models.SettingSourceInstance, view.Source)
	require.NoError(t, svc.Reset(ctx, testAuthzUserID, testAuthzOrgID))
}
