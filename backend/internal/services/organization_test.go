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
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestOrganizationService_GetForUser(t *testing.T) {
	errDB := errors.New("db down")
	org := &models.Organization{ID: "org-1", Name: "Acme"}
	member := &models.OrganizationMember{OrganizationID: "org-1", UserID: "user-1", Role: models.OrganizationRoleAdmin}

	tests := []struct {
		name      string
		memberErr error
		orgErr    error
		wantErr   error
	}{
		{name: "a member gets the organization with their role"},
		{name: "a non-member gets not found", memberErr: repositories.ErrOrganizationMemberNotFound, wantErr: ErrOrganizationNotFound},
		{name: "a membership lookup failure is not a 404", memberErr: errDB, wantErr: errDB},
		{name: "an organization deleted in between is not found", orgErr: repositories.ErrOrganizationNotFound, wantErr: ErrOrganizationNotFound},
		{name: "an organization lookup failure is not a 404", orgErr: errDB, wantErr: errDB},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := repomocks.NewMockOrganizationRepository(t)
			if tt.memberErr != nil {
				repo.EXPECT().GetMember(mock.Anything, "org-1", "user-1").Return(nil, tt.memberErr)
			} else {
				repo.EXPECT().GetMember(mock.Anything, "org-1", "user-1").Return(member, nil)
				if tt.orgErr != nil {
					repo.EXPECT().GetByID(mock.Anything, "org-1").Return(nil, tt.orgErr)
				} else {
					repo.EXPECT().GetByID(mock.Anything, "org-1").Return(org, nil)
				}
			}

			got, err := NewOrganizationService(repo).GetForUser(context.Background(), "user-1", "org-1")

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "Acme", got.Name)
			assert.Equal(t, models.OrganizationRoleAdmin, got.Role)
		})
	}
}

func TestOrganizationService_ListForUser(t *testing.T) {
	want := []models.UserOrganization{{Organization: models.Organization{ID: "org-1"}, Role: models.OrganizationRoleOwner}}
	repo := repomocks.NewMockOrganizationRepository(t)
	repo.EXPECT().ListForUser(mock.Anything, "user-1").Return(want, nil)

	got, err := NewOrganizationService(repo).ListForUser(context.Background(), "user-1")

	require.NoError(t, err)
	assert.Equal(t, want, got)
}
