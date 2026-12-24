package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

// switchWorld is one team in memory: its items, their embeddings, the providers
// and the switch. It stands in for every repository the switcher uses, so the
// tests exercise how the parts act together.
type switchWorld struct {
	EmbeddingServiceInterface

	mu sync.Mutex
	// items maps the id of a memory to its text, in the order of ids.
	items   map[string]string
	vectors map[string]map[string]string // item -> model -> embedded text
	active  string                       // model the team searches with, "" for none
	target  string                       // model it moves to while running, "" for none
	// embed is called for every request, without the lock; its error is the
	// provider's answer.
	embed func(model, text string) error

	// beforeActive is called once, before the active provider is read; beforeList
	// before every listing. Both without the lock.
	beforeActive func()
	beforeList   func()

	claims   int
	embedded int // stored by an earlier claim
	personal bool
	complete bool
	failure  models.EmbeddingSwitchFailure
	counts   models.EmbeddingSwitchCounts
	renewals int
	lost     bool
	listErr  error
	running  int
	peak     int
}

func newSwitchWorld(items ...string) *switchWorld {
	w := &switchWorld{items: map[string]string{}, vectors: map[string]map[string]string{}, active: "old", claims: 1}
	for i, text := range items {
		id := fmt.Sprintf("m%03d", i)
		w.items[id] = text
		w.vectors[id] = map[string]string{"old": text}
	}
	return w
}

type worldProvider struct {
	world *switchWorld
	model string
}

func (p worldProvider) Model() string   { return p.model }
func (p worldProvider) Dimensions() int { return 1 }
func (p worldProvider) Type() string    { return ProviderTypeOpenAICompatible }
func (p worldProvider) GenerateEmbeddings(_ context.Context, texts []string) ([][]float32, error) {
	w := p.world
	w.mu.Lock()
	w.running++
	w.peak = max(w.peak, w.running)
	w.mu.Unlock()
	defer func() { w.mu.Lock(); w.running--; w.mu.Unlock() }()
	if w.embed != nil {
		if err := w.embed(p.model, texts[0]); err != nil {
			return nil, err
		}
	}
	return make([][]float32, len(texts)), nil
}

func (w *switchWorld) resolve(model string) *ResolvedEmbeddingProvider {
	if model == "" {
		return nil
	}
	return &ResolvedEmbeddingProvider{
		ID: "provider-" + model, Provider: worldProvider{w, model}, ChunkSize: 1000, ChunkOverlap: 10, Concurrency: 2,
	}
}

func (w *switchWorld) ResolveActiveProvider(context.Context, string) (*ResolvedEmbeddingProvider, error) {
	if hook := w.beforeActive; hook != nil {
		w.beforeActive = nil
		hook()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.resolve(w.active), nil
}

func (w *switchWorld) ResolveSwitchTarget(context.Context, string) (*ResolvedEmbeddingProvider, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.resolve(w.target), nil
}

func (w *switchWorld) ResolveEntityTeam(context.Context, string, string, string) (string, error) {
	return "team", nil
}

func (w *switchWorld) DeleteEmbeddingsByEntity(_, entityID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.vectors, entityID)
	return nil
}

func (w *switchWorld) DeleteOtherModelEmbeddings(_ context.Context, _, entityID, keep string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for model := range w.vectors[entityID] {
		if model != keep {
			delete(w.vectors[entityID], model)
		}
	}
	return nil
}

func (w *switchWorld) SaveEmbeddingChunks(_, _, entityID, model string, chunks []EmbeddingChunk) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.vectors[entityID] = map[string]string{model: chunks[0].Content}
	return nil
}

func (w *switchWorld) SaveModelEmbeddingChunks(
	_ context.Context, _, _, entityID, model string, chunks []EmbeddingChunk, onlyIfMissing bool,
) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, exists := w.items[entityID]; !exists {
		return fmt.Errorf("gone: %w", ErrEntityNotFound)
	}
	if _, exists := w.vectors[entityID][model]; exists && onlyIfMissing {
		return nil
	}
	if w.vectors[entityID] == nil {
		w.vectors[entityID] = map[string]string{}
	}
	w.vectors[entityID][model] = chunks[0].Content
	return nil
}

