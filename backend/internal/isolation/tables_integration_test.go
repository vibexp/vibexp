//go:build integration

package isolation

import (
	"maps"
	"net/http"
	"strings"
	"time"
)

// This file is what the suite knows about the API beyond the OpenAPI document.
// A new operation usually needs nothing here. One that takes a new kind of
// identifier needs that kind seeded (seed_integration_test.go) and named here.

// pathKinds says what a path parameter refers to, by the end of the path up to
// it. The longest match wins. After a space comes what has to follow.
var pathKinds = map[string]kind{
	"/v1/{team_id}":                         teamID,
	"/v1/{team_id} /relations/shared-teams": emptyTeamID,
	"/teams/{id}":                           teamID,
	"/teams/{team_id}":                      teamID,
	"/teams/{team_id} /sharing":             otherTeamID,
	"/organizations/{organization_id}":      organizationID,
	"/members/{user_id}":                    userID,
	"/members/{userId}":                     userID,
	"/members/{user_id} /restore":           workspaceOwnerID,
	"/members/{user_id} /transfer":          workspaceOwnerID,
	"/projects/{project_id}":                projectID,
	"/projects/{slug}":                      projectSlug,
	"/artifacts/{project_id}":               projectID,
	"/artifacts/{project_id}/{slug}":        artifactSlug,
	"/blueprints/{project_id}":              projectID,
	"/blueprints/{project_id}/{slug}":       blueprintSlug,
	"/prompts/{slug}":                       promptSlug,
	"/memories/{id}":                        memoryID,
	"/attachments/{id}":                     attachmentID,
	"/feeds/{feed_id}":                      feedID,
	"/feed-items/{item_id}":                 feedItemID,
	"/agents/{id}":                          agentID,
	"/executions/{id}":                      executionID,
	"/executions/{execution_id}":            executionID,
	"/conversations/{conversation_id}":      conversationID,
	"/comments/{comment_id}":                commentID,
	"/relations/{relation_id}":              relationID,
	"/rules/{rule_id}":                      freshnessRuleID,
	"/types/{id}":                           typeID,
	"/statuses/{id}":                        statusID,
	"/model-providers/{id}":                 modelProviderID,
	"/embedding-providers/{id}":             embeddingProviderID,
	"/invitations/{invitation_id}":          orgInvitationID,
	"/activities/{id}":                      activityID,
	"/api-keys/{id}":                        apiKeyID,
	"/notifications/{id}":                   notificationID,

	"/organizations/{organization_id}/settings/freshness/rules/{rule_id}":     orgFreshnessRuleID,
	"/organizations/{organization_id}/settings/model-providers/{provider_id}": orgModelProviderID,
	"/organizations/{organization_id}/settings/statuses/{id}":                 orgStatusID,
	"/organizations/{organization_id}/settings/types/{id}":                    orgTypeID,
}

// pathConstants are the path parameters that name no record of their own.
var pathConstants = map[string]any{
	"{version_number}": 1,
	"{repo_id}":        1, // a repository on GitHub
}

// fieldKinds says what a query parameter or property refers to. An entry with
// the operation in front wins.
var fieldKinds = map[string]kind{
	"team_id":                teamID,
	"team_ids":               teamID,
	"source_team_id":         teamID,
	"target_team_id":         teamID,
	"replace_blueprint_ids":  blueprintID,
	"project_id":             projectID,
	"destination_project_id": otherProjectID,
	"feed_id":                feedID,
	"agent_id":               agentID,
	"conversation_id":        conversationID,
	"owner_id":               artifactID,
	"resource_id":            artifactID,
	"entity_id":              artifactID,
	"from_id":                artifactID,
	"model_provider_id":      modelProviderID,
	"provider_id":            modelProviderID,
	"new_owner_id":           userID,
	"owner_user_id":          userID,
	"actor_user_id":          userID,
	"installation_id":        installationID,
	"organization_id":        organizationID,
	"attachment_id":          attachmentID,
	"feed_item_id":           feedItemID,

	"copyTypesFromTeam.source_team_id":                      otherTeamID,
	"createRelation.to_id":                                  blueprintID,
	"removeOrganizationMember.new_team_owner_id":            secondUserID,
	"addTeamMembers.user_ids":                               teamlessUserID,
	"deleteTeam.id":                                         emptyTeamID,
	"unlockArtifact.slug":                                   lockedArtifactSlug,
	"unlockBlueprint.slug":                                  lockedBlueprintSlug,
	"unlockPrompt.slug":                                     lockedPromptSlug,
	"unlockArtifact.project_id":                             lockedProjectID,
	"unlockBlueprint.project_id":                            lockedProjectID,
	"unarchiveFeedItem.item_id":                             archivedFeedItemID,
	"createTeam.owner_id":                                   userID,
	"listOrganizationProviderModels.provider_id":            orgModelProviderID,
	"updateOrganizationAISummarySettings.model_provider_id": orgModelProviderID,
	"copyOrganizationModelProvidersFromTeam.provider_ids":   modelProviderID,
	"copyOrganizationFreshnessRulesFromTeam.rule_ids":       freshnessRuleID,
}

