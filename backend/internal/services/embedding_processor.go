package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/vibexp/vibexp/pkg/events"
)

// embeddingInput is the normalized text and identifiers extracted from a domain
// event for embedding. title and description are carried separately from body so
// the processor can build a per-chunk context header (title + description) and
// prepend it to every chunk, not just the first. Untitled/undescribed entities
// (memories, feed-item replies) leave title and description empty, reproducing the
// pre-header behaviour exactly.
type embeddingInput struct {
	entityType  string
	entityID    string
	userID      string
	title       string
	description string
	body        string
	// save is how the generated embeddings are stored.
	save embeddingSaveMode
}

// embeddingSaveMode is what a save does to embeddings the entity already has.
type embeddingSaveMode int

const (
	// saveReplacingAll replaces those of every model.
	saveReplacingAll embeddingSaveMode = iota
	// saveReplacingModel replaces those of the same model.
	saveReplacingModel
	// saveIfMissing keeps them when there are any of the same model.
	saveIfMissing
)

// errSaveEmbeddings marks a failure to store embeddings, as opposed to one to
// generate them.
var errSaveEmbeddings = errors.New("failed to save embeddings")

// maxHeaderDescriptionRunes caps the description portion of the context header so a
// long description can't crowd out the body in the header-plus-body window. ~300
// runes is enough to carry a paraphrase that bridges query/body vocabulary while
// leaving ample room under a typical embedding token limit.
const maxHeaderDescriptionRunes = 300

// maxHeaderRunes is a defensive cap on the whole assembled header (title + newline +
// truncated description). It guards against a pathologically long title inflating
// every chunk; the header stays well under the chunk window in all normal cases.
const maxHeaderRunes = 512

// header returns the per-chunk context header: the entity's title and (truncated)
// description joined by a single newline. It returns the parts it has — title only,
// description only, or "" when the entity carries neither (memories, replies) — and
// is capped defensively so it never dominates a chunk.
func (in embeddingInput) header() string {
	title := strings.TrimSpace(in.title)
	desc := strings.TrimSpace(in.description)
	if desc != "" {
		desc = truncateRunes(desc, maxHeaderDescriptionRunes)
	}

	var header string
	switch {
	case title != "" && desc != "":
		header = title + "\n" + desc
	case title != "":
		header = title
	default:
		header = desc // titled types with an empty title but a description (rare)
	}
	return truncateRunes(header, maxHeaderRunes)
}

// embedText assembles the full text to chunk: the context header, a blank line, and
// the body. With no header (untitled/undescribed entities) it is just the trimmed
// body, byte-identical to the pre-header pipeline. With no body it is just the
// header.
func (in embeddingInput) embedText() string {
	body := strings.TrimSpace(in.body)
	header := in.header()
	switch {
	case header == "":
		return body
	case body == "":
		return header
	default:
		return header + "\n\n" + body
	}
}

// truncateRunes returns s truncated to at most maxLen runes, preserving whole UTF-8
// characters. A non-positive maxLen yields the empty string.
func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}

// EmbeddingGenerationProcessor implements events.EmbeddingProcessor. On each entity
// created/updated event it resolves the active system-wide provider, chunks the
// entity text in Go, embeds the chunks, and persists them via EmbeddingService.
// It is the in-process replacement for the external ai-service embedding path.
//
// model is EMBEDDING_MODEL and dimensions is the fixed EmbeddingVectorDimensions
// constant. model is the model_id tag written on every chunk row and is also used
// by search to filter candidate rows, so document and query embeddings stay
// comparable.
type EmbeddingGenerationProcessor struct {
	resolver         ActiveEmbeddingProviderResolver
	embeddingService EmbeddingServiceInterface
	logger           *slog.Logger
}

// Ensure EmbeddingGenerationProcessor implements events.EmbeddingProcessor.
var _ events.EmbeddingProcessor = (*EmbeddingGenerationProcessor)(nil)

// NewEmbeddingGenerationProcessor creates an EmbeddingGenerationProcessor. The
// provider (and its model + chunk sizing) is resolved per event from the entity's
// team, so there is no global model or chunker.
func NewEmbeddingGenerationProcessor(
	resolver ActiveEmbeddingProviderResolver,
	embeddingService EmbeddingServiceInterface,
	logger *slog.Logger,
) *EmbeddingGenerationProcessor {
	return &EmbeddingGenerationProcessor{
		resolver:         resolver,
		embeddingService: embeddingService,
		logger:           logger,
	}
}

