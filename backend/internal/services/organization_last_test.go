package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

func TestOrganizationService_SetLast(t *testing.T) {
	ctx, boom := context.Background(), errors.New("db down")
	for name, tc := range map[string]struct{ stored, want error }{
		"recorded":     {nil, nil},
		"not a member": {repositories.ErrOrganizationMemberNotFound, ErrOrganizationNotFound},
		"failure":      {boom, boom},
	} {
		t.Run(name, func(t *testing.T) {
			repo := mocks.NewMockOrganizationRepository(t)
			repo.EXPECT().SetLastOrganization(mock.Anything, "org", "ada").Return(tc.stored).Once()
			require.ErrorIs(t, NewOrganizationService(repo).SetLast(ctx, "ada", "org"), tc.want)
		})
	}

	// The strict mock fails on any write.
	service := NewOrganizationService(mocks.NewMockOrganizationRepository(t))
	require.ErrorIs(t, service.SetLast(contextkeys.WithCredentialOrganization(ctx, "other"), "ada", "org"),
		ErrOrganizationNotFound)
}
