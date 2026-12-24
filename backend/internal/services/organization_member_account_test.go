package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/contextkeys"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/repositories/mocks"
)

const (
	memberTestCaller = "caller"
	memberTestTarget = "target"
	memberTestEmail  = "target@example.com"
)

// memberLinks is an AccountLinkMailerInterface that records the member links it
// is asked to email.
type memberLinks struct {
	AccountLinkMailerInterface
	purposes []string
	err      error
}

func (m *memberLinks) EmailMemberLink(_ context.Context, userID, purpose string) (time.Time, error) {
	if m.err != nil {
		return time.Time{}, m.err
	}
	m.purposes = append(m.purposes, userID+":"+purpose)
	return time.Unix(60, 0), nil
}

// memberAdmins is an InstanceAdminResolver whose answers a test sets.
type memberAdmins struct {
	InstanceAdminResolver
	admin, root bool
	err         error
}

func (a *memberAdmins) IsInstanceAdmin(context.Context, *models.User) (bool, error) {
	return a.admin, a.err
}
func (a *memberAdmins) IsRootAdmin(string) bool { return a.root }

type memberPolicy struct {
	channelPolicy
	passwordsOff bool
}

func (p *memberPolicy) Policy(context.Context) (models.InstanceAuthPolicy, error) {
	return models.InstanceAuthPolicy{PasswordLoginEnabled: !p.passwordsOff}, nil
}

type memberAccountFixture struct {
	roles    map[string]models.OrganizationRole
	insights *mocks.MockOrganizationMemberInsightsRepository
	links    *memberLinks
	admins   *memberAdmins
	policy   *memberPolicy
	pending  bool
	audit    *auditEvents
	svc      *OrganizationMemberAccountService
}

// newMemberAccount is an organization whose caller is an admin and whose target
// is a plain member with a password.
func newMemberAccount(t *testing.T) *memberAccountFixture {
	t.Helper()
	f := &memberAccountFixture{
		roles:    map[string]models.OrganizationRole{memberTestCaller: roleAdmin, memberTestTarget: roleMember},
		insights: mocks.NewMockOrganizationMemberInsightsRepository(t),
		links:    &memberLinks{}, admins: &memberAdmins{}, audit: &auditEvents{},
		policy: &memberPolicy{channelPolicy: channelPolicy{channel: PasswordResetByEmail}},
	}
	members := mocks.NewMockOrganizationRepository(t)
	members.EXPECT().GetMember(mock.Anything, "org", mock.Anything).RunAndReturn(
		func(_ context.Context, _, userID string) (*models.OrganizationMember, error) {
			role, ok := f.roles[userID]
			if !ok {
				return nil, repositories.ErrOrganizationMemberNotFound
			}
			return &models.OrganizationMember{UserID: userID, Role: role}, nil
		}).Maybe()
	members.EXPECT().GetMemberDetail(mock.Anything, "org", mock.Anything).RunAndReturn(
		func(_ context.Context, _, userID string) (*models.OrganizationMemberDetail, error) {
			role, ok := f.roles[userID]
			if !ok {
				return nil, repositories.ErrOrganizationMemberNotFound
			}
			return &models.OrganizationMemberDetail{UserID: userID, Role: role, Email: memberTestEmail}, nil
		}).Maybe()
	users := mocks.NewMockUserRepository(t)
	users.EXPECT().GetByID(mock.Anything, memberTestTarget).
		Return(&models.User{ID: memberTestTarget, Email: memberTestEmail}, nil).Maybe()
	f.insights.EXPECT().IsPendingSetup(mock.Anything, memberTestTarget).
		RunAndReturn(func(context.Context, string) (bool, error) { return f.pending, nil }).Maybe()
	f.svc = NewOrganizationMemberAccountService(OrganizationMemberAccountDeps{
		Organizations: members, Insights: f.insights, Users: users,
		Authorizer: NewOrganizationAuthorizationService(members, nil),
		Admins:     f.admins, Policy: f.policy, Mailer: f.links, Recorder: f.audit,
	})
	return f
}

