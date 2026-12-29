package server

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
)

// adminOrgSteps are the four steps of an organization's lifecycle.
var adminOrgSteps = []struct{ service, method, path string }{
	{"Suspend", http.MethodPost, "/suspend"},
	{"Reactivate", http.MethodPost, "/reactivate"},
	{"ScheduleDeletion", http.MethodPost, "/deletion"},
	{"CancelDeletion", http.MethodDelete, "/deletion"},
}

func TestAdminOrganizationLifecycle(t *testing.T) {
	for _, step := range adminOrgSteps {
		t.Run(step.service, func(t *testing.T) {
			purgeAfter := time.Date(2027, 1, 25, 10, 0, 0, 0, time.UTC)
			org := adminOrg()
			org.Status, org.PurgeAfter = models.OrganizationStatusSuspended, &purgeAfter
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			svc.On(step.service, mock.Anything, instanceEmailActingAdmin, adminOrgID).Return(&org, nil).Once()

			rr := serveAdminOrgs(t, svc, step.method, adminOrgsPath+"/"+adminOrgID+step.path, nil)

			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			assertJSONKeyPaths(t, rr.Body.Bytes(), adminOrgKeyPaths("")...)
			got := decodeJSONMap(t, rr)
			assert.Equal(t, "suspended", got["status"])
			assert.Equal(t, "2027-01-25T10:00:00Z", got["purge_after"])
		})
	}
}

func TestAdminOrganizationLifecycle_Errors(t *testing.T) {
	for err, want := range map[error]int{
		services.ErrDefaultOrganizationPermanent:  http.StatusConflict,
		services.ErrOrganizationNotSuspended:      http.StatusConflict,
		services.ErrOrganizationDeletionScheduled: http.StatusConflict,
		services.ErrOrganizationDeletionStarted:   http.StatusConflict,
		repositories.ErrOrganizationNotFound:      http.StatusNotFound,
		errors.New("db down"):                     http.StatusInternalServerError,
	} {
		for _, step := range adminOrgSteps {
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			svc.On(step.service, mock.Anything, mock.Anything, adminOrgID).Return(nil, err).Once()
			rr := serveAdminOrgs(t, svc, step.method, adminOrgsPath+"/"+adminOrgID+step.path, nil)
			assert.Equal(t, want, rr.Code, "%s: %v", step.service, err)
			assert.NotContains(t, rr.Body.String(), "db down")
		}
	}
}

func TestSetAdminOrganizationDefault(t *testing.T) {
	org := adminOrg()
	org.IsDefault = true
	svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
	svc.EXPECT().MakeDefault(mock.Anything, instanceEmailActingAdmin, adminOrgID).Return(&org, nil).Once()

	rr := serveAdminOrgs(t, svc, http.MethodPost, adminOrgsPath+"/"+adminOrgID+"/default", nil)

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assertJSONKeyPaths(t, rr.Body.Bytes(), adminOrgKeyPaths("")...)
	assert.Equal(t, true, decodeJSONMap(t, rr)["is_default"])
}

func TestSetAdminOrganizationDefault_Errors(t *testing.T) {
	for err, want := range map[error]struct {
		status int
		body   string
	}{
		services.ErrOrganizationNotActive:    {http.StatusConflict, "Only an active organization"},
		services.ErrOrganizationHasNoOwner:   {http.StatusConflict, "pending owner invitation is not enough"},
		repositories.ErrOrganizationNotFound: {http.StatusNotFound, "not found"},
		errors.New("db down"):                {http.StatusInternalServerError, "Internal server error"},
	} {
		svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
		svc.EXPECT().MakeDefault(mock.Anything, mock.Anything, adminOrgID).Return(nil, err).Once()
		rr := serveAdminOrgs(t, svc, http.MethodPost, adminOrgsPath+"/"+adminOrgID+"/default", nil)
		assert.Equal(t, want.status, rr.Code, "%v", err)
		assert.Contains(t, rr.Body.String(), want.body)
		assert.NotContains(t, rr.Body.String(), "db down")
	}
}

func TestAppointAdminOrganizationOwner(t *testing.T) {
	for name, invited := range map[string]bool{"member": false, "invited": true} {
		t.Run(name, func(t *testing.T) {
			appointed := &services.AdminOrganizationOwnerAppointment{Organization: adminOrg()}
			keys := append(adminOrgKeyPaths("organization."), "organization")
			if invited {
				appointed.Invitation = &models.OrganizationInvitation{
					ID: adminOrgOwner, InviteeEmail: "new@example.com", Token: "tok", ExpiresAt: time.Now(),
				}
				keys = append(keys, "owner_invitation", "owner_invitation.id", "owner_invitation.invitee_email",
					"owner_invitation.token", "owner_invitation.expires_at")
			}
			svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
			svc.EXPECT().AppointOwner(mock.Anything, instanceEmailActingAdmin, adminOrgID, "new@example.com", !invited).
				Return(appointed, nil).Once()

			rr := serveAdminOrgs(t, svc, http.MethodPost, adminOrgsPath+"/"+adminOrgID+"/owners",
				map[string]any{"email": "New@Example.com", "demote_current_owners": !invited})

			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			assertJSONKeyPaths(t, rr.Body.Bytes(), keys...)
		})
	}
}

func TestAppointAdminOrganizationOwner_Refused(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"no address":       {"demote_current_owners": true},
		"not an address":   {"email": "nobody"},
		"too long":         {"email": strings.Repeat("a", 250) + "@example.com"},
		"an unknown field": {"email": "new@example.com", "role": "admin"},
	} {
		t.Run(name, func(t *testing.T) {
			rr := serveAdminOrgs(t, servicesmocks.NewMockAdminOrganizationServiceInterface(t), http.MethodPost,
				adminOrgsPath+"/"+adminOrgID+"/owners", body)
			assert.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
		})
	}
	for want, err := range map[int]error{
		http.StatusConflict:   services.ErrOwnersNeedSuccessor,
		http.StatusNotFound:   repositories.ErrOrganizationNotFound,
		http.StatusBadRequest: &services.InviteesNotAllowedError{Emails: []string{"new@example.com"}},
	} {
		svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
		svc.EXPECT().AppointOwner(mock.Anything, mock.Anything, adminOrgID, "new@example.com", false).Return(nil, err).Once()
		rr := serveAdminOrgs(t, svc, http.MethodPost, adminOrgsPath+"/"+adminOrgID+"/owners",
			map[string]any{"email": "new@example.com"})
		assert.Equal(t, want, rr.Code, rr.Body.String())
		if want == http.StatusBadRequest {
			field := decodeJSONMap(t, rr)["validation_errors"].([]any)[0].(map[string]any)
			assert.Equal(t, "email", field["field"])
			assert.Equal(t, "email_not_allowed", field["code"])
		}
	}
}
