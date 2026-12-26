package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
	"github.com/vibexp/vibexp/internal/services"
)

// Read-only team configuration for an organization's administrators (#1140,
// epic #1131 decision 9; #1773), one read per settings section. The
// instance-wide operations these were written for are gone (#1783).
//
// Every response is a DTO of its own, mapped field by field from the service
// read model — never a team-scoped response type re-used or re-marshalled — so
// a field added to a team settings response cannot reach this surface until it
// is deliberately added to schemas/admin.yaml and to a converter below. The
// exact key set of every response is pinned with assertJSONKeyPaths
// (admin_noleak_test.go).
//
// The getters these reads call take only a team id and carry no authz of their
// own; that is safe because readTeamConfig (handlers_organization_team_views.go)
// asks OrganizationTeamViewService first. The settings audit log is the
// exception in the service layer — TeamSettingsAuditService.ListAudit
// role-checks — so that read goes to the repository directly and shares the
// extracted name resolver instead of bypassing or weakening that check.

// adminArtifactResourceType is the only resource type TypeService supports.
const adminArtifactResourceType = "artifacts"

// adminConfigInternalError logs an unexpected failure and returns the generic
// problem detail.
func (o *organizationsStrictServer) adminConfigInternalError(handler, teamID string, err error) error {
	o.s.logger.With(
		"service", serverLogServiceName,
		"handler", handler,
		"team_id", teamID,
		"error", err,
	).Error("Failed to read team configuration")
	return apierrors.NewInternalError(adminMsgInternalError)
}

// teamSearchConfig reads the response of GetOrganizationTeamSearchConfig. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamSearchConfig(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamSearchConfig, error) {
	view, err := o.s.container.TeamSearchSettingsService().Get(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamSearchConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	return organizationsgen.AdminTeamSearchConfig{
		Source:           organizationsgen.AdminTeamConfigSource(view.Source),
		Values:           toGenAdminSearchValues(view.Values),
		InstanceDefaults: toGenAdminSearchValues(view.InstanceDefaults),
		RankCandidateCap: view.RankCandidateCap,
	}, nil
}

func toGenAdminSearchValues(v models.TeamSearchSettingsValues) organizationsgen.AdminSearchValues {
	return organizationsgen.AdminSearchValues{
		RecencyRankingEnabled: v.RecencyRankingEnabled,
		RankWeightRelevance:   v.RankWeightRelevance,
		RankWeightCreated:     v.RankWeightCreated,
		RankWeightUpdated:     v.RankWeightUpdated,
		RankHalfLifeDays:      v.RankHalfLifeDays,
	}
}

