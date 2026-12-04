package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/mock"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services"
)

// The unified read dispatchers reuse newDeleteResourceTestServer (it mocks the
// memory/artifact/blueprint/team services and stubs team membership). Artifact
// and memory get/list behavior is covered in the artifact/memory tool tests via
// getResource/listResources; these tests focus on the blueprint paths (a new
// capability), the resource_type discriminator, and identifier validation.

// TestGetResource_BlueprintSuccess reads a blueprint a teammate created: the
// lookup must be the team-membership one keyed on the resolved team, not the
// creator-scoped one (#1101).
func TestGetResource_BlueprintSuccess(t *testing.T) {
	srv, m := newDeleteResourceTestServer(t)
	m.blueprint.On("GetBlueprintByProjectIDAndSlugInTeam", testMemberUserID, testTeamUUID, testProjectID, "bp").
		Return(&models.Blueprint{
			ID: "bp-1", Slug: "bp", Title: "My BP", Content: "full body",
			UserID: "teammate-user", TeamID: testTeamUUID,
		}, nil)

	params := &GetResourceParams{
		TeamID: testTeamUUID, ResourceType: "blueprint", ProjectID: testProjectID, Slug: "bp",
	}
	result, structured, err := srv.getResource(context.Background(), nil, params, testMemberUserID)
	if err != nil {
		t.Fatalf("getResource returned error: %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("expected success, got %v", result)
	}
	bp, ok := structured.(mcpBlueprintResource)
	if !ok || bp.ID != "bp-1" {
		t.Fatalf("expected an mcpBlueprintResource for bp-1, got %T %+v", structured, structured)
	}
	// get_resource returns the full resource, so content is present.
	if !strings.Contains(extractText(t, result), "full body") {
		t.Error("get_resource(blueprint) should return full content")
	}
	m.blueprint.AssertExpectations(t)
}

// TestGetResource_BlueprintWrongTeamNotFound proves team_id is enforced: the
// lookup runs against the team the caller named, and a blueprint living in
// another team (even one the caller created) comes back as not-found (#1101).
func TestGetResource_BlueprintWrongTeamNotFound(t *testing.T) {
	srv, m := newDeleteResourceTestServer(t)
	srv.container.(*TestContainer).TeamRepositoryMock = stubTeamResolution(t, []models.Team{
		memberTeam(),
		{ID: testOtherTeamUUID, Name: "Other", Slug: testOtherTeamSlug},
	})
	m.blueprint.On("GetBlueprintByProjectIDAndSlugInTeam", testMemberUserID, testOtherTeamUUID, testProjectID, "bp").
		Return(nil, repositories.ErrBlueprintNotFound)

	params := &GetResourceParams{
		TeamID: testOtherTeamUUID, ResourceType: "blueprint", ProjectID: testProjectID, Slug: "bp",
	}
	result, structured, err := srv.getResource(context.Background(), nil, params, testMemberUserID)
	if err != nil {
		t.Fatalf("getResource returned error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected a not-found tool error, got %v", result)
	}
	if structured != nil {
		t.Errorf("expected no structured result, got %T", structured)
	}
	if !strings.Contains(extractText(t, result), repositories.ErrBlueprintNotFound.Error()) {
		t.Errorf("expected not-found message, got %q", extractText(t, result))
	}
	m.blueprint.AssertExpectations(t)
}

func TestListResources_BlueprintSuccessIsSlim(t *testing.T) {
	srv, m := newDeleteResourceTestServer(t)
	m.blueprint.On("ListBlueprintsByProject", testMemberUserID, testProjectID, mock.Anything).
		Return(&models.BlueprintListResponse{
			Blueprints: models.JSONArray[models.Blueprint]{
				{ID: "bp-1", Slug: "bp", Title: "My BP", Content: "SECRET BODY"},
			},
			TotalCount: 1, Page: 1, PerPage: 10, TotalPages: 1,
		}, nil)

	params := &ListResourcesParams{
		TeamID: testTeamUUID, ResourceType: "blueprint", ProjectID: testProjectID, Page: 1, Limit: 10,
	}
	result, structured, err := srv.listResources(context.Background(), nil, params, testMemberUserID)
	if err != nil {
		t.Fatalf("listResources returned error: %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("expected success, got %v", result)
	}
	if _, ok := structured.(*blueprintListResponse); !ok {
		t.Fatalf("expected *blueprintListResponse, got %T", structured)
	}
	text := extractText(t, result)
	if strings.Contains(text, "SECRET BODY") || strings.Contains(text, "\"content\"") {
		t.Error("list_resources(blueprint) must be slim — no content field/value")
	}
	if !strings.Contains(text, "bp-1") {
		t.Error("list_resources(blueprint) should include the blueprint id")
	}
	m.blueprint.AssertExpectations(t)
}

// TestListResources_BlueprintCaseInsensitiveType proves the discriminator is
// trimmed + lowercased before dispatch, matching delete_resource.
func TestListResources_BlueprintCaseInsensitiveType(t *testing.T) {
	srv, m := newDeleteResourceTestServer(t)
	m.blueprint.On("ListBlueprintsByProject", testMemberUserID, testProjectID, mock.Anything).
		Return(&models.BlueprintListResponse{Blueprints: models.JSONArray[models.Blueprint]{}, Page: 1, PerPage: 10}, nil)

	params := &ListResourcesParams{
		TeamID: testTeamUUID, ResourceType: "  Blueprint  ", ProjectID: testProjectID, Page: 1, Limit: 10,
	}
	result, _, err := srv.listResources(context.Background(), nil, params, testMemberUserID)
	if err != nil {
		t.Fatalf("listResources returned error: %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("expected success for normalized type, got %v", result)
	}
	m.blueprint.AssertExpectations(t)
}

func TestGetResource_UnknownType(t *testing.T) {
	srv, _ := newDeleteResourceTestServer(t)
	params := &GetResourceParams{TeamID: testTeamUUID, ResourceType: "team", ID: "x"}
	result, structured, err := srv.getResource(context.Background(), nil, params, testMemberUserID)
	assertReadIsError(t, result, structured, err)
}

// list_resources does not support prompt (reads flow through prompt primitives),
// so a prompt resource_type must be rejected.
func TestListResources_UnsupportedType(t *testing.T) {
	srv, _ := newDeleteResourceTestServer(t)
	params := &ListResourcesParams{TeamID: testTeamUUID, ResourceType: "prompt", ProjectID: testProjectID}
	result, structured, err := srv.listResources(context.Background(), nil, params, testMemberUserID)
	assertReadIsError(t, result, structured, err)
}

func TestGetResource_MemoryRequiresID(t *testing.T) {
	srv, _ := newDeleteResourceTestServer(t)
	params := &GetResourceParams{TeamID: testTeamUUID, ResourceType: "memory"}
	result, structured, err := srv.getResource(context.Background(), nil, params, testMemberUserID)
	assertReadIsError(t, result, structured, err)
}

func TestGetResource_ArtifactRequiresSlug(t *testing.T) {
	srv, _ := newDeleteResourceTestServer(t)
	params := &GetResourceParams{TeamID: testTeamUUID, ResourceType: "artifact", ProjectID: testProjectID}
	result, structured, err := srv.getResource(context.Background(), nil, params, testMemberUserID)
	assertReadIsError(t, result, structured, err)
}

// assertReadIsError asserts an IsError result with no structured payload and no function error.
func assertReadIsError(t *testing.T, result *mcp.CallToolResult, structured any, err error) {
	t.Helper()
	if err != nil {
		t.Errorf("unexpected function error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected IsError=true, got %v", result)
	}
	if structured != nil {
		t.Error("expected nil structured result on error")
	}
}

// TestListResources_CustomStatusFilterAccepted passes a team's custom status
// through to each of the three services untouched: the tool does not judge the
// value itself, so a status only the team's catalog knows still filters (#1268).
func TestListResources_CustomStatusFilterAccepted(t *testing.T) {
	const custom = "in-review"
	list := func(t *testing.T, srv *Server, resourceType string) {
		t.Helper()
		result, _, err := srv.listResources(context.Background(), nil, &ListResourcesParams{
			TeamID: testTeamUUID, ResourceType: resourceType, ProjectID: testProjectID, Status: custom,
		}, testMemberUserID)
		if err != nil {
			t.Fatalf("listResources returned error: %v", err)
		}
		if result == nil || result.IsError {
			t.Fatalf("expected a custom status filter to be accepted, got %v", result)
		}
	}

	t.Run(resourceTypeMemory, func(t *testing.T) {
		srv, m := newDeleteResourceTestServer(t)
		m.memory.On("ListMemories", testMemberUserID, mock.MatchedBy(func(f services.MemoryFilters) bool {
			return f.TeamID == testTeamUUID && f.Status != nil && *f.Status == custom
		})).Return(&models.MemoryListResponse{Page: 1, PerPage: 10}, nil)
		list(t, srv, resourceTypeMemory)
	})

	t.Run(resourceTypeArtifact, func(t *testing.T) {
		srv, m := newDeleteResourceTestServer(t)
		m.artifact.On("ListArtifactsByProject", testMemberUserID, testProjectID,
			mock.MatchedBy(func(f services.ArtifactFilters) bool {
				return f.TeamID == testTeamUUID && f.Status == custom
			})).Return(&models.ArtifactListResponse{Page: 1, PerPage: 10}, nil)
		list(t, srv, resourceTypeArtifact)
	})

	t.Run(resourceTypeBlueprint, func(t *testing.T) {
		srv, m := newDeleteResourceTestServer(t)
		m.blueprint.On("ListBlueprintsByProject", testMemberUserID, testProjectID,
			mock.MatchedBy(func(f services.BlueprintFilters) bool {
				return f.TeamID == testTeamUUID && f.Status == custom
			})).Return(&models.BlueprintListResponse{Page: 1, PerPage: 10}, nil)
		list(t, srv, resourceTypeBlueprint)
	})
}

// TestListResources_ArtifactTeamWideWithoutProject lists a team's artifacts
// across projects (#1683): no project_id reaches the same service call REST's
// team-wide list uses, still scoped to the resolved team.
func TestListResources_ArtifactTeamWideWithoutProject(t *testing.T) {
	srv, m := newDeleteResourceTestServer(t)
	m.artifact.On("ListArtifactsByProject", testMemberUserID, "",
		mock.MatchedBy(func(f services.ArtifactFilters) bool {
			return f.TeamID == testTeamUUID && f.ProjectID == ""
		})).Return(&models.ArtifactListResponse{Page: 1, PerPage: 10}, nil)

	result, _, err := srv.listResources(context.Background(), nil, &ListResourcesParams{
		TeamID: testTeamUUID, ResourceType: resourceTypeArtifact,
	}, testMemberUserID)
	if err != nil {
		t.Fatalf("listResources returned error: %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("expected a team-wide artifact list, got %v", result)
	}
	m.artifact.AssertExpectations(t)
}

// TestListResources_ProjectStillRequiredForMemoryAndBlueprint keeps project_id
// required for the types #1683 did not open up.
func TestListResources_ProjectStillRequiredForMemoryAndBlueprint(t *testing.T) {
	for _, rt := range []string{resourceTypeMemory, resourceTypeBlueprint} {
		t.Run(rt, func(t *testing.T) {
			srv, _ := newDeleteResourceTestServer(t)
			result, _, err := srv.listResources(context.Background(), nil, &ListResourcesParams{
				TeamID: testTeamUUID, ResourceType: rt,
			}, testMemberUserID)
			if err != nil {
				t.Fatalf("listResources returned error: %v", err)
			}
			assertValidationFailure(t, result, []string{"required"})
		})
	}
}

// TestListResources_LabelsFilter passes labels through to the artifact,
// memory and blueprint services, as REST's `labels` query parameter does (#1683).
func TestListResources_LabelsFilter(t *testing.T) {
	labels := []string{"todo", "amim"}
	params := func(rt string) *ListResourcesParams {
		return &ListResourcesParams{
			TeamID: testTeamUUID, ResourceType: rt, ProjectID: testProjectID, Labels: labels,
		}
	}

	t.Run(resourceTypeArtifact, func(t *testing.T) {
		srv, m := newDeleteResourceTestServer(t)
		m.artifact.On("ListArtifactsByProject", testMemberUserID, testProjectID,
			mock.MatchedBy(func(f services.ArtifactFilters) bool {
				return strings.Join(f.Labels, ",") == "todo,amim"
			})).Return(&models.ArtifactListResponse{Page: 1, PerPage: 10}, nil)
		result, _, err := srv.listResources(context.Background(), nil, params(resourceTypeArtifact), testMemberUserID)
		if err != nil || result == nil || result.IsError {
			t.Fatalf("expected success, got %v / %v", result, err)
		}
		m.artifact.AssertExpectations(t)
	})

	t.Run(resourceTypeMemory, func(t *testing.T) {
		srv, m := newDeleteResourceTestServer(t)
		m.memory.On("ListMemories", testMemberUserID, mock.MatchedBy(func(f services.MemoryFilters) bool {
			return strings.Join(f.Labels, ",") == "todo,amim"
		})).Return(&models.MemoryListResponse{Page: 1, PerPage: 10}, nil)
		result, _, err := srv.listResources(context.Background(), nil, params(resourceTypeMemory), testMemberUserID)
		if err != nil || result == nil || result.IsError {
			t.Fatalf("expected success, got %v / %v", result, err)
		}
		m.memory.AssertExpectations(t)
	})

	t.Run(resourceTypeBlueprint, func(t *testing.T) {
		srv, m := newDeleteResourceTestServer(t)
		m.blueprint.On("ListBlueprintsByProject", testMemberUserID, testProjectID,
			mock.MatchedBy(func(f services.BlueprintFilters) bool {
				return strings.Join(f.Labels, ",") == "todo,amim"
			})).Return(&models.BlueprintListResponse{Page: 1, PerPage: 10}, nil)
		result, _, err := srv.listResources(context.Background(), nil, params(resourceTypeBlueprint), testMemberUserID)
		if err != nil || result == nil || result.IsError {
			t.Fatalf("expected success, got %v / %v", result, err)
		}
		m.blueprint.AssertExpectations(t)
	})
}

// TestListResources_LabelsFilterValidated applies REST's label limits.
func TestListResources_LabelsFilterValidated(t *testing.T) {
	tooMany := make([]string, MaxLabelsFilterValues+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("l%d", i)
	}
	cases := map[string][]string{
		"too_many": tooMany,
		"too_long": {strings.Repeat("x", models.MaxLabelLength+1)},
	}
	for name, labels := range cases {
		t.Run(name, func(t *testing.T) {
			srv, m := newDeleteResourceTestServer(t)
			result, _, err := srv.listResources(context.Background(), nil, &ListResourcesParams{
				TeamID: testTeamUUID, ResourceType: resourceTypeArtifact, ProjectID: testProjectID, Labels: labels,
			}, testMemberUserID)
			if err != nil {
				t.Fatalf("listResources returned error: %v", err)
			}
			assertValidationFailure(t, result, []string{"labels"})
			m.artifact.AssertNotCalled(t, "ListArtifactsByProject")
		})
	}
}

// TestListResources_LimitMatchesREST allows pages up to REST's cap (#1683);
// a larger limit is capped rather than silently reset to the default.
func TestListResources_LimitMatchesREST(t *testing.T) {
	for _, tc := range []struct{ in, want int }{{50, 50}, {paginationMaxLimit, paginationMaxLimit}, {500, paginationMaxLimit}, {0, 10}} {
		t.Run(fmt.Sprint(tc.in), func(t *testing.T) {
			srv, m := newDeleteResourceTestServer(t)
			m.artifact.On("ListArtifactsByProject", testMemberUserID, testProjectID,
				mock.MatchedBy(func(f services.ArtifactFilters) bool { return f.Limit == tc.want })).
				Return(&models.ArtifactListResponse{Page: 1, PerPage: tc.want}, nil)
			result, _, err := srv.listResources(context.Background(), nil, &ListResourcesParams{
				TeamID: testTeamUUID, ResourceType: resourceTypeArtifact, ProjectID: testProjectID, Limit: tc.in,
			}, testMemberUserID)
			if err != nil || result == nil || result.IsError {
				t.Fatalf("expected success, got %v / %v", result, err)
			}
			m.artifact.AssertExpectations(t)
		})
	}
}

// TestSemanticSearchDescription_NoRemovedToolName guards against pointing
// agents at vibexp_io_search_artifacts, removed in #261.
func TestSemanticSearchDescription_NoRemovedToolName(t *testing.T) {
	if strings.Contains(semanticSearchToolDescription, "vibexp_io_search_artifacts") {
		t.Error("semantic search description names the removed tool vibexp_io_search_artifacts")
	}
	if !strings.Contains(semanticSearchToolDescription, listResourcesToolName) {
		t.Errorf("semantic search description should point at %s", listResourcesToolName)
	}
}