// notIdentifiers are the fields that look like identifiers and name no record
// of VibeXP.
var notIdentifiers = map[string]string{
	"app_id":        "an App on GitHub",
	"client_id":     "an App on GitHub",
	"app_slug":      "an App on GitHub",
	"repository_id": "a repository on GitHub",
	"session_id":    "free text the client sends with an activity",
}

// readsWithPost are the operations that read and still use POST.
var readsWithPost = map[string]bool{"searchTeamResources": true, "summarizeSearchResults": true}

// defaultValues are the values of properties whose type does not say what is
// valid.
var defaultValues = object{
	"resource_type": "artifact",
	"owner_type":    "artifact",
	"provider_type": "openai_compatible",
	"model":         "isolation-model",
}

// notFilters are the optional parameters the suite does not send, with the
// reason.
var notFilters = map[string]string{
	"cursor": "a marker from an earlier answer",
}

// filterValues are the values of the optional query parameters and arguments of
// reading tools whose type does not say what is valid.
var filterValues = object{
	"search":   sharedTerm,
	"query":    sharedTerm,
	"key":      sharedLabel,
	"q":        sharedTerm,
	"status":   "active",
	"labels":   sharedLabel,
	"types":    []any{"artifacts"},
	"metadata": object{sharedLabel: []any{}},

	"from":      lastYear,
	"since":     lastYear,
	"date_from": lastYear,
	"date_to":   "2100-01-01T00:00:00Z",
}

// lastYear is before everything the suite seeds.
var lastYear = time.Now().AddDate(0, -11, 0).UTC().Format(time.RFC3339)

