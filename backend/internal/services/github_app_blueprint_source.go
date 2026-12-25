package services

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/models"
)

// blueprintOrigin says how an existing blueprint relates to the repository
// being imported.
type blueprintOrigin int

const (
	// originUnknown: the blueprint names no source repository, so it was written
	// in VibeXP or imported before the source was recorded.
	originUnknown blueprintOrigin = iota
	originThisRepository
	originOtherRepository
)

// existingBlueprint is the blueprint an imported file maps to.
type existingBlueprint struct {
	blueprint *models.Blueprint
	origin    blueprintOrigin
	// keepPath is set when the blueprint was found by its slug while another
	// blueprint holds the file's path, which it therefore cannot take.
	keepPath bool
}

// findExistingForReimport returns the blueprint an imported file maps to, or nil
// when the file is new to the project. It matches the canonical path first and
// the slug second. A blueprint of the imported repository wins over one that only
// happens to hold the path, so a repository always finds its own blueprint again.
func (s *GitHubAppService) findExistingForReimport(
	ctx context.Context, job *blueprintImportJob, path, slug string,
) *existingBlueprint {
	var byPath *existingBlueprint
	bp, err := s.blueprintRepo.GetByProjectIDAndPath(ctx, job.userID, job.teamID, job.projectID, path)
	if err == nil && bp != nil {
		byPath = &existingBlueprint{blueprint: bp, origin: s.blueprintOrigin(ctx, job, bp)}
		if byPath.origin == originThisRepository {
			return byPath
		}
	}

	bp, err = s.blueprintRepo.GetByProjectIDAndSlug(ctx, job.userID, job.teamID, job.projectID, slug)
	if err != nil || bp == nil {
		return byPath
	}
	bySlug := &existingBlueprint{blueprint: bp, origin: s.blueprintOrigin(ctx, job, bp), keepPath: byPath != nil}
	if byPath != nil && bySlug.origin != originThisRepository {
		return byPath
	}
	return bySlug
}

func (s *GitHubAppService) blueprintOrigin(
	ctx context.Context, job *blueprintImportJob, bp *models.Blueprint,
) blueprintOrigin {
	if bp.Source == nil || bp.Source.Repo == "" {
		return originUnknown
	}
	if s.isImportedRepository(ctx, job, bp.Source.Repo) {
		return originThisRepository
	}
	return originOtherRepository
}

// isImportedRepository reports whether sourceURL, the repository URL stored on a
// blueprint, is the repository being imported.
//
// A renamed or transferred repository has a new URL. GitHub redirects the old
// name to it, so a URL that differs is looked up and compared by repository id.
// A lookup that fails counts as another repository, because leaving a blueprint
// alone is the safe answer.
//
// The limit: only the address is stored. Once another repository takes the old
// name, GitHub drops the redirect, so the renamed repository no longer finds its
// earlier blueprints, and the repository that took the name counts as their source.
func (s *GitHubAppService) isImportedRepository(
	ctx context.Context, job *blueprintImportJob, sourceURL string,
) bool {
	source, ok := parseRepositoryURL(sourceURL)
	if !ok {
		return false
	}
	current, ok := parseRepositoryURL(job.repo.HTMLURL)
	if !ok || source.host != current.host {
		return false
	}
	if source == current {
		return true
	}
	if same, known := job.sameRepository[source]; known {
		return same
	}

	repo, err := job.client.GetRepositoryByName(ctx, job.installationID, source.owner, source.name)
	if err != nil && !errors.Is(err, external.ErrGitHubRepositoryNotFound) {
		s.logger.With("error", err, "repo_id", job.repo.ID, "team_id", job.teamID).
			Warn("Failed to look up a blueprint's source repository; treating it as another repository")
	}
	same := err == nil && repo != nil && repo.ID == job.repo.ID
	if job.sameRepository == nil {
		job.sameRepository = make(map[repositoryName]bool)
	}
	job.sameRepository[source] = same
	return same
}

