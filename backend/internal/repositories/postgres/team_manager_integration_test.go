//go:build integration

package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// managerAudit keeps the operations recorded, in order.
type managerAudit struct {
	mu         sync.Mutex
	operations []models.AuditOperation
}

func (a *managerAudit) Record(_ context.Context, e audit.Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.operations = append(a.operations, e.Operation)
}

// invitationMail stands in for sending an invitation email.
type invitationMail struct{ services.EmailServiceInterface }

func (invitationMail) SendTeamInvitation(
	context.Context, string, *models.TeamInvitation, string, string,
) error {
	return nil
}

type managedTeamFixture struct {
	audit                  *managerAudit
	invitations            *services.TeamInvitationService
	orgInvitations         *services.OrganizationInvitationService
	orgs                   repositories.OrganizationRepository
	teams                  repositories.TeamRepository
	members                repositories.TeamMemberRepository
	resolver               services.TeamAccessResolver
	service                *services.TeamService
	org                    *models.Organization
	team                   *models.Team
	owner, teammate, admin *models.User
}

// newManagedTeamFixture has a team with an owner and a member, and an
// organization admin who is in neither it nor any other team.
func newManagedTeamFixture(t *testing.T) *managedTeamFixture {
	t.Helper()
	resetIntegrationTables(t)
	ctx := context.Background()
	f := &managedTeamFixture{
		orgs: NewOrganizationRepository(integrationDB), teams: NewTeamRepository(integrationDB),
		members: NewTeamMemberRepository(integrationDB),
		owner:   createOrgTestUser(t, "owner"), teammate: createOrgTestUser(t, "teammate"),
		admin: createOrgTestUser(t, "admin"),
	}
	logger := slog.New(slog.DiscardHandler)
	f.resolver = services.NewTeamAccessResolver(f.members, services.WithTeamManagers(f.teams, f.orgs))
	authorizer := services.NewAuthorizationService(f.resolver, logger)
	users := NewUserRepository(integrationDB)
	f.audit = &managerAudit{}
	f.service = services.NewTeamService(f.orgs, f.teams, f.members, users, authorizer, logger, nil,
		services.WithTeamAuditRecorder(f.audit))
	orgInvitationRepo := NewOrganizationInvitationRepository(integrationDB)
	f.invitations = services.NewTeamInvitationService(services.TeamInvitationServiceDeps{
		InvitationRepo: NewTeamInvitationRepository(integrationDB), OrganizationInvitationRepo: orgInvitationRepo,
		TeamRepo: f.teams, TeamMemberRepo: f.members, UserRepo: users, EmailService: invitationMail{},
		Authz: authorizer, Cfg: &config.Config{}, Logger: logger, Audit: f.audit,
	})
	// What the invitation link endpoints use to accept what the team endpoint
	// sent (#1742).
	f.orgInvitations = services.NewOrganizationInvitationService(services.OrganizationInvitationServiceDeps{
		Invitations: orgInvitationRepo, Organizations: f.orgs, Teams: f.teams, Users: users,
		Audit: f.audit, Logger: logger,
	})

	var err error
	f.org, err = f.orgs.GetDefault(ctx)
	require.NoError(t, err)
	_, err = f.orgs.PromoteMemberToAdmin(ctx, f.org.ID, f.admin.ID)
	require.NoError(t, err)
	f.team = &models.Team{OrganizationID: f.org.ID, OwnerID: f.owner.ID, Name: "Acme", Slug: "acme"}
	require.NoError(t, f.teams.Create(ctx, f.team))
	f.join(t, f.teammate.ID, models.TeamMemberRoleMember)
	return f
}

func (f *managedTeamFixture) join(t *testing.T, userID string, role models.TeamMemberRole) {
	t.Helper()
	now := time.Now()
	require.NoError(t, f.members.Create(context.Background(), &models.TeamMember{
		TeamID: f.team.ID, UserID: userID, Role: role, CreatedAt: now, UpdatedAt: now,
	}))
}

func (f *managedTeamFixture) level(t *testing.T, userID, teamID string) services.TeamAccess {
	t.Helper()
	access, err := f.resolver.ResolveTeamAccess(context.Background(), userID, teamID)
	require.NoError(t, err)
	return access
}

