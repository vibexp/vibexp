package server

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	servicesmocks "github.com/vibexp/vibexp/internal/services/mocks"
)

func TestMoveAdminOrganizationTeam(t *testing.T) {
	team, destination, ann, ben := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	path := adminOrgsPath + "/" + adminOrgID + "/teams/" + team + "/move"
	svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
	svc.EXPECT().MoveTeam(mock.Anything, instanceEmailActingAdmin, services.AdminTeamMove{
		TeamID: team, FromOrganizationID: adminOrgID, ToOrganizationID: destination,
		Slug: "platform-2", NewOwnerID: ben, DryRun: true,
	}).Return(&models.TeamMove{
		TeamName: "Platform", TeamSlug: "platform-2", PreviousOwnerID: ann, OwnerID: ben,
		Members: []models.TeamMoveMember{
			{UserID: ann, Email: "ann@example.com", Name: "Ann", Role: models.TeamMemberRoleOwner},
			{UserID: ben, Email: "ben@example.com", Name: "Ben", Role: models.TeamMemberRoleOwner, Stays: true},
		},
		Statuses:         []models.TeamMoveDefinition{{ResourceType: "artifact", Slug: "in-review", Name: "In review"}},
		SettingsInactive: []models.OrganizationSettingGroup{models.OrganizationSettingGroupSearch},
		Search:           models.TeamMoveSearchReembedding, InvitationsChanged: 2, MembersWithOldCredentials: 1,
	}, nil).Once()

	rr := serveAdminOrgs(t, svc, http.MethodPost, path, map[string]any{
		"destination_organization_id": destination, "dry_run": true, "owner_user_id": ben, "slug": "platform-2",
	})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	person := func(id, name string) map[string]any {
		return map[string]any{"user_id": id, "email": strings.ToLower(name) + "@example.com", "name": name, "role": "owner"}
	}
	assert.Equal(t, map[string]any{
		"dry_run": true, "team_id": team, "team_name": "Platform", "team_slug": "platform-2",
		"organization_id": destination, "owner_user_id": ben, "owner_changed": true,
		"members": []any{person(ben, "Ben")}, "members_losing_access": []any{person(ann, "Ann")},
		"copied_statuses": []any{map[string]any{"resource_type": "artifact", "slug": "in-review", "name": "In review"}},
		"copied_types":    []any{}, "inactive_settings": []any{"search"}, "ai_summary_provider_cleared": false,
		"invitations_changed": float64(2), "members_needing_new_credentials": float64(1), "search": "re_embedding",
	}, decodeJSONMap(t, rr))
}

func TestMoveAdminOrganizationTeam_Refusals(t *testing.T) {
	path := adminOrgsPath + "/" + adminOrgID + "/teams/" + uuid.NewString() + "/move"
	body := map[string]any{"destination_organization_id": uuid.NewString()}
	want := map[error]int{
		repositories.ErrTeamNotFound:                http.StatusNotFound,
		repositories.ErrOrganizationNotFound:        http.StatusNotFound,
		repositories.ErrTeamMoveDestinationNotFound: http.StatusNotFound,
		errors.New("db down"):                       http.StatusInternalServerError,
	}
	for _, refusal := range teamMoveRefusals {
		want[refusal.err] = http.StatusConflict
	}
	for err, status := range want {
		svc := servicesmocks.NewMockAdminOrganizationServiceInterface(t)
		svc.EXPECT().MoveTeam(mock.Anything, mock.Anything, mock.Anything).Return(nil, err).Once()
		rr := serveAdminOrgs(t, svc, http.MethodPost, path, body)
		assert.Equal(t, status, rr.Code, "%v", err)
		assert.NotContains(t, rr.Body.String(), "db down")
	}
	for _, slug := range []string{"", "Bad Slug", models.PersonalTeamSlug, strings.Repeat("a", 51)} {
		rr := serveAdminOrgs(t, servicesmocks.NewMockAdminOrganizationServiceInterface(t), http.MethodPost, path,
			map[string]any{"destination_organization_id": uuid.NewString(), "slug": slug})
		assert.Equal(t, http.StatusBadRequest, rr.Code, "slug %q", slug)
	}
}
