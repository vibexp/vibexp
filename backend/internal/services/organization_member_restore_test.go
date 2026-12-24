package services

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// removedState is a removed member as the repository fake holds them.
type removedState struct {
	role        models.OrganizationRole
	err         error              // what the repository reports about their state, if anything
	transferred bool               // their workspace is gone
	event       *models.AuditEvent // stored with the transfer
}

// Prepare implements audit.Preparer as the real recorder does, minus the lookups.
func (a *auditEvents) Prepare(_ context.Context, e audit.Event) (*models.AuditEvent, error) {
	if a.prepareErr != nil {
		return nil, a.prepareErr
	}
	metadata, err := json.Marshal(e.Metadata)
	return &models.AuditEvent{
		Operation: e.Operation, ActorUserID: e.Actor.UserID, OrganizationID: &e.OrganizationID,
		ResourceType: &e.ResourceType, Metadata: metadata,
	}, err
}

// newRemovedMembers is newOrgMembers plus removed members, behind
// RestoreMember and TransferMemberWorkspace fakes that run the check as the
// real repository does: before the state.
func newRemovedMembers(t *testing.T, removed map[string]*removedState) *orgMembers {
	t.Helper()
	f := newOrgMembers(t, map[string]models.OrganizationRole{
		"owner": roleOwner, "admin": roleAdmin, "member": roleMember,
	})
	lookup := func(userID string, check repositories.OrganizationRemovedMemberCheck, actors ...string) (
		*removedState, error,
	) {
		state, ok := removed[userID]
		if !ok {
			if _, active := f.roles[userID]; !active {
				return nil, repositories.ErrOrganizationMemberNotFound
			}
			state = &removedState{role: f.roles[userID], err: repositories.ErrOrganizationMemberActive}
		}
		current := map[string]models.OrganizationRole{}
		for _, id := range actors {
			if role, ok := f.roles[id]; ok {
				current[id] = role
			}
		}
		if err := check(current, state.role); err != nil {
			return nil, err
		}
		return state, state.err
	}
	f.repo.EXPECT().RestoreMember(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, r repositories.OrganizationMemberRestore, check repositories.OrganizationRemovedMemberCheck,
		) (*models.RestoredOrganizationMember, error) {
			assert.Equal(t, models.PersonalTeamSlug, r.Workspace.Slug)
			state, err := lookup(r.UserID, check, r.ActorID)
			if err != nil {
				return nil, err
			}
			f.roles[r.UserID] = state.role
			delete(removed, r.UserID)
			return &models.RestoredOrganizationMember{
				Email: r.UserID + "@example.com", Role: state.role, WorkspaceID: "ws", WorkspaceCreated: state.transferred,
			}, nil
		}).Maybe()
	f.repo.EXPECT().TransferMemberWorkspace(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, tr repositories.OrganizationWorkspaceTransfer,
			check repositories.OrganizationRemovedMemberCheck,
		) (*models.OrganizationTeam, error) {
			state, err := lookup(tr.UserID, check, tr.ActorID, tr.OwnerID)
			if err != nil {
				return nil, err
			}
			if state.transferred {
				return nil, repositories.ErrOrganizationWorkspaceTransferred
			}
			state.transferred, state.event = true, tr.Event
			return &models.OrganizationTeam{
				ID: "ws", Name: tr.Name, Slug: tr.Slug, OwnerID: tr.OwnerID, MemberCount: 1,
			}, nil
		}).Maybe()
	f.teams.EXPECT().IsSlugTaken(mock.Anything, "org", mock.Anything, "").RunAndReturn(
		func(_ context.Context, _, slug, _ string) (bool, error) { return slug == "notes", nil }).Maybe()
	return f
}

func eventsOf(recorded *auditEvents, op models.AuditOperation) []audit.Event {
	var events []audit.Event
	for _, event := range recorded.got {
		if event.Operation == op {
			events = append(events, event)
		}
	}
	return events
}

