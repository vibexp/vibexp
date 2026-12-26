package services

import (
	"context"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/storage"
	"github.com/vibexp/vibexp/pkg/events"
)

const (
	adminDefaultListLimit = 20
	adminMaxListLimit     = 100
)

// AdminServiceInterface exposes instance-level administrative reads. It backs
// the /api/v1/admin surface (guarded by instance-admin auth at the transport
// layer) and is intentionally separate from the team-scoped services and from
// the machine-only BackofficeService.
type AdminServiceInterface interface {
	// GetInstanceCounts returns instance-wide totals for the top-level entities.
	GetInstanceCounts(ctx context.Context) (models.InstanceCounts, error)
	// CountTeamsWithSearchSettingsOverride returns how many teams store search
	// settings of their own, in effect or not.
	CountTeamsWithSearchSettingsOverride(ctx context.Context) (int, error)
	// CountTeamsWithAISummarySettingsOverride returns how many teams store AI
	// summary settings of their own, in effect or not.
	CountTeamsWithAISummarySettingsOverride(ctx context.Context) (int, error)
	// GetUserDetail returns one account with the organizations it belongs to, or
	// (nil, nil) when no user with that id exists (the handler maps that to 404).
	GetUserDetail(ctx context.Context, id string) (*models.AdminUserDetail, error)
	// LookupUser returns the account whose email address is exactly email, after
	// the normalisation sign-in applies, or (nil, nil) when no account has it:
	// there is no partial match.
	LookupUser(ctx context.Context, email string) (*models.AdminUserDetail, error)
	// GetDashboardOverview returns instance-wide totals, status/type breakdowns
	// and system health, stamped with the supplied app version.
	GetDashboardOverview(ctx context.Context, version string) (models.AdminDashboardOverview, error)
	// GetDashboardTimeseries returns gap-filled growth, sign-in and
	// access-by-source series for the requested range. An invalid range or
	// granularity yields *ErrAdminTimeseriesRange, which the handler maps to 400.
	GetDashboardTimeseries(
		ctx context.Context, q AdminTimeseriesQuery, window models.AdminDataWindow,
	) (models.AdminTimeseries, error)
	// SuspendUser blocks an account at every auth entry point. Returns
	// (nil, nil) for an unknown id (handler: 404); *ErrAdminSuspendSelf or
	// *ErrAdminSuspendInstanceAdmin for the two lockout guards, and
	// *ErrAdminAccountRetired for a retired account (handler: 409).
	SuspendUser(
		ctx context.Context, actingAdminID, targetID string, isInstanceAdmin InstanceAdminPredicate,
	) (*models.AdminUserDetail, error)
	// ReactivateUser restores a suspended account. Returns (nil, nil) for an
	// unknown id (handler: 404) and *ErrAdminAccountRetired for a retired
	// account (handler: 409).
	ReactivateUser(ctx context.Context, targetID string) (*models.AdminUserDetail, error)
	// UpdateUserName changes the only admin-editable user field and returns the
	// refreshed detail. (nil, nil) for an unknown id (handler: 404) and
	// *ErrAdminAccountRetired for a deleted account (handler: 409).
	UpdateUserName(ctx context.Context, targetID, name string) (*models.AdminUserDetail, error)
	// DeleteUser ends a user's account after the self, root-admin and
	// organization-owner guards. The shared teams the user owns pass to another
	// member of their organization and are listed in the result. Returns
	// (nil, nil) for an unknown id (handler: 404), and *ErrAdminDeleteSelf,
	// *ErrAdminDeleteInstanceAdmin, *ErrAdminDeleteOrganizationOwner,
	// *ErrAdminDeleteNoTeamOwner or *ErrAdminDeleteAlreadyDeleted (handler: 409)
	// when refused — in every refusal case nothing is deleted.
	DeleteUser(
		ctx context.Context, actingAdminID, targetID string, isInstanceAdmin InstanceAdminPredicate,
	) (*AdminDeletedUser, error)
	// CreateUser creates a user and publishes `user.created` so the personal
	// workspace and default project are provisioned by the same listener
	// self-signup uses. Returns *ErrAdminUserEmailTaken (handler: 409) when the
	// email is already registered.
	CreateUser(ctx context.Context, req AdminUserCreateRequest) (*models.AdminUserDetail, error)
	// ListProjects returns a page of projects matching the filters with pagination
	// metadata over the filtered set. filters.Page/Limit are clamped.
	ListProjects(
		ctx context.Context, filters repositories.AdminProjectFilters,
	) (models.AdminProjectList, error)
	// GetProjectDetail returns one project with its team, owner and resource
	// counts, or (nil, nil) when no project with that id exists (handler: 404).
	GetProjectDetail(ctx context.Context, id string) (*models.AdminProjectDetail, error)
	// GetProjectCreationMetrics returns the gap-filled per-type creation series
	// for a project; *ErrAdminTimeseriesRange for an invalid range (handler:
	// 400) and (nil, nil) for an unknown project.
	GetProjectCreationMetrics(
		ctx context.Context, id string, q AdminTimeseriesQuery,
	) (*models.AdminProjectCreationMetrics, error)
	// GetProjectAccessMetrics returns the gap-filled per-source access series
	// for a project; *ErrAdminTimeseriesRange for an invalid range (handler:
	// 400) and (nil, nil) for an unknown project.
	GetProjectAccessMetrics(
		ctx context.Context, id string, q AdminTimeseriesQuery,
	) (*models.AdminProjectAccessMetrics, error)
	// GetProjectConfig returns the freshness rules that apply to a project,
	// split into its own and the team-wide ones; (nil, nil) for an unknown
	// project.
	GetProjectConfig(ctx context.Context, id string) (*models.AdminProjectConfig, error)
}