// calls runs every method and returns its error.
func (f *memberAccountFixture) calls(ctx context.Context, caller, organizationID, target string) map[string]error {
	out := map[string]error{}
	_, out["profile"] = f.svc.GetProfile(ctx, caller, organizationID, target)
	_, out["insights"] = f.svc.GetInsights(ctx, caller, organizationID, target)
	_, out["creation"] = f.svc.GetCreationMetrics(ctx, caller, organizationID, target, AdminTimeseriesQuery{})
	_, out["access"] = f.svc.GetAccessMetrics(ctx, caller, organizationID, target, AdminTimeseriesQuery{})
	_, out["setup"] = f.svc.EmailLink(ctx, caller, organizationID, target, models.AccountTokenPurposeSetup)
	_, out["reset"] = f.svc.EmailLink(ctx, caller, organizationID, target, models.AccountTokenPurposeReset)
	return out
}

// TestOrganizationMemberAccount_Access: the insights mock has no expectations
// for the reads, so a refusal that came after one would fail the test.
func TestOrganizationMemberAccount_Access(t *testing.T) {
	bound := contextkeys.WithCredentialOrganization(context.Background(), "another-org")
	for name, tc := range map[string]struct {
		ctx            context.Context
		caller, target string
		callerRole     models.OrganizationRole
		want           error
	}{
		"a plain member may not":            {context.Background(), memberTestCaller, memberTestTarget, roleMember, ErrPermissionDenied},
		"an outsider sees no organization":  {context.Background(), "outsider", memberTestTarget, roleAdmin, ErrOrganizationNotFound},
		"a key of another organization too": {bound, memberTestCaller, memberTestTarget, roleOwner, ErrOrganizationNotFound},
		"someone else is not a member": {
			context.Background(), memberTestCaller, "stranger", roleOwner, repositories.ErrOrganizationMemberNotFound,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMemberAccount(t)
			f.roles[memberTestCaller] = tc.callerRole
			for call, err := range f.calls(tc.ctx, tc.caller, "org", tc.target) {
				require.ErrorIs(t, err, tc.want, call)
			}
			assert.Empty(t, f.links.purposes)
			assert.Empty(t, f.audit.got)
		})
	}
}

func TestOrganizationMemberAccount_Reads(t *testing.T) {
	ctx := context.Background()
	f := newMemberAccount(t)
	f.pending = true
	teams := []models.OrganizationMemberTeam{{ID: "t", Name: "Team", Role: models.TeamMemberRoleAdmin}}
	f.insights.EXPECT().ListTeams(mock.Anything, "org", memberTestTarget).Return(teams, nil)
	project, projectName := "p", "Secret project"
	f.insights.EXPECT().GetResourceCounts(mock.Anything, "org", memberTestTarget).
		Return([]models.AdminUserResourceCountRow{
			{ResourceType: "prompt", TeamID: "t", TeamName: "Team", ProjectID: &project, ProjectName: &projectName, Count: 2},
			{ResourceType: "agent", TeamID: "t", TeamName: "Team", Count: 1},
		}, nil)

	profile, err := f.svc.GetProfile(ctx, memberTestCaller, "org", memberTestTarget)
	require.NoError(t, err)
	assert.Equal(t, memberTestEmail, profile.Member.Email)
	assert.Equal(t, teams, profile.Teams)
	assert.True(t, profile.NeedsSetup)

	insights, err := f.svc.GetInsights(ctx, memberTestCaller, "org", memberTestTarget)
	require.NoError(t, err)
	assert.EqualValues(t, 3, insights.Totals.Total)
	require.Len(t, insights.Teams, 1)
	assert.EqualValues(t, 2, insights.Teams[0].Counts.Prompts)
	assert.Empty(t, insights.Teams[0].Projects, "project names are not the organization's to show")

	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	to := day.AddDate(0, 0, 2)
	q := AdminTimeseriesQuery{From: &day, To: &to}
	f.insights.EXPECT().GetCreationSeries(mock.Anything, "org", memberTestTarget, day, to, adminGranularityDay).
		Return([]models.AdminGrowthCount{{Entity: "prompt", Bucket: day, Count: 4}}, nil)
	f.insights.EXPECT().GetAccessBySourceSeries(mock.Anything, "org", memberTestTarget, day, to, adminGranularityDay).
		Return([]models.AdminSourcePoint{{Bucket: day, Source: "mcp", Count: 5}}, nil)
	creation, err := f.svc.GetCreationMetrics(ctx, memberTestCaller, "org", memberTestTarget, q)
	require.NoError(t, err)
	require.Len(t, creation.Series, 2, "every bucket is present")
	assert.EqualValues(t, 4, creation.Series[0].Prompts)
	access, err := f.svc.GetAccessMetrics(ctx, memberTestCaller, "org", memberTestTarget, q)
	require.NoError(t, err)
	assert.Equal(t, []models.AdminSourcePoint{
		{Bucket: day, Source: "mcp", Count: 5}, {Bucket: day.AddDate(0, 0, 1), Source: "mcp"},
	}, access.AccessBySource)

	var rangeErr *ErrAdminTimeseriesRange
	backwards := AdminTimeseriesQuery{From: &to, To: &day}
	_, err = f.svc.GetCreationMetrics(ctx, memberTestCaller, "org", memberTestTarget, backwards)
	require.ErrorAs(t, err, &rangeErr)
	_, err = f.svc.GetAccessMetrics(ctx, memberTestCaller, "org", memberTestTarget, backwards)
	require.ErrorAs(t, err, &rangeErr)
}