func TestOrganizationMember_RestoreMember(t *testing.T) {
	tests := []struct {
		name          string
		actor, target string
		state         *removedState
		wantErr       error
		wantCreated   bool
	}{
		{name: "an admin restores a member", actor: "admin", target: "gone", state: &removedState{role: roleMember}},
		{name: "an owner restores an owner", actor: "owner", target: "gone", state: &removedState{role: roleOwner}},
		{
			name: "a transferred workspace is replaced with a new one", actor: "admin", target: "gone",
			state: &removedState{role: roleMember, transferred: true}, wantCreated: true,
		},
		{
			name: "an admin cannot restore an owner", actor: "admin", target: "gone",
			state: &removedState{role: roleOwner}, wantErr: ErrOrganizationOwnerOnly,
		},
		{
			name: "past the purge date", actor: "admin", target: "gone",
			state:   &removedState{role: roleMember, err: repositories.ErrOrganizationMemberPurgeDue},
			wantErr: repositories.ErrOrganizationMemberPurgeDue,
		},
		{name: "an active member", actor: "admin", target: "member", wantErr: repositories.ErrOrganizationMemberActive},
		{name: "never a member", actor: "admin", target: "stranger", wantErr: repositories.ErrOrganizationMemberNotFound},
		{name: "a member may not restore", actor: "member", target: "gone", state: &removedState{role: roleMember}, wantErr: ErrPermissionDenied},
		{name: "a non-member gets not found", actor: "stranger", target: "gone", state: &removedState{role: roleMember}, wantErr: ErrOrganizationNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			removed := map[string]*removedState{}
			if tt.state != nil {
				removed[tt.target] = tt.state
			}
			f := newRemovedMembers(t, removed)

			member, err := f.svc.RestoreMember(context.Background(), tt.actor, "org", tt.target)

			events := eventsOf(f.audit, models.AuditOpOrganizationMemberRestored)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, events)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.target, member.UserID)
			assert.Equal(t, tt.state.role, member.Role)
			require.Len(t, events, 1, "one audit event per restore")
			assert.Equal(t, tt.actor, *events[0].Actor.UserID)
			assert.Equal(t, "org", events[0].OrganizationID)
			assert.Equal(t, tt.target, events[0].ResourceID)
			assert.Equal(t, tt.wantCreated, events[0].Metadata["workspace_created"])
			assert.Equal(t, "ws", events[0].Metadata["workspace_id"])
		})
	}
}

func TestOrganizationMember_TransferMemberWorkspace(t *testing.T) {
	tests := []struct {
		name               string
		actor, owner, team string
		state              *removedState
		target             string
		wantErr            error
		wantOwner          string
		wantSlug           string
	}{
		{name: "to the caller", actor: "admin", team: "Jane's work", wantOwner: "admin", wantSlug: "janes-work"},
		{name: "to a named member", actor: "admin", owner: "member", team: "Jane", wantOwner: "member", wantSlug: "jane"},
		{name: "a taken slug gets a suffix", actor: "owner", team: "Notes", wantOwner: "owner", wantSlug: "notes-1"},
		{name: "already transferred", actor: "admin", team: "X", state: &removedState{role: roleMember, transferred: true}, wantErr: repositories.ErrOrganizationWorkspaceTransferred},
		{name: "past the purge date", actor: "admin", team: "X", state: &removedState{role: roleMember, err: repositories.ErrOrganizationMemberPurgeDue}, wantErr: repositories.ErrOrganizationMemberPurgeDue},
		{name: "an active member", actor: "admin", team: "X", target: "member", wantErr: repositories.ErrOrganizationMemberActive},
		{name: "the owner must be a member", actor: "admin", owner: "stranger", team: "X", wantErr: ErrInvalidTeamOwner},
		{name: "the owner cannot be the removed person", actor: "admin", owner: "gone", team: "X", wantErr: ErrInvalidTeamOwner},
		{name: "a member may not transfer", actor: "member", team: "X", wantErr: ErrPermissionDenied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := tt.target
			if target == "" {
				target = "gone"
			}
			state := tt.state
			if state == nil {
				state = &removedState{role: roleMember}
			}
			f := newRemovedMembers(t, map[string]*removedState{"gone": state})

			team, err := f.svc.TransferMemberWorkspace(context.Background(), tt.actor, "org", target, tt.owner, tt.team)

			assert.Empty(t, eventsOf(f.audit, models.AuditOpOrganizationWorkspaceTransferred),
				"the event is stored with the transfer, never on its own")
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, state.event)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOwner, team.OwnerID)
			assert.Equal(t, tt.wantSlug, team.Slug)
			wantRole := authz.RoleManager
			if tt.wantOwner == tt.actor {
				wantRole = models.TeamMemberRoleOwner
			}
			assert.Equal(t, authz.RolePermissionStrings(wantRole), team.Permissions,
				"the caller owns a workspace transferred to them and manages one transferred to someone else")
			require.NotNil(t, state.event)
			assert.Equal(t, models.AuditOpOrganizationWorkspaceTransferred, state.event.Operation)
			assert.Equal(t, tt.actor, *state.event.ActorUserID)
			assert.Equal(t, "org", *state.event.OrganizationID)
			assert.JSONEq(t, `{"target_user_id":"gone","owner_id":"`+tt.wantOwner+`"}`, string(state.event.Metadata))

			_, err = f.svc.TransferMemberWorkspace(context.Background(), tt.actor, "org", target, tt.owner, tt.team)
			require.ErrorIs(t, err, repositories.ErrOrganizationWorkspaceTransferred, "a second transfer is refused")
		})
	}
}

