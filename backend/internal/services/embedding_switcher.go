package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

const (
	// embeddingSwitchLoops is how many organizations one process moves teams of
	// at the same time. Within one organization it is always one team.
	embeddingSwitchLoops = 2
	// embeddingSwitchPageSize caps how many items are read at once.
	embeddingSwitchPageSize = 50
)

// EmbeddingSwitchTiming paces the switches. A zero value gets the defaults.
type EmbeddingSwitchTiming struct {
	// PollInterval is how often a loop without work looks for some.
	PollInterval time.Duration
	// Lease is how long a switch stays claimed without a sign of life.
	Lease time.Duration
	// StallWait is the pause after a page on which the provider or the database
	// failed, and MaxStalls how many such pages in a row without any progress
	// fail the switch.
	StallWait time.Duration
	MaxStalls int
}

func (t EmbeddingSwitchTiming) withDefaults() EmbeddingSwitchTiming {
	if t.PollInterval <= 0 {
		t.PollInterval = 5 * time.Second
	}
	if t.Lease <= 0 {
		t.Lease = 2 * time.Minute
	}
	if t.StallWait <= 0 {
		t.StallWait = 30 * time.Second
	}
	if t.MaxStalls < 1 {
		t.MaxStalls = 5
	}
	return t
}

// EmbeddingSwitchDeps is what moving teams onto their organization's embedding
// provider needs.
type EmbeddingSwitchDeps struct {
	Switches repositories.EmbeddingSwitchRepository
	Entities repositories.EmbeddingBackfillRepository
	Targets  EmbeddingSwitchTargetResolver
	Prompts  PromptBodyRenderer
	Audit    audit.Recorder
	Logger   *slog.Logger
	Timing   EmbeddingSwitchTiming
}

// WithTeamSwitches lets the dispatcher move teams onto their organization's
// embedding provider (#1756). It is part of the dispatcher because both share
// the provider's request limit, and because content edited during a switch needs
// embeddings of both providers. It needs WithDurableQueue.
func WithTeamSwitches(deps EmbeddingSwitchDeps) EmbeddingDispatcherOption {
	deps.Timing = deps.Timing.withDefaults()
	return func(d *EmbeddingDispatcher) { d.switcher = &embeddingSwitcher{deps: deps} }
}

// embeddingSwitcher claims one switch after another and embeds what the team
// lacks for the new provider. The team keeps searching with its previous setup
// until the last item is done.
type embeddingSwitcher struct {
	deps EmbeddingSwitchDeps
}

// start launches the loops; they end with the dispatcher.
func (w *embeddingSwitcher) start(d *EmbeddingDispatcher) {
	for range embeddingSwitchLoops {
		d.pollerWG.Go(func() { w.loop(d, uuid.NewString()) })
	}
}

func (w *embeddingSwitcher) loop(d *EmbeddingDispatcher, workerID string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-d.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	for ctx.Err() == nil {
		if !w.switchNext(ctx, d, workerID) {
			sleepCtx(ctx, w.deps.Timing.PollInterval)
		}
	}
}

// switchNext runs one claimed switch and reports whether there was one.
func (w *embeddingSwitcher) switchNext(ctx context.Context, d *EmbeddingDispatcher, workerID string) bool {
	claimed, err := w.deps.Switches.Claim(ctx, workerID, w.deps.Timing.Lease)
	if err != nil {
		if ctx.Err() == nil {
			w.deps.Logger.Error("Failed to claim an embedding switch", "error", fmt.Sprintf("%+v", err))
		}
		return false
	}
	if claimed == nil {
		return false
	}
	run := &embeddingSwitchRun{
		embeddingSwitcher: w, dispatcher: d, workerID: workerID, claimed: claimed, tried: make(map[string]bool),
		counts: models.EmbeddingSwitchCounts{Embedded: claimed.Embedded},
		logger: w.deps.Logger.With("service", "embedding", "component", "embedding-switch",
			"organization_id", claimed.OrganizationID, "team_id", claimed.TeamID, "model", claimed.ModelID),
	}
	run.do(ctx)
	return true
}

