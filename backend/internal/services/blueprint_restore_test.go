package services_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/logging/logtest"
	"github.com/vibexp/vibexp/internal/models"
	repomocks "github.com/vibexp/vibexp/internal/repositories/mocks"
	"github.com/vibexp/vibexp/internal/services"
	servicemocks "github.com/vibexp/vibexp/internal/services/mocks"
)

const importedRaw = "---\nname: Old title\ndescription: Old description\nmodel: opus\n---\nold body"

// restorable is an imported blueprint as it looks after an edit in VibeXP.
func restorable() *models.Blueprint {
	return &models.Blueprint{
		ID: "bp-1", ProjectID: "p1", Slug: "doc", TeamID: "t1", UserID: "u1",
		Title: "New title", Description: "New description", Type: "general",
		Content: "new body", RawContent: "---\nmodel: haiku\n---\nnew body",
		Metadata: map[string]interface{}{"model": "haiku"},
		Path:     "docs/doc.md",
		Source:   &models.BlueprintSource{Repo: "https://github.com/org/repo"},
	}
}

func sha(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// restoreVersion restores version 1 of existing and returns the result together
// with the snapshot request of the state before the restore.
func restoreVersion(
	t *testing.T, existing *models.Blueprint, version *models.ContentVersion,
) (*models.Blueprint, *services.SnapshotRequest) {
	t.Helper()
	repo := repomocks.NewMockBlueprintRepository(t)
	cvs := servicemocks.NewMockContentVersionServiceInterface(t)
	logger, _ := logtest.New()

	repo.EXPECT().GetByProjectIDAndSlug(mock.Anything, "u1", "t1", "p1", "doc").Return(existing, nil).Once()
	repo.EXPECT().Update(mock.Anything, mock.Anything).Return(nil).Once()
	cvs.EXPECT().GetVersion(mock.Anything, "t1", "blueprint", "bp-1", 1).Return(version, nil).Once()
	var snapshot *services.SnapshotRequest
	cvs.EXPECT().SnapshotIfChanged(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, req services.SnapshotRequest) error {
			snapshot = &req
			return nil
		}).Maybe()

	svc := services.NewBlueprintService(services.BlueprintServiceDeps{
		Repo: repo, Authz: permissiveAuthz(t), Logger: logger, ContentVersionSvc: cvs,
	})
	restored, err := svc.RestoreBlueprintVersionInTeam(context.Background(), "u1", "t1", "p1", "doc", 1, nil)
	require.NoError(t, err)
	return restored, snapshot
}

func TestBlueprintService_Restore_BringsBackTheFrontmatterFields(t *testing.T) {
	restored, _ := restoreVersion(t, restorable(),
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})

	assert.Equal(t, "Old title", restored.Title)
	assert.Equal(t, "Old description", restored.Description)
	assert.Equal(t, map[string]interface{}{"model": "opus"}, restored.Metadata)
	assert.Equal(t, "old body", restored.Content)
	assert.Equal(t, importedRaw, restored.RawContent, "the raw content comes back byte for byte")
}

func TestBlueprintService_Restore_FrontmatterOnlyKeepsThePreviousState(t *testing.T) {
	existing := restorable()
	existing.Content = "old body"
	existing.RawContent = "---\nmodel: haiku\n---\nold body"

	_, snapshot := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})

	require.NotNil(t, snapshot, "the text is the same, but the frontmatter is not")
	assert.Equal(t, "---\ndescription: New description\nmodel: haiku\nname: New title\n---\nold body",
		snapshot.OldRawContent, "the title and description have no other place in a version")
	assert.Equal(t, importedRaw, snapshot.NewRawContent)
}

func TestBlueprintService_Restore_LockedKeepsItsMetadata(t *testing.T) {
	existing := restorable()
	existing.Lock = &models.ResourceLock{LockedBy: "u2"}

	restored, _ := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})

	assert.Equal(t, map[string]interface{}{"model": "haiku"}, restored.Metadata, "metadata is frozen")
	assert.Equal(t, "---\nmodel: haiku\n---\nold body", restored.RawContent, "raw content agrees with it")
	assert.Equal(t, "Old title", restored.Title, "title is not frozen")
	assert.Equal(t, "Old description", restored.Description)
}

func TestBlueprintService_Restore_LockedWithTheSameMetadataIsExact(t *testing.T) {
	existing := restorable()
	existing.Lock = &models.ResourceLock{LockedBy: "u2"}
	existing.Metadata = map[string]interface{}{"model": "opus"}

	restored, _ := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})

	assert.Equal(t, importedRaw, restored.RawContent)
}