// requestValues are the values an operation needs instead of made-up ones, by
// operation and property. A kind stands for an identifier.
func requestValues(externalURL string) map[string]object {
	email := object{
		"provider_type": "smtp", "settings": object{"smtp": object{"host": "127.0.0.1", "port": "1"}}, "secret": "isolation",
	}
	provider := object{"base_url": externalURL, "api_key": "isolation"}
	card := object{"card_url": externalURL + agentCardPath}
	types := object{"resource_type": "artifacts"}
	relation := object{"from_type": "artifact", "to_type": "blueprint", "relation_type": "governed-by"}
	return map[string]object{
		"createTeam":                       {"name": teamSlug},
		"listStatuses":                     {"resource_type": "artifact"},
		"listOrganizationStatuses":         {"resource_type": "artifact"},
		"previewPromoteOrganizationStatus": {"resource_type": "artifact", "slug": statusSlug},
		"promoteOrganizationStatus":        {"resource_type": "artifact", "slug": statusSlug, "name": "Promoted Status"},

		"createOrganizationInvitations": {"team_assignments": []any{object{"team_id": teamID, "role": "member"}}},
		"migrateProject": {"resources": object{
			"prompts": object{"ids": []any{promptID}}, "artifacts": object{"ids": []any{artifactID}},
			"blueprints": object{"ids": []any{blueprintID}}, "feed_items": object{"ids": []any{feedItemID}},
		}},
		"getMetadataValues":                         {"key": sharedLabel},
		"searchTeamResources":                       {"query": sharedTerm},
		"summarizeSearchResults":                    {"query": sharedTerm},
		"listPrompts":                               {"status": "published"},
		"listTypes":                                 types,
		"createType":                                types,
		"listOrganizationTypes":                     types,
		"createOrganizationType":                    types,
		"previewPromoteOrganizationType":            {"resource_type": "artifacts", "slug": typeSlug},
		"promoteOrganizationType":                   {"resource_type": "artifacts", "slug": typeSlug, "name": "Promoted Type"},
		"updateTeam":                                {"name": "isolation"},
		"createAgent":                               card,
		"updateAgent":                               {"name": "isolation"},
		"previewAgentCard":                          card,
		"createRelation":                            relation,
		"upsertTeamEmailProvider":                   email,
		"upsertTeamEmailProviderSettings":           email,
		"upsertOrganizationEmailProvider":           email,
		"testTeamEmailProvider":                     email,
		"testTeamEmailProviderSettings":             email,
		"testOrganizationEmailProvider":             email,
		"updateOrganizationEmbeddingProvider":       {"base_url": externalURL, "api_key": "isolation", "chunk_size": 500, "chunk_overlap": 50, "request_timeout_seconds": 30},
		"validateOrganizationEmbeddingProvider":     provider,
		"validateOrganizationModelProvider":         provider,
		"listOrganizationProviderModels":            {"base_url": externalURL},
		"listProviderModels":                        {"base_url": externalURL},
		"listProviderModelsSettings":                {"base_url": externalURL},
		"validateModelProvider":                     provider,
		"validateModelProviderSettings":             provider,
		"copyOrganizationSearchSettingsFromTeam":    {"replace": true},
		"copyOrganizationAISummarySettingsFromTeam": {"replace": true},
		"copyOrganizationFreshnessSettingsFromTeam": {"replace": true},
		"copyOrganizationModelProvidersFromTeam":    {"replace": true},
		"copyOrganizationEmailProviderFromTeam":     {"replace": true},
		"updateOrganizationTeamSharing":             {"mode": "selected", "target_team_ids": []any{emptyTeamID}},
	}
}

// typeVariants are further ways to call an operation that takes several types of
// resources, each of which the server looks up with a query of its own.
var typeVariants = func() map[string][]object {
	resources := map[string]kind{
		"prompt": promptID, "blueprint": blueprintID, "memory": memoryID, "project": projectID, "agent": agentID,
	}
	each := func(typeField, idField string, types ...string) []object {
		var variants []object
		for _, resourceType := range types {
			variants = append(variants, object{typeField: resourceType, idField: resources[resourceType]})
		}
		return variants
	}
	comments := each("resource_type", "resource_id", "prompt", "blueprint", "memory")
	attachments := each("owner_type", "owner_id", "prompt", "blueprint")
	custom := []object{{"status": statusSlug}, {"type": typeSlug}}
	return map[string][]object{
		"createArtifact": custom, "updateArtifact": custom,
		"listComments": comments, "createComment": comments, "listRelations": comments,
		"listAttachments": attachments, "uploadAttachment": attachments,
		"getResourceAccessMetrics": each("resource_type", "resource_id", "prompt", "blueprint", "memory", "project", "agent"),
		"createRelation": append(each("from_type", "from_id", "prompt", "memory"),
			object{"to_type": "prompt", "to_id": promptID, "relation_type": "built-from"},
			object{"to_type": "memory", "to_id": memoryID, "relation_type": "explained-by"}),
		"getMetadataKeys":   {{"resource_type": "blueprints"}, {"resource_type": "memories"}},
		"getMetadataValues": {{"resource_type": "blueprints"}, {"resource_type": "memories"}},
	}
}()