// errSwitchLost ends a run whose switch belongs to another worker by now, was
// dropped because the provider changed, or is interrupted by a shutdown. In the
// last case the lease runs out and the switch is resumed.
var errSwitchLost = errors.New("embedding switch is no longer held")

// switchFailedError ends a run with the reason that is stored and shown.
type switchFailedError struct {
	reason models.EmbeddingSwitchFailure
	cause  error
}

func (e *switchFailedError) Error() string { return fmt.Sprintf("%s: %v", e.reason, e.cause) }
func (e *switchFailedError) Unwrap() error { return e.cause }

// embeddingSwitchRun is one claimed switch being worked on.
type embeddingSwitchRun struct {
	*embeddingSwitcher
	dispatcher *EmbeddingDispatcher
	workerID   string
	claimed    *models.EmbeddingSwitch
	logger     *slog.Logger
	// stalls counts the pages in a row that failed without any progress.
	stalls int
	// probed is the number of skipped items up to which the provider was found to
	// accept other texts.
	probed int

	mu     sync.Mutex
	counts models.EmbeddingSwitchCounts
	// tried holds the items not to embed again although they still lack an
	// embedding: rejected, empty or deleted.
	tried map[string]bool
}

func (r *embeddingSwitchRun) do(ctx context.Context) {
	r.logger.Info("Embedding switch running")
	err := r.embedMissingUnderLease(ctx)
	if err == nil {
		var done bool
		done, err = r.deps.Switches.Complete(ctx, r.claimed, r.workerID, r.progress())
		if err == nil && !done {
			err = errSwitchLost
		}
	}
	var failed *switchFailedError
	switch {
	case err == nil:
		r.logger.Info("Embedding switch completed", "counts", r.progress())
		r.record(ctx, models.AuditOpOrganizationEmbeddingSwitchCompleted, nil)
	case errors.As(err, &failed):
		r.fail(ctx, failed)
	case errors.Is(err, errSwitchLost) || ctx.Err() != nil:
		r.logger.Info("Embedding switch stopped: it is no longer held by this worker")
	default:
		// Complete failed: the lease runs out and the switch is resumed.
		r.logger.Error("Failed to complete an embedding switch", "error", fmt.Sprintf("%+v", err))
	}
}

func (r *embeddingSwitchRun) fail(ctx context.Context, failed *switchFailedError) {
	r.logger.Error("Embedding switch failed", "error", fmt.Sprintf("%+v", failed), "counts", r.progress())
	held, err := r.deps.Switches.Fail(ctx, r.claimed.TeamID, r.workerID, failed.reason, r.progress())
	if err != nil {
		r.logger.Error("Failed to store the failure of an embedding switch", "error", fmt.Sprintf("%+v", err))
		return
	}
	if held {
		r.record(ctx, models.AuditOpOrganizationEmbeddingSwitchFailed, map[string]any{auditMetaReason: string(failed.reason)})
	}
}

// embedMissingUnderLease runs embedMissing while renewing the lease, and stops
// it when the lease is lost.
func (r *embeddingSwitchRun) embedMissingUnderLease(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	var heartbeat sync.WaitGroup
	heartbeat.Go(func() {
		for sleepCtx(ctx, r.deps.Timing.Lease/4) {
			held, err := r.deps.Switches.Renew(ctx, r.claimed.TeamID, r.workerID, r.deps.Timing.Lease, r.progress())
			if err != nil && ctx.Err() == nil {
				r.logger.Warn("Failed to renew an embedding switch", "error", fmt.Sprintf("%+v", err))
			}
			if err == nil && !held {
				cancel(errSwitchLost)
			}
		}
	})
	err := r.embedMissing(ctx)
	lost := ctx.Err() != nil
	cancel(nil)
	heartbeat.Wait()
	if lost {
		return errSwitchLost
	}
	return err
}