func (w *switchWorld) ListEntities(
	_ context.Context, entityType, model, _ string, _ bool, limit, offset int,
) ([]models.BackfillEntity, error) {
	if w.beforeList != nil {
		w.beforeList()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.listErr != nil {
		return nil, w.listErr
	}
	var missing []models.BackfillEntity
	for id, text := range w.items {
		if _, embedded := w.vectors[id][model]; !embedded && entityType == "memory" {
			missing = append(missing, models.BackfillEntity{EntityType: "memory", EntityID: id, UserID: "user", Body: text})
		}
	}
	slices.SortFunc(missing, func(a, b models.BackfillEntity) int { return strings.Compare(a.EntityID, b.EntityID) })
	start := min(offset, len(missing))
	return missing[start:min(start+limit, len(missing))], nil
}

func (w *switchWorld) CountCoverage(_ context.Context, model, _ string) ([]models.EmbeddingCoverageCount, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	covered := models.EmbeddingCoverageCount{EntityType: "memory", Total: int64(len(w.items))}
	for id := range w.items {
		if _, embedded := w.vectors[id][model]; embedded {
			covered.Embedded++
		}
	}
	return []models.EmbeddingCoverageCount{covered}, nil
}

func (w *switchWorld) ListTeams(context.Context, *models.EmbeddingProvider) ([]models.EmbeddingSwitchTeam, error) {
	return nil, nil
}

func (w *switchWorld) Start(
	context.Context, string, string, []string,
) (*models.EmbeddingProvider, []models.EmbeddingSwitchTeam, error) {
	return nil, nil, nil
}

func (w *switchWorld) Claim(context.Context, string, time.Duration) (*models.EmbeddingSwitch, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.claims == 0 {
		return nil, nil
	}
	w.claims--
	w.target = "new"
	return &models.EmbeddingSwitch{
		TeamID: "team", OrganizationID: "org", ProviderID: "provider-new", ModelID: "new", Embedded: w.embedded,
		IsPersonal: w.personal,
	}, nil
}

func (w *switchWorld) Renew(
	_ context.Context, _, _ string, _ time.Duration, counts models.EmbeddingSwitchCounts,
) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.renewals++
	w.counts = counts
	return !w.lost, nil
}

func (w *switchWorld) Fail(
	_ context.Context, _, _ string, reason models.EmbeddingSwitchFailure, counts models.EmbeddingSwitchCounts,
) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failure, w.counts, w.target = reason, counts, ""
	return true, nil
}

func (w *switchWorld) Complete(
	_ context.Context, claimed *models.EmbeddingSwitch, _ string, counts models.EmbeddingSwitchCounts,
) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lost {
		return false, nil
	}
	w.complete, w.counts, w.active, w.target = true, counts, claimed.ModelID, ""
	for _, vectors := range w.vectors {
		for model := range vectors {
			if model != claimed.ModelID {
				delete(vectors, model)
			}
		}
	}
	return true, nil
}

func (w *switchWorld) GetForTeam(context.Context, string) (*models.TeamEmbeddingSwitchOver, error) {
	return nil, nil
}

var _ repositories.EmbeddingSwitchRepository = (*switchWorld)(nil)

func (w *switchWorld) dispatcher(recorder *auditEvents, queue repositories.EmbeddingJobRepository) *EmbeddingDispatcher {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewEmbeddingDispatcher(NewEmbeddingGenerationProcessor(w, w, logger), 4,
		EmbeddingRetryConfig{MaxRetries: 1, BaseBackoff: time.Millisecond}, logger,
		WithDurableQueue(queue, EmbeddingQueueConfig{PollInterval: time.Hour}),
		WithTeamSwitches(EmbeddingSwitchDeps{
			Switches: w, Entities: w, Targets: w, Audit: recorder, Logger: logger,
			Timing: EmbeddingSwitchTiming{
				PollInterval: time.Millisecond, Lease: 40 * time.Millisecond, StallWait: time.Millisecond, MaxStalls: 3,
			},
		}))
}

// run lets the switcher work on the one claimable switch.
func (w *switchWorld) run(t *testing.T) *auditEvents {
	t.Helper()
	recorder := &auditEvents{}
	d := w.dispatcher(recorder, newFakeQueue())
	t.Cleanup(d.Stop)
	require.True(t, d.switcher.switchNext(t.Context(), d, "worker"))
	return recorder
}

func httpError(status int) error {
	return &providerHTTPError{StatusCode: status, Body: "secret detail"}
}

func numbered(n int) []string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf("text %d", i)
	}
	return items
}

