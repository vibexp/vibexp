package services

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

const (
	thisRepoURL  = "https://github.com/o/r"
	otherRepoURL = "https://github.com/o/other"
)

// recordingVersions keeps the snapshots it is asked for.
type recordingVersions struct {
	ContentVersionServiceInterface
	snapshots []SnapshotRequest
	err       error
}

func (r *recordingVersions) SnapshotIfChanged(_ context.Context, req SnapshotRequest) error {
	r.snapshots = append(r.snapshots, req)
	return r.err
}

// otherRepoFixture imports CLAUDE.md of o/r into a project where blueprints may
// already hold its path or its slug.
type otherRepoFixture struct {
	svc      *GitHubAppService
	repo     *MockBlueprintRepository
	client   *MockGitHubAppClient
	versions *recordingVersions
	job      *blueprintImportJob
}

func newOtherRepoFixture(byPath, bySlug *models.Blueprint) *otherRepoFixture {
	svc, repo := newSanitizeTestService()
	versions := &recordingVersions{}
	svc.contentVersionSvc = versions
	client := new(MockGitHubAppClient)

	find := func(method, arg string, bp *models.Blueprint) {
		var err error
		if bp == nil {
			err = repositories.ErrBlueprintNotFound
		}
		repo.On(method, mock.Anything, "u", "t", "p", arg).Return(bp, err).Maybe()
	}
	find("GetByProjectIDAndPath", "CLAUDE.md", byPath)
	find("GetByProjectIDAndSlug", "claude-from-r", bySlug)
	repo.On("Create", mock.Anything, mock.Anything).Return(nil).Maybe()
	repo.On("UpdateOnReimport", mock.Anything, mock.Anything).Return(nil).Maybe()

	return &otherRepoFixture{svc: svc, repo: repo, client: client, versions: versions, job: &blueprintImportJob{
		client: client, installationID: 7, userID: "u", teamID: "t", projectID: "p",
		report: &models.BlueprintImportReport{},
		repo:   &models.GitHubRepository{ID: 100, Name: "r", FullName: "o/r", HTMLURL: thisRepoURL},
	}}
}

func (f *otherRepoFixture) importFile() {
	f.svc.importSingleFile(context.Background(), f.job,
		&external.GitHubFile{Path: "CLAUDE.md", Content: "# mine", BlobSHA: "blob"})
}

// otherIsAnotherRepository lets GitHub answer that o/other is a repository of its own.
func (f *otherRepoFixture) otherIsAnotherRepository() {
	f.client.On("GetRepositoryByName", mock.Anything, int64(7), "o", "other").
		Return(&models.GitHubRepository{ID: 200, HTMLURL: otherRepoURL}, nil)
}

func importedBlueprint(id, path, sourceRepo string) *models.Blueprint {
	return &models.Blueprint{
		ID: id, Slug: "slug-" + id, Path: path, Content: "# old", RawContent: "# old raw",
		ContentSHA: "sha", SourceContentSHA: "sha",
		Source: &models.BlueprintSource{Repo: sourceRepo, BlobSHA: "old-blob"},
	}
}

func (f *otherRepoFixture) assertLeftAlone(t *testing.T, bp *models.Blueprint) models.BlueprintImportConflict {
	t.Helper()
	assert.Equal(t, "# old", bp.Content)
	f.repo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	f.repo.AssertNotCalled(t, "UpdateOnReimport", mock.Anything, mock.Anything)
	assert.Equal(t, 1, f.job.report.TotalConflicts)
	require.Len(t, f.job.report.ConflictItems, 1)
	conflict := f.job.report.ConflictItems[0]
	assert.Equal(t, bp.ID, conflict.BlueprintID)
	assert.Equal(t, "CLAUDE.md", conflict.FilePath)
	return conflict
}

