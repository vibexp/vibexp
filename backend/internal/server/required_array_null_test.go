package server

import (
	"encoding/json"
	"testing"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/specconformance"
)

// TestRequiredResponseArraysNeverNull enforces issue #125 (Layer C of the
// response-conformance epic #122): a *required* array field in a documented
// API response must never serialize as JSON `null` — always `[]` — regardless
// of test coverage.
//
// It derives the required-array response fields from the OpenAPI spec
// (specconformance.RequiredArrayFields, the source of truth) and checks each
// against the Go type that produces it:
//
//   - Named Go response types (requiredArrayResponseRegistry) are marshaled
//     from their ZERO value; every spec-required array field must serialize as
//     `[]`. This holds by construction because those fields use
//     models.JSONArray[T], so the guarantee is coverage-independent.
//   - A small, documented set of responses built ad-hoc (map/generic envelope)
//     or by generated types that cannot use the shim is allowlisted; those
//     coerce nil→[] at their construction site (see each reason).
//   - Request-body schemas that happen to have required arrays are skipped.
//
// A NEW documented response schema with a required array that is neither
// registered (JSONArray-protected) nor allowlisted fails this test — that is
// the CI regression guard (acceptance criterion #2).
func TestRequiredResponseArraysNeverNull(t *testing.T) {
	fields, err := specconformance.RequiredArrayFields()
	if err != nil {
		t.Fatalf("enumerate required array fields from spec: %v", err)
	}
	if len(fields) == 0 {
		t.Fatal("spec reported no required array fields — enumeration is broken")
	}

	// 1. Completeness: every required-array schema is accounted for.
	assertRequiredArraySchemasAccounted(t, fields)

	// 2. By construction: each registered type marshals its required arrays as [].
	assertRegistryMarshalsEmptyArrays(t, fields)

	// 3. Keep the allowlist honest: an entry whose schema no longer has a
	//    required array (or was renamed) must be removed.
	assertAllowlistEntriesStillRequired(t, fields)
}

// assertRequiredArraySchemasAccounted checks every required-array schema in the
// spec is registered (JSONArray-protected), allowlisted, or request-only.
func assertRequiredArraySchemasAccounted(t *testing.T, fields map[string][]string) {
	t.Helper()
	for schema := range fields {
		if _, ok := requestOnlyRequiredArraySchemas[schema]; ok {
			continue
		}
		_, registered := requiredArrayResponseRegistry[schema]
		_, allowed := adHocRequiredArrayAllowlist[schema]
		if !registered && !allowed {
			t.Errorf("schema %q has required array field(s) %v but is neither registered "+
				"(give it a Go response type whose array fields use models.JSONArray[T]) nor in "+
				"the documented ad-hoc allowlist. A required array must serialize as [] by "+
				"construction, never null (issue #125).", schema, fields[schema])
		}
	}
}

// assertRegistryMarshalsEmptyArrays marshals each registered type's zero value
// and checks every spec-required array field serializes as [].
func assertRegistryMarshalsEmptyArrays(t *testing.T, fields map[string][]string) {
	t.Helper()
	for schema, proto := range requiredArrayResponseRegistry {
		want, ok := fields[schema]
		if !ok {
			t.Errorf("registry entry %q is no longer a required-array schema in the spec — remove it", schema)
			continue
		}
		b, err := json.Marshal(proto)
		if err != nil {
			t.Errorf("registry %q: marshal zero value: %v", schema, err)
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			t.Errorf("registry %q: zero value did not marshal to a JSON object (%s): %v", schema, b, err)
			continue
		}
		for _, field := range want {
			assertRequiredFieldIsEmptyArray(t, schema, field, m)
		}
	}
}

// assertRequiredFieldIsEmptyArray checks one required array field marshaled as [].
func assertRequiredFieldIsEmptyArray(t *testing.T, schema, field string, m map[string]json.RawMessage) {
	t.Helper()
	raw, present := m[field]
	if !present {
		t.Errorf("registry %q: required array field %q is absent from the marshaled zero value", schema, field)
		return
	}
	if string(raw) != "[]" {
		t.Errorf("registry %q: required array field %q serialized as %s from a zero value; "+
			"want []. Use models.JSONArray[T] for this field (issue #125).", schema, field, raw)
	}
}

