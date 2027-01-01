package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestTeamAccessResolver_Levels(t *testing.T) {
	tests := []struct {
		name      string
		member    *models.TeamMember
		err       error
		wantLevel TeamAccessLevel
		wantRole  models.TeamMemberRole
	}{
		{
			name:      "member with their role",
			member:    &models.TeamMember{Role: models.TeamMemberRoleAdmin, OrganizationStatus: models.OrganizationStatusActive},
			wantLevel: TeamAccessMember, wantRole: models.TeamMemberRoleAdmin,
		},
		{name: "no membership", err: repositories.ErrTeamMemberNotFound, wantLevel: TeamAccessNone},
		{
			name:      "even the owner is shut out of a suspended organization",
			member:    &models.TeamMember{Role: models.TeamMemberRoleOwner, OrganizationStatus: models.OrganizationStatusSuspended},
			wantLevel: TeamAccessNone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockTeamMemberRepository(t)
			ctx := context.Background()
			repo.EXPECT().GetByTeamAndUser(ctx, testAuthzTeamID, testAuthzUserID).Return(tt.member, tt.err).Once()

			access, err := NewTeamAccessResolver(repo).ResolveTeamAccess(ctx, testAuthzUserID, testAuthzTeamID)

			require.NoError(t, err)
			assert.Equal(t, TeamAccess{
				UserID: testAuthzUserID, TeamID: testAuthzTeamID, Level: tt.wantLevel, Role: tt.wantRole,
			}, access)
		})
	}
}

func TestTeamAccessResolver_LookupFailureIsAnErrorWithoutAccess(t *testing.T) {
	dbErr := errors.New("connection refused")
	repo := mocks.NewMockTeamMemberRepository(t)
	ctx := context.Background()
	repo.EXPECT().GetByTeamAndUser(ctx, testAuthzTeamID, testAuthzUserID).Return(nil, dbErr).Once()

	access, err := NewTeamAccessResolver(repo).ResolveTeamAccess(ctx, testAuthzUserID, testAuthzTeamID)

	require.ErrorIs(t, err, dbErr)
	assert.False(t, access.IsMember())
}

// TestTeamAccessResolver_ContextReuse pins that carried access answers only for
// the user and team it was resolved for.
func TestTeamAccessResolver_ContextReuse(t *testing.T) {
	carried := TeamAccess{
		UserID: testAuthzUserID, TeamID: testAuthzTeamID, Level: TeamAccessMember, Role: models.TeamMemberRoleOwner,
	}
	ctx := WithTeamAccess(context.Background(), carried)

	t.Run("same user and team needs no lookup", func(t *testing.T) {
		repo := mocks.NewMockTeamMemberRepository(t)
		access, err := NewTeamAccessResolver(repo).ResolveTeamAccess(ctx, testAuthzUserID, testAuthzTeamID)
		require.NoError(t, err)
		assert.Equal(t, carried, access)
	})

	for name, ids := range map[string][2]string{
		"another team": {testAuthzUserID, "other-team"},
		"another user": {"other-user", testAuthzTeamID},
	} {
		t.Run(name+" is looked up", func(t *testing.T) {
			repo := mocks.NewMockTeamMemberRepository(t)
			repo.EXPECT().GetByTeamAndUser(ctx, ids[1], ids[0]).Return(nil, repositories.ErrTeamMemberNotFound).Once()
			access, err := NewTeamAccessResolver(repo).ResolveTeamAccess(ctx, ids[0], ids[1])
			require.NoError(t, err)
			assert.False(t, access.IsMember())
		})
	}
}

func TestTeamAccessForTeam(t *testing.T) {
	carried := TeamAccess{
		UserID: testAuthzUserID, TeamID: testAuthzTeamID, Level: TeamAccessManager,
	}
	ctx := WithTeamAccess(context.Background(), carried)

	got, ok := TeamAccessForTeam(ctx, testAuthzTeamID)
	require.True(t, ok)
	assert.Equal(t, carried, got)
	assert.False(t, got.IsMember())

	_, ok = TeamAccessForTeam(ctx, "other-team")
	assert.False(t, ok)

	_, ok = TeamAccessForTeam(context.Background(), testAuthzTeamID)
	assert.False(t, ok)
}

func TestTeamAccessForTeam_MatchesCanonicalUUIDEncodings(t *testing.T) {
	const (
		canonical    = "550e8400-e29b-41d4-a716-446655440000"
		uppercase    = "550E8400-E29B-41D4-A716-446655440000"
		unhyphenated = "550e8400e29b41d4a716446655440000"
	)
	for name, carriedID := range map[string]string{
		"uppercase":    uppercase,
		"unhyphenated": unhyphenated,
	} {
		t.Run(name, func(t *testing.T) {
			carried := TeamAccess{UserID: testAuthzUserID, TeamID: carriedID, Level: TeamAccessManager}
			ctx := WithTeamAccess(context.Background(), carried)

			got, ok := TeamAccessForTeam(ctx, canonical)
			require.True(t, ok)
			assert.Equal(t, carried, got)
			assert.False(t, got.IsMember())

			repo := mocks.NewMockTeamMemberRepository(t)
			reused, err := NewTeamAccessResolver(repo).ResolveTeamAccess(ctx, testAuthzUserID, canonical)
			require.NoError(t, err)
			assert.Equal(t, carried, reused)
		})
	}
}