// name, title and description are ordinary metadata keys unless an import moved
// them into the blueprint's own fields.
func TestBlueprintService_Restore_KeepsMetadataKeysThatWereNeverMoved(t *testing.T) {
	version := &models.ContentVersion{
		Content: "old body", RawContent: "---\ndescription: for the tool\nmodel: opus\n---\nold body",
	}
	want := map[string]interface{}{"description": "for the tool", "model": "opus"}

	t.Run("written in VibeXP", func(t *testing.T) {
		existing := restorable()
		existing.Source = nil

		restored, _ := restoreVersion(t, existing, version)

		assert.Equal(t, want, restored.Metadata)
		assert.Equal(t, "New title", restored.Title, "the version does not know the title")
		assert.Equal(t, "New description", restored.Description)
	})

	t.Run("imported, key added to the metadata later", func(t *testing.T) {
		existing := restorable()
		existing.Metadata["description"] = "changed"

		restored, _ := restoreVersion(t, existing, version)

		assert.Equal(t, want, restored.Metadata)
		assert.Equal(t, "New description", restored.Description)
	})
}

func TestBlueprintService_Restore_SkillNameStaysOutOfTheMetadata(t *testing.T) {
	existing := restorable()
	existing.Source = nil
	existing.Type = "claude-code"
	existing.Subtype = lockPtr("skills")
	existing.Path = ".claude/skills/doc/SKILL.md"
	raw := "---\nmodel: opus\nname: doc\n---\nold body"

	restored, _ := restoreVersion(t, existing, &models.ContentVersion{Content: "old body", RawContent: raw})

	assert.Equal(t, map[string]interface{}{"model": "opus"}, restored.Metadata)
	assert.Equal(t, "doc", restored.Title)
	assert.Equal(t, raw, restored.RawContent)
}

func TestBlueprintService_Restore_VersionsWithoutFrontmatter(t *testing.T) {
	t.Run("a version without metadata clears it", func(t *testing.T) {
		restored, _ := restoreVersion(t, restorable(),
			&models.ContentVersion{Content: "old body", RawContent: "old body"})

		assert.Empty(t, restored.Metadata)
		assert.Equal(t, "New title", restored.Title)
		assert.Equal(t, "old body", restored.RawContent)
	})

	t.Run("a block inside the text itself is text", func(t *testing.T) {
		restored, _ := restoreVersion(t, restorable(),
			&models.ContentVersion{Content: importedRaw, RawContent: importedRaw})

		assert.Empty(t, restored.Metadata)
		assert.Equal(t, "New title", restored.Title)
		assert.Equal(t, importedRaw, restored.Content)
	})

	t.Run("a version from before raw content was stored keeps the fields", func(t *testing.T) {
		restored, _ := restoreVersion(t, restorable(), &models.ContentVersion{Content: "old body"})

		assert.Equal(t, map[string]interface{}{"model": "haiku"}, restored.Metadata)
		assert.Equal(t, "---\nmodel: haiku\n---\nold body", restored.RawContent)
	})
}

// A sub-agent needs a model. A version without one can still be restored: it
// keeps the current metadata.
func TestBlueprintService_Restore_SubAgentKeepsItsModel(t *testing.T) {
	existing := restorable()
	existing.Subtype = lockPtr("sub-agents")

	restored, _ := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: "old body"})

	assert.Equal(t, map[string]interface{}{"model": "haiku"}, restored.Metadata)
	assert.Equal(t, "---\nmodel: haiku\n---\nold body", restored.RawContent)
}

// Restoring the version a restore saved undoes that restore completely.
func TestBlueprintService_Restore_CanBeUndone(t *testing.T) {
	restored, snapshot := restoreVersion(t, restorable(),
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})
	require.NotNil(t, snapshot)

	undone, _ := restoreVersion(t, restored,
		&models.ContentVersion{Content: snapshot.OldContent, RawContent: snapshot.OldRawContent})

	before := restorable()
	assert.Equal(t, before.Title, undone.Title)
	assert.Equal(t, before.Description, undone.Description)
	assert.Equal(t, before.Metadata, undone.Metadata)
	assert.Equal(t, before.Content, undone.Content)
}

func TestBlueprintService_Restore_UndoBringsBackAnEmptyDescription(t *testing.T) {
	existing := restorable()
	existing.Description = ""
	restored, snapshot := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})
	require.NotNil(t, snapshot)
	require.Equal(t, "Old description", restored.Description)

	undone, _ := restoreVersion(t, restored,
		&models.ContentVersion{Content: snapshot.OldContent, RawContent: snapshot.OldRawContent})

	assert.Empty(t, undone.Description)
}

