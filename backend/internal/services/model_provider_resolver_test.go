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

// testProviderOrgID is the organization every test team belongs to.
const testProviderOrgID = "99999999-aaaa-4bbb-8ccc-dddddddddddd"

// stubOverrides is a TeamOverrideChecker that allows every setting group or none.
type stubOverrides bool

func (o stubOverrides) ForTeam(context.Context, string) (*models.OrganizationTeamOverridePolicy, error) {
	policy := models.TeamOverridePolicy{}
	for _, group := range models.AllOrganizationSettingGroups() {
		policy[group] = bool(o)
	}
	return &models.OrganizationTeamOverridePolicy{OrganizationID: testProviderOrgID, Policy: policy}, nil
}

func (o stubOverrides) AuthorizeTeamWrite(
	_ context.Context, _ string, group models.OrganizationSettingGroup,
) error {
	if !o {
		return &TeamOverrideRefusedError{Group: group, OrganizationID: testProviderOrgID}
	}
	return nil
}

// unreadableOverrides is a policy that cannot be read.
type unreadableOverrides struct{}

func (unreadableOverrides) ForTeam(context.Context, string) (*models.OrganizationTeamOverridePolicy, error) {
	return nil, errors.New("policy unavailable")
}

func (unreadableOverrides) AuthorizeTeamWrite(context.Context, string, models.OrganizationSettingGroup) error {
	return errors.New("policy unavailable")
}

func teamOwnedProvider(id string) *models.ModelProvider {
	teamID := testProviderTeamID
	return &models.ModelProvider{ID: id, TeamID: &teamID, Configuration: "{}"}
}

func organizationOwnedProvider(id string) *models.ModelProvider {
	orgID := testProviderOrgID
	return &models.ModelProvider{ID: id, OrganizationID: &orgID, Configuration: "{}"}
}

func TestModelProviderResolver_Default(t *testing.T) {
	tests := []struct {
		name       string
		overrides  stubOverrides
		team, org  *models.ModelProvider
		want       string
		asksTeam   bool
		asksOrg    bool
		noProvider bool
	}{
		{name: "the team's own wins when allowed", overrides: true, team: teamOwnedProvider("own"), want: "own", asksTeam: true},
		{
			name: "a team without one inherits", overrides: true, org: organizationOwnedProvider("org"),
			want: "org", asksTeam: true, asksOrg: true,
		},
		{
			name: "overrides off ignores the team's", overrides: false, team: teamOwnedProvider("own"),
			org: organizationOwnedProvider("org"), want: "org", asksOrg: true,
		},
		{name: "neither has one", overrides: true, asksTeam: true, asksOrg: true, noProvider: true},
		{
			name: "overrides off and the organization has none", overrides: false, team: teamOwnedProvider("own"),
			asksOrg: true, noProvider: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockModelProviderRepository(t)
			result := func(row *models.ModelProvider) (*models.ModelProvider, error) {
				if row == nil {
					return nil, repositories.ErrDefaultModelProviderNotFound
				}
				return row, nil
			}
			if tt.asksTeam {
				repo.EXPECT().GetDefault(mock.Anything, testProviderTeamID).Return(result(tt.team)).Once()
			}
			if tt.asksOrg {
				repo.EXPECT().GetDefaultForOrganization(mock.Anything, testProviderOrgID).Return(result(tt.org)).Once()
			}

			got, err := NewModelProviderResolver(repo, tt.overrides).Resolve(context.Background(), testProviderTeamID, "")

			if tt.noProvider {
				require.ErrorIs(t, err, ErrNoModelProvider)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.ID)
		})
	}
}

func TestModelProviderResolver_NamedProvider(t *testing.T) {
	ctx := context.Background()

	t.Run("the organization's is usable whatever the policy", func(t *testing.T) {
		for _, overrides := range []stubOverrides{true, false} {
			repo := mocks.NewMockModelProviderRepository(t)
			repo.EXPECT().GetByID(mock.Anything, testProviderTeamID, "p").Return(nil, repositories.ErrModelProviderNotFound)
			repo.EXPECT().GetByIDForOrganization(mock.Anything, testProviderOrgID, "p").
				Return(organizationOwnedProvider("p"), nil)
			got, err := NewModelProviderResolver(repo, overrides).Resolve(ctx, testProviderTeamID, "p")
			require.NoError(t, err)
			assert.Equal(t, "p", got.ID)
		}
	})
	t.Run("the team's own is ignored with overrides off", func(t *testing.T) {
		repo := mocks.NewMockModelProviderRepository(t)
		repo.EXPECT().GetByID(mock.Anything, testProviderTeamID, "p").Return(teamOwnedProvider("p"), nil)
		repo.EXPECT().GetDefaultForOrganization(mock.Anything, testProviderOrgID).
			Return(organizationOwnedProvider("org"), nil)
		got, err := NewModelProviderResolver(repo, stubOverrides(false)).Resolve(ctx, testProviderTeamID, "p")
		require.NoError(t, err)
		assert.Equal(t, "org", got.ID)
	})
	// The mock fails the test on any other call, so this also proves that a
	// foreign id never falls back to a default provider.
	t.Run("any other owner's is refused without a fallback", func(t *testing.T) {
		repo := mocks.NewMockModelProviderRepository(t)
		repo.EXPECT().GetByID(mock.Anything, testProviderTeamID, "p").Return(nil, repositories.ErrModelProviderNotFound)
		repo.EXPECT().GetByIDForOrganization(mock.Anything, testProviderOrgID, "p").
			Return(nil, repositories.ErrModelProviderNotFound)
		_, err := NewModelProviderResolver(repo, stubOverrides(true)).Resolve(ctx, testProviderTeamID, "p")
		require.ErrorIs(t, err, ErrNoModelProvider)
	})
}

