//go:build integration

package postgres

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/config"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// managerAudit keeps the operations recorded, in order.
type managerAudit struct{ operations []models.AuditOperation }

func (a *managerAudit) Record(_ context.Context, e audit.Event) {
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
	f.invitations = services.NewTeamInvitationService(services.TeamInvitationServiceDeps{
		InvitationRepo: NewTeamInvitationRepository(integrationDB), TeamRepo: f.teams, TeamMemberRepo: f.members,
		UserRepo: users, EmailService: invitationMail{}, Authz: authorizer, Cfg: &config.Config{}, Logger: logger,
		Audit: f.audit,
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
	require.NoError(t, f.invitations.RevokeInvitation(ctx, f.admin.ID, sent[0].ID))

	require.ErrorIs(t, f.service.RemoveTeamMember(ctx, f.admin.ID, f.team.ID, f.owner.ID),
		services.ErrCannotRemoveTeamOwner)
	assert.Equal(t, []models.AuditOperation{
		models.AuditOpTeamMemberRoleChanged, models.AuditOpTeamMemberRemoved,
		models.AuditOpTeamInviteSent, models.AuditOpTeamInviteRevoked,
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
	_, err = f.invitations.AcceptInvitation(ctx, sent[0].Token, f.admin.ID)
	require.NoError(t, err)

	access := f.level(t, f.admin.ID, f.team.ID)
	assert.True(t, access.IsMember())
	assert.Equal(t, models.TeamMemberRoleMember, access.Role)
	require.ErrorIs(t, f.service.DeleteTeam(ctx, f.admin.ID, f.team.ID), services.ErrPermissionDenied)
	assert.Equal(t, []models.AuditOperation{
		models.AuditOpTeamInviteSent, models.AuditOpTeamInviteAccepted,
	}, f.audit.operations)
}