func TestImport_LeavesAnotherRepositorysBlueprintAlone(t *testing.T) {
	sameFile := importedBlueprint("other", "CLAUDE.md", otherRepoURL)
	sameFile.Source.BlobSHA = "blob"
	otherHost := importedBlueprint("other", "CLAUDE.md", "https://git.example.com/o/r")

	tests := map[string]struct{ byPath, bySlug *models.Blueprint }{
		"holds the path":              {byPath: importedBlueprint("other", "CLAUDE.md", otherRepoURL)},
		"holds the slug":              {bySlug: importedBlueprint("other", "AGENTS.md", otherRepoURL)},
		"has the same file content":   {byPath: sameFile},
		"same name on another server": {byPath: otherHost},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newOtherRepoFixture(tt.byPath, tt.bySlug)
			f.otherIsAnotherRepository()
			other := tt.byPath
			if other == nil {
				other = tt.bySlug
			}

			f.importFile()

			conflict := f.assertLeftAlone(t, other)
			assert.Equal(t, models.BlueprintImportConflictOtherRepository, conflict.Cause)
			assert.Equal(t, other.Source.Repo, conflict.SourceRepository)
			assert.Contains(t, conflict.Reason, other.Source.Repo)
		})
	}
}

func TestImport_BlueprintWrittenInVibeXPIsReportedAsEdited(t *testing.T) {
	own := &models.Blueprint{ID: "own", Path: "CLAUDE.md", Content: "# old", ContentSHA: "sha"}
	f := newOtherRepoFixture(own, nil)
	f.job.replaceIDs = []string{"own"}

	f.importFile()

	conflict := f.assertLeftAlone(t, own)
	assert.Equal(t, models.BlueprintImportConflictEdited, conflict.Cause)
	assert.Empty(t, conflict.SourceRepository)
}

// The repository's own blueprint, found by its slug, is updated even while
// another repository's blueprint holds the path.
func TestImport_OwnBlueprintWinsOverTheOneHoldingThePath(t *testing.T) {
	other := importedBlueprint("other", "CLAUDE.md", otherRepoURL)
	own := importedBlueprint("own", "CLAUDE-2.md", thisRepoURL)
	f := newOtherRepoFixture(other, own)
	f.otherIsAnotherRepository()

	f.importFile()

	assert.Equal(t, "# old", other.Content)
	assert.Equal(t, "# mine", own.Content)
	assert.Equal(t, "CLAUDE-2.md", own.Path)
	assert.Equal(t, 1, f.job.report.TotalUpdated)
	assert.Zero(t, f.job.report.TotalConflicts)
}