// ProcessEvent resolves the provider, chunks, embeds, and saves. It no-ops when
// the event is not embeddable, carries no text, or no provider is configured —
// the originating entity write must never be failed by embedding generation.
func (p *EmbeddingGenerationProcessor) ProcessEvent(ctx context.Context, event events.Event) error {
	input, teamID, resolved, err := p.resolveJob(ctx, event)
	if err != nil {
		return err
	}
	if resolved == nil {
		return nil // not embeddable, no text, or no provider configured
	}
	return p.generateAndSave(ctx, input, teamID, resolved)
}

// resolveJob extracts the embeddable input from event and resolves the entity's
// team and active provider. It returns a nil *ResolvedEmbeddingProvider (with no
// error) for the no-op cases the caller skips: an event that is not embeddable,
// carries no text, or whose team has no provider configured. A non-nil error is a
// genuine resolution failure (team lookup or provider decode) worth surfacing. It
// is the shared front half of the sync ProcessEvent path and the async
// EmbeddingDispatcher, so both resolve identically.
func (p *EmbeddingGenerationProcessor) resolveJob(
	ctx context.Context, event events.Event,
) (embeddingInput, string, *ResolvedEmbeddingProvider, error) {
	input, ok := embeddableInput(event)
	if !ok {
		return embeddingInput{}, "", nil, nil // not embeddable, or nothing to embed
	}
	teamID, resolved, err := p.resolveInput(ctx, input)
	return input, teamID, resolved, err
}

// embeddableInput extracts the embedding input from an event and reports whether
// there is anything to embed at all. It is deliberately PURE -- no I/O -- so the
// durable queue (#820) can decide whether an event is worth persisting while
// still on the bus dispatch goroutine, before any database call that a crash
// could lose.
func embeddableInput(event events.Event) (embeddingInput, bool) {
	input, ok := extractEmbeddingInput(event)
	if !ok {
		return embeddingInput{}, false // event type is not embeddable
	}
	if input.entityID == "" || input.userID == "" || input.embedText() == "" {
		return embeddingInput{}, false // nothing to embed
	}
	return input, true
}

// resolveInput is the I/O half of resolveJob: it resolves an already-extracted
// input's team and active provider. It is split out so a job replayed from the
// durable queue -- which has the input but no longer has the originating event --
// resolves through exactly the same code as a live one.
//
// Like resolveJob it returns a nil provider with no error for "the team has no
// provider configured", which is a no-op rather than a failure.
func (p *EmbeddingGenerationProcessor) resolveInput(
	ctx context.Context, input embeddingInput,
) (string, *ResolvedEmbeddingProvider, error) {
	teamID, err := p.resolveTeam(ctx, input)
	if err != nil {
		return "", nil, err
	}

	resolved, err := p.resolver.ResolveActiveProvider(ctx, teamID)
	if err != nil {
		return teamID, nil, fmt.Errorf("failed to resolve embedding provider: %w", err)
	}
	if resolved == nil {
		p.logger.With(
			"service", "embedding",
			"component", "embedding-processor",
			"entity_type", input.entityType,
			"entity_id", input.entityID,
			"team_id", teamID,
		).Debug("No active embedding provider configured for team; skipping embedding generation")
		return teamID, nil, nil
	}

	return teamID, resolved, nil
}

func (p *EmbeddingGenerationProcessor) resolveTeam(ctx context.Context, input embeddingInput) (string, error) {
	teamID, err := p.embeddingService.ResolveEntityTeam(ctx, input.userID, input.entityType, input.entityID)
	if err != nil {
		return "", fmt.Errorf("failed to resolve team for %s %s: %w", input.entityType, input.entityID, err)
	}
	return teamID, nil
}