// toolCalls are the ways to call the MCP tools that take a resource type, or a
// slug or ID whose type depends on another argument.
var toolCalls = func() map[string][]toolCall {
	byType := func() []toolCall {
		return []toolCall{
			{name: "artifact", args: object{"resource_type": "artifact", "slug": artifactSlug, "project_id": projectID}},
			{name: "blueprint", args: object{"resource_type": "blueprint", "slug": blueprintSlug, "project_id": projectID}},
			{name: "memory", args: object{"resource_type": "memory", "id": memoryID}},
		}
	}
	lists := func(types ...string) []toolCall {
		var calls []toolCall
		for _, resourceType := range types {
			calls = append(calls, toolCall{name: resourceType, args: object{"resource_type": resourceType, "project_id": projectID}})
		}
		return calls
	}
	prompt := toolCall{name: "prompt", args: object{"resource_type": "prompt", "slug": promptSlug}}
	inProject := func(slug kind) []toolCall {
		return []toolCall{{name: "", args: object{"slug": slug, "project_id": projectID, "title": "isolation"}}}
	}
	return map[string][]toolCall{
		"vibexp_io_get_resource":           byType(),
		"vibexp_io_delete_resource":        append(byType(), prompt),
		"vibexp_io_lock_resource":          append(byType()[:2], prompt),
		"vibexp_io_list_resources":         lists("artifact", "blueprint", "memory"),
		"vibexp_io_list_resource_metadata": lists("artifact", "blueprint", "memory"),
		"vibexp_io_render_prompt":          {{name: "", args: object{"slug": promptSlug}}},
		"vibexp_io_update_prompt":          {{name: "", args: object{"slug": promptSlug, "project_id": projectID, "name": "isolation"}}},
		"vibexp_io_update_artifact":        inProject(artifactSlug),
		"vibexp_io_update_blueprint":       inProject(blueprintSlug),
		"vibexp_io_update_memory":          {{name: "", args: object{"memory_id": memoryID, "text": "isolation"}}},
		"vibexp_io_link_resources": {{name: "", args: object{
			"project_id": projectID, "from_type": "artifact", "from_id": artifactID, "to_type": "blueprint", "to_id": blueprintID,
			"target_team_id": teamID, "relation_type": "governed-by",
		}}},
		"vibexp_io_search":            {{name: "", args: object{"query": sharedTerm}}, {name: "in a project", args: object{"query": sharedTerm, "project_id": projectID}}},
		"vibexp_io_upload_attachment": {{name: "", args: object{"owner_id": artifactID, "file_name": "isolation.txt", "file_content_base64": "aXNvbGF0aW9u"}}},
	}
}()

// exempt are the paths outside the suite, with the reason why no rule about
// organizations applies to them, or where the rule is checked instead. An entry
// that ends in a slash covers every path below it. Nothing in a team's or an
// organization's path can be exempt.
var exempt = map[string]string{
	"/ping":                                        everybody,
	"/health":                                      everybody,
	"/api/v1/site-info":                            everybody,
	"/api/v1/setup/":                               "sets up how the instance signs users in, with a token of its own; names no organization",
	"/api/v1/auth/login":                           signIn,
	"/api/v1/auth/logout":                          signIn,
	"/api/v1/auth/callback":                        signIn,
	"/api/v1/auth/providers":                       signIn,
	"/api/v1/auth/dev/login":                       signIn,
	"/api/v1/auth/password/login":                  signIn,
	"/api/v1/auth/password/setup":                  signIn,
	"/api/v1/auth/password/reset":                  signIn,
	"/api/v1/auth/password/forgot":                 accountLink,
	"/api/v1/auth/password/token/preview":          accountLink,
	"/api/v1/account":                              ownAccount,
	"/api/v1/account/password":                     "the user's own account, in the browser only; can end their keys everywhere, when asked",
	"/api/v1/account/last-organization":            "the browser only, which reaches every organization of the user; the service refuses one they are not in",
	"/api/v1/account/identities/{id}":              ownAccount,
	"/api/v1/account/disconnected-identities/{id}": ownAccount,
	"/api/v1/preferences":                          ownAccount,
	"/api/v1/user/onboarding/complete":             "the user's own account, but it names their default team; checkDefaultTeam covers it",
	"/api/v1/support/message":                      "sends the user's own text and name to the operator",
	"/api/v1/prompt-gallery/":                      "templates that come with the instance; no organization can add one",
	"/api/v1/webhooks/github":                      "answers every delivery that it is retired",
	"/api/v1/webhooks/github/{token}":              "called by GitHub, not by a user; checkWebhook covers it",
	"/api/v1/admin/":                               "the right belongs to the person and covers the whole instance; checkAdministration covers who has it",
	"/api/v1/admin/saved-filters/{list}":           "the instance admin's own filters",
	"/bo/":                                         "instance administration with a key of its own",
	"/api/v1/invitations/{token}":                  "in the browser it shows the invitation to whoever has the link; checkInvitation covers the rest",
	"/api/v1/invitations/{token}/preview":          invitationLink,
	"/api/v1/invitations/{token}/register":         "needs no account; whoever has the link may create one with the invited address, which joins B",
	"/api/v1/invitations/{token}/accept":           "depends on the address and on the credential; checkInvitation covers it",
	"/api/v1/invitations/{token}/reject":           "depends on the address and on the credential; checkInvitation covers it",
	"/api/v1/shared/prompts/{token}":               "a public link is for everybody; checkRestrictedShare covers the others",
}

