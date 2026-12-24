package services

import (
	"context"
	stderrors "errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// orgDefinitions holds both services over repository mocks, for a caller with
// role in the organization, or an outsider when role is empty.
type orgDefinitions struct {
	statuses   *OrganizationStatusService
	types      *OrganizationTypeService
	statusRepo *mocks.MockOrganizationStatusRepository
	typeRepo   *mocks.MockOrganizationTypeRepository
	events     *auditEvents
}

func newOrgDefinitions(t *testing.T, role models.OrganizationRole) orgDefinitions {
	t.Helper()
	orgs := mocks.NewMockOrganizationRepository(t)
	if role == "" {
		orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).
			Return(nil, repositories.ErrOrganizationMemberNotFound).Maybe()
	} else {
		orgs.EXPECT().GetMember(mock.Anything, testAuthzOrgID, testAuthzUserID).Return(
			&models.OrganizationMember{OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, Role: role}, nil).Maybe()
	}
	// Denials go to their own recorder, so events holds changes only.
	authorizer := NewOrganizationAuthorizationService(orgs, &auditEvents{})
	h := orgDefinitions{
		statusRepo: mocks.NewMockOrganizationStatusRepository(t),
		typeRepo:   mocks.NewMockOrganizationTypeRepository(t),
		events:     &auditEvents{},
	}
	h.statuses = NewOrganizationStatusService(h.statusRepo, authorizer, h.events, slog.New(slog.DiscardHandler))
	h.types = NewOrganizationTypeService(h.typeRepo, authorizer, h.events)
	return h
}

func orgStatusModel(name string) *models.TeamStatus {
	return &models.TeamStatus{
		ID: "status-1", OrganizationID: testAuthzOrgID, ResourceType: "artifact", Slug: "in-review", Name: name,
	}
}

func orgStatusParams() CreateOrganizationStatusParams {
	return CreateOrganizationStatusParams{
		OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, ResourceType: "artifact", Slug: "in-review", Name: " In review ",
	}
}

func orgTypeParams() CreateOrganizationTypeParams {
	return CreateOrganizationTypeParams{
		OrganizationID: testAuthzOrgID, UserID: testAuthzUserID, ResourceType: "artifacts", Slug: "runbook", Name: "Runbook",
	}
}

// Every operation needs org.settings.update, checked before anything is read.
func TestOrganizationDefinitions_NeedOrganizationSettingsUpdate(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(h orgDefinitions) error{
		"list statuses": func(h orgDefinitions) error {
			_, err := h.statuses.List(ctx, testAuthzUserID, testAuthzOrgID, "artifact")
			return err
		},
		"create status": func(h orgDefinitions) error { _, err := h.statuses.Create(ctx, orgStatusParams()); return err },
		"rename status": func(h orgDefinitions) error {
			_, err := h.statuses.Rename(ctx, testAuthzUserID, testAuthzOrgID, "status-1", "X")
			return err
		},
		"delete status": func(h orgDefinitions) error {
			_, err := h.statuses.Delete(ctx, testAuthzUserID, testAuthzOrgID, "status-1")
			return err
		},
		"list types": func(h orgDefinitions) error {
			_, err := h.types.List(ctx, testAuthzUserID, testAuthzOrgID, "artifacts")
			return err
		},
		"create type": func(h orgDefinitions) error { _, err := h.types.Create(ctx, orgTypeParams()); return err },
		"delete type": func(h orgDefinitions) error {
			return h.types.Delete(ctx, testAuthzUserID, testAuthzOrgID, "type-1")
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			// Strict mocks: reaching a repository fails the test.
			member := newOrgDefinitions(t, models.OrganizationRoleMember)
			err := call(member)
			require.ErrorIs(t, err, ErrPermissionDenied)
			assert.NotErrorIs(t, err, ErrOrganizationNotFound)
			assert.Empty(t, member.events.got)

			require.ErrorIs(t, call(newOrgDefinitions(t, "")), ErrOrganizationNotFound, "an outsider")
		})
	}
}