// generateAndSave chunks the input, embeds it with the team's resolved provider,
// and persists the chunks tagged with that provider's model.
func (p *EmbeddingGenerationProcessor) generateAndSave(
	ctx context.Context, input embeddingInput, teamID string, resolved *ResolvedEmbeddingProvider,
) error {
	chunker := NewTextChunker(resolved.ChunkSize, resolved.ChunkOverlap)
	chunkTexts := chunker.Chunk(input.embedText())
	if len(chunkTexts) == 0 {
		return nil
	}

	// Prepend the context header (title + description) to every chunk that does not
	// already start with it. The rune-window chunker only leaves the header on the
	// first chunk of a multi-chunk document; re-prefixing the rest gives each chunk
	// its document's identity (title-per-chunk) and folds the description into every
	// window. The prefixed text is both embedded and stored, so later-chunk excerpts
	// stay self-describing and "stored content == embedded text" holds. Header-less
	// entities (memories, replies) are untouched — byte-identical to before.
	if header := input.header(); header != "" {
		for i, chunk := range chunkTexts {
			if !strings.HasPrefix(chunk, header) {
				chunkTexts[i] = header + "\n\n" + chunk
			}
		}
	}

	// Prepend the provider's configured document instruction prefix (empty for
	// symmetric models) to the text sent to the provider, while storing each chunk
	// unchanged. The prefix is a model instruction, not part of the document, so it
	// must not pollute the stored content (used for keyword-search fallback and
	// result snippets). An empty prefix reproduces the exact prior behaviour.
	embedTexts := chunkTexts
	if resolved.DocumentPrefix != "" {
		embedTexts = make([]string, len(chunkTexts))
		for i, text := range chunkTexts {
			embedTexts[i] = resolved.DocumentPrefix + text
		}
	}

	vectors, err := resolved.Provider.GenerateEmbeddings(ctx, embedTexts)
	if err != nil {
		return fmt.Errorf("failed to generate embeddings for %s %s: %w", input.entityType, input.entityID, err)
	}
	if len(vectors) != len(chunkTexts) {
		return fmt.Errorf(
			"provider returned %d vectors for %d chunks (%s %s)",
			len(vectors), len(chunkTexts), input.entityType, input.entityID,
		)
	}

	chunks := make([]EmbeddingChunk, len(chunkTexts))
	for i := range chunkTexts {
		chunks[i] = EmbeddingChunk{Content: chunkTexts[i], Embedding: vectors[i]}
	}

	model := resolved.Provider.Model()
	if err := p.save(ctx, input, model, chunks); err != nil {
		return fmt.Errorf("%w for %s %s: %w", errSaveEmbeddings, input.entityType, input.entityID, err)
	}

	p.logger.With(
		"service", "embedding",
		"component", "embedding-processor",
		"entity_type", input.entityType,
		"entity_id", input.entityID,
		"team_id", teamID,
		"model", model,
		"chunk_count", len(chunks),
	).Info("Embeddings generated and saved")

	return nil
}

func (p *EmbeddingGenerationProcessor) save(
	ctx context.Context, input embeddingInput, model string, chunks []EmbeddingChunk,
) error {
	if input.save == saveReplacingAll {
		return p.embeddingService.SaveEmbeddingChunks(input.userID, input.entityType, input.entityID, model, chunks)
	}
	return p.embeddingService.SaveModelEmbeddingChunks(
		ctx, input.userID, input.entityType, input.entityID, model, chunks, input.save == saveIfMissing)
}

// extractEmbeddingInput maps a domain event to the entity text + identifiers to
// embed. The second return is false for event types that are not embeddable. The
// entity-type strings must match the embeddings registry keys in embedding.go.
func extractEmbeddingInput(event events.Event) (embeddingInput, bool) {
	in := func(entityType, entityID, userID, title, description, body string) (embeddingInput, bool) {
		return embeddingInput{
			entityType:  entityType,
			entityID:    entityID,
			userID:      userID,
			title:       title,
			description: description,
			body:        body,
		}, true
	}

	switch p := event.Payload().(type) {
	case *events.PromptCreatedPayload:
		return in("prompt", p.PromptID, p.UserID, p.Title, p.Description, p.Body)
	case *events.PromptUpdatedPayload:
		return in("prompt", p.PromptID, p.UserID, p.Title, p.Description, p.Body)
	case *events.ArtifactCreatedPayload:
		return in("artifact", p.ArtifactID, p.UserID, p.Title, p.Description, p.Body)
	case *events.ArtifactUpdatedPayload:
		return in("artifact", p.ArtifactID, p.UserID, p.Title, p.Description, p.Body)
	case *events.MemoryCreatedPayload:
		// A memory has no description, and an untitled one passes "" for the
		// title too -- embedText emits no context header for an empty header,
		// so untitled memories keep producing byte-identical embed text (#911).
		return in("memory", p.MemoryID, p.UserID, p.Title, "", p.Text)
	case *events.MemoryUpdatedPayload:
		return in("memory", p.MemoryID, p.UserID, p.Title, "", p.Text)
	case *events.BlueprintCreatedPayload:
		return in("blueprint", p.BlueprintID, p.UserID, p.Title, p.Description, p.Body)
	case *events.BlueprintUpdatedPayload:
		return in("blueprint", p.BlueprintID, p.UserID, p.Title, p.Description, p.Body)
	case *events.FeedItemCreatedPayload:
		return in("feed_item", p.ItemID, p.UserID, p.Title, "", p.Content)
	case *events.FeedItemReplyCreatedPayload:
		return in("feed_item_reply", p.ReplyID, p.UserID, "", "", p.Content)
	default:
		return embeddingInput{}, false
	}
}