func TestIntegrationTeamManager_Levels(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()
	outsider := createOrgTestUser(t, "outsider")
	private := &models.Team{
		OrganizationID: f.org.ID, OwnerID: f.owner.ID, Name: "Private Workspace",
		Slug: models.PersonalTeamSlug, IsPersonal: true,
	}
	require.NoError(t, f.teams.Create(ctx, private))

	assert.True(t, f.level(t, f.admin.ID, f.team.ID).IsManager())
	assert.Equal(t, services.TeamAccessNone, f.level(t, f.admin.ID, private.ID).Level, "a private workspace")
	assert.Equal(t, services.TeamAccessNone, f.level(t, outsider.ID, f.team.ID).Level, "no organization role")
}

func TestIntegrationTeamManager_SuspendedOrganization(t *testing.T) {
	f := newManagedTeamFixture(t)
	setStatus := func(status models.OrganizationStatus) {
		_, err := integrationDB.ExecContext(
			context.Background(), "UPDATE organizations SET status = $1 WHERE id = $2", status, f.org.ID)
		require.NoError(t, err)
	}
	// The default organization is shared by the whole suite.
	t.Cleanup(func() { setStatus(models.OrganizationStatusActive) })
	setStatus(models.OrganizationStatusSuspended)

	assert.Equal(t, services.TeamAccessNone, f.level(t, f.admin.ID, f.team.ID).Level)
}

// TestIntegrationTeamManager_DeletesATeamWithMembers covers what the service
// leaves to the schema: memberships go with the team, and it stops being
// anyone's default.
func TestIntegrationTeamManager_DeletesATeamWithMembers(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()
	users := NewUserRepository(integrationDB)
	require.NoError(t, users.UpdateDefaultTeamID(ctx, f.teammate.ID, f.team.ID))

	require.Error(t, f.service.DeleteTeam(ctx, f.owner.ID, f.team.ID), "the owner still has to empty it")
	require.NoError(t, f.service.DeleteTeam(ctx, f.admin.ID, f.team.ID))

	_, err := f.teams.GetByID(ctx, f.team.ID)
	require.ErrorIs(t, err, repositories.ErrTeamNotFound)
	left, err := f.members.GetByTeamID(ctx, f.team.ID)
	require.NoError(t, err)
	assert.Empty(t, left)
	teammate, err := users.GetByID(ctx, f.teammate.ID)
	require.NoError(t, err)
	assert.Nil(t, teammate.DefaultTeamID)
}

// TestIntegrationTeamManager_StaffsTheTeam covers re-staffing a team from
// outside it.
func TestIntegrationTeamManager_StaffsTheTeam(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()

	member, err := f.service.UpdateMemberRole(ctx, f.admin.ID, f.team.ID, f.teammate.ID, models.TeamMemberRoleAdmin)
	require.NoError(t, err)
	assert.Equal(t, "admin", member.Role)
	require.NoError(t, f.service.RemoveTeamMember(ctx, f.admin.ID, f.team.ID, f.teammate.ID))
	assert.Equal(t, services.TeamAccessNone, f.level(t, f.teammate.ID, f.team.ID).Level)

	sent, err := f.invitations.InviteMembers(
		ctx, f.admin.ID, f.team.ID, []string{f.teammate.Email}, models.TeamMemberRoleMember)
	require.NoError(t, err)
	require.Len(t, sent, 1)
	require.NoError(t, f.invitations.RevokeInvitation(ctx, f.admin.ID, f.team.ID, sent[0].ID))

	require.ErrorIs(t, f.service.RemoveTeamMember(ctx, f.admin.ID, f.team.ID, f.owner.ID),
		services.ErrCannotRemoveTeamOwner)
	assert.Equal(t, []models.AuditOperation{
		models.AuditOpTeamMemberRoleChanged, models.AuditOpTeamMemberRemoved,
		models.AuditOpOrganizationInviteSent, models.AuditOpOrganizationInviteRevoked,
	}, f.audit.operations)
}