func TestOrganizationStatusService_List(t *testing.T) {
	ctx := context.Background()
	h := newOrgDefinitions(t, models.OrganizationRoleAdmin)
	h.statusRepo.EXPECT().List(mock.Anything, testAuthzOrgID, "artifact").
		Return([]models.TeamStatus{*orgStatusModel("In review")}, nil)
	h.statusRepo.EXPECT().UsageCounts(mock.Anything, testAuthzOrgID, "artifact").
		Return(map[string]int{"in-review": 4, "draft": 2}, nil)

	got, err := h.statuses.List(ctx, testAuthzUserID, testAuthzOrgID, "artifact")

	require.NoError(t, err)
	require.Len(t, got, 4)
	assert.Equal(t, []string{"active", "draft", "archived", "in-review"},
		[]string{got[0].Slug, got[1].Slug, got[2].Slug, got[3].Slug})
	assert.Equal(t, models.DefinitionSourceSystem, got[1].Source)
	assert.Equal(t, 2, got[1].UsageCount)
	assert.Equal(t, models.DefinitionSourceOrganization, got[3].Source)
	assert.Equal(t, 4, got[3].UsageCount)
	assert.True(t, got[3].IsLive)

	_, err = h.statuses.List(ctx, testAuthzUserID, testAuthzOrgID, "widget")
	require.ErrorIs(t, err, ErrStatusResourceTypeUnsupported)

	boom := stderrors.New("boom")
	h = newOrgDefinitions(t, models.OrganizationRoleOwner)
	h.statusRepo.EXPECT().List(mock.Anything, testAuthzOrgID, "artifact").Return(nil, boom).Once()
	_, err = h.statuses.List(ctx, testAuthzUserID, testAuthzOrgID, "artifact")
	require.ErrorIs(t, err, boom)
	h.statusRepo.EXPECT().List(mock.Anything, testAuthzOrgID, "artifact").Return(nil, nil).Once()
	h.statusRepo.EXPECT().UsageCounts(mock.Anything, testAuthzOrgID, "artifact").Return(nil, boom)
	_, err = h.statuses.List(ctx, testAuthzUserID, testAuthzOrgID, "artifact")
	require.ErrorIs(t, err, boom)
}

func requireOrgSettingsEvent(t *testing.T, events *auditEvents, label, surface, action string) audit.Event {
	t.Helper()
	event := events.only(t)
	assert.Equal(t, models.AuditOpOrganizationSettingsUpdated, event.Operation)
	assert.Equal(t, models.AuditResourceTypeOrganizationSettings, event.ResourceType)
	assert.Equal(t, testAuthzOrgID, event.OrganizationID)
	assert.Empty(t, event.TeamID)
	assert.Equal(t, label, event.ResourceName)
	require.NotNil(t, event.Actor)
	require.NotNil(t, event.Actor.UserID)
	assert.Equal(t, testAuthzUserID, *event.Actor.UserID)
	metadata := fmt.Sprint(event.Metadata)
	assert.Contains(t, metadata, surface)
	assert.Contains(t, metadata, action)
	return event
}