const (
	everybody      = "answers everybody the same, signed in or not"
	signIn         = "signs a user in or out in the browser, where no organization is chosen; a new user joins the default one"
	accountLink    = "sends or shows a link for an account; names no organization"
	ownAccount     = "the user's own account, which is the same in every organization"
	invitationLink = "shows the invitation to whoever has the link, signed in or not"
)

func exemption(path string) string {
	if reason, ok := exempt[path]; ok {
		return reason
	}
	for entry, reason := range exempt {
		if covers(entry, path) {
			return reason
		}
	}
	return ""
}

func covers(entry, path string) bool {
	return entry == path || strings.HasSuffix(entry, "/") && strings.HasPrefix(path, entry)
}

// tablesWithoutB are the tables that hold nothing of an organization.
var tablesWithoutB = map[string]string{
	"account_tokens":                 account,
	"api_key_integrations_catalog":   catalog,
	"financial_kpi_snapshots":        "a leftover that nothing uses",
	"instance_admins":                instanceWide,
	"instance_ai_summary_settings":   instanceWide,
	"instance_audit_settings":        instanceWide,
	"instance_auth_allowlist":        instanceWide,
	"instance_auth_policy":           instanceWide,
	"instance_auth_providers":        instanceWide,
	"instance_auth_settings_version": instanceWide,
	"instance_auth_setup":            instanceWide,
	"instance_email_provider":        instanceWide,
	"instance_provider_admins":       instanceWide,
	"instance_search_settings":       instanceWide,
	"instance_settings_audit":        instanceWide,
	"instance_site_info":             instanceWide,
	"misplaced_record_moves":         "what a migration moved, which nothing reads; this database never had such records",
	"oauth_clients":                  "programs, which register before anybody signs in",
	"oauth_login_sessions":           "programs waiting for the user's consent",
	"prompt_gallery_templates":       catalog,
	"schema_migrations":              catalog,
	"sessions":                       account,
	"test_table":                     "a leftover of the first migration that nothing uses",
	"user_credentials":               account,
	"user_disconnected_identities":   account,
	"user_identities":                account,
	"user_preferences":               account,
	"oauth_signing_keys":             instanceWide,
}

const (
	account      = "belongs to a user's account, which is the same in every organization"
	instanceWide = "belongs to the instance"
	catalog      = "comes with the migrations"
)