// repositoryName identifies a repository by its URL, in lower case because
// GitHub names are not case-sensitive.
type repositoryName struct {
	host, owner, name string
}

func parseRepositoryURL(raw string) (repositoryName, bool) {
	u, err := url.Parse(strings.ToLower(strings.TrimSpace(raw)))
	if err != nil || u.Host == "" {
		return repositoryName{}, false
	}
	owner, name, ok := strings.Cut(strings.Trim(u.Path, "/"), "/")
	name = strings.TrimSuffix(name, ".git")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return repositoryName{}, false
	}
	return repositoryName{host: u.Host, owner: owner, name: name}, true
}

// reconcileOtherRepository handles a file whose place in the project is taken by
// a blueprint of another repository. The blueprint is left alone and reported,
// unless the person who started the import chose to replace it.
func (s *GitHubAppService) reconcileOtherRepository(
	ctx context.Context, job *blueprintImportJob,
	file *external.GitHubFile, existing, imported *models.Blueprint,
) (*models.Blueprint, importOutcome) {
	source := existing.Source.Repo
	conflict := models.BlueprintImportConflict{
		FilePath:         file.Path,
		BlueprintID:      existing.ID,
		Cause:            models.BlueprintImportConflictOtherRepository,
		SourceRepository: source,
		Reason: fmt.Sprintf(
			"A blueprint imported from %s already uses this path or slug; it was left unchanged", source),
	}
	if !job.replaces(existing.ID) {
		job.report.AddConflict(conflict)
		return existing, outcomeConflict
	}
	if existing.Lock != nil {
		conflict.Reason = fmt.Sprintf(
			"The blueprint imported from %s is locked; unlock it before replacing it", source)
		job.report.AddConflict(conflict)
		return existing, outcomeConflict
	}
	// The replaced content is in neither the new repository nor, if it was edited,
	// the old one, so it must be kept as a version before it is overwritten.
	if err := s.snapshotReplacedBlueprint(ctx, job, existing, imported); err != nil {
		s.recordFailedImport(job.report, file.Path, existing.Slug, err)
		return nil, outcomeFailed
	}
	blueprint, outcome := s.refreshFromRepository(ctx, job, file, existing, imported)
	if outcome == outcomeUpdated {
		outcome = outcomeReplaced
	}
	return blueprint, outcome
}

func (s *GitHubAppService) snapshotReplacedBlueprint(
	ctx context.Context, job *blueprintImportJob, existing, imported *models.Blueprint,
) error {
	summary := fmt.Sprintf("Replaced by an import from %s", job.repo.FullName)
	err := s.contentVersionSvc.SnapshotIfChanged(ctx, SnapshotRequest{
		ResourceType:  models.RelationResourceTypeBlueprint,
		ResourceID:    existing.ID,
		TeamID:        job.teamID,
		UserID:        job.userID,
		OldContent:    existing.Content,
		NewContent:    imported.Content,
		OldRawContent: existing.RawContent,
		NewRawContent: imported.RawContent,
		ChangeSummary: &summary,
		ActorType:     models.ActorTypeHuman,
		Origin:        job.writeOrigin,
	})
	if err != nil {
		return fmt.Errorf("failed to keep the replaced content as a version: %w", err)
	}
	return nil
}

// refreshFromRepository overwrites an existing blueprint with the imported file.
func (s *GitHubAppService) refreshFromRepository(
	ctx context.Context, job *blueprintImportJob,
	file *external.GitHubFile, existing, imported *models.Blueprint,
) (*models.Blueprint, importOutcome) {
	applyReimportUpdate(existing, imported)
	if err := s.blueprintRepo.UpdateOnReimport(ctx, existing); err != nil {
		s.recordFailedImport(job.report, file.Path, existing.Slug, err)
		return nil, outcomeFailed
	}
	s.recordUpdated(file, job.teamID, existing, job.report)
	return existing, outcomeUpdated
}