// Without its event a transfer would show the workspace's private past to the
// organization's admins, so it does not happen.
func TestOrganizationMember_TransferNeedsItsAuditEvent(t *testing.T) {
	state := &removedState{role: roleMember}
	f := newRemovedMembers(t, map[string]*removedState{"gone": state})
	f.audit.prepareErr = errors.New("audit down")

	_, err := f.svc.TransferMemberWorkspace(context.Background(), "admin", "org", "gone", "", "Notes")

	require.ErrorIs(t, err, f.audit.prepareErr)
	assert.False(t, state.transferred)
}

// Listing removed members takes org.member.remove; the active directory does not.
func TestOrganizationMember_ListRemovedMembers(t *testing.T) {
	f := newOrgMembers(t, map[string]models.OrganizationRole{"admin": roleAdmin, "member": roleMember})
	filter := repositories.OrganizationMemberFilter{Limit: 5, Removed: true}
	page := []models.OrganizationMemberDetail{{UserID: "gone"}}
	f.repo.EXPECT().ListMemberDetails(mock.Anything, "org", filter).Return(page, 1, nil).Once()

	got, total, err := f.svc.ListMembers(context.Background(), "admin", "org", filter)
	require.NoError(t, err)
	assert.Equal(t, page, got)
	assert.Equal(t, 1, total)

	_, _, err = f.svc.ListMembers(context.Background(), "member", "org", filter)
	require.ErrorIs(t, err, ErrPermissionDenied)
	_, _, err = f.svc.ListMembers(context.Background(), "stranger", "org", filter)
	require.ErrorIs(t, err, ErrOrganizationNotFound)
}

// What the checks read under the lock can differ from what the first permission
// check saw.
func TestRemovedMemberChecks_UnderTheLock(t *testing.T) {
	restore := checkRestore("a")
	assert.ErrorIs(t, restore(map[string]models.OrganizationRole{}, roleMember), ErrPermissionDenied)
	assert.ErrorIs(t, restore(map[string]models.OrganizationRole{"a": roleMember}, roleMember), ErrPermissionDenied)
	assert.NoError(t, restore(map[string]models.OrganizationRole{"a": roleAdmin}, roleMember))

	transfer := checkTransfer("a", "b")
	assert.ErrorIs(t, transfer(map[string]models.OrganizationRole{"b": roleOwner}, roleMember), ErrPermissionDenied)
	assert.ErrorIs(t, transfer(map[string]models.OrganizationRole{"a": roleAdmin}, roleMember), ErrInvalidTeamOwner)
	assert.NoError(t, transfer(map[string]models.OrganizationRole{"a": roleAdmin, "b": roleMember}, roleMember))
}

// A member with no private workspace in the organization is restored without
// one, and the audit event names none.
func TestRestoreMetadata_WithoutAWorkspace(t *testing.T) {
	metadata := restoreMetadata("u", &models.RestoredOrganizationMember{Email: "u@example.com", Role: roleMember})
	assert.NotContains(t, metadata, "workspace_id")
	assert.Equal(t, false, metadata["workspace_created"])
	assert.Equal(t, "u@example.com", metadata[auditMetaTargetEmail])
}