// assertAllowlistEntriesStillRequired fails on allowlist/request-only entries
// whose schema no longer has a required array in the spec.
func assertAllowlistEntriesStillRequired(t *testing.T, fields map[string][]string) {
	t.Helper()
	for schema := range adHocRequiredArrayAllowlist {
		if _, ok := fields[schema]; !ok {
			t.Errorf("allowlist entry %q is no longer a required-array schema in the spec — remove it", schema)
		}
	}
	for schema := range requestOnlyRequiredArraySchemas {
		if _, ok := fields[schema]; !ok {
			t.Errorf("request-only entry %q is no longer a required-array schema in the spec — remove it", schema)
		}
	}
}

// requiredArrayResponseRegistry maps an OpenAPI response schema name to a
// zero-value instance of the Go type the live handler serializes for it. Every
// listed type's required array field(s) use models.JSONArray[T] -- or, for the
// shared `labels` taxonomy, models.LabelList, which is JSONArray[string] plus
// the sql.Scanner/driver.Valuer a text[] column needs (issue #910) -- so a nil
// value serializes as [] by construction. Add an entry when you introduce a
// documented response with a required array (and use one of those types).
var requiredArrayResponseRegistry = map[string]any{
	"APIKey":                         models.APIKey{},
	"AgentListResponse":              models.AgentListResponse{},
	"Artifact":                       models.Artifact{},
	"ArtifactVersionListResponse":    models.ArtifactVersionListResponse{},
	"AttachmentListResponse":         models.AttachmentListResponse{},
	"Blueprint":                      models.Blueprint{},
	"BlueprintImportReport":          models.BlueprintImportReport{},
	"BlueprintVersionListResponse":   models.BlueprintVersionListResponse{},
	"ConversationListResponse":       models.ConversationListResponse{},
	"EmbeddingCoverageResponse":      models.EmbeddingCoverageResponse{},
	"FeedItemListResponse":           models.FeedItemListResponse{},
	"FeedItemReplyListResponse":      models.FeedItemReplyListResponse{},
	"FeedListResponse":               models.FeedListResponse{},
	"GitHubRepositoriesResponse":     models.GitHubRepositoriesResponse{},
	"Memory":                         models.Memory{},
	"MemoryVersionListResponse":      models.MemoryVersionListResponse{},
	"ModelProviderListResponse":      models.ModelProviderListResponse{},
	"PendingInvitationsListResponse": models.PendingInvitationsListResponse{},
	"ProjectListResponse":            models.ProjectListResponse{},
	"PromptDependenciesResponse":     models.PromptDependenciesResponse{},
	"PromptGalleryListResponse":      models.PromptGalleryListResponse{},
	"PromptVersionListResponse":      models.PromptVersionListResponse{},
	"ResourceFreshnessState":         models.ResourceFreshnessState{},
	"SearchResultsResponse":          models.SearchResultsResponse{},
	"CurrentUserOrganization":        models.CurrentUserOrganization{},
	"Team":                           models.Team{},
	"TeamListResponse":               models.TeamListResponse{},
	"TeamMembersListResponse":        models.TeamMembersListResponse{},
	"ProvidersResponse":              ProvidersResponse{},
}