func TestModelProviderResolver_FailedReadsAreErrorsNotFallbacks(t *testing.T) {
	ctx := context.Background()
	down := errors.New("database is down")

	unreadable := NewModelProviderResolver(mocks.NewMockModelProviderRepository(t), unreadableOverrides{})
	_, err := unreadable.Resolve(ctx, testProviderTeamID, "")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoModelProvider)
	_, err = unreadable.Available(ctx, testProviderTeamID)
	require.Error(t, err)
	_, err = NewModelProviderResolver(mocks.NewMockModelProviderRepository(t), nil).Resolve(ctx, testProviderTeamID, "")
	require.Error(t, err, "a missing policy is not a yes")

	repo := mocks.NewMockModelProviderRepository(t)
	repo.EXPECT().GetDefault(mock.Anything, testProviderTeamID).Return(nil, down)
	_, err = NewModelProviderResolver(repo, stubOverrides(true)).Resolve(ctx, testProviderTeamID, "")
	require.ErrorIs(t, err, down)

	repo = mocks.NewMockModelProviderRepository(t)
	repo.EXPECT().GetByID(mock.Anything, testProviderTeamID, "p").Return(nil, down)
	_, err = NewModelProviderResolver(repo, stubOverrides(true)).Resolve(ctx, testProviderTeamID, "p")
	require.ErrorIs(t, err, down)

	repo = mocks.NewMockModelProviderRepository(t)
	repo.EXPECT().GetDefaultForOrganization(mock.Anything, testProviderOrgID).Return(nil, down)
	_, err = NewModelProviderResolver(repo, stubOverrides(false)).Resolve(ctx, testProviderTeamID, "")
	require.ErrorIs(t, err, down)
	assert.NotErrorIs(t, err, ErrNoModelProvider)
}