func TestOrganizationMemberAccount_EmailLink(t *testing.T) {
	const setup, reset = models.AccountTokenPurposeSetup, models.AccountTokenPurposeReset
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		arrange func(f *memberAccountFixture)
		target  string
		purpose string
		want    error
		// audited is a failure that leaves an event all the same.
		audited bool
	}{
		"a reset link": {purpose: reset},
		"a setup link for an account without a way in": {arrange: func(f *memberAccountFixture) { f.pending = true }, purpose: setup},
		"an owner may do it for an owner": {arrange: func(f *memberAccountFixture) {
			f.roles[memberTestCaller], f.roles[memberTestTarget] = roleOwner, roleOwner
		}, purpose: reset},
		"an admin may not": {arrange: func(f *memberAccountFixture) {
			f.roles[memberTestTarget] = roleOwner
		}, purpose: reset, want: ErrOrganizationLinkOwnerOnly},
		"nobody for themselves": {target: memberTestCaller, purpose: reset, want: ErrOrganizationLinkOwnAccount},
		"password sign-in off": {arrange: func(f *memberAccountFixture) {
			f.policy.passwordsOff = true
		}, purpose: reset, want: ErrAdminLocalSignInOff},
		"no instance email": {arrange: func(f *memberAccountFixture) {
			f.policy.channel = PasswordResetByAdmin
		}, purpose: reset, want: ErrAccountEmailUnavailable},
		"an instance admin": {arrange: func(f *memberAccountFixture) {
			f.admins.admin = true
		}, purpose: reset, want: ErrAccountLinkIneligible},
		"an unverified root admin address": {arrange: func(f *memberAccountFixture) {
			f.admins.root, f.pending = true, true
		}, purpose: setup, want: ErrAccountLinkIneligible},
		"an unknown admin status fails closed": {arrange: func(f *memberAccountFixture) {
			f.admins.err = boom
		}, purpose: reset, want: boom},
		"setup for an account that can sign in": {purpose: setup, want: ErrAccountLinkIneligible},
		"reset for an account without a way in": {arrange: func(f *memberAccountFixture) {
			f.pending = true
		}, purpose: reset, want: ErrAccountLinkIneligible},
		"too soon": {arrange: func(f *memberAccountFixture) {
			f.links.err = ErrAccountLinkTooRecent
		}, purpose: reset, want: ErrAccountLinkTooRecent},
		"a failed send": {arrange: func(f *memberAccountFixture) {
			f.links.err = boom
		}, purpose: reset, want: boom, audited: true},
		"an unknown purpose": {purpose: "other", want: ErrInvalidAccountTokenRequest},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMemberAccount(t)
			if tc.arrange != nil {
				tc.arrange(f)
			}
			target := memberTestTarget
			if tc.target != "" {
				target = tc.target
			}

			expiresAt, err := f.svc.EmailLink(context.Background(), memberTestCaller, "org", target, tc.purpose)

			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.Empty(t, f.links.purposes)
				if tc.audited {
					assert.Equal(t, models.AuditOutcomeFailure, f.audit.only(t).Outcome)
				} else {
					assert.Empty(t, f.audit.got)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, time.Unix(60, 0), expiresAt)
			assert.Equal(t, []string{memberTestTarget + ":" + tc.purpose}, f.links.purposes)
			event := f.audit.only(t)
			assert.Equal(t, models.AuditOpAuthLocalCredentialResetLinkIssued, event.Operation)
			assert.Equal(t, "org", event.OrganizationID)
			assert.Equal(t, memberTestTarget, event.ResourceID)
			assert.Equal(t, tc.purpose, event.Metadata["purpose"])
			require.NotNil(t, event.Actor)
			assert.Equal(t, memberTestCaller, *event.Actor.UserID)
		})
	}
}
