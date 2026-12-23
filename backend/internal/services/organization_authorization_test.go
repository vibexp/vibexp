package services

import (
	"context"
	stderrors "errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const testAuthzOrgID = "org-789"

// newOrgAuthz returns the service with one stubbed membership lookup.
func newOrgAuthz(
	t *testing.T, role models.OrganizationRole, lookupErr error,
) (*OrganizationAuthorizationService, *auditEvents) {
	t.Helper()
	var member *models.OrganizationMember
	if lookupErr == nil {
		member = &models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}
	}
	repo := mocks.NewMockOrganizationRepository(t)
	repo.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).Return(member, lookupErr).Once()
	events := &auditEvents{}
	return NewOrganizationAuthorizationService(repo, events), events
}

func TestOrganizationAuthorization_Allowed(t *testing.T) {
	svc, events := newOrgAuthz(t, models.OrganizationRoleAdmin, nil)

	role, err := svc.Authorize(context.Background(), testAuthzUserID, testAuthzOrgID, authz.OrganizationTeamCreate)

	require.NoError(t, err)
	assert.Equal(t, models.OrganizationRoleAdmin, role)
	assert.Empty(t, events.got)
}

func TestOrganizationAuthorization_DenialIsRecordedWithTheOrganization(t *testing.T) {
	tests := []struct {
		name         string
		role         models.OrganizationRole
		lookupErr    error
		perm         authz.OrganizationPermission
		wantRole     string
		wantNotFound bool
	}{
		{
			name: "a member", role: models.OrganizationRoleMember,
			perm: authz.OrganizationTeamCreate, wantRole: "member",
		},
		{
			name: "an admin transferring ownership", role: models.OrganizationRoleAdmin,
			perm: authz.OrganizationTransfer, wantRole: "admin",
		},
		{
			name: "a non-member", lookupErr: repositories.ErrOrganizationMemberNotFound,
			perm: authz.OrganizationUpdate, wantRole: auditRoleNonMember, wantNotFound: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, events := newOrgAuthz(t, tt.role, tt.lookupErr)

			role, err := svc.Authorize(context.Background(), testAuthzUserID, testAuthzOrgID, tt.perm)

			require.ErrorIs(t, err, ErrPermissionDenied)
			assert.Equal(t, tt.wantNotFound, stderrors.Is(err, ErrOrganizationNotFound))
			assert.Empty(t, role, "a denial returns no role")

			e := events.only(t)
			assert.Equal(t, models.AuditOpAuthzDenied, e.Operation)
			assert.Equal(t, models.AuditOutcomeDenied, e.Outcome)
			assert.Equal(t, testAuthzOrgID, e.OrganizationID)
			assert.Empty(t, e.TeamID)
			require.NotNil(t, e.Actor)
			assert.Equal(t, testAuthzUserID, *e.Actor.UserID)
			assert.Equal(t, map[string]any{auditMetaPermission: tt.perm.String(), "role": tt.wantRole}, e.Metadata)
		})
	}
}

func TestOrganizationAuthorization_LookupFailureIsNotADenial(t *testing.T) {
	errDB := stderrors.New("db down")
	svc, events := newOrgAuthz(t, "", errDB)

	err := svc.Can(context.Background(), testAuthzUserID, testAuthzOrgID, authz.OrganizationUpdate)

	require.ErrorIs(t, err, errDB)
	assert.NotErrorIs(t, err, ErrPermissionDenied)
	assert.Empty(t, events.got)
}

func TestOrganizationAuthorization_CanAnswersLikeAuthorize(t *testing.T) {
	allowed, _ := newOrgAuthz(t, models.OrganizationRoleOwner, nil)
	require.NoError(t, allowed.Can(context.Background(), testAuthzUserID, testAuthzOrgID, authz.OrganizationTransfer))

	denied, events := newOrgAuthz(t, models.OrganizationRoleMember, nil)
	err := denied.Can(context.Background(), testAuthzUserID, testAuthzOrgID, authz.OrganizationTransfer)
	require.ErrorIs(t, err, ErrPermissionDenied)
	assert.Equal(t, testAuthzOrgID, events.only(t).OrganizationID)
}