func TestModelProviderResolver_Available(t *testing.T) {
	tests := []struct {
		name      string
		overrides stubOverrides
		own, org  int
		want      bool
	}{
		{"own", true, 1, 0, true},
		{"inherited", true, 0, 1, true},
		{"none", true, 0, 0, false},
		{"own but not allowed", false, 1, 0, false},
		{"inherited, own not allowed", false, 1, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockModelProviderRepository(t)
			repo.EXPECT().Count(mock.Anything, testProviderTeamID).Return(tt.own, nil).Maybe()
			repo.EXPECT().CountForOrganization(mock.Anything, testProviderOrgID).Return(tt.org, nil).Maybe()
			got, err := NewModelProviderResolver(repo, tt.overrides).Available(context.Background(), testProviderTeamID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func newTeamProviderService(
	t *testing.T, overrides TeamOverrideChecker,
) (*ModelProviderService, *mocks.MockModelProviderRepository, *auditEvents) {
	t.Helper()
	enc, err := NewEncryptionService(testEncryptionKey)
	require.NoError(t, err)
	repo, events := mocks.NewMockModelProviderRepository(t), &auditEvents{}
	return NewModelProviderService(repo, enc, localDevProviderConfig(), permissiveProviderAuthz{}, overrides,
		&recordingAuditService{}, WithModelProviderAuditRecorder(events)), repo, events
}

// With overrides off a team cannot give itself a provider. The mocks fail the
// test on any store access.
func TestModelProviderService_OverridesOffRefusesTeamWrites(t *testing.T) {
	ctx := context.Background()
	for name, write := range map[string]func(*ModelProviderService) error{
		"create": func(s *ModelProviderService) error {
			_, err := s.CreateModelProvider(ctx, testProviderTeamID, testProviderUserID,
				models.CreateModelProviderRequest{Name: "n", ProviderType: ProviderTypeOpenAICompatible, Model: "m"})
			return err
		},
		"update": func(s *ModelProviderService) error {
			_, err := s.UpdateModelProvider(ctx, testProviderTeamID, testProviderUserID, "p",
				models.UpdateModelProviderRequest{})
			return err
		},
		"copy": func(s *ModelProviderService) error {
			_, err := s.CopyFromTeam(ctx, copyProviderParams())
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _, events := newTeamProviderService(t, stubOverrides(false))
			var refused *TeamOverrideRefusedError
			require.ErrorAs(t, write(svc), &refused)
			assert.Equal(t, models.OrganizationSettingGroupModelProviders, refused.Group)
			assert.Empty(t, events.got)

			svc, _, _ = newTeamProviderService(t, unreadableOverrides{})
			require.Error(t, write(svc), "an unreadable policy is not a yes")
			svc, _, _ = newTeamProviderService(t, nil)
			require.Error(t, write(svc), "nor is a missing one")
		})
	}
}

// A team can always remove a key it stored: with overrides off even its last
// provider, and with overrides on the last one once it can inherit.
func TestModelProviderService_DeleteOfTheLastProvider(t *testing.T) {
	for name, tt := range map[string]struct {
		overrides stubOverrides
		orgErr    error
		blocked   bool
	}{
		"overrides off":                       {overrides: false},
		"overrides on, inherits one":          {overrides: true},
		"overrides on, no default to inherit": {overrides: true, orgErr: repositories.ErrDefaultModelProviderNotFound, blocked: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, repo, events := newTeamProviderService(t, tt.overrides)
			repo.EXPECT().GetByID(mock.Anything, testProviderTeamID, "p").Return(teamOwnedProvider("p"), nil)
			repo.EXPECT().Count(mock.Anything, testProviderTeamID).Return(1, nil).Maybe()
			repo.EXPECT().GetDefaultForOrganization(mock.Anything, testProviderOrgID).
				Return(organizationOwnedProvider("org"), tt.orgErr).Maybe()
			if !tt.blocked {
				repo.EXPECT().Delete(mock.Anything, testProviderTeamID, "p").Return(nil).Once()
			}
			err := svc.DeleteModelProvider(context.Background(), testProviderTeamID, testProviderUserID, "p")
			if tt.blocked {
				require.ErrorIs(t, err, ErrLastModelProviderDelete)
				assert.Empty(t, events.got)
				return
			}
			require.NoError(t, err)
			events.only(t)
		})
	}
}

func TestModelProviderService_TeamReadsShowInheritedProvidersWithoutDetails(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newTeamProviderService(t, stubOverrides(true))
	key, internalURL := "ciphertext", "https://llm.internal.example.com/v1"
	own, inherited := teamOwnedProvider("own"), organizationOwnedProvider("org")
	for _, p := range []*models.ModelProvider{own, inherited} {
		p.APIKeyEncrypted, p.BaseURL, p.Configuration = &key, &internalURL, `{"header":"secret"}`
	}
	repo.EXPECT().List(mock.Anything, testProviderTeamID, mock.Anything).
		Return([]models.ModelProvider{*own}, 1, nil)
	repo.EXPECT().ListForOrganization(mock.Anything, testProviderOrgID).
		Return([]models.ModelProvider{*inherited}, nil)

	list, err := svc.ListForTeam(ctx, testProviderTeamID)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.False(t, list[0].Inherited)
	assert.Equal(t, &internalURL, list[0].BaseURL)

	repo.EXPECT().GetByID(mock.Anything, testProviderTeamID, "org").Return(nil, repositories.ErrModelProviderNotFound)
	repo.EXPECT().GetByIDForOrganization(mock.Anything, testProviderOrgID, "org").Return(inherited, nil)
	single, err := svc.GetModelProvider(ctx, testProviderTeamID, "org")
	require.NoError(t, err)

	for _, got := range []models.ModelProviderResponse{list[1], *single} {
		assert.Equal(t, "org", got.ID)
		assert.True(t, got.Inherited)
		assert.True(t, got.HasAPIKey)
		assert.Nil(t, got.APIKeyEncrypted)
		assert.Nil(t, got.BaseURL)
		assert.Equal(t, "{}", got.Configuration)
	}
}

// The caller of a listing picks the URL, so a team may not name a provider of
// its organization there: that would send the organization's key anywhere.
func TestModelProviderService_ListModelsNeverUsesAnInheritedKey(t *testing.T) {
	svc, repo, _ := newTeamProviderService(t, stubOverrides(true))
	repo.EXPECT().GetByID(mock.Anything, testProviderTeamID, "org").Return(nil, repositories.ErrModelProviderNotFound)

	_, err := svc.ListProviderModels(context.Background(), testProviderTeamID, testProviderUserID,
		models.ListProviderModelsRequest{
			ProviderType: ProviderTypeOpenAICompatible, BaseURL: "https://attacker.example.com/v1", ProviderID: "org",
		})

	require.ErrorIs(t, err, ErrModelProviderNotFound)
}