func TestImport_RecognisesItsOwnRepository(t *testing.T) {
	for name, source := range map[string]string{
		"same URL": thisRepoURL, "other case": "https://GitHub.com/O/R", "git suffix": thisRepoURL + ".git/",
	} {
		t.Run(name, func(t *testing.T) {
			bp := importedBlueprint("own", "CLAUDE.md", source)
			f := newOtherRepoFixture(bp, nil)

			f.importFile()

			assert.Equal(t, 1, f.job.report.TotalUpdated)
			assert.Equal(t, "# mine", bp.Content)
			assert.Empty(t, f.versions.snapshots)
			f.client.AssertNotCalled(t, "GetRepositoryByName", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestImport_RenamedRepository(t *testing.T) {
	t.Run("is recognised through GitHub's redirect, with one lookup per run", func(t *testing.T) {
		bp := importedBlueprint("own", "CLAUDE.md", "https://github.com/former/name")
		f := newOtherRepoFixture(bp, nil)
		f.client.On("GetRepositoryByName", mock.Anything, int64(7), "former", "name").
			Return(&models.GitHubRepository{ID: 100, HTMLURL: thisRepoURL}, nil).Once()

		f.importFile()
		assert.Equal(t, 1, f.job.report.TotalUpdated)
		assert.Equal(t, thisRepoURL, bp.Source.Repo, "the new address is stored")

		bp.Source = &models.BlueprintSource{Repo: "https://github.com/former/name", BlobSHA: "old-blob"}
		f.importFile()
		assert.Equal(t, 2, f.job.report.TotalUpdated)
		f.client.AssertExpectations(t)
	})

	for name, err := range map[string]error{
		"GitHub does not know": external.ErrGitHubRepositoryNotFound,
		"the lookup fails":     errors.New("bad gateway"),
	} {
		t.Run("is left alone when "+name, func(t *testing.T) {
			bp := importedBlueprint("other", "CLAUDE.md", otherRepoURL)
			f := newOtherRepoFixture(bp, nil)
			f.client.On("GetRepositoryByName", mock.Anything, int64(7), "o", "other").Return(nil, err)

			f.importFile()

			conflict := f.assertLeftAlone(t, bp)
			assert.Equal(t, models.BlueprintImportConflictOtherRepository, conflict.Cause)
		})
	}
}

func TestImport_ReplacesAnotherRepositorysBlueprintWhenChosen(t *testing.T) {
	newEdited := func() *models.Blueprint {
		bp := importedBlueprint("other", "CLAUDE.md", otherRepoURL)
		bp.ContentSHA = "edited"
		return bp
	}

	t.Run("the old content stays as a version", func(t *testing.T) {
		bp := newEdited()
		f := newOtherRepoFixture(bp, nil)
		f.otherIsAnotherRepository()
		f.job.replaceIDs = []string{"other"}
		f.job.writeOrigin = &models.WriteOrigin{}

		f.importFile()

		assert.Zero(t, f.job.report.TotalConflicts)
		require.Len(t, f.job.report.UpdatedItems, 1)
		assert.Equal(t, "other", f.job.report.UpdatedItems[0].BlueprintID)
		assert.Equal(t, "# mine", bp.Content)
		assert.Equal(t, thisRepoURL, bp.Source.Repo)
		assert.Equal(t, "slug-other", bp.Slug)

		require.Len(t, f.versions.snapshots, 1)
		snapshot := f.versions.snapshots[0]
		assert.Equal(t, "other", snapshot.ResourceID)
		assert.Equal(t, "# old", snapshot.OldContent)
		assert.Equal(t, "# old raw", snapshot.OldRawContent)
		assert.Equal(t, "# mine", snapshot.NewContent)
		assert.Equal(t, "# mine", snapshot.NewRawContent)
		assert.Same(t, f.job.writeOrigin, snapshot.Origin)
	})

	t.Run("nothing is overwritten when the version cannot be saved", func(t *testing.T) {
		bp := newEdited()
		f := newOtherRepoFixture(bp, nil)
		f.otherIsAnotherRepository()
		f.job.replaceIDs = []string{"other"}
		f.versions.err = errors.New("database down")

		f.importFile()

		assert.Equal(t, "# old", bp.Content)
		assert.Equal(t, 1, f.job.report.TotalFailed)
		f.repo.AssertNotCalled(t, "UpdateOnReimport", mock.Anything, mock.Anything)
	})

	t.Run("a choice for another blueprint changes nothing", func(t *testing.T) {
		bp := newEdited()
		f := newOtherRepoFixture(bp, nil)
		f.otherIsAnotherRepository()
		f.job.replaceIDs = []string{"something-else"}

		f.importFile()

		f.assertLeftAlone(t, bp)
	})

	t.Run("a locked blueprint is not replaced", func(t *testing.T) {
		bp := newEdited()
		bp.Lock = &models.ResourceLock{}
		f := newOtherRepoFixture(bp, nil)
		f.otherIsAnotherRepository()
		f.job.replaceIDs = []string{"other"}

		f.importFile()

		assert.Contains(t, f.assertLeftAlone(t, bp).Reason, "locked")
		assert.Empty(t, f.versions.snapshots)
	})
}

func TestImport_SlugTakenInAnotherProjectIsExplained(t *testing.T) {
	f := newOtherRepoFixture(nil, nil)
	f.repo.ExpectedCalls = removeMockCall(f.repo.ExpectedCalls, "Create", "")
	f.repo.On("Create", mock.Anything, mock.Anything).
		Return(fmt.Errorf("create: %w", repositories.ErrBlueprintSlugTaken))

	f.importFile()

	require.Len(t, f.job.report.FailedItems, 1)
	assert.Contains(t, f.job.report.FailedItems[0].Error, `"claude-from-r"`)
	assert.Contains(t, f.job.report.FailedItems[0].Error, "another project of this team")
}

func TestParseRepositoryURL(t *testing.T) {
	for _, raw := range []string{"", "not a url", "https://github.com", "https://github.com/o", "https://github.com/o/r/tree/main"} {
		_, ok := parseRepositoryURL(raw)
		assert.False(t, ok, raw)
	}
}