func TestEmbeddingSwitcher_EmbedsWhatIsMissing(t *testing.T) {
	w := newSwitchWorld(numbered(embeddingSwitchPageSize*2 + 5)...)
	w.vectors["m000"]["new"] = "already there"
	w.embed = func(model, _ string) error {
		assert.Equal(t, "new", model)
		w.mu.Lock()
		defer w.mu.Unlock()
		assert.Equal(t, "old", w.active, "search stays on the old model until the end")
		return nil
	}

	recorder := w.run(t)

	assert.True(t, w.complete)
	assert.Equal(t, models.EmbeddingSwitchCounts{Embedded: embeddingSwitchPageSize*2 + 4}, w.counts)
	for id, text := range w.items {
		if id != "m000" {
			assert.Equal(t, map[string]string{"new": text}, w.vectors[id])
		}
	}
	assert.Equal(t, "already there", w.vectors["m000"]["new"])
	assert.LessOrEqual(t, w.peak, 2, "the provider's concurrency")
	require.Len(t, recorder.got, 1)
	event := recorder.got[0]
	assert.Equal(t, models.AuditOpOrganizationEmbeddingSwitchCompleted, event.Operation)
	assert.Equal(t, "org", event.OrganizationID)
	assert.Equal(t, "team", event.TeamID)
}

func TestEmbeddingSwitcher_SkipsWhatTheProviderRejects(t *testing.T) {
	// More rejected items than a page holds, ahead of the good ones.
	items := append(slices.Repeat([]string{"too long"}, embeddingSwitchPageSize+3), "good", " ", "good too")
	w := newSwitchWorld(items...)
	w.embed = func(_, text string) error {
		if text == "too long" {
			return httpError(http.StatusUnprocessableEntity)
		}
		return nil
	}

	w.run(t)

	assert.True(t, w.complete)
	assert.Equal(t, models.EmbeddingSwitchCounts{Embedded: 2, Skipped: embeddingSwitchPageSize + 4}, w.counts)
}

// A provider that starts to reject everything, with the status of a rejected
// text, fails the switch however much it embedded before.
func TestEmbeddingSwitcher_FailsWhenTheProviderStopsAccepting(t *testing.T) {
	w := newSwitchWorld(numbered(embeddingSwitchPageSize * 3)...)
	var requests atomic.Int32
	w.embed = func(string, string) error {
		if requests.Add(1) > 5 {
			return httpError(http.StatusBadRequest)
		}
		return nil
	}

	w.run(t)

	assert.False(t, w.complete)
	assert.Equal(t, models.EmbeddingSwitchProviderRejected, w.failure)
	assert.Equal(t, "old", w.active)
	assert.Equal(t, "text 100", w.vectors["m100"]["old"], "the team keeps its search")
}

// Embeddings deleted while the switch runs are embedded before it completes.
func TestEmbeddingSwitcher_LeavesNoGap(t *testing.T) {
	w := newSwitchWorld("one", "two")
	lists := 0
	w.beforeList = func() {
		if lists++; lists == 3 {
			w.mu.Lock()
			defer w.mu.Unlock()
			delete(w.vectors["m000"], "new")
		}
	}
	w.vectors["m000"]["new"] = "one"

	w.run(t)

	assert.True(t, w.complete)
	assert.Equal(t, map[string]string{"new": "one"}, w.vectors["m000"])
}

func TestEmbeddingSwitcher_ResumesTheCount(t *testing.T) {
	w := newSwitchWorld("one", "two")
	w.embedded = 40

	w.run(t)

	assert.Equal(t, models.EmbeddingSwitchCounts{Embedded: 42}, w.counts)
}

func TestEmbeddingSwitcher_Fails(t *testing.T) {
	for name, tt := range map[string]struct {
		answer  error
		listErr error
		want    models.EmbeddingSwitchFailure
	}{
		"a wrong key":         {httpError(http.StatusUnauthorized), nil, models.EmbeddingSwitchProviderRejected},
		"an unknown model":    {httpError(http.StatusNotFound), nil, models.EmbeddingSwitchProviderRejected},
		"everything rejected": {httpError(http.StatusBadRequest), nil, models.EmbeddingSwitchProviderRejected},
		"an outage":           {httpError(http.StatusBadGateway), nil, models.EmbeddingSwitchProviderUnavailable},
		"no connection":       {errors.New("dial tcp"), nil, models.EmbeddingSwitchProviderUnavailable},
		"a database error":    {nil, errors.New("connection reset"), models.EmbeddingSwitchInternalError},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSwitchWorld(numbered(3)...)
			w.listErr = tt.listErr
			w.embed = func(string, string) error { return tt.answer }

			recorder := w.run(t)

			assert.False(t, w.complete)
			assert.Equal(t, tt.want, w.failure)
			assert.Equal(t, "old", w.active)
			require.Len(t, recorder.got, 1)
			event := recorder.got[0]
			assert.Equal(t, models.AuditOpOrganizationEmbeddingSwitchFailed, event.Operation)
			assert.Equal(t, string(tt.want), event.Metadata["reason"])
			assert.NotContains(t, fmt.Sprint(event.Metadata), "secret detail")
		})
	}
}