// teamAISummaryConfig reads the response of GetOrganizationTeamAISummaryConfig. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamAISummaryConfig(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamAISummaryConfig, error) {
	view, err := o.s.container.TeamAISummarySettingsService().Get(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamAISummaryConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	values, err := toGenAdminAISummaryValues(view.Values)
	if err != nil {
		return organizationsgen.AdminTeamAISummaryConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}
	defaults, err := toGenAdminAISummaryValues(view.InstanceDefaults)
	if err != nil {
		return organizationsgen.AdminTeamAISummaryConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	providerName, err := o.adminModelProviderName(ctx, teamID, view.Values.ModelProviderID)
	if err != nil {
		return organizationsgen.AdminTeamAISummaryConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	return organizationsgen.AdminTeamAISummaryConfig{
		Source:                 organizationsgen.AdminTeamConfigSource(view.Source),
		Values:                 values,
		InstanceDefaults:       defaults,
		ModelProviderName:      providerName,
		MaxTopN:                view.MaxTopN,
		MaxOutputTokensCeiling: view.MaxOutputTokensCeiling,
		Available:              view.Available,
	}, nil
}

// adminModelProviderName resolves the selected provider's display name. Only
// the name is read off the provider row — never its config or credential. A
// provider that no longer resolves is the documented `null`, not an error. The
// provider can be the team's or one it inherits from its organization.
func (o *organizationsStrictServer) adminModelProviderName(
	ctx context.Context, teamID string, providerID *string,
) (*string, error) {
	if providerID == nil || *providerID == "" {
		return nil, nil
	}
	provider, err := o.s.container.ModelProviderService().GetModelProvider(ctx, teamID, *providerID)
	if err != nil {
		if errors.Is(err, repositories.ErrModelProviderNotFound) {
			return nil, nil
		}
		return nil, err
	}
	name := provider.Name
	return &name, nil
}

func toGenAdminAISummaryValues(v models.TeamAISummarySettingsValues) (organizationsgen.AdminAISummaryValues, error) {
	providerID, err := optionalGenUUID(v.ModelProviderID)
	if err != nil {
		return organizationsgen.AdminAISummaryValues{}, fmt.Errorf("model_provider_id: %w", err)
	}
	return organizationsgen.AdminAISummaryValues{
		Enabled:         v.Enabled,
		ModelProviderId: providerID,
		TopN:            v.TopN,
		Style:           organizationsgen.AdminAISummaryValuesStyle(v.Style),
		MaxOutputTokens: v.MaxOutputTokens,
	}, nil
}

// teamFreshnessConfig reads the response of GetOrganizationTeamFreshnessConfig. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamFreshnessConfig(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamFreshnessConfig, error) {
	freshness := o.s.container.FreshnessService()
	view, err := freshness.GetSettings(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamFreshnessConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}
	rules, err := freshness.ListRules(ctx, teamID)
	if err != nil {
		return organizationsgen.AdminTeamFreshnessConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	genRules, err := toGenAdminFreshnessRules(rules.InEffect())
	if err != nil {
		return organizationsgen.AdminTeamFreshnessConfig{}, o.adminConfigInternalError(handler, teamID, err)
	}

	return organizationsgen.AdminTeamFreshnessConfig{
		Source:      organizationsgen.AdminTeamConfigSource(view.Source),
		Values:      toGenAdminFreshnessValues(view.Values),
		Defaults:    toGenAdminFreshnessValues(view.Defaults),
		Rules:       genRules,
		RulesSource: organizationsgen.AdminTeamConfigSource(rules.Source),
	}, nil
}

func toGenAdminFreshnessValues(v models.FreshnessSettingsValues) organizationsgen.AdminFreshnessValues {
	return organizationsgen.AdminFreshnessValues{
		IntervalSeconds:      v.IntervalSeconds,
		ReversibilityEnabled: v.ReversibilityEnabled,
	}
}

func toGenAdminFreshnessRule(r *models.FreshnessRule) (organizationsgen.AdminFreshnessRule, error) {
	id, err := parseAdminUUID("freshness rule", r.ID)
	if err != nil {
		return organizationsgen.AdminFreshnessRule{}, err
	}
	projectID, err := optionalGenUUID(r.ProjectID)
	if err != nil {
		return organizationsgen.AdminFreshnessRule{}, fmt.Errorf("freshness rule project_id: %w", err)
	}
	return organizationsgen.AdminFreshnessRule{
		Id:            id,
		ProjectId:     projectID,
		ResourceTypes: nonNilStrings(r.ResourceTypes),
		Mediums:       nonNilStrings(r.Mediums),
		ThresholdDays: r.ThresholdDays,
		Enabled:       r.Enabled,
		CreatedAt:     r.CreatedAt,
		UpdatedAt:     r.UpdatedAt,
	}, nil
}

// toGenAdminFreshnessRules converts rules through toGenAdminFreshnessRule. The
// result is make(...,0): both config arrays are required, so an empty rule set
// serializes as `[]`, not `null`.
func toGenAdminFreshnessRules(rules []*models.FreshnessRule) ([]organizationsgen.AdminFreshnessRule, error) {
	out := make([]organizationsgen.AdminFreshnessRule, 0, len(rules))
	for _, rule := range rules {
		converted, err := toGenAdminFreshnessRule(rule)
		if err != nil {
			return nil, err
		}
		out = append(out, converted)
	}
	return out, nil
}

// teamArtifactTypes reads the response of GetOrganizationTeamArtifactTypes. The
// caller has checked that the team may be read.
func (o *organizationsStrictServer) teamArtifactTypes(
	ctx context.Context, handler, teamID string,
) (organizationsgen.AdminTeamArtifactTypes, error) {
	types, err := o.s.container.TypeService().List(ctx, teamID, adminArtifactResourceType)
	if err != nil {
		return organizationsgen.AdminTeamArtifactTypes{}, o.adminConfigInternalError(handler, teamID, err)
	}

	// make(...,0,...): `types` is a required array on a generated type.
	genTypes := make([]organizationsgen.AdminArtifactType, 0, len(types))
	for i := range types {
		t := &types[i]
		id, perr := parseAdminUUID("type", t.ID)
		if perr != nil {
			return organizationsgen.AdminTeamArtifactTypes{}, o.adminConfigInternalError(handler, teamID, perr)
		}
		genTypes = append(genTypes, organizationsgen.AdminArtifactType{
			Id:        id,
			Slug:      t.Slug,
			Name:      t.Name,
			IsSystem:  t.IsSystem,
			Source:    organizationsgen.DefinitionSource(t.Source()),
			CreatedAt: t.CreatedAt,
			UpdatedAt: t.UpdatedAt,
		})
	}

	return organizationsgen.AdminTeamArtifactTypes{
		Types: genTypes,
	}, nil
}

// Keys of a settings audit entry's `detail` that the code names in more than
// one place.
const (
	auditDetailSourceName   = "source_name"
	auditDetailCreatedName  = "created_name"
	auditDetailProviderType = "provider_type"
	auditDetailModel        = "model"
	auditDetailHasAPIKey    = "has_api_key"
	auditDetailAction       = "action"
	auditDetailResourceType = "resource_type"
)

// settingsAuditDetailAllowlist is the closed set of `detail` keys each surface
// writes (type.go, status_management.go) or once wrote: provider copies are gone
// (#1775), their entries stay. Anything
// else stored on a row is dropped on this surface — fail-closed, so a future
// writer that puts something sensitive in `detail` cannot leak it to the admin
// view by accident. An unknown surface keeps no keys at all.
var settingsAuditDetailAllowlist = map[string][]string{
	models.SettingsAuditSurfaceModelProvider: {
		auditDetailSourceName, auditDetailCreatedName, auditDetailProviderType, auditDetailModel, auditDetailHasAPIKey,
	},
	models.SettingsAuditSurfaceEmbeddingProvider: {
		auditDetailSourceName, auditDetailCreatedName, auditDetailProviderType, auditDetailModel, auditDetailHasAPIKey,
		"becomes_active", "displaced_model", "displaced_embedded_resources",
	},
	models.SettingsAuditSurfaceCustomTypes: {
		"added_ids", "added_slugs", "skipped_slugs",
	},
	models.SettingsAuditSurfaceCustomStatuses: {
		auditDetailAction, auditDetailResourceType, "slug", "name", "previous_name",
		"reassigned_count", "reassigned_to",
	},
}

// filterSettingsAuditDetail decodes a stored detail and keeps only the
// surface's allowlisted keys. It always returns a non-nil map, since `detail`
// is a required, non-nullable object.
func filterSettingsAuditDetail(surface string, raw json.RawMessage) map[string]interface{} {
	allowed := settingsAuditDetailAllowlist[surface]
	decoded := auditDetailObject(raw)
	filtered := make(map[string]interface{}, len(allowed))
	for key, value := range decoded {
		if slices.Contains(allowed, key) {
			filtered[key] = value
		}
	}
	return filtered
}

// teamSettingsAudit reads the response of ListOrganizationTeamSettingsAudit. The caller
// has checked that the team may be read.
func (o *organizationsStrictServer) teamSettingsAudit(
	ctx context.Context, handler, teamID string, page, limit int,
) (organizationsgen.AdminTeamSettingsAuditListResponse, error) {
	rows, total, err := o.s.container.TeamSettingsAuditRepository().
		ListByTeam(ctx, teamID, limit, (page-1)*limit)
	if err != nil {
		return organizationsgen.AdminTeamSettingsAuditListResponse{}, o.adminConfigInternalError(handler, teamID, err)
	}
	views := services.ResolveSettingsAuditNames(ctx,
		o.s.container.UserRepository(), o.s.container.TeamRepository(),
		o.s.logger, teamID, rows)

	// make(...,0,...): `entries` is a required array on a generated type.
	entries := make([]organizationsgen.AdminTeamSettingsAuditEntry, 0, len(views))
	for _, view := range views {
		converted, cerr := toGenAdminTeamSettingsAuditEntry(view)
		if cerr != nil {
			return organizationsgen.AdminTeamSettingsAuditListResponse{}, o.adminConfigInternalError(handler, teamID, cerr)
		}
		entries = append(entries, converted)
	}

	return organizationsgen.AdminTeamSettingsAuditListResponse{
		Entries:    entries,
		TotalCount: total,
		Page:       page,
		PerPage:    limit,
		TotalPages: totalPagesFor(total, limit),
	}, nil
}

func toGenAdminTeamSettingsAuditEntry(
	view *models.TeamSettingsAuditEntryView,
) (organizationsgen.AdminTeamSettingsAuditEntry, error) {
	entry := view.Entry

	id, err := parseAdminUUID("settings audit entry", entry.ID)
	if err != nil {
		return organizationsgen.AdminTeamSettingsAuditEntry{}, err
	}
	actorID, err := optionalGenUUID(entry.ActorUserID)
	if err != nil {
		return organizationsgen.AdminTeamSettingsAuditEntry{}, fmt.Errorf("actor_user_id: %w", err)
	}
	sourceTeamID, err := optionalGenUUID(entry.SourceTeamID)
	if err != nil {
		return organizationsgen.AdminTeamSettingsAuditEntry{}, fmt.Errorf("source_team_id: %w", err)
	}
	sourceResourceID, err := optionalGenUUID(entry.SourceResourceID)
	if err != nil {
		return organizationsgen.AdminTeamSettingsAuditEntry{}, fmt.Errorf("source_resource_id: %w", err)
	}
	createdResourceID, err := optionalGenUUID(entry.CreatedResourceID)
	if err != nil {
		return organizationsgen.AdminTeamSettingsAuditEntry{}, fmt.Errorf("created_resource_id: %w", err)
	}

	return organizationsgen.AdminTeamSettingsAuditEntry{
		Id:                id,
		Surface:           organizationsgen.AdminTeamSettingsAuditEntrySurface(entry.Surface),
		ActorUserId:       actorID,
		ActorName:         view.ActorName,
		SourceTeamId:      sourceTeamID,
		SourceTeamName:    view.SourceTeamName,
		SourceResourceId:  sourceResourceID,
		CreatedResourceId: createdResourceID,
		Detail:            filterSettingsAuditDetail(entry.Surface, entry.Detail),
		CreatedAt:         entry.CreatedAt,
	}, nil
}