// TestIntegrationTeamManager_JoiningMakesAnOrdinaryMember covers a manager who
// adds themselves: it is audited, and they hold the role they joined in.
func TestIntegrationTeamManager_JoiningMakesAnOrdinaryMember(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()

	sent, err := f.invitations.InviteMembers(
		ctx, f.admin.ID, f.team.ID, []string{f.admin.Email}, models.TeamMemberRoleMember)
	require.NoError(t, err)
	require.Len(t, sent, 1)
	assert.True(t, f.level(t, f.admin.ID, f.team.ID).IsManager(), "inviting is not joining")
	_, err = f.orgInvitations.Accept(ctx, f.admin.ID, sent[0].Token)
	require.NoError(t, err)

	access := f.level(t, f.admin.ID, f.team.ID)
	assert.True(t, access.IsMember())
	assert.Equal(t, models.TeamMemberRoleMember, access.Role)
	require.ErrorIs(t, f.service.DeleteTeam(ctx, f.admin.ID, f.team.ID), services.ErrPermissionDenied)
	assert.Equal(t, []models.AuditOperation{
		models.AuditOpOrganizationInviteSent, models.AuditOpOrganizationInviteAccepted,
	}, f.audit.operations)
}

// TestIntegrationTeamManager_AddsOrganizationMembers covers staffing from the
// directory by someone who is not in the team, and that it is all or nothing.
func TestIntegrationTeamManager_AddsOrganizationMembers(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()
	first, second, outsider := createOrgTestUser(t, "first"), createOrgTestUser(t, "second"), createOrgTestUser(t, "outsider")
	_, err := integrationDB.ExecContext(ctx, `
		UPDATE organization_members SET removed_at = NOW() WHERE organization_id = $1 AND user_id = $2`,
		f.org.ID, outsider.ID)
	require.NoError(t, err)
	add := func(ids ...string) ([]models.TeamMemberDetail, error) {
		return f.service.AddTeamMembers(ctx, f.admin.ID, f.team.ID, ids, models.TeamMemberRoleAdmin)
	}

	_, err = add(first.ID, outsider.ID)
	require.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
	_, err = add(first.ID, f.teammate.ID)
	require.ErrorIs(t, err, repositories.ErrTeamMemberExists)
	assert.Equal(t, services.TeamAccessNone, f.level(t, first.ID, f.team.ID).Level, "nobody is added on an error")
	assert.Empty(t, f.audit.operations)

	added, err := add(first.ID, second.ID)
	require.NoError(t, err)
	require.Len(t, added, 2)
	assert.Equal(t, first.Email, added[0].Email)
	assert.Equal(t, models.TeamMemberRoleAdmin, f.level(t, second.ID, f.team.ID).Role)
	assert.Equal(t, []models.AuditOperation{
		models.AuditOpTeamMemberAdded, models.AuditOpTeamMemberAdded,
	}, f.audit.operations)
}

// TestIntegrationTeamMembers_OverlappingAddsDoNotDeadlock adds the same people
// twice at once, in opposite orders.
func TestIntegrationTeamMembers_OverlappingAddsDoNotDeadlock(t *testing.T) {
	f := newManagedTeamFixture(t)
	ctx := context.Background()
	ids := make([]string, 0, 10)
	for i := range 10 {
		ids = append(ids, createOrgTestUser(t, fmt.Sprintf("overlap-%d", i)).ID)
	}
	reversed := slices.Clone(ids)
	slices.Reverse(reversed)

	for range 20 {
		results := make(chan error, 2)
		for _, order := range [][]string{ids, reversed} {
			go func() {
				_, err := f.service.AddTeamMembers(ctx, f.admin.ID, f.team.ID, order, models.TeamMemberRoleMember)
				results <- err
			}()
		}
		first, second := <-results, <-results
		if first == nil {
			first, second = second, first
		}
		require.NoError(t, second, "one of them wins")
		require.ErrorIs(t, first, repositories.ErrTeamMemberExists)
		_, err := integrationDB.ExecContext(ctx,
			"DELETE FROM team_members WHERE team_id = $1 AND user_id = ANY($2)", f.team.ID, pq.Array(ids))
		require.NoError(t, err)
	}
}
