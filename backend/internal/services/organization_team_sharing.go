package services

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Validation errors of OrganizationTeamSharingService (#1705).
var (
	ErrTeamSharingInvalidMode         = errors.New("sharing mode must be off, all, or selected")
	ErrTeamSharingTargetsNotAllowed   = errors.New("target_team_ids must be empty unless mode is selected")
	ErrTeamSharingTargetsRequired     = errors.New("target_team_ids must name at least one team when mode is selected")
	ErrTeamSharingDuplicateTargets    = errors.New("target_team_ids must not contain duplicate team IDs")
	ErrTeamSharingSelfTarget          = errors.New("a team cannot be shared with itself")
	ErrTeamSharingPersonalSource      = errors.New("a personal workspace cannot be shared")
	ErrTeamSharingPersonalTarget      = errors.New("a personal workspace cannot be a sharing target")
	ErrTeamSharingTargetNotFound      = errors.New("every target team must belong to this organization")
	ErrTeamSharingLegacyEmbeddingProv = errors.New(
		"cannot enable sharing while the source team or a receiving team still uses a legacy team-level embedding provider",
	)
)

// Audit metadata keys for organization.team.sharing_updated (#1705).
const (
	auditMetaSharingMode            = "mode"
	auditMetaSharingTargets         = "target_team_ids"
	auditMetaSharingPreviousMode    = "previous_mode"
	auditMetaSharingPreviousTargets = "previous_target_team_ids"
)

// OrganizationTeamSharingServiceInterface manages intra-organization read-only
// sharing of a team (#1705). Every operation requires org.team.manage.
type OrganizationTeamSharingServiceInterface interface {
	// Get returns the current sharing configuration for teamID in organizationID.
	Get(ctx context.Context, userID, organizationID, teamID string) (*models.TeamSharing, error)

	// Update replaces who teamID is shared with inside organizationID and writes
	// one organization audit event when the configuration changes.
	Update(
		ctx context.Context, userID, organizationID, teamID string,
		mode models.TeamSharingMode, targetTeamIDs []string,
	) (*models.TeamSharing, error)
}

// OrganizationTeamSharingService implements OrganizationTeamSharingServiceInterface.
type OrganizationTeamSharingService struct {
	shares repositories.TeamShareRepository
	authz  OrganizationAuthorizationServiceInterface
	audit  audit.Recorder
}

var _ OrganizationTeamSharingServiceInterface = (*OrganizationTeamSharingService)(nil)

// NewOrganizationTeamSharingService creates the service; a nil recorder audits nothing.
func NewOrganizationTeamSharingService(
	shares repositories.TeamShareRepository,
	authorizer OrganizationAuthorizationServiceInterface,
	recorder audit.Recorder,
) *OrganizationTeamSharingService {
	return &OrganizationTeamSharingService{
		shares: shares,
		authz:  authorizer,
		audit:  recorder,
	}
}

// Get implements OrganizationTeamSharingServiceInterface.
func (s *OrganizationTeamSharingService) Get(
	ctx context.Context, userID, organizationID, teamID string,
) (*models.TeamSharing, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationTeamManage); err != nil {
		return nil, err
	}
	sharing, err := s.shares.GetForTeam(ctx, organizationID, teamID)
	if err != nil {
		return nil, mapTeamSharingRepoError(err)
	}
	return sharing, nil
}

// Update implements OrganizationTeamSharingServiceInterface.
func (s *OrganizationTeamSharingService) Update(
	ctx context.Context, userID, organizationID, teamID string,
	mode models.TeamSharingMode, targetTeamIDs []string,
) (*models.TeamSharing, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationTeamManage); err != nil {
		return nil, err
	}
	if err := validateTeamSharingInput(teamID, mode, targetTeamIDs); err != nil {
		return nil, err
	}
	change, err := s.shares.Replace(ctx, organizationID, teamID, userID, mode, targetTeamIDs)
	if err != nil {
		return nil, mapTeamSharingRepoError(err)
	}
	if change.Changed {
		s.recordSharingChange(ctx, userID, organizationID, teamID, change)
	}
	return &change.Current, nil
}

func validateTeamSharingInput(teamID string, mode models.TeamSharingMode, targetTeamIDs []string) error {
	if !mode.IsValid() {
		return ErrTeamSharingInvalidMode
	}
	if mode != models.TeamSharingModeSelected {
		if len(targetTeamIDs) > 0 {
			return ErrTeamSharingTargetsNotAllowed
		}
		return nil
	}
	if len(targetTeamIDs) == 0 {
		return ErrTeamSharingTargetsRequired
	}
	seen := make(map[string]struct{}, len(targetTeamIDs))
	for _, targetID := range targetTeamIDs {
		if targetID == teamID {
			return ErrTeamSharingSelfTarget
		}
		if _, dup := seen[targetID]; dup {
			return ErrTeamSharingDuplicateTargets
		}
		seen[targetID] = struct{}{}
	}
	return nil
}

func mapTeamSharingRepoError(err error) error {
	switch {
	case errors.Is(err, repositories.ErrOrganizationNotFound):
		return ErrOrganizationNotFound
	case errors.Is(err, repositories.ErrTeamSharePersonalSource):
		return ErrTeamSharingPersonalSource
	case errors.Is(err, repositories.ErrTeamSharePersonalTarget):
		return ErrTeamSharingPersonalTarget
	case errors.Is(err, repositories.ErrTeamShareSelfTarget):
		return ErrTeamSharingSelfTarget
	case errors.Is(err, repositories.ErrTeamShareTargetsRequired):
		return ErrTeamSharingTargetsRequired
	case errors.Is(err, repositories.ErrTeamShareTargetNotFound):
		return ErrTeamSharingTargetNotFound
	case errors.Is(err, repositories.ErrTeamShareLegacyEmbeddingProvider):
		return ErrTeamSharingLegacyEmbeddingProv
	case errors.Is(err, repositories.ErrTeamNotFound):
		return repositories.ErrTeamNotFound
	}
	return fmt.Errorf("team sharing operation failed: %w", err)
}

func (s *OrganizationTeamSharingService) recordSharingChange(
	ctx context.Context, userID, organizationID, teamID string, change *models.TeamSharingChange,
) {
	targets := nonNilCopy(change.Current.TargetTeamIDs)
	previousTargets := nonNilCopy(change.Previous.TargetTeamIDs)
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation:      models.AuditOpOrganizationTeamSharingUpdated,
		Actor:          auditActorID(userID),
		OrganizationID: organizationID,
		TeamID:         teamID,
		TeamName:       change.SourceTeamName,
		ResourceType:   models.AuditResourceTypeTeam,
		ResourceID:     teamID,
		ResourceName:   change.SourceTeamName,
		Metadata: map[string]any{
			auditMetaSharingMode:            string(change.Current.Mode),
			auditMetaSharingTargets:         targets,
			auditMetaSharingPreviousMode:    string(change.Previous.Mode),
			auditMetaSharingPreviousTargets: previousTargets,
		},
	})
}

func nonNilCopy(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return slices.Clone(in)
}