// The imported bytes are saved as they are, so that an undo makes the blueprint
// count as unedited again and the next import can update it.
func TestBlueprintService_Restore_SavesTheExactImportedBytes(t *testing.T) {
	const named = "---\n# keep me\nname: New title\ndescription: New description\nmodel: haiku\n---\nnew body"
	tests := map[string]struct {
		raw       string
		sourceSHA string
	}{
		"the latest import":            {raw: named, sourceSHA: sha(named)},
		"an earlier import":            {raw: named, sourceSHA: sha("another file")},
		"an import that names nothing": {raw: "new body", sourceSHA: sha("new body")},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			existing := restorable()
			existing.RawContent, existing.ContentSHA, existing.SourceContentSHA = tt.raw, sha(tt.raw), tt.sourceSHA

			restored, snapshot := restoreVersion(t, existing,
				&models.ContentVersion{Content: "old body", RawContent: importedRaw})
			require.NotNil(t, snapshot)
			assert.Equal(t, tt.raw, snapshot.OldRawContent)

			undone, _ := restoreVersion(t, restored,
				&models.ContentVersion{Content: snapshot.OldContent, RawContent: snapshot.OldRawContent})
			assert.Equal(t, sha(tt.raw), undone.ContentSHA)
		})
	}
}

// The title and description can be all that changes, as on a locked blueprint.
func TestBlueprintService_Restore_LockedSavesTheReplacedTitle(t *testing.T) {
	existing := restorable()
	existing.Lock = &models.ResourceLock{LockedBy: "u2"}
	existing.Content = "old body"
	existing.RawContent = "---\nmodel: haiku\n---\nold body"

	restored, snapshot := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})

	assert.Equal(t, "Old title", restored.Title)
	require.NotNil(t, snapshot)
	assert.Contains(t, snapshot.OldRawContent, "name: New title")
	assert.NotEqual(t, snapshot.OldRawContent, snapshot.NewRawContent)
}

func TestBlueprintService_Restore_NothingChangedSavesNoVersion(t *testing.T) {
	existing := restorable()
	existing.Title, existing.Description = "Old title", "Old description"
	existing.Content, existing.RawContent = "old body", importedRaw
	existing.Metadata = map[string]interface{}{"model": "opus"}

	_, snapshot := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})

	assert.Nil(t, snapshot)
}

// The title of a skill is its directory, whatever title its file has.
func TestBlueprintService_Restore_SameSkillWithATitleSavesNoVersion(t *testing.T) {
	raw := "---\nname: doc\ntitle: Nice\nmodel: opus\n---\nold body"
	existing := restorable()
	existing.Type = "claude-code"
	existing.Subtype = lockPtr("skills")
	existing.Path = ".claude/skills/doc/SKILL.md"
	existing.Title = "doc"
	existing.Content, existing.RawContent = "old body", raw
	existing.Metadata = map[string]interface{}{"model": "opus"}

	restored, snapshot := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: raw})

	assert.Equal(t, "doc", restored.Title)
	assert.Nil(t, snapshot)
}

// A skill written in VibeXP always has a frontmatter, so a version without one
// says nothing about the metadata.
func TestBlueprintService_Restore_SkillVersionWithoutFrontmatter(t *testing.T) {
	existing := restorable()
	existing.Source = nil
	existing.Type = "claude-code"
	existing.Subtype = lockPtr("skills")
	existing.PathDerived = true

	restored, _ := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: "old body"})

	assert.Equal(t, map[string]interface{}{"model": "haiku"}, restored.Metadata)
	assert.Equal(t, "---\nmodel: haiku\nname: doc\n---\nold body", restored.RawContent)
}

func TestBlueprintService_Restore_RenamedSkillKeepsItsNewName(t *testing.T) {
	existing := restorable()
	existing.Source = nil
	existing.Type = "claude-code"
	existing.Subtype = lockPtr("skills")
	existing.PathDerived = true
	existing.Path = ".claude/skills/doc/SKILL.md"

	restored, _ := restoreVersion(t, existing, &models.ContentVersion{
		Content: "old body", RawContent: "---\nmodel: opus\nname: before-rename\n---\nold body",
	})

	assert.Equal(t, "doc", restored.Title)
	assert.Equal(t, "---\nmodel: opus\nname: doc\n---\nold body", restored.RawContent)
}

func TestBlueprintService_Restore_ExactImportLiftsEveryField(t *testing.T) {
	existing := restorable()
	existing.Metadata["description"] = "added later"
	existing.SourceContentSHA = sha(importedRaw)

	restored, _ := restoreVersion(t, existing,
		&models.ContentVersion{Content: "old body", RawContent: importedRaw})

	assert.Equal(t, map[string]interface{}{"model": "opus"}, restored.Metadata)
	assert.Equal(t, "Old description", restored.Description)
}

func TestBlueprintService_Restore_NullFrontmatterClearsTheMetadata(t *testing.T) {
	restored, _ := restoreVersion(t, restorable(),
		&models.ContentVersion{Content: "old body", RawContent: "---\nnull\n---\nold body"})

	assert.Empty(t, restored.Metadata)
}