// restControls are the operations that fail for a member of B too, by operation
// ID. Each has to fail after the check of the team or organization.
var restControls = func() map[string]expected {
	key := expected{http.StatusBadRequest, "needs the private key of a GitHub App"}
	state := expected{http.StatusBadRequest, "needs a state that the server signed and a code from GitHub"}
	github := expected{http.StatusInternalServerError, "needs the private key of a GitHub App, to call GitHub"}
	email := expected{http.StatusConflict, "needs an instance that can send email"}
	locked := expected{http.StatusForbidden, "team-level settings are locked; manage settings at the organization level (#1994)"}
	controls := map[string]expected{
		"createOrganizationGitHubApp": key,
		"moveOrganizationGitHubAppFromTeam": {
			http.StatusConflict, "the organization already has a GitHub App configured; remove it before moving",
		},
		"handleOrganizationGitHubCallback": state,
		"importGitHubBlueprints":           github,
		"listGitHubRepositories":           github,
		"importGitHubProject":              github,
		"emailOrganizationMemberResetLink": email,
		"emailOrganizationMemberSetupLink": email,
	}
	for _, id := range []string{
		"createModelProvider", "createModelProviderSettings",
		"updateModelProvider", "updateModelProviderSettings",
		"validateModelProvider", "validateModelProviderSettings",
		"listProviderModels", "listProviderModelsSettings",
		"upsertTeamEmailProvider", "upsertTeamEmailProviderSettings",
		"testTeamEmailProvider", "testTeamEmailProviderSettings",
		"createGitHubAppConfig", "createGitHubAppConfigSettings",
		"updateGitHubAppConfig", "updateGitHubAppConfigSettings",
		"validateGitHubAppConfig", "validateGitHubAppConfigSettings",
		"rotateGitHubAppWebhookToken", "rotateGitHubAppWebhookTokenSettings",
		"getGitHubInstallURL", "handleGitHubCallback",
		"updateTeamSearchSettings", "updateTeamAISummarySettings",
		"createFreshnessRule", "updateFreshnessRule", "updateTeamFreshnessSettings",
		"createStatus", "updateStatus",
		"createType", "copyTypesFromTeam",
	} {
		controls[id] = locked
	}
	return controls
}()

// showsNothing are the operations and tools that read and never answer with a
// text or ID of the records they read, with what they answer instead. For those
// the suite relies on the comparison of the answers with and without B.
var showsNothing = func() map[string]string {
	operations := map[string]string{
		"getActivityTypes":       "a list fixed in the code",
		"getActivityEntityTypes": "a list fixed in the code",
		"getPendingInvitations":  "the caller is a member already; checkInvitation covers it",
		"getAgentStats":          "counts; its list of recent activities is always empty",
		"getArtifactStats":       "counts the caller's own records by type and status, all of them system ones here",
		"getBlueprintStats":      "counts the caller's own records by type and status, all of them system ones here",
		// The model is the same in A and B. Otherwise the vector search would keep
		// them apart by the model, and a missing team filter would go unnoticed.
		"getEmbeddingCoverage":         "counts, and the name of the model, which is the same in A and B",
		"getEmbeddingCoverageSettings": "counts, and the name of the model, which is the same in A and B",
	}
	for _, id := range []string{
		"getOrganizationMemberResourceAccessMetrics", "getOrganizationMemberResourceCreationMetrics",
		"getOrganizationProjectResourceAccessMetrics", "getOrganizationProjectResourceCreationMetrics",
		"getTeamFeedCreationMetrics", "getTeamResourceAccessMetrics", "getTeamResourceCreationMetrics",
		"getTeamStats", "getFreshnessByTypeMetrics", "getFreshnessOverTimeMetrics",
		"getProjectResourceCreationMetrics", "getProjectStats", "getResourceAccessMetrics",
		"getUnreadNotificationCount",
	} {
		operations[id] = "counts"
	}
	for _, id := range []string{
		"getOrganizationFreshnessSettings", "getOrganizationTeamOverridePolicy", "getOrganizationSearchSettings",
		"getOrganizationTeamSearchConfig", "getTeamFreshnessSettings", "getTeamOverridePolicy",
		"getTeamSearchSettings",
	} {
		operations[id] = "numbers, switches and whose they are"
	}
	return operations
}()

// ownFailures are the operations that fail for a key or token of A about A too,
// by operation ID.
var ownFailures = func() map[string]expected {
	failures := maps.Clone(restControls)
	browser := expected{http.StatusForbidden, "refuses an OAuth token; a key may make another one for its own organization"}
	failures["createAPIKey"], failures["createAPIKeySettings"] = browser, browser
	return failures
}()

// acceptsUnknown are the writes outside a team or organization that succeed for
// an identifier nothing has, with the reason. They still may not tell B's
// identifiers from unknown ones, or change anything of B.
var acceptsUnknown = map[string]string{
	"createActivity":       "writes the caller's own log, which names a record by free text",
	"markNotificationRead": "changes the caller's own notifications only, and does nothing without a match",
}