// embedMissing embeds every item of the team that has no embedding of the new
// model. Items written meanwhile are embedded by their own job. It goes through
// all types until nothing is left, because embeddings can be deleted meanwhile.
func (r *embeddingSwitchRun) embedMissing(ctx context.Context) error {
	for found := true; found; {
		found = false
		for _, entityType := range backfillEntityTypes {
			for {
				more, err := r.tryPage(ctx, entityType)
				if err != nil {
					return err
				}
				if !more {
					break
				}
				found = true
			}
		}
	}
	return nil
}

// tryPage embeds one page, or waits when that failed for now. It reports
// whether there is more to do.
func (r *embeddingSwitchRun) tryPage(ctx context.Context, entityType string) (bool, error) {
	if ctx.Err() != nil {
		return false, errSwitchLost
	}
	before := r.progress()
	more, err := r.embedPage(ctx, entityType)
	if err == nil {
		err = r.checkRejections(ctx)
	}
	if err == nil || r.progress() != before {
		r.stalls = 0
	}
	if err == nil {
		return more, nil
	}
	return true, r.waitAfter(ctx, err)
}

// waitAfter pauses after a failed page so that it can be tried again. It
// returns the error that ends the run instead when another try is pointless.
func (r *embeddingSwitchRun) waitAfter(ctx context.Context, err error) error {
	var failed *switchFailedError
	if !errors.As(err, &failed) || failed.reason == models.EmbeddingSwitchProviderRejected {
		return err
	}
	if r.stalls++; r.stalls > r.deps.Timing.MaxStalls {
		return err
	}
	r.logger.Warn("Embedding switch waits before trying again", "error", err.Error(), "stalls", r.stalls)
	if !sleepCtx(ctx, r.deps.Timing.StallWait) {
		return errSwitchLost
	}
	return nil
}

// embedPage embeds up to a page of missing items, as many at a time as the
// provider allows, and reports whether there were any. The provider is resolved
// for every page, so a corrected key or URL is used at once.
func (r *embeddingSwitchRun) embedPage(ctx context.Context, entityType string) (bool, error) {
	page, err := r.nextPage(ctx, entityType)
	if err != nil {
		return false, &switchFailedError{models.EmbeddingSwitchInternalError, err}
	}
	if len(page) == 0 {
		return false, nil
	}
	target, err := r.target(ctx)
	if err != nil {
		return false, err
	}
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(max(target.Concurrency, 1))
	for i := range page {
		group.Go(func() error {
			if groupCtx.Err() != nil {
				return nil
			}
			return r.embedItem(&page[i], target)
		})
	}
	return true, group.Wait()
}

// target returns the provider to embed with, as it is configured now.
func (r *embeddingSwitchRun) target(ctx context.Context) (*ResolvedEmbeddingProvider, error) {
	target, err := r.deps.Targets.ResolveSwitchTarget(ctx, r.claimed.TeamID)
	if err != nil {
		return nil, &switchFailedError{models.EmbeddingSwitchInternalError, err}
	}
	if target == nil || target.ID != r.claimed.ProviderID || target.Provider.Model() != r.claimed.ModelID {
		return nil, errSwitchLost
	}
	return target, nil
}

// nextPage returns the first missing items that were not tried yet. The tried
// ones stay missing, so they are read past.
func (r *embeddingSwitchRun) nextPage(ctx context.Context, entityType string) ([]models.BackfillEntity, error) {
	for offset := 0; ; offset += embeddingSwitchPageSize {
		listed, err := r.deps.Entities.ListEntities(
			ctx, entityType, r.claimed.ModelID, r.claimed.TeamID, true, embeddingSwitchPageSize, offset)
		if err != nil {
			return nil, err
		}
		fresh := make([]models.BackfillEntity, 0, len(listed))
		for i := range listed {
			if !r.tried[triedKey(&listed[i])] {
				fresh = append(fresh, listed[i])
			}
		}
		if len(fresh) > 0 || len(listed) < embeddingSwitchPageSize {
			return fresh, nil
		}
	}
}

