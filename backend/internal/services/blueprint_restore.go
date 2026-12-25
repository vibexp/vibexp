package services

import (
	"maps"
	"path/filepath"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/utils"
)

// blueprintRestoreRequest builds the update that brings a blueprint back to
// version, including the fields its frontmatter holds (#1956). A version stores
// only the text and the raw content, so a field the raw content does not name
// keeps its current value. That is always so for the title and description of a
// blueprint written in VibeXP: its raw content holds the metadata alone.
//
// The second result is the raw content to store as it was. It is nil when the
// raw content has to be rebuilt instead: the version has none, a skill was
// renamed since, or the blueprint keeps its current metadata because a lock
// freezes it or the version's metadata breaks a rule it has to meet today.
func blueprintRestoreRequest(
	blueprint *models.Blueprint, version *models.ContentVersion, origin *models.WriteOrigin,
) (*models.UpdateBlueprintRequest, *string) {
	req := &models.UpdateBlueprintRequest{Content: &version.Content, WriteOrigin: origin}
	hasFrontMatter := version.RawContent != version.Content
	// The raw content of a skill written in VibeXP always has at least a name,
	// so a version without any holds no metadata to go by.
	nativeSkill := isSkillBlueprint(blueprint) && blueprint.PathDerived
	if version.RawContent == "" || (nativeSkill && !hasFrontMatter) {
		return req, nil
	}

	metadata := map[string]interface{}{}
	rawContent := &version.RawContent
	// Raw content equal to the text reads as "no metadata", and a block at the
	// start of such a text belongs to the text. Migration 007 also stored the
	// text as raw content for the rows that existed then, and the two cannot be
	// told apart. The metadata a restore clears stays in the version it saves.
	if hasFrontMatter {
		fm := utils.ParseFrontMatter(version.RawContent)
		if !fm.HasFrontMatter {
			return req, rawContent
		}
		metadata = liftFrontMatterFields(blueprint, fm, version.RawContent, req)
		// A renamed skill keeps its new name. An imported skill keeps its path
		// and its exact bytes.
		if nativeSkill && frontMatterString(fm, frontMatterNameKey) != filepath.Base(filepath.Dir(blueprint.Path)) {
			rawContent = nil
		}
	}

	restored := *blueprint
	restored.Metadata = metadata
	frozen := blueprint.Lock != nil && metadataChanged(metadata, blueprint.Metadata)
	if frozen || validateBlueprintBusinessRules(&restored) != nil {
		return req, nil
	}
	req.Metadata = metadata
	return req, rawContent
}

// liftFrontMatterFields sets the title and description fm holds on req and
// returns the rest as metadata. Only an import moves name, title and
// description out of the frontmatter. In a blueprint that was never imported,
// or whose metadata has the key itself, the key is ordinary metadata, unless
// rawContent is exactly what the last import stored.
func liftFrontMatterFields(
	blueprint *models.Blueprint, fm utils.FrontMatterResult, rawContent string, req *models.UpdateBlueprintRequest,
) map[string]interface{} {
	metadata := make(map[string]interface{}, len(fm.Metadata))
	maps.Copy(metadata, fm.Metadata)
	if isSkillBlueprint(blueprint) {
		// The name of a skill always comes from its directory.
		delete(metadata, frontMatterNameKey)
	}
	if blueprint.Source == nil {
		return metadata
	}

	asImported := computeContentSHA(rawContent) == blueprint.SourceContentSHA
	lifted := utils.FrontMatterResult{Metadata: map[string]any{}}
	for _, key := range []string{frontMatterNameKey, frontMatterTitleKey, frontMatterDescriptionKey} {
		if _, isMetadata := blueprint.Metadata[key]; isMetadata && !asImported {
			continue
		}
		if value, ok := metadata[key]; ok {
			lifted.Metadata[key] = value
			delete(metadata, key)
		}
	}
	if title := frontMatterTitle(lifted); title != "" && !isSkillBlueprint(blueprint) {
		title = truncateRunes(title, maxTitleLen)
		req.Title = &title
	}
	// An import replaces an empty description with a default text. In any other
	// version an empty one was the description.
	description, ok := lifted.Metadata[frontMatterDescriptionKey].(string)
	if ok && (description != "" || !asImported) {
		description = truncateRunes(description, maxDescriptionLen)
		req.Description = &description
	}
	return metadata
}

// rawContentBeforeRestore returns the raw content to save as the version of
// before, the blueprint as it was before a restore. An edit in VibeXP leaves the
// title and description out of the raw content, and a version has no other place
// for them. When the restore replaces one that the raw content does not hold,
// both are written into the frontmatter, so restoring that version brings them
// back.
//
// Two values are not kept. An import that still has its exact bytes loses a title
// or description its file does not name, even one a user has set, because the
// bytes matter more. A description beside a metadata key of the same name is lost
// too, because one key cannot hold both.
func rawContentBeforeRestore(before *models.Blueprint, req *models.UpdateBlueprintRequest) string {
	unedited := before.SourceContentSHA != "" && before.ContentSHA == before.SourceContentSHA
	held := &models.UpdateBlueprintRequest{}
	if before.RawContent != before.Content {
		liftFrontMatterFields(before, utils.ParseFrontMatter(before.RawContent), before.RawContent, held)
	}
	kept := func(replacement *string, current string, held *string) bool {
		return !stringChanged(replacement, current) || (held != nil && *held == current)
	}
	if unedited || (kept(req.Title, before.Title, held.Title) &&
		kept(req.Description, before.Description, held.Description)) {
		return before.RawContent
	}

	frontMatter := make(map[string]any, len(before.Metadata)+2)
	frontMatter[frontMatterNameKey] = before.Title
	frontMatter[frontMatterDescriptionKey] = before.Description
	maps.Copy(frontMatter, before.Metadata)
	return utils.SerializeFrontMatter(frontMatter, before.Content)
}
