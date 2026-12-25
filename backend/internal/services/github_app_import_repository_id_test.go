package services

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/external"
	"github.com/vibexp/vibexp/internal/models"
)

// The fixture imports repository 100 at o/r.
const (
	thisRepoID  = int64(100)
	otherRepoID = int64(200)
)

func blueprintOfRepository(sourceRepo string, repoID int64) *models.Blueprint {
	bp := importedBlueprint("bp", "CLAUDE.md", sourceRepo)
	bp.Source.RepoID = repoID
	return bp
}

// A repository was renamed and a new one took its name: the address on the
// blueprint is that of the imported repository, but the id is not.
func TestImport_ReusedRepositoryNameLeavesTheBlueprintAlone(t *testing.T) {
	bp := blueprintOfRepository(thisRepoURL, otherRepoID)
	f := newOtherRepoFixture(bp, nil)

	f.importFile()

	conflict := f.assertLeftAlone(t, bp)
	assert.Equal(t, models.BlueprintImportConflictOtherRepository, conflict.Cause)
	assert.Equal(t, thisRepoURL, conflict.SourceRepository)
	assert.Contains(t, conflict.Reason, "an earlier repository at "+thisRepoURL)
	assert.Equal(t, otherRepoID, bp.Source.RepoID)
}

// The other side of the same story: the renamed repository finds its blueprint
// although GitHub no longer redirects the old name to it.
func TestImport_RenamedRepositoryFindsItsBlueprintByID(t *testing.T) {
	bp := blueprintOfRepository(otherRepoURL, thisRepoID)
	f := newOtherRepoFixture(bp, nil)

	f.importFile()

	assert.Equal(t, 1, f.job.report.TotalUpdated)
	assert.Equal(t, "# mine", bp.Content)
	assert.Equal(t, thisRepoURL, bp.Source.Repo)
	assert.Equal(t, thisRepoID, bp.Source.RepoID)
	f.client.AssertNotCalled(t, "GetRepositoryByName", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

// Ids are only unique within one GitHub server.
func TestImport_SameIDOnAnotherServerIsAnotherRepository(t *testing.T) {
	bp := blueprintOfRepository("https://git.example.com/o/r", thisRepoID)
	f := newOtherRepoFixture(bp, nil)

	f.importFile()

	f.assertLeftAlone(t, bp)
}

func TestImport_StoresTheRepositoryID(t *testing.T) {
	t.Run("on a new blueprint", func(t *testing.T) {
		f := newOtherRepoFixture(nil, nil)

		f.importFile()

		f.repo.AssertCalled(t, "Create", mock.Anything, mock.MatchedBy(func(bp *models.Blueprint) bool {
			return bp.Source.RepoID == thisRepoID
		}))
	})

	t.Run("on an updated blueprint without one", func(t *testing.T) {
		bp := blueprintOfRepository(thisRepoURL, 0)
		f := newOtherRepoFixture(bp, nil)

		f.importFile()

		assert.Equal(t, 1, f.job.report.TotalUpdated)
		assert.Equal(t, thisRepoID, bp.Source.RepoID)
	})

	unchanged := map[string]func(*models.Blueprint){
		"on an up-to-date blueprint without one": func(bp *models.Blueprint) { bp.Source.BlobSHA = "blob" },
		"on an edited blueprint without one":     func(bp *models.Blueprint) { bp.ContentSHA = "edited" },
	}
	for name, prepare := range unchanged {
		t.Run(name, func(t *testing.T) {
			bp := blueprintOfRepository(thisRepoURL, 0)
			prepare(bp)
			f := newOtherRepoFixture(bp, nil)
			f.repo.On("SetSourceRepositoryID", mock.Anything, "t", "bp", thisRepoID).Return(nil).Once()

			f.importFile()

			f.repo.AssertNumberOfCalls(t, "SetSourceRepositoryID", 1)
			f.repo.AssertNotCalled(t, "UpdateOnReimport", mock.Anything, mock.Anything)
			assert.Equal(t, "# old", bp.Content)
		})
	}
}

// The redirect that finds this blueprint can go away, the stored id stays.
func TestImport_StoresTheRepositoryIDWhenTheRedirectFindsTheBlueprint(t *testing.T) {
	bp := blueprintOfRepository("https://github.com/former/name", 0)
	bp.Source.BlobSHA = "blob"
	f := newOtherRepoFixture(bp, nil)
	f.client.On("GetRepositoryByName", mock.Anything, int64(7), "former", "name").
		Return(&models.GitHubRepository{ID: thisRepoID, HTMLURL: thisRepoURL}, nil).Once()
	f.repo.On("SetSourceRepositoryID", mock.Anything, "t", "bp", thisRepoID).Return(nil).Once()

	f.importFile()

	assert.Equal(t, 1, f.job.report.TotalUpToDate)
	f.repo.AssertNumberOfCalls(t, "SetSourceRepositoryID", 1)
}

func TestImport_DoesNotStoreTheRepositoryIDTwiceOrOnOthers(t *testing.T) {
	known := blueprintOfRepository(thisRepoURL, thisRepoID)
	known.Source.BlobSHA = "blob"
	written := importedBlueprint("bp", "CLAUDE.md", "")
	written.Source = nil
	written.ContentSHA = "edited"

	for name, bp := range map[string]*models.Blueprint{
		"it is there already":              known,
		"it belongs to another repository": blueprintOfRepository(otherRepoURL, 0),
		"it was written in VibeXP":         written,
	} {
		t.Run(name, func(t *testing.T) {
			f := newOtherRepoFixture(bp, nil)
			f.otherIsAnotherRepository()

			f.importFile()

			f.repo.AssertNotCalled(t, "SetSourceRepositoryID", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		})
	}
}

func TestImport_FailingToStoreTheRepositoryIDDoesNotFailTheFile(t *testing.T) {
	bp := blueprintOfRepository(thisRepoURL, 0)
	bp.Source.BlobSHA = "blob"
	f := newOtherRepoFixture(bp, nil)
	f.repo.On("SetSourceRepositoryID", mock.Anything, "t", "bp", thisRepoID).Return(errors.New("down")).Once()

	f.importFile()

	assert.Equal(t, 1, f.job.report.TotalUpToDate)
	assert.Zero(t, f.job.report.TotalFailed)
}

// Replacing hands the blueprint over to the imported repository, id included.
func TestImport_ReplacingTakesOverTheRepositoryID(t *testing.T) {
	bp := blueprintOfRepository(thisRepoURL, otherRepoID)
	f := newOtherRepoFixture(bp, nil)
	f.job.replaceIDs = []string{bp.ID}

	blueprint, outcome := f.svc.importSingleFileWithOutcome(context.Background(), f.job,
		&external.GitHubFile{Path: "CLAUDE.md", Content: "# mine", BlobSHA: "blob"})

	require.Equal(t, outcomeReplaced, outcome)
	assert.Equal(t, thisRepoID, blueprint.Source.RepoID)
	assert.Len(t, f.versions.snapshots, 1)
}