func TestOrganizationStatusService_Create(t *testing.T) {
	ctx := context.Background()

	t.Run("stores the status and records one event", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleOwner)
		h.statusRepo.EXPECT().List(mock.Anything, testAuthzOrgID, "artifact").Return(nil, nil)
		h.statusRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(s *models.TeamStatus) bool {
			return s.OrganizationID == testAuthzOrgID && s.TeamID == "" && s.Slug == "in-review" &&
				s.Name == "In review" && s.CreatedBy != nil && *s.CreatedBy == testAuthzUserID
		})).Run(func(_ context.Context, s *models.TeamStatus) { s.ID = "status-1" }).Return(nil)

		got, err := h.statuses.Create(ctx, orgStatusParams())

		require.NoError(t, err)
		require.NotNil(t, got.ID)
		assert.Equal(t, "status-1", *got.ID)
		assert.Equal(t, models.DefinitionSourceOrganization, got.Source)
		event := requireOrgSettingsEvent(t, h.events, "Custom statuses", "custom_statuses", statusAuditActionCreated)
		assert.Contains(t, fmt.Sprint(event.Metadata), "status-1")
	})

	t.Run("bad input stores nothing", func(t *testing.T) {
		for want, change := range map[error]func(p *CreateOrganizationStatusParams){
			ErrStatusResourceTypeUnsupported: func(p *CreateOrganizationStatusParams) { p.ResourceType = "widget" },
			ErrStatusSlugInvalid:             func(p *CreateOrganizationStatusParams) { p.Slug = "In Review" },
			ErrStatusSlugTooLong:             func(p *CreateOrganizationStatusParams) { p.Slug = strings.Repeat("a", 51) },
			ErrStatusReserved:                func(p *CreateOrganizationStatusParams) { p.Slug = "archived" },
			ErrStatusNameRequired:            func(p *CreateOrganizationStatusParams) { p.Name = "  " },
		} {
			h := newOrgDefinitions(t, models.OrganizationRoleOwner)
			params := orgStatusParams()
			change(&params)
			_, err := h.statuses.Create(ctx, params)
			require.ErrorIs(t, err, want)
			assert.Empty(t, h.events.got)
		}
	})

	t.Run("the limit", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleOwner)
		h.statusRepo.EXPECT().List(mock.Anything, testAuthzOrgID, "artifact").
			Return(make([]models.TeamStatus, MaxCustomStatusesPerResourceType), nil)
		_, err := h.statuses.Create(ctx, orgStatusParams())
		require.ErrorIs(t, err, ErrOrganizationStatusLimitReached)
	})

	t.Run("a repository refusal reaches the caller and is not audited", func(t *testing.T) {
		for _, tc := range []struct{ stored, want error }{
			{&repositories.SlugUsedByTeamsError{TeamNames: []string{"Alpha"}, TeamCount: 1}, nil},
			{repositories.ErrTeamStatusExists, repositories.ErrTeamStatusExists},
			{repositories.ErrOrganizationNotFound, ErrOrganizationNotFound},
		} {
			h := newOrgDefinitions(t, models.OrganizationRoleOwner)
			h.statusRepo.EXPECT().List(mock.Anything, testAuthzOrgID, "artifact").Return(nil, nil)
			h.statusRepo.EXPECT().Create(mock.Anything, mock.Anything).Return(tc.stored)
			_, err := h.statuses.Create(ctx, orgStatusParams())
			if tc.want == nil {
				tc.want = tc.stored
			}
			require.ErrorIs(t, err, tc.want)
			assert.Empty(t, h.events.got)
		}
	})
}

