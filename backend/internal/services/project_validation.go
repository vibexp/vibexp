package services

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// Create-time limits for a project, matching the CreateProjectRequest schema
// (backend/schemas/projects.yaml) and the models.CreateProjectRequest tags.
const (
	projectNameMaxLen        = 255
	projectSlugMaxLen        = 100
	projectDescriptionMaxLen = 1000
	projectURLMaxLen         = 500
)

// ErrProjectValidation is wrapped by every create-time project validation
// error. The wrapping message names the field and the rule it broke, so REST
// (400) and MCP can hand it to the caller as is.
var ErrProjectValidation = errors.New("invalid project")

// ProjectConflictError is returned by CreateProject when the slug or git_url
// is already taken in the team. Existing is the project holding it, so a
// caller can point at that project instead of retrying. It unwraps to the
// repository sentinel (repositories.ErrProjectSlugExists or
// repositories.ErrProjectGitURLExists).
type ProjectConflictError struct {
	// Field is "slug" or "git_url".
	Field    string
	Existing *models.Project
	err      error
}

// Error describes the conflict and the project that already holds the value.
func (e *ProjectConflictError) Error() string {
	if e.Field == projectFieldGitURL {
		return fmt.Sprintf("a project with git_url %q already exists in this team (id %s, slug %q)",
			e.Existing.GitURL, e.Existing.ID, e.Existing.Slug)
	}
	return fmt.Sprintf("a project with slug %q already exists in this team (id %s, git_url %q)",
		e.Existing.Slug, e.Existing.ID, e.Existing.GitURL)
}

// Unwrap returns the repository sentinel, so errors.Is keeps working.
func (e *ProjectConflictError) Unwrap() error { return e.err }

const (
	projectFieldSlug   = "slug"
	projectFieldGitURL = "git_url"
)

// validateCreateProjectRequest enforces the documented create rules. It is
// create-only on purpose: existing projects may carry slugs that predate the
// pattern, and they must stay editable.
func validateCreateProjectRequest(req *models.CreateProjectRequest) error {
	if strings.TrimSpace(req.Name) == "" {
		return projectValidationError("name is required")
	}
	if utf8.RuneCountInString(req.Name) > projectNameMaxLen {
		return projectValidationError(fmt.Sprintf("name must be at most %d characters", projectNameMaxLen))
	}
	if err := validateProjectSlug(req.Slug); err != nil {
		return err
	}
	if utf8.RuneCountInString(req.Description) > projectDescriptionMaxLen {
		return projectValidationError(
			fmt.Sprintf("description must be at most %d characters", projectDescriptionMaxLen))
	}
	if err := validateProjectURL(projectFieldGitURL, req.GitURL); err != nil {
		return err
	}
	return validateProjectURL("homepage", req.Homepage)
}

func validateProjectSlug(slug string) error {
	switch {
	case slug == "":
		return projectValidationError("slug is required")
	case utf8.RuneCountInString(slug) > projectSlugMaxLen:
		return projectValidationError(fmt.Sprintf("slug must be at most %d characters", projectSlugMaxLen))
	case !slugPattern.MatchString(slug):
		return projectValidationError(
			"slug must be lowercase letters and digits in hyphen-separated groups (e.g. my-project)")
	default:
		return nil
	}
}

// validateProjectURL accepts an empty value (the field is optional) or an
// absolute http(s) URL with a host, up to projectURLMaxLen characters.
func validateProjectURL(field, value string) error {
	if value == "" {
		return nil
	}
	if utf8.RuneCountInString(value) > projectURLMaxLen {
		return projectValidationError(fmt.Sprintf("%s must be at most %d characters", field, projectURLMaxLen))
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return projectValidationError(field + " must be an http or https URL")
	}
	return nil
}

func projectValidationError(msg string) error {
	return fmt.Errorf("%w: %s", ErrProjectValidation, msg)
}

// projectConflict turns a repository unique-violation into a
// *ProjectConflictError carrying the existing project. Any other error, or a
// failed lookup, is returned unchanged (it still wraps the sentinel).
func (s *ProjectService) projectConflict(teamID, userID string, req *models.CreateProjectRequest, err error) error {
	var (
		field    string
		existing *models.Project
		getErr   error
	)
	switch {
	case errors.Is(err, repositories.ErrProjectGitURLExists):
		field = projectFieldGitURL
		existing, getErr = s.repo.GetByGitURL(context.Background(), teamID, userID, req.GitURL)
	case errors.Is(err, repositories.ErrProjectSlugExists):
		field = projectFieldSlug
		existing, getErr = s.repo.GetBySlug(context.Background(), teamID, userID, req.Slug)
	default:
		return err
	}
	if getErr != nil || existing == nil {
		s.logger.With("service", "project", "team_id", teamID, "field", field, "error", getErr).
			Warn("Failed to look up the project holding a conflicting value")
		return err
	}
	return &ProjectConflictError{Field: field, Existing: existing, err: err}
}