// A provider that fails now and then only slows the switch down.
func TestEmbeddingSwitcher_SurvivesOutages(t *testing.T) {
	w := newSwitchWorld(numbered(20)...)
	calls := 0
	w.embed = func(string, string) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		if calls++; calls%4 == 0 {
			return httpError(http.StatusTooManyRequests)
		}
		return nil
	}

	w.run(t)

	assert.True(t, w.complete)
	assert.Equal(t, 20, w.counts.Embedded)
}

func TestEmbeddingSwitcher_StopsWhenTheSwitchIsLost(t *testing.T) {
	w := newSwitchWorld(numbered(500)...)
	w.lost = true
	w.embed = func(string, string) error { time.Sleep(time.Millisecond); return nil }

	recorder := w.run(t)

	assert.False(t, w.complete)
	assert.Empty(t, w.failure)
	assert.Positive(t, w.renewals)
	assert.Empty(t, recorder.got)
	embedded, err := w.CountCoverage(t.Context(), "new", "team")
	require.NoError(t, err)
	assert.Less(t, embedded[0].Embedded, int64(500), "it did not go on to the end")
}

func TestEmbeddingSwitcher_IgnoresDeletedItems(t *testing.T) {
	w := newSwitchWorld("stays", "deleted")
	w.embed = func(_, text string) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		if text == "deleted" {
			delete(w.items, "m001")
		}
		return nil
	}

	w.run(t)

	assert.True(t, w.complete)
	assert.Equal(t, models.EmbeddingSwitchCounts{Embedded: 1}, w.counts)
}

func TestEmbeddingSwitcher_DoesNotNameAPrivateWorkspace(t *testing.T) {
	w := newSwitchWorld("text")
	w.personal = true

	recorder := w.run(t)

	require.Len(t, recorder.got, 1)
	assert.Empty(t, recorder.got[0].TeamID)
	assert.NotContains(t, fmt.Sprint(recorder.got[0].Metadata), "team")
	assert.Equal(t, true, recorder.got[0].Metadata["private_workspace"])
}

// Start picks the switch up on its own, and Stop does not wait for the end.
func TestEmbeddingSwitcher_StartAndStop(t *testing.T) {
	w := newSwitchWorld(numbered(3)...)
	d := w.dispatcher(&auditEvents{}, newFakeQueue())
	d.Start()
	require.Eventually(t, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.complete },
		5*time.Second, time.Millisecond)
	d.Stop()

	w = newSwitchWorld(numbered(5000)...)
	w.embed = func(string, string) error { time.Sleep(time.Millisecond); return nil }
	d = w.dispatcher(&auditEvents{}, newFakeQueue())
	d.Start()
	require.Eventually(t, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.running > 0 },
		5*time.Second, time.Millisecond)
	d.Stop()
	assert.False(t, w.complete)
	assert.Empty(t, w.failure, "a shutdown is not a failure: the switch is resumed")
}

// edit runs the queued job of one edited item.
func (w *switchWorld) edit(t *testing.T, text string) *fakeQueue {
	t.Helper()
	queue := newFakeQueue()
	d := w.dispatcher(&auditEvents{}, queue)
	t.Cleanup(d.Stop)
	d.runQueuedJob(&models.EmbeddingJob{
		ID: "job", EntityType: "memory", EntityID: "m000", UserID: "user",
		Payload: models.EmbeddingJobPayload{Body: text},
	})
	return queue
}