// AdminService implements AdminServiceInterface.
//
// userRepo and eventPublisher exist only for user CREATION (#462): a new user
// must be provisioned by the same `user.created` listener self-signup uses, so
// this service needs to write the users row and publish that event. Everything
// else goes through adminRepo. Both may be nil in a read-only wiring; CreateUser
// reports a clear error rather than panicking.
//
// freshness exists only for the project configuration read (#1145), whose rules
// live behind FreshnessService.ListRules (no authz; instanceAdminMiddleware is
// the boundary). It may be nil in a wiring that never calls GetProjectConfig.
type AdminService struct {
	adminRepo      repositories.AdminRepository
	userRepo       repositories.UserRepository
	eventPublisher events.EventPublisher
	freshness      FreshnessServiceInterface
	// allowlist is the access allowlist a created user's address must satisfy
	// (#1434). Nil skips the check; the running server always sets it.
	allowlist AccessAllowlistResolver
	// teams and members add a created user to existing teams (#1436). Nil
	// refuses a request that names teams.
	teams   repositories.TeamRepository
	members repositories.TeamMemberRepository
	// organizations names the default organization, the one a created user
	// joins and whose teams they can therefore be added to (#1942).
	organizations repositories.OrganizationRepository
	// store holds the attachments of a deleted user's private workspace. Nil
	// means no attachment store is configured: then there is nothing to delete.
	store storage.ObjectStore
}

// NewAdminService creates a new AdminService.
func NewAdminService(
	adminRepo repositories.AdminRepository,
	userRepo repositories.UserRepository,
	eventPublisher events.EventPublisher,
	freshness FreshnessServiceInterface,
	opts ...AdminServiceOption,
) AdminServiceInterface {
	s := &AdminService{
		adminRepo:      adminRepo,
		userRepo:       userRepo,
		eventPublisher: eventPublisher,
		freshness:      freshness,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// AdminServiceOption customizes an AdminService at construction.
type AdminServiceOption func(*AdminService)

// WithAdminAccessAllowlist makes user creation reject an address the access
// allowlist does not admit. A nil resolver is ignored.
func WithAdminAccessAllowlist(allowlist AccessAllowlistResolver) AdminServiceOption {
	return func(s *AdminService) {
		if allowlist != nil {
			s.allowlist = allowlist
		}
	}
}

// WithAdminTeamAssignment lets user creation add the new user to existing
// teams (#1436).
func WithAdminTeamAssignment(
	teams repositories.TeamRepository, members repositories.TeamMemberRepository,
	organizations repositories.OrganizationRepository,
) AdminServiceOption {
	return func(s *AdminService) {
		s.teams, s.members, s.organizations = teams, members, organizations
	}
}

// WithAdminObjectStore sets the store that deleting a user removes the
// attachments of their private workspace from. A nil store is allowed.
func WithAdminObjectStore(store storage.ObjectStore) AdminServiceOption {
	return func(s *AdminService) { s.store = store }
}

// GetInstanceCounts returns instance-wide entity totals from the repository.
func (s *AdminService) GetInstanceCounts(ctx context.Context) (models.InstanceCounts, error) {
	return s.adminRepo.GetInstanceCounts(ctx)
}

// CountTeamsWithSearchSettingsOverride implements AdminServiceInterface.
func (s *AdminService) CountTeamsWithSearchSettingsOverride(ctx context.Context) (int, error) {
	return s.adminRepo.CountTeamsWithSearchSettingsOverride(ctx)
}

// CountTeamsWithAISummarySettingsOverride implements AdminServiceInterface.
func (s *AdminService) CountTeamsWithAISummarySettingsOverride(ctx context.Context) (int, error) {
	return s.adminRepo.CountTeamsWithAISummarySettingsOverride(ctx)
}

// clampAdminPage normalizes page/limit to safe bounds (page>=1, limit in
// [1, adminMaxListLimit], defaulting to adminDefaultListLimit).
func clampAdminPage(page, limit int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = adminDefaultListLimit
	} else if limit > adminMaxListLimit {
		limit = adminMaxListLimit
	}
	return page, limit
}

// GetUserDetail returns one account with the organizations it belongs to, or
// (nil, nil) when the user does not exist.
func (s *AdminService) GetUserDetail(ctx context.Context, id string) (*models.AdminUserDetail, error) {
	return s.adminRepo.GetUserDetail(ctx, id)
}

// LookupUser implements AdminServiceInterface. The address is normalised as at
// sign-in and compared whole: nothing here matches a part of an address, so
// the lookup cannot be used to list accounts. An empty address finds nobody.
func (s *AdminService) LookupUser(ctx context.Context, email string) (*models.AdminUserDetail, error) {
	email = models.NormalizeEmail(email)
	if email == "" {
		return nil, nil
	}
	return s.adminRepo.GetUserDetailByEmail(ctx, email)
}