func TestOrganizationStatusService_Rename(t *testing.T) {
	ctx := context.Background()
	rename := func(h orgDefinitions, name string) (*ManagedStatus, error) {
		return h.statuses.Rename(ctx, testAuthzUserID, testAuthzOrgID, "status-1", name)
	}

	t.Run("records the old and the new name", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleOwner)
		h.statusRepo.EXPECT().UpdateName(mock.Anything, testAuthzOrgID, "status-1", "New name").
			Return(repositories.TeamStatusChange{Status: orgStatusModel("New name"), PreviousName: "Old name"}, nil)
		h.statusRepo.EXPECT().UsageCounts(mock.Anything, testAuthzOrgID, "artifact").
			Return(map[string]int{"in-review": 3}, nil)
		got, err := rename(h, " New name ")
		require.NoError(t, err)
		assert.Equal(t, 3, got.UsageCount)
		event := requireOrgSettingsEvent(t, h.events, "Custom statuses", "custom_statuses", statusAuditActionRenamed)
		assert.Contains(t, fmt.Sprint(event.Metadata), "Old name")
		assert.Contains(t, fmt.Sprint(event.Metadata), "New name")
	})

	t.Run("the same name is no change, and a failed count is not a failed rename", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleOwner)
		h.statusRepo.EXPECT().UpdateName(mock.Anything, testAuthzOrgID, "status-1", "Same").
			Return(repositories.TeamStatusChange{Status: orgStatusModel("Same"), PreviousName: "Same"}, nil)
		h.statusRepo.EXPECT().UsageCounts(mock.Anything, testAuthzOrgID, "artifact").Return(nil, stderrors.New("boom"))
		got, err := rename(h, "Same")
		require.NoError(t, err)
		assert.Zero(t, got.UsageCount)
		assert.Empty(t, h.events.got)
	})

	t.Run("refusals", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleOwner)
		_, err := rename(h, "")
		require.ErrorIs(t, err, ErrStatusNameRequired)
		h.statusRepo.EXPECT().UpdateName(mock.Anything, testAuthzOrgID, "status-1", "X").
			Return(repositories.TeamStatusChange{}, repositories.ErrTeamStatusNotFound)
		_, err = rename(h, "X")
		require.ErrorIs(t, err, repositories.ErrTeamStatusNotFound)
		assert.Empty(t, h.events.got)
	})
}

func TestOrganizationStatusService_Delete(t *testing.T) {
	ctx := context.Background()
	h := newOrgDefinitions(t, models.OrganizationRoleOwner)
	h.statusRepo.EXPECT().GetByID(mock.Anything, testAuthzOrgID, "status-1").Return(orgStatusModel("In review"), nil)
	h.statusRepo.EXPECT().DeleteAndReassign(mock.Anything, testAuthzOrgID, "status-1", "active").
		Return(repositories.TeamStatusChange{Status: orgStatusModel("In review"), ReassignedCount: 7}, nil)
	got, err := h.statuses.Delete(ctx, testAuthzUserID, testAuthzOrgID, "status-1")
	require.NoError(t, err)
	assert.Equal(t, &StatusDeletion{ReassignedCount: 7, ReassignedTo: "active"}, got)
	event := requireOrgSettingsEvent(t, h.events, "Custom statuses", "custom_statuses", statusAuditActionDeleted)
	assert.Contains(t, fmt.Sprint(event.Metadata), "reassigned_count:7")

	unknown := orgStatusModel("X")
	unknown.ResourceType = "widget"
	refused := &repositories.LockedResourcesCountError{Reason: repositories.ErrTeamStatusUsedByLockedResource, Count: 2}
	for name, tc := range map[string]struct {
		row               *models.TeamStatus
		getErr, deleteErr error
		want              error
	}{
		"unknown id":            {nil, repositories.ErrTeamStatusNotFound, nil, repositories.ErrTeamStatusNotFound},
		"unknown resource type": {unknown, nil, nil, ErrStatusResourceTypeUnsupported},
		"locked resources":      {orgStatusModel("X"), nil, refused, repositories.ErrTeamStatusUsedByLockedResource},
		"organization gone":     {orgStatusModel("X"), nil, repositories.ErrOrganizationNotFound, ErrOrganizationNotFound},
	} {
		h := newOrgDefinitions(t, models.OrganizationRoleOwner)
		h.statusRepo.EXPECT().GetByID(mock.Anything, testAuthzOrgID, "status-1").Return(tc.row, tc.getErr)
		if tc.deleteErr != nil {
			h.statusRepo.EXPECT().DeleteAndReassign(mock.Anything, testAuthzOrgID, "status-1", "active").
				Return(repositories.TeamStatusChange{}, tc.deleteErr)
		}
		_, err := h.statuses.Delete(ctx, testAuthzUserID, testAuthzOrgID, "status-1")
		require.ErrorIs(t, err, tc.want, name)
		assert.Empty(t, h.events.got, name)
	}
}

