package server

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/mocks"
)

const (
	orgRestorePath   = orgMemberRolePath + "/restore"
	orgWorkspacePath = orgMemberRolePath + "/transfer-workspace"
	orgTestHeirID    = "7f1c9a52-0a7e-4d0e-9a55-3f5a7a0c1d33"
	orgTestTeamID    = "9a1c9a52-0a7e-4d0e-9a55-3f5a7a0c1d44"
)

func TestListOrganizationMembers_Removed(t *testing.T) {
	t.Run("removed members carry their dates", func(t *testing.T) {
		removedAt, purgeAfter := time.Unix(0, 0).UTC(), time.Unix(30*24*3600, 0).UTC()
		member := testMemberDetail()
		member.TeamCount, member.RemovedAt, member.PurgeAfter = 0, &removedAt, &purgeAfter
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().ListMembers(mock.Anything, orgTestUserID, orgTestID,
			repositories.OrganizationMemberFilter{Limit: 20, Removed: true}).
			Return([]models.OrganizationMemberDetail{member}, 1, nil)

		rec := serveOrgMembers(t, svc, http.MethodGet, orgMembersPath+"?status=removed", "")

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), `"removed_at":"1970-01-01T00:00:00Z"`)
		assert.Contains(t, rec.Body.String(), `"purge_after":"1970-01-31T00:00:00Z"`)
	})
	t.Run("active is the default", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().ListMembers(mock.Anything, orgTestUserID, orgTestID,
			repositories.OrganizationMemberFilter{Limit: 20}).Return(nil, 0, nil)

		rec := serveOrgMembers(t, svc, http.MethodGet, orgMembersPath+"?status=active", "")

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	})
	t.Run("without the permission", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().ListMembers(mock.Anything, orgTestUserID, orgTestID, mock.Anything).
			Return(nil, 0, services.ErrPermissionDenied)

		rec := serveOrgMembers(t, svc, http.MethodGet, orgMembersPath+"?status=removed", "")

		assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	})
	t.Run("an unknown status", func(t *testing.T) {
		rec := serveOrgMembers(t, mocks.NewMockOrganizationMemberServiceInterface(t),
			http.MethodGet, orgMembersPath+"?status=gone", "")
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	})
}

func TestRestoreOrganizationMember(t *testing.T) {
	t.Run("restored", func(t *testing.T) {
		member := testMemberDetail()
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().RestoreMember(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID).Return(&member, nil)

		rec := serveOrgMembers(t, svc, http.MethodPost, orgRestorePath, "")

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, testMemberJSON, rec.Body.String())
	})
	for _, tt := range removedMemberErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationMemberServiceInterface(t)
			svc.EXPECT().RestoreMember(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID).Return(nil, tt.err)

			rec := serveOrgMembers(t, svc, http.MethodPost, orgRestorePath, "")

			assert.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.wantBody)
		})
	}
}

type removedMemberErrorCase struct {
	name     string
	err      error
	want     int
	wantBody string
}

func removedMemberErrorCases() []removedMemberErrorCase {
	return []removedMemberErrorCase{
		{"an active member", repositories.ErrOrganizationMemberActive, http.StatusConflict, "RESOURCE_CONFLICT"},
		{"past the purge date", repositories.ErrOrganizationMemberPurgeDue, http.StatusConflict, "more than 30 days"},
		{"deleted account", repositories.ErrOrganizationMemberAccountDeleted, http.StatusConflict, "account has been deleted"},
		{"already transferred", repositories.ErrOrganizationWorkspaceTransferred, http.StatusConflict, "already transferred"},
		{"no permission", services.ErrPermissionDenied, http.StatusForbidden, "FORBIDDEN"},
		{"a former owner, by an admin", services.ErrOrganizationOwnerOnly, http.StatusForbidden, "owner"},
		{"never a member", repositories.ErrOrganizationMemberNotFound, http.StatusNotFound, "not a member"},
		{"failure", errors.New("db down"), http.StatusInternalServerError, "Internal server error"},
	}
}

func TestTransferOrganizationMemberWorkspace(t *testing.T) {
	team := models.OrganizationTeam{
		ID: orgTestTeamID, Name: "Jane's notes", Slug: "janes-notes", Description: "",
		OwnerID: orgTestHeirID, OwnerName: "Heir", OwnerEmail: "heir@example.com", MemberCount: 1,
		CreatedAt: time.Unix(0, 0).UTC(), Permissions: []string{"team.update"},
	}
	t.Run("to a named owner", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().TransferMemberWorkspace(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID,
			orgTestHeirID, "Jane's notes").Return(&team, nil)

		rec := serveOrgMembers(t, svc, http.MethodPost, orgWorkspacePath,
			`{"name":"  Jane's notes ","owner_user_id":"`+orgTestHeirID+`"}`)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"id":"`+orgTestTeamID+`","name":"Jane's notes","slug":"janes-notes","description":"",
			"owner":{"user_id":"`+orgTestHeirID+`","name":"Heir","email":"heir@example.com"},"member_count":1,
			"created_at":"1970-01-01T00:00:00Z","permissions":["team.update"]}`, rec.Body.String())
	})
	t.Run("to the caller", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().TransferMemberWorkspace(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, "", "Notes").
			Return(&team, nil)

		rec := serveOrgMembers(t, svc, http.MethodPost, orgWorkspacePath, `{"name":"Notes"}`)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	})
	t.Run("the owner is not an active member", func(t *testing.T) {
		svc := mocks.NewMockOrganizationMemberServiceInterface(t)
		svc.EXPECT().TransferMemberWorkspace(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, "", "Notes").
			Return(nil, services.ErrInvalidTeamOwner)

		rec := serveOrgMembers(t, svc, http.MethodPost, orgWorkspacePath, `{"name":"Notes"}`)

		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "owner_user_id")
	})
	for name, body := range map[string]string{
		"no name":        `{}`,
		"a blank name":   `{"name":"   "}`,
		"a long name":    `{"name":"` + longName() + `"}`,
		"no body":        ``,
		"a bad owner id": `{"name":"Notes","owner_user_id":"x"}`,
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			rec := serveOrgMembers(t, mocks.NewMockOrganizationMemberServiceInterface(t),
				http.MethodPost, orgWorkspacePath, body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
	for _, tt := range removedMemberErrorCases() {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewMockOrganizationMemberServiceInterface(t)
			svc.EXPECT().TransferMemberWorkspace(mock.Anything, orgTestUserID, orgTestID, orgTestTargetID, "", "Notes").
				Return(nil, tt.err)

			rec := serveOrgMembers(t, svc, http.MethodPost, orgWorkspacePath, `{"name":"Notes"}`)

			assert.Equal(t, tt.want, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Body.String(), tt.wantBody)
		})
	}
}

func longName() string {
	name := make([]rune, workspaceTeamNameMaxLength+1)
	for i := range name {
		name[i] = 'é'
	}
	return string(name)
}