// adHocRequiredArrayAllowlist lists required-array response schemas whose body
// is NOT a shim-protected Go struct: it is built ad-hoc (a map or a generic
// data-envelope) with the slice always initialized via make(...,0) at the
// construction site, or it is an oapi-codegen generated type that cannot use
// the shim. Each is safe today by construction-site initialization; the value
// documents where. These are covered by their handler tests / the payload
// coverage ledger rather than the zero-value marshal check above.
var adHocRequiredArrayAllowlist = map[string]string{
	"Account":                                 "generated strict-server type (internal/server/gen/account); handler builds identities via make(...,0) — account_handlers.go toGenAccount",
	"NotificationListResponse":                "generated strict-server type (internal/server/gen); handler builds via make(...,0) — handlers_notifications.go toGenNotifications",
	"Organization":                            "generated strict-server type (internal/server/gen/organizations); handler builds permissions via make(...,0) — handlers_organizations.go toGenOrganization",
	"InvitationPreview":                       "generated strict-server type (internal/server/gen/invitationregistration); handler builds team_names from a non-nil slice — invitation_registration_handlers.go",
	"EmbeddingSwitchOver":                     "generated strict-server type (internal/server/gen/organizations); handler builds teams via make(...) — handlers_organization_embedding_switch.go toGenEmbeddingSwitchOver",
	"OrganizationInvitation":                  "generated strict-server type (internal/server/gen/organizations); handler builds its arrays via make(...,0) — handlers_organization_invitations.go",
	"OrganizationInvitationListResponse":      "generated strict-server type (internal/server/gen/organizations); handler builds its arrays via make(...,0) — handlers_organization_invitations.go",
	"CreateOrganizationInvitationsRequest":    "request body, never serialized by the backend",
	"CreateOrganizationInvitationsResponse":   "generated strict-server type (internal/server/gen/organizations); handler builds its arrays via make(...,0) — handlers_organization_invitations.go",
	"OrganizationTeam":                        "generated strict-server type (internal/server/gen/organizations); handler builds permissions via make(...,0) — handlers_organization_teams.go toGenOrganizationTeamPermissions",
	"OrganizationTeamListResponse":            "generated strict-server type (internal/server/gen/organizations); handler builds teams via make(...,0) — handlers_organization_teams.go ListOrganizationTeams",
	"OrganizationTeamSharing":                 "generated strict-server type (internal/server/gen/organizations); handler builds target_team_ids via make(...,0) — handlers_organization_team_sharing.go toGenOrganizationTeamSharing",
	"OrganizationMemberProfile":               "generated strict-server type (internal/server/gen/organizations); handler builds teams via make(...,0) — handlers_organization_member_account.go GetOrganizationMember",
	"OrganizationMemberInsights":              "generated strict-server type (internal/server/gen/organizations); handler builds teams via make(...,0) — handlers_organization_member_account.go GetOrganizationMemberInsights",
	"OrganizationMemberListResponse":          "generated strict-server type (internal/server/gen/organizations); handler builds members via make(...,0) — handlers_organization_members.go ListOrganizationMembers",
	"OrganizationListResponse":                "generated strict-server type (internal/server/gen/organizations); handler builds organizations via make(...,0) — handlers_organizations.go ListOrganizations",
	"CopyOrganizationModelProvidersResponse":  "generated strict-server type (internal/server/gen/organizations); handler builds copied/replaced/skipped via make(...,0) — handlers_organization_model_providers.go toGenCopyOrganizationModelProvidersResponse",
	"OrganizationGitHubMigrationPreview":      "generated strict-server type (internal/server/gen/organizations); handler builds repositories/affected_projects via make(...,0) — handlers_organization_github_app.go toGenOrganizationGitHubMigrationPreview",
	"PromoteOrganizationDefinitionPreview":    "generated strict-server type (internal/server/gen/organizations); handler builds distinct_names/affected_teams via make(...,0) — handlers_organization_definitions.go toGenPromoteDefinitionPreview",
	"TypeListResponse":                        "generated strict-server type (internal/server/gen/types); handler builds via make(...,0) — handlers_types.go toGenTypes",
	"CopyTypesResponse":                       "generated strict-server type (internal/server/gen/types); handler builds added via make(...,0) — handlers_types.go toGenTypes, skipped via toGenSkippedTypes",
	"StatusListResponse":                      "generated strict-server type (internal/server/gen/statuses); handler builds via make(...,0) — handlers_statuses.go ListStatuses",
	"CommentListResponse":                     "generated strict-server type (internal/server/gen/comments); handler builds via make(...,0) — handlers_comments.go toGenCommentListResponse",
	"RelationListResponse":                    "generated strict-server type (internal/server/gen/relations); handler builds via make(...,0) — handlers_relations.go toGenRelationListResponse",
	"RelationSharedTeamsResponse":             "generated strict-server type (internal/server/gen/relations); handler builds via make(...,0) — handlers_relations.go ListRelationSharedTeams",
	"KnowledgePulseResponse":                  "generated strict-server type (internal/server/gen/knowledgepulse); handler builds events via make(...,0) — handlers_knowledge_pulse.go toGenKnowledgePulse",
	"KnowledgePulseSnapshot":                  "generated strict-server type (internal/server/gen/knowledgepulse); handler builds nodes/edges/actors via make(...,0) — handlers_knowledge_pulse.go toGenPulseSnapshot",
	"FreshnessRuleListResponse":               "generated strict-server type (internal/server/gen/freshness); handler builds via make(...,0) — handlers_freshness.go toGenFreshnessRuleListResponse",
	"FreshnessOverTimeMetricsData":            "generated strict-server type (internal/server/gen/freshness); handler builds counts via make(...,0) — handlers_freshness_metrics.go GetFreshnessOverTimeMetrics",
	"FreshnessByTypeMetricsData":              "generated strict-server type (internal/server/gen/freshness); handler builds counts via make(...,0) — handlers_freshness_metrics.go GetFreshnessByTypeMetrics",
	"FreshnessByProjectMetricsData":           "generated strict-server type (internal/server/gen/freshness); handler builds counts via make(...,0) — handlers_freshness_metrics.go GetFreshnessByProjectMetrics",
	"FreshnessByRuleMetricsData":              "generated strict-server type (internal/server/gen/freshness); handler builds counts via make(...,0) — handlers_freshness_metrics.go GetFreshnessByRuleMetrics",
	"FreshnessRuleImpact":                     "generated strict-server type (internal/server/gen/freshness); handler builds resource_types via make(...,0) — handlers_freshness_metrics.go toGenFreshnessRuleImpact",
	"FreshnessAuditListResponse":              "generated strict-server type (internal/server/gen/freshness); handler builds entries via make(...,0) — handlers_freshness_metrics.go ListFreshnessAudit",
	"TeamSettingsAuditListResponse":           "generated strict-server type (internal/server/gen/teamsettings); handler builds entries via make(...,0) — handlers_team_settings_audit.go ListTeamSettingsAudit",
	"MemoryListResponse":                      "generated strict-server type (internal/server/gen/memories); handler builds memories via make(...,0) — handlers_memories.go toGenMemoryListResponse",
	"ArtifactListResponse":                    "generated strict-server type (internal/server/gen/artifacts); handler builds artifacts via make(...,0) — handlers_artifacts.go toGenArtifactListResponse",
	"BlueprintListResponse":                   "generated strict-server type (internal/server/gen/blueprints); handler builds blueprints via make(...,0) — handlers_blueprints.go toGenBlueprintListResponse",
	"ResourceLockHistoryResponse":             "generated strict-server type (internal/server/gen/{prompts,blueprints,artifacts}); handlers build events via make(...,0) — handlers_{prompts,blueprints,artifacts}_lock.go toGen*LockHistory",
	"PromptListResponse":                      "generated strict-server type (internal/server/gen/prompts); handler builds prompts via make(...,0) — handlers_prompts.go toGenPromptListEnvelope (nested in the legacy PromptListEnvelope)",
	"OrganizationFreshnessRuleListResponse":   "generated strict-server type (internal/server/gen/organizations); rules built via make(...,0) — handlers_organization_freshness.go ListOrganizationFreshnessRules",
	"OrganizationSettingGroupUsage":           "generated strict-server type (internal/server/gen/organizations); teams built via make(...,0) — handlers_organization_settings.go toGenSettingGroupUsage",
	"OrganizationLegacyDefinitionsGroupUsage": "generated strict-server type (internal/server/gen/organizations); teams built via make(...,0) — handlers_organization_settings.go toGenLegacyDefinitionsGroupUsage",
	"OrganizationLegacyDefinitionTeamUsage":   "generated strict-server type (internal/server/gen/organizations); definitions built via make(...,0) — handlers_organization_settings.go toGenLegacyDefinitionsGroupUsage",
	"OrganizationFreshnessRule":               "generated strict-server type (internal/server/gen/{organizations,freshness}); lists built via make(...,0) — handlers_organization_freshness.go enumsOf, handlers_freshness.go toGenFreshnessRule",
	"FreshnessRule":                           "generated strict-server type (internal/server/gen/freshness); handler builds resource_types + mediums via make(...,0) — handlers_freshness.go toGenFreshnessRule",
	"SearchSummaryResponse":                   "generated strict-server type (internal/server/gen/searchsummary); handler builds sources via make(...,0) — search_summary_handlers.go toGenSearchSummaryResponse (the domain models.SearchSummary also uses JSONArray[T])",
	"ProviderModelList":                       "generated strict-server type (internal/server/gen/modelproviders); handler builds models via make(...,0) — model_provider_strict_handlers.go toGenProviderModelList (the domain models.ProviderModelList also uses JSONArray[T])",
	"MetadataKeysResponse":                    "generated strict-server type (internal/server/gen/metadata); handler coerces nil->[] via make(...,0) — handlers_metadata.go metadataEntries",
	"MetadataValuesResponse":                  "generated strict-server type (internal/server/gen/metadata); handler coerces nil->[] via make(...,0) — handlers_metadata.go metadataEntries",
	"AdminOrganizationListResponse":           "generated strict-server type (internal/server/gen/admin); organizations built via make(...,0) — handlers_admin_organizations.go ListAdminOrganizations",
	"AdminOrganization":                       "generated strict-server type (internal/server/gen/admin); owners and pending_owner_invitations built via make(...,0) — handlers_admin_organizations.go toGenAdminOrganization",
	"AdminTeamMoveReport":                     "generated strict-server type (internal/server/gen/admin); every array built via make(...,0) or a literal — handlers_admin_team_move.go toGenTeamMoveReport",
	"AdminUserDetail":                         "generated strict-server type (internal/server/gen/admin); handler builds organizations via make(...,0) and sign_in_methods via nonNilStrings — handlers_admin.go toGenAdminUserDetail",
	"AdminDashboardOverview":                  "generated strict-server type (internal/server/gen/admin); handler builds breakdowns via make(...,0) — handlers_admin_dashboard.go toGenAdminOverview",
	"AdminEntityBreakdown":                    "generated strict-server type (internal/server/gen/admin); handler builds buckets via make(...,0) — handlers_admin_dashboard.go toGenAdminOverview",
	"AdminSystemHealth":                       "generated strict-server type (internal/server/gen/admin); handler builds tables via make(...,0) — handlers_admin_dashboard.go toGenAdminOverview",
	"AdminTimeseriesResponse":                 "generated strict-server type (internal/server/gen/admin); handler builds growth/sign_ins/access_by_source via make(...,0) — handlers_admin_dashboard.go toGenAdminTimeseries",
	"AdminTeamFreshnessConfig":                "generated strict-server type (internal/server/gen/organizations); rules built via make(...,0) — handlers_organization_team_config.go toGenAdminFreshnessRules",
	"AdminFreshnessRule":                      "generated strict-server type (internal/server/gen/organizations); resource_types/mediums copied through nonNilStrings — handlers_organization_team_config.go toGenAdminFreshnessRule",
	"AdminTeamArtifactTypes":                  "generated strict-server type (internal/server/gen/organizations); handler builds types via make(...,0) — handlers_organization_team_config.go teamArtifactTypes",
	"AdminTeamSettingsAuditListResponse":      "generated strict-server type (internal/server/gen/organizations); handler builds entries via make(...,0) — handlers_organization_team_config.go teamSettingsAudit",
	"AdminTeamModelProvidersConfig":           "generated strict-server type (internal/server/gen/organizations); handler builds providers via make(...,0) — handlers_organization_team_config_providers.go teamModelProviders",
	"AdminModelProvider":                      "generated strict-server type (internal/server/gen/organizations); configuration_keys built via make(...,0) — handlers_organization_team_config_providers.go configurationKeys",
	"AdminTeamEmbeddingProvidersConfig":       "generated strict-server type (internal/server/gen/organizations); handler builds providers via make(...,0) — handlers_organization_team_config_providers.go teamEmbeddingProviders",
	"AdminEmbeddingProvider":                  "generated strict-server type (internal/server/gen/organizations); configuration_keys built via make(...,0) — handlers_organization_team_config_providers.go configurationKeys",
	"AdminEmbeddingCoverage":                  "generated strict-server type (internal/server/gen/organizations); items built via make(...,0) — handlers_organization_team_config_providers.go toGenAdminEmbeddingCoverage",
	"AdminProjectListResponse":                "generated strict-server type (internal/server/gen/organizations); handler builds projects via make(...,0) — handlers_organization_projects.go toGenAdminProjectList",
	"AdminUserResourceCreationMetrics":        "generated strict-server type (internal/server/gen/organizations); handler builds series via make(...,0) — handlers_organization_member_account.go GetOrganizationMemberResourceCreationMetrics",
	"AdminInstanceSettingsAuditPage":          "generated strict-server type (internal/server/gen/admin); handler builds entries via make(...,0) — handlers_admin_instance_email.go toGenAdminInstanceSettingsAuditPage",
	"AdminUserAccessMetrics":                  "generated strict-server type (internal/server/gen/organizations); access_by_source built via make(...,0) — handlers_organization_project_analytics.go toGenAdminSourcePoints",
	"AdminProjectResourceCreationMetrics":     "generated strict-server type (internal/server/gen/organizations); handler builds series via make(...,0) — handlers_organization_project_analytics.go toGenAdminProjectCreationMetrics",
	"AdminProjectAccessMetrics":               "generated strict-server type (internal/server/gen/organizations); access_by_source built via make(...,0) — handlers_organization_project_analytics.go toGenAdminSourcePoints",
	"AdminProjectConfig":                      "generated strict-server type (internal/server/gen/organizations); project_rules/team_wide_rules built via make(...,0) — handlers_organization_team_config.go toGenAdminFreshnessRules",
	"AdminSavedFilters":                       "generated strict-server type (internal/server/gen/admin); presets built via make(...,0) — handlers_admin_saved_filters.go toGenAdminSavedFilters",
	"AdminAuditEventPage":                     "generated strict-server type (internal/server/gen/admin); items built via make(...,0) — handlers_admin_audit.go toGenAdminAuditEventPage",
	"AdminAuthProviderList":                   "generated strict-server type (internal/server/gen/admin); handler builds providers via make(...,0) — handlers_admin_instance_auth.go ListAdminAuthProviders",
	"AdminAuthProvider":                       "generated strict-server type (internal/server/gen/admin); admin_values copied through nonNilStrings — handlers_admin_instance_auth.go toGenAdminAuthProvider",
	"AdminAuthAllowlist":                      "generated strict-server type (internal/server/gen/admin); domains/emails copied through nonNilStrings, or literal empty slices when nothing is stored — handlers_admin_instance_auth.go toGenAdminAuthAllowlist",
	"AdminAuthAllowlistImpact":                "generated strict-server type (internal/server/gen/admin); sample copied through nonNilStrings — handlers_admin_instance_auth.go PreviewAdminAuthAllowlist",
	"AdminInstanceAdminList":                  "generated strict-server type (internal/server/gen/admin); admins and provider_admins built via make(...,0), root_admins copied through nonNilStrings — handlers_admin_instance_auth.go ListAdminInstanceAdmins",
	"RecentCommentListResponse":               "generated strict-server type (internal/server/gen/comments); handler builds via make(...,0) — handlers_comments.go toGenRecentComments",
	"ActivityListResponse":                    "activities-pkg wire type wrapped in a data-envelope map; slices always make(...,0) — services/activities/service.go",
	"ActivityStatsResponse":                   "activities-pkg wire type wrapped in a data-envelope map; slices always make(...,0) — services/activities/service.go",
	"ActivityTypesResponse":                   "activities-pkg wire type wrapped in a data-envelope map; literal non-nil string slices — services/activities/service.go",
	"ActivityEntityTypesEnvelope":             "bare []string in a data-envelope map (structural, not object) — activity_handlers.go handleActivitiesEntityTypesGet; literal slice",
	"EntityTypesResponse":                     "structural spec drift: /activities/entity-types emits a bare array on the wire (#122); literal non-nil slice",
	"AgentExecutionEventsPageResponse":        "ad-hoc map response; events always make(...,0) — agent_execution_handlers.go handlePageBasedPagination",
	"AgentExecutionEventsPollResponse":        "ad-hoc map response; events always make(...,0) — agent_execution_handlers.go handleCursorBasedPolling",
	"AgentExecutionListResponse":              "ad-hoc map response; executions always make(...,0) — agent_handlers.go handleListAgentExecutions",
	"ConversationExecutionsResponse":          "ad-hoc map response; executions always make(...,0) — agent_execution_handlers.go handleGetConversationExecutions",
	"PromptPlaceholdersResponse":              "ad-hoc map response; placeholders coerced nil->[] in handler (#121) — prompt_handlers.go handleGetPromptPlaceholders",
	"APIKeyListResponse":                      "structural spec drift: GET /api-keys emits a top-level array, not an object (#122); slice always make(...,0)",
	"PaginatedResponse":                       "orphan generic schema — not referenced by any operation; no Go type or endpoint",
	"ResourceAccessMetricsData":               "component used only as the nested `data` of ResourceAccessMetricsResponse, not a top-level response array; counts built via make(...,0) — resource_access_handlers.go buildResourceAccessMetricsData",
	"AddTeamMembersResponse":                  "generated strict-server type (internal/server/gen/teamroles); handler builds members via make(...,0) — handlers_teamroles.go AddTeamMembers",
}

// requestOnlyRequiredArraySchemas are request-body schemas whose required
// array fields are not response payloads and so are out of scope for #125.
var requestOnlyRequiredArraySchemas = map[string]struct{}{
	"CreateAPIKeyRequest":                    {}, // integration_codes
	"AddTeamMembersRequest":                  {}, // user_ids
	"CreateFreshnessRuleRequest":             {}, // resource_types
	"UpdateFreshnessRuleRequest":             {}, // resource_types, mediums
	"CreateOrganizationFreshnessRuleRequest": {}, // resource_types
	"UpdateOrganizationFreshnessRuleRequest": {}, // resource_types, mediums
	"AdminSavedFiltersReplaceRequest":        {}, // presets
	"AdminAuthAllowlistUpdate":               {}, // domains, emails
	"AdminAuthAllowlistPreviewRequest":       {}, // domains, emails
}