func TestOrganizationTypeService(t *testing.T) {
	ctx := context.Background()
	runbook := &models.Type{
		ID: "type-1", OrganizationID: testAuthzOrgID, ResourceType: "artifacts", Slug: "runbook", Name: "Runbook",
	}

	t.Run("list", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleAdmin)
		h.typeRepo.EXPECT().List(mock.Anything, testAuthzOrgID, "artifacts").Return([]models.Type{*runbook}, nil)
		got, err := h.types.List(ctx, testAuthzUserID, testAuthzOrgID, "artifacts")
		require.NoError(t, err)
		assert.Equal(t, []models.Type{*runbook}, got)
		_, err = h.types.List(ctx, testAuthzUserID, testAuthzOrgID, "prompts")
		require.ErrorIs(t, err, ErrTypeResourceTypeUnsupported)
	})

	t.Run("create", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleAdmin)
		h.typeRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(tp *models.Type) bool {
			return tp.OrganizationID == testAuthzOrgID && tp.TeamID == "" && tp.Slug == "runbook" && tp.CreatedBy == testAuthzUserID
		})).Run(func(_ context.Context, tp *models.Type) { tp.ID = "type-1" }).Return(nil)
		got, err := h.types.Create(ctx, orgTypeParams())
		require.NoError(t, err)
		assert.Equal(t, "type-1", got.ID)
		requireOrgSettingsEvent(t, h.events, "Custom types", "custom_types", string(teamSettingsActionCreate))
	})

	t.Run("create refuses bad input", func(t *testing.T) {
		for want, change := range map[error]func(p *CreateOrganizationTypeParams){
			ErrTypeResourceTypeUnsupported: func(p *CreateOrganizationTypeParams) { p.ResourceType = "prompts" },
			ErrTypeSlugInvalid:             func(p *CreateOrganizationTypeParams) { p.Slug = "Run Book" },
			ErrTypeNameRequired:            func(p *CreateOrganizationTypeParams) { p.Name = "" },
		} {
			h := newOrgDefinitions(t, models.OrganizationRoleAdmin)
			params := orgTypeParams()
			change(&params)
			_, err := h.types.Create(ctx, params)
			require.ErrorIs(t, err, want)
		}
	})

	t.Run("create passes a repository refusal on, unaudited", func(t *testing.T) {
		for stored, want := range map[error]error{
			repositories.ErrTypeAlreadyExists:    repositories.ErrTypeAlreadyExists,
			repositories.ErrOrganizationNotFound: ErrOrganizationNotFound,
		} {
			h := newOrgDefinitions(t, models.OrganizationRoleAdmin)
			h.typeRepo.EXPECT().Create(mock.Anything, mock.Anything).Return(stored)
			_, err := h.types.Create(ctx, orgTypeParams())
			require.ErrorIs(t, err, want)
			assert.Empty(t, h.events.got)
		}
	})

	t.Run("delete", func(t *testing.T) {
		h := newOrgDefinitions(t, models.OrganizationRoleAdmin)
		h.typeRepo.EXPECT().DeleteCustom(mock.Anything, testAuthzOrgID, "type-1", "general").Return(runbook, 5, nil).Once()
		require.NoError(t, h.types.Delete(ctx, testAuthzUserID, testAuthzOrgID, "type-1"))
		event := requireOrgSettingsEvent(t, h.events, "Custom types", "custom_types", string(teamSettingsActionDelete))
		assert.Contains(t, fmt.Sprint(event.Metadata), "reassigned_count:5")

		h.typeRepo.EXPECT().DeleteCustom(mock.Anything, testAuthzOrgID, "type-1", "general").
			Return(nil, 0, repositories.ErrTypeNotFound).Once()
		require.ErrorIs(t, h.types.Delete(ctx, testAuthzUserID, testAuthzOrgID, "type-1"), repositories.ErrTypeNotFound)
		h.events.only(t)
	})
}