func triedKey(entity *models.BackfillEntity) string { return entity.EntityType + "/" + entity.EntityID }

// embedItem embeds one item. An error means that the item is still to be done.
func (r *embeddingSwitchRun) embedItem(entity *models.BackfillEntity, target *ResolvedEmbeddingProvider) error {
	event, err := buildCreatedEvent(entity, r.deps.Prompts, r.logger)
	if err != nil {
		return &switchFailedError{models.EmbeddingSwitchInternalError, err}
	}
	input, ok := embeddableInput(event)
	if !ok {
		r.settle(entity, true) // empty
		return nil
	}
	input.save = saveIfMissing
	outcome := r.dispatcher.runGenerate(input, r.claimed.TeamID, target, true)

	var rejection *providerHTTPError
	switch {
	case outcome.err == nil:
		r.mu.Lock()
		r.counts.Embedded++
		r.mu.Unlock()
		return nil
	case errors.Is(outcome.err, ErrEntityNotFound):
		r.settle(entity, false)
		return nil
	case errors.Is(outcome.err, errSaveEmbeddings):
		return &switchFailedError{models.EmbeddingSwitchInternalError, outcome.err}
	case errors.As(outcome.err, &rejection) && rejectsContent(rejection):
		r.settle(entity, true)
		return nil
	case !outcome.retryable:
		return &switchFailedError{models.EmbeddingSwitchProviderRejected, outcome.err}
	}
	return &switchFailedError{models.EmbeddingSwitchProviderUnavailable, outcome.err}
}

// rejectsContent reports whether a refusal can be about the text itself, such
// as one that is too long, rather than about the key, the URL or the model.
func rejectsContent(err *providerHTTPError) bool {
	switch err.StatusCode {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

func (r *embeddingSwitchRun) settle(entity *models.BackfillEntity, skipped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tried[triedKey(entity)] = true
	if skipped {
		r.counts.Skipped++
	}
}

func (r *embeddingSwitchRun) progress() models.EmbeddingSwitchCounts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts
}

// embeddingProbeText is a text every working provider accepts.
const embeddingProbeText = "test"

// checkRejections tells rejected texts from a provider that rejects everything,
// which some do with the same status for a wrong key or model. After new
// rejections it asks for the embedding of a harmless text: if that is refused
// too, the texts are not the problem, and switching would leave the team without
// most of its semantic search.
func (r *embeddingSwitchRun) checkRejections(ctx context.Context) error {
	skipped := r.progress().Skipped
	if skipped == r.probed {
		return nil
	}
	target, err := r.target(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, embeddingJobTimeout)
	defer cancel()
	_, err = target.Provider.GenerateEmbeddings(ctx, []string{embeddingProbeText})
	switch {
	case err == nil:
		r.probed = skipped
		return nil
	case isPermanentProviderError(err):
		return &switchFailedError{models.EmbeddingSwitchProviderRejected, err}
	}
	return &switchFailedError{models.EmbeddingSwitchProviderUnavailable, err}
}

// record audits the outcome as the system's. A private workspace is not named:
// its existence is its owner's business.
func (r *embeddingSwitchRun) record(ctx context.Context, operation models.AuditOperation, details map[string]any) {
	counts := r.progress()
	metadata := map[string]any{
		auditMetaProviderID: r.claimed.ProviderID, auditMetaModel: r.claimed.ModelID,
		"embedded_count": counts.Embedded, "skipped_count": counts.Skipped,
		"private_workspace": r.claimed.IsPersonal,
	}
	for key, value := range details {
		metadata[key] = value
	}
	event := audit.Event{
		Operation: operation, OrganizationID: r.claimed.OrganizationID,
		ResourceType: models.AuditResourceTypeOrganizationSettings, ResourceName: organizationSettingsLabelEmbeddingProvider,
		Metadata: metadata,
	}
	if !r.claimed.IsPersonal {
		event.TeamID = r.claimed.TeamID
	}
	audit.SafeRecord(ctx, r.deps.Audit, event)
}