func TestEmbeddingDispatcher_EditsAroundASwitch(t *testing.T) {
	for name, tt := range map[string]struct {
		active, target string
		// during changes the providers while the first request is on its way.
		during func(*switchWorld)
		want   map[string]string
	}{
		"no switch":              {"old", "", nil, map[string]string{"old": "edited"}},
		"during a switch":        {"old", "new", nil, map[string]string{"old": "edited", "new": "edited"}},
		"from keyword search":    {"", "new", nil, map[string]string{"new": "edited"}},
		"without any provider":   {"", "", nil, map[string]string{}},
		"to the same model":      {"new", "new", nil, map[string]string{"new": "edited"}},
		"a switch starts during": {"old", "", func(w *switchWorld) { w.target = "new" }, map[string]string{"old": "edited", "new": "edited"}},
		"a switch ends during":   {"old", "new", func(w *switchWorld) { w.active, w.target = "new", "" }, map[string]string{"new": "edited"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSwitchWorld("before")
			w.active, w.target = tt.active, tt.target
			w.vectors["m000"]["new"] = "before"
			var once sync.Once
			w.embed = func(string, string) error {
				if tt.during != nil {
					once.Do(func() { w.mu.Lock(); defer w.mu.Unlock(); tt.during(w) })
				}
				return nil
			}

			queue := w.edit(t, "edited")

			assert.Equal(t, tt.want, w.vectors["m000"])
			assert.Equal(t, []string{"job"}, queue.acked)
		})
	}
}

// A provider that rejects an edited text does not keep the other from it, and
// one that is unavailable has the whole job retried.
func TestEmbeddingDispatcher_EditDuringASwitchFails(t *testing.T) {
	w := newSwitchWorld("before")
	w.target = "new"
	w.embed = func(model, _ string) error {
		if model == "old" {
			return httpError(http.StatusBadRequest)
		}
		return nil
	}
	queue := w.edit(t, "edited")
	assert.Equal(t, "edited", w.vectors["m000"]["new"])
	assert.Equal(t, []string{"job"}, queue.failed)

	w.embed = func(model, _ string) error {
		if model == "new" {
			return httpError(http.StatusBadGateway)
		}
		return nil
	}
	queue = w.edit(t, "again")
	assert.Equal(t, 1, queue.extended, "the second provider has a lease of its own")
	assert.Equal(t, map[string]string{"old": "again"}, w.vectors["m000"], "no embedding of the older text remains")
	assert.Equal(t, []string{"job"}, queue.released)
}

// A switch that completes between the reads of the two providers leaves the
// edited item embedded.
func TestEmbeddingDispatcher_EditWhileASwitchCompletes(t *testing.T) {
	for _, active := range []string{"old", ""} {
		for read := 1; read <= 4; read++ {
			t.Run(fmt.Sprintf("from %q at read %d", active, read), func(t *testing.T) {
				w := newSwitchWorld("before")
				w.active, w.target = active, "new"
				var arm func(left int) func()
				arm = func(left int) func() {
					return func() {
						if left > 1 {
							w.beforeActive = arm(left - 1)
							return
						}
						_, err := w.Complete(t.Context(), &models.EmbeddingSwitch{ModelID: "new"}, "", w.counts)
						assert.NoError(t, err)
					}
				}
				w.beforeActive = arm(read)

				queue := w.edit(t, "edited")

				assert.Equal(t, "edited", w.vectors["m000"]["new"])
				assert.Equal(t, []string{"job"}, queue.acked)
			})
		}
	}
}

// An old provider that no longer works does not keep the new one from the edit.
func TestEmbeddingDispatcher_EditWithABrokenOldProvider(t *testing.T) {
	for _, target := range []string{"new", ""} {
		for _, status := range []int{http.StatusUnauthorized, http.StatusBadGateway} {
			t.Run(fmt.Sprintf("target %q, status %d", target, status), func(t *testing.T) {
				w := newSwitchWorld("before")
				w.target = target
				w.vectors["m000"]["new"] = "before"
				w.embed = func(model, _ string) error {
					if model == "old" {
						return httpError(status)
					}
					return nil
				}

				queue := w.edit(t, "edited")

				want := map[string]string{"old": "before"}
				if target != "" {
					want["new"] = "edited"
				}
				assert.Equal(t, want, w.vectors["m000"], "no switch may find the older text under its model")
				assert.Empty(t, queue.acked)
			})
		}
	}
}

// Newer text that was enqueued meanwhile is left to its own job.
func TestEmbeddingDispatcher_SupersededEditStops(t *testing.T) {
	w := newSwitchWorld("before")
	w.target = "new"
	queue := newFakeQueue()
	queue.superseded = true
	d := w.dispatcher(&auditEvents{}, queue)
	t.Cleanup(d.Stop)

	d.runQueuedJob(&models.EmbeddingJob{
		ID: "job", EntityType: "memory", EntityID: "m000", UserID: "user",
		Payload: models.EmbeddingJobPayload{Body: "edited"},
	})

	assert.Equal(t, map[string]string{"old": "edited"}, w.vectors["m000"])
}
