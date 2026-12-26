package server

import (
	"fmt"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/vibexp/vibexp/internal/models"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
)

// Converters for the projects an organization's administrators see (#1773).
// They were shared with the instance-wide project views until those were
// removed (#1783).

// toGenAdminProjectTeam converts the owning team.
func toGenAdminProjectTeam(t models.AdminProjectTeam) (organizationsgen.AdminProjectTeam, error) {
	id, err := uuid.Parse(t.ID)
	if err != nil {
		return organizationsgen.AdminProjectTeam{}, fmt.Errorf("project team id %q is not a UUID: %w", t.ID, err)
	}
	return organizationsgen.AdminProjectTeam{Id: id, Name: t.Name, Slug: t.Slug}, nil
}

// toGenAdminProjectListItem converts one project-list row.
func toGenAdminProjectListItem(p models.AdminProjectListItem) (organizationsgen.AdminProjectListItem, error) {
	id, err := uuid.Parse(p.ID)
	if err != nil {
		return organizationsgen.AdminProjectListItem{}, fmt.Errorf("project id %q is not a UUID: %w", p.ID, err)
	}
	team, err := toGenAdminProjectTeam(p.Team)
	if err != nil {
		return organizationsgen.AdminProjectListItem{}, err
	}
	owner, err := toGenAdminTeamOwner(p.Owner)
	if err != nil {
		return organizationsgen.AdminProjectListItem{}, err
	}
	return organizationsgen.AdminProjectListItem{
		Id:                    id,
		Name:                  p.Name,
		Slug:                  p.Slug,
		Team:                  team,
		Owner:                 owner,
		CreatedAt:             p.CreatedAt,
		UpdatedAt:             p.UpdatedAt,
		ResourceCounts:        toGenAdminProjectResourceCounts(p.ResourceCounts),
		LastResourceCreatedAt: p.LastResourceCreatedAt,
	}, nil
}

// toGenAdminProjectResourceCounts converts the project-scoped counts, shared by
// the list row and the detail so the two can never disagree.
func toGenAdminProjectResourceCounts(c models.AdminProjectResourceCounts) organizationsgen.AdminProjectResourceCounts {
	return organizationsgen.AdminProjectResourceCounts{
		Prompts:    c.Prompts,
		Artifacts:  c.Artifacts,
		Memories:   c.Memories,
		Blueprints: c.Blueprints,
		FeedItems:  c.FeedItems,
		Total:      c.Total,
	}
}

// toGenAdminProjectList converts a project page. The projects slice is always
// non-nil so the required array serializes as [], never null (#125).
func toGenAdminProjectList(l models.AdminProjectList) (organizationsgen.AdminProjectListResponse, error) {
	projects := make([]organizationsgen.AdminProjectListItem, 0, len(l.Projects))
	for _, p := range l.Projects {
		gp, err := toGenAdminProjectListItem(p)
		if err != nil {
			return organizationsgen.AdminProjectListResponse{}, err
		}
		projects = append(projects, gp)
	}
	return organizationsgen.AdminProjectListResponse{
		Projects:   projects,
		TotalCount: l.TotalCount,
		Page:       l.Page,
		PerPage:    l.PerPage,
		TotalPages: l.TotalPages,
	}, nil
}

// toGenOrganizationProject converts a project for the organization's
// administrators. The project's description, repository and homepage are the
// team's to show, so they are not copied.
func toGenOrganizationProject(d *models.AdminProjectDetail) (organizationsgen.OrganizationProject, error) {
	id, err := uuid.Parse(d.ID)
	if err != nil {
		return organizationsgen.OrganizationProject{}, fmt.Errorf("project id %q is not a UUID: %w", d.ID, err)
	}
	team, err := toGenAdminProjectTeam(d.Team)
	if err != nil {
		return organizationsgen.OrganizationProject{}, err
	}
	owner, err := toGenAdminTeamOwner(d.Owner)
	if err != nil {
		return organizationsgen.OrganizationProject{}, err
	}
	return organizationsgen.OrganizationProject{
		Id:             id,
		Name:           d.Name,
		Slug:           d.Slug,
		Team:           team,
		Owner:          owner,
		ResourceCounts: toGenAdminProjectResourceCounts(d.ResourceCounts),
		CreatedAt:      d.CreatedAt,
		UpdatedAt:      d.UpdatedAt,
	}, nil
}

// toGenAdminResourceCounts converts per-type authored-resource counts to the
// generated shared AdminResourceCounts schema.
func toGenAdminResourceCounts(c models.AdminResourceCounts) organizationsgen.AdminResourceCounts {
	return organizationsgen.AdminResourceCounts{
		Prompts:     c.Prompts,
		Memories:    c.Memories,
		Artifacts:   c.Artifacts,
		Blueprints:  c.Blueprints,
		Agents:      c.Agents,
		Feeds:       c.Feeds,
		FeedItems:   c.FeedItems,
		Comments:    c.Comments,
		Attachments: c.Attachments,
		Total:       c.Total,
	}
}

// toGenAdminTeamOwner converts a domain team owner to the generated type.
func toGenAdminTeamOwner(o models.AdminTeamOwner) (organizationsgen.AdminTeamOwner, error) {
	id, err := uuid.Parse(o.ID)
	if err != nil {
		return organizationsgen.AdminTeamOwner{}, fmt.Errorf("team owner id %q is not a UUID: %w", o.ID, err)
	}
	return organizationsgen.AdminTeamOwner{Id: id, Email: openapi_types.Email(o.Email), Name: o.Name}, nil
}
