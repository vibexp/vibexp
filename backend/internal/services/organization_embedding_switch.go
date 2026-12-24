package services

import (
	"context"
	"errors"

	"github.com/vibexp/vibexp/internal/authz"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// Metadata of the embedding switch audit events.
const (
	auditMetaProviderID = "provider_id"
	auditMetaModel      = "model"
	auditMetaReason     = "reason"
)

// GetSwitchOver implements OrganizationEmbeddingProviderServiceInterface.
func (s *OrganizationEmbeddingProviderService) GetSwitchOver(
	ctx context.Context, userID, organizationID string,
) (*models.EmbeddingSwitchOver, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	provider, err := s.repo.GetForOrganization(ctx, organizationID)
	if err != nil {
		return nil, embeddingSwitchError(err)
	}
	return s.switchOver(ctx, provider)
}

// StartSwitchOver implements OrganizationEmbeddingProviderServiceInterface.
func (s *OrganizationEmbeddingProviderService) StartSwitchOver(
	ctx context.Context, userID, organizationID string, teamIDs []string,
) (*models.EmbeddingSwitchOver, error) {
	if err := s.authz.Can(ctx, userID, organizationID, authz.OrganizationSettingsUpdate); err != nil {
		return nil, err
	}
	provider, started, err := s.switches.Start(ctx, organizationID, userID, teamIDs)
	if err != nil {
		return nil, embeddingSwitchError(err)
	}
	s.recordSwitchStart(ctx, userID, organizationID, provider, started)
	return s.switchOver(ctx, provider)
}

func (s *OrganizationEmbeddingProviderService) switchOver(
	ctx context.Context, provider *models.EmbeddingProvider,
) (*models.EmbeddingSwitchOver, error) {
	teams, err := s.switches.ListTeams(ctx, provider)
	if err != nil {
		return nil, err
	}
	return models.NewEmbeddingSwitchOver(provider, teams), nil
}

// recordSwitchStart names the teams, and only counts the private workspaces.
func (s *OrganizationEmbeddingProviderService) recordSwitchStart(
	ctx context.Context, userID, organizationID string, provider *models.EmbeddingProvider,
	started []models.EmbeddingSwitchTeam,
) {
	if len(started) == 0 {
		return
	}
	teamIDs := make([]string, 0, len(started))
	for i := range started {
		if !started[i].IsPersonal {
			teamIDs = append(teamIDs, started[i].TeamID)
		}
	}
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation:      models.AuditOpOrganizationEmbeddingSwitchStarted,
		Actor:          auditActorID(userID),
		OrganizationID: organizationID,
		ResourceType:   models.AuditResourceTypeOrganizationSettings,
		ResourceName:   organizationSettingsLabelEmbeddingProvider,
		Metadata: map[string]any{
			auditMetaProviderID: provider.ID, auditMetaModel: provider.Model,
			auditMetaTeamIDs: teamIDs, "private_workspace_count": len(started) - len(teamIDs),
		},
	})
}

func embeddingSwitchError(err error) error {
	switch {
	case errors.Is(err, repositories.ErrEmbeddingProviderNotFound):
		return ErrProviderNotFound
	case errors.Is(err, repositories.ErrOrganizationNotFound):
		return ErrOrganizationNotFound
	}
	return err
}
