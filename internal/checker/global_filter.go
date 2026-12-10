package checker

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	defaultGlobalFilterReconcileInterval = 5 * time.Minute
	defaultGlobalFilterReloadTimeout     = 10 * time.Second
	globalFilterSubscribeReadyTimeout    = 2 * time.Second
	globalFilterReconnectMin             = 250 * time.Millisecond
	globalFilterReconnectMax             = 5 * time.Second
)

// GlobalFilterRedisStore defines the narrow L2 persistence and Pub/Sub
// invalidation contract required by GlobalFilterManager. Concrete
// implementations (such as *redisstate.Client) satisfy this interface without
// importing Redis or database packages into internal/checker.
type GlobalFilterRedisStore interface {
	EnsureSeeded(ctx context.Context, normWords []string) (seeded bool, count int64, err error)
	ListGlobalFilters(ctx context.Context) ([]string, error)
	SubscribeGlobalFilterChanges(ctx context.Context, onChange func()) error
}

type globalFilterReadySubscriber interface {
	SubscribeGlobalFilterChangesReady(ctx context.Context, onReady func(), onChange func()) error
}

type globalFilterStoreHolder struct {
	store GlobalFilterRedisStore
}

//go:embed seeds/default_filters.txt
var embeddedDefaultFilters string

// DefaultSeedContent returns the raw embedded UTF-8 seed file contents.
func DefaultSeedContent() string {
	return embeddedDefaultFilters
}

// DefaultSeedWords returns the parsed and normalized baseline words from the
// embedded seed file.
func DefaultSeedWords() []string {
	return ParseSeedWords(embeddedDefaultFilters)
}

// ParseSeedWords parses a UTF-8 newline-delimited filter list, ignoring empty
// or whitespace-only lines and '#' comments, and normalizes every entry via
// NormalizeText (internal/model/text.go). Duplicate normalized entries are
// deduplicated while preserving deterministic order.
func ParseSeedWords(content string) []string {
	content = strings.TrimPrefix(content, "\ufeff")
	scanner := bufio.NewScanner(strings.NewReader(content))
	// Allow lines longer than the default 64 KiB scanner limit only up to a
	// safe bound while skipping any invalid/oversized terms cleanly.
	scanner.Buffer(make([]byte, 0, 4096), 256*1024)

	seen := make(map[string]struct{})
	out := make([]string, 0, 32)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !utf8.ValidString(line) || utf8.RuneCountInString(line) > 256 {
			continue
		}
		norm := NormalizeText(line)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

// GlobalFilterManager owns the process-wide immutable L1 compiled global filter
// matcher and normalized word set. Reads on the hot path are completely
// lock-free via atomic.Pointer and never perform DB or network I/O.
type GlobalFilterManager struct {
	matcher     atomic.Pointer[matcher]
	wordSet     atomic.Pointer[map[string]struct{}]
	wordCount   atomic.Int64
	ready       atomic.Bool
	store       atomic.Pointer[globalFilterStoreHolder]
	logger      atomic.Pointer[slog.Logger]
	onReloadOK  atomic.Pointer[func(int64)]
	onReloadErr atomic.Pointer[func(error)]
}

// NewGlobalFilterManager creates an empty, lock-free GlobalFilterManager.
func NewGlobalFilterManager() *GlobalFilterManager {
	return &GlobalFilterManager{}
}

// SetStore configures the backing L2 store used by Reload.
func (g *GlobalFilterManager) SetStore(store GlobalFilterRedisStore) {
	if g == nil {
		return
	}
	if store == nil {
		g.store.Store(nil)
		return
	}
	g.store.Store(&globalFilterStoreHolder{store: store})
}

// SetLogger configures the structured logger used for sync and reload warnings.
func (g *GlobalFilterManager) SetLogger(logger *slog.Logger) {
	if g == nil {
		return
	}
	g.logger.Store(logger)
}

// SetOnReload configures an optional callback invoked with the compiled word
// count after every successful Reload.
func (g *GlobalFilterManager) SetOnReload(fn func(wordCount int64)) {
	if g == nil {
		return
	}
	if fn == nil {
		g.onReloadOK.Store(nil)
		return
	}
	g.onReloadOK.Store(&fn)
}

// SetOnReloadError configures an optional callback invoked whenever Reload
// fails due to a transient store error.
func (g *GlobalFilterManager) SetOnReloadError(fn func(err error)) {
	if g == nil {
		return
	}
	if fn == nil {
		g.onReloadErr.Store(nil)
		return
	}
	g.onReloadErr.Store(&fn)
}

// ReplaceWords normalizes and deduplicates rawOrNormWords, compiles a brand-new
// immutable matcher off the hot path, and atomically swaps both the matcher and
// word set into place. Returns the number of unique normalized words stored.
func (g *GlobalFilterManager) ReplaceWords(rawOrNormWords []string) int {
	if g == nil {
		return 0
	}
	set := make(map[string]struct{}, len(rawOrNormWords))
	words := make([]string, 0, len(rawOrNormWords))
	for _, raw := range rawOrNormWords {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > 256 {
			continue
		}
		norm := NormalizeText(trimmed)
		if norm == "" {
			continue
		}
		if _, exists := set[norm]; exists {
			continue
		}
		set[norm] = struct{}{}
		words = append(words, norm)
	}
	slices.Sort(words)
	compiled := compileGlobalMatcher(words)

	g.wordSet.Store(&set)
	g.matcher.Store(compiled)
	g.wordCount.Store(int64(len(words)))
	g.ready.Store(true)
	return len(words)
}

// Reload fetches the global filter word list from the configured L2 store,
// compiles a brand-new immutable matcher off the hot path, and atomically
// replaces the active L1 matcher. On any transient error, Reload logs a
// structured warning, invokes the optional reload-error callback, and leaves
// the last known good L1 matcher untouched (fail-safe).
func (g *GlobalFilterManager) Reload(ctx context.Context) error {
	if g == nil {
		return errors.New("global filter manager not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	holder := g.store.Load()
	if holder == nil || holder.store == nil {
		err := errors.New("global filter store not initialized")
		g.handleReloadError(ctx, err)
		return err
	}
	words, err := holder.store.ListGlobalFilters(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			g.handleReloadError(ctx, err)
		}
		return err
	}
	count := g.ReplaceWords(words)
	if cb := g.onReloadOK.Load(); cb != nil && *cb != nil {
		(*cb)(int64(count))
	}
	return nil
}

// StartSync runs idempotent seeding via EnsureSeeded, performs the initial
// Reload into L1 RAM, and launches background Pub/Sub invalidation and
// periodic reconciliation until ctx is canceled.
func (g *GlobalFilterManager) StartSync(ctx context.Context, store GlobalFilterRedisStore, seedWords []string, reconcileInterval time.Duration) error {
	if g == nil {
		return errors.New("global filter manager not initialized")
	}
	if store == nil {
		return errors.New("global filter store not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if reconcileInterval <= 0 {
		reconcileInterval = defaultGlobalFilterReconcileInterval
	}

	g.SetStore(store)

	if _, _, err := store.EnsureSeeded(ctx, seedWords); err != nil {
		g.logWarn(ctx, "global_filter.seed.failed", "dependency_unavailable")
		return err
	}
	if err := g.Reload(ctx); err != nil {
		return err
	}

	notifyCh := make(chan struct{}, 1)
	triggerReload := func() {
		select {
		case notifyCh <- struct{}{}:
		default:
		}
	}

	readyCh := make(chan struct{})
	var readyClosed atomic.Bool
	markReady := func() {
		if readyClosed.CompareAndSwap(false, true) {
			close(readyCh)
		}
	}

	readySub, supportsReady := store.(globalFilterReadySubscriber)

	// Background Pub/Sub listener with reconnect backoff and catch-up reload.
	go func() {
		backoff := globalFilterReconnectMin
		connectedOnce := false
		for {
			if ctx.Err() != nil {
				markReady()
				return
			}
			var subErr error
			if supportsReady {
				subErr = readySub.SubscribeGlobalFilterChangesReady(ctx, func() {
					markReady()
					backoff = globalFilterReconnectMin
					if connectedOnce {
						triggerReload()
					}
					connectedOnce = true
				}, triggerReload)
			} else {
				markReady()
				if connectedOnce {
					triggerReload()
				}
				connectedOnce = true
				subErr = store.SubscribeGlobalFilterChanges(ctx, triggerReload)
			}
			markReady()
			if ctx.Err() != nil {
				return
			}
			if subErr != nil {
				g.logWarn(ctx, "global_filter.subscribe.failed", "dependency_unavailable")
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if backoff < globalFilterReconnectMax {
				backoff *= 2
				if backoff > globalFilterReconnectMax {
					backoff = globalFilterReconnectMax
				}
			}
		}
	}()

	// Background reload worker coalescing Pub/Sub events and periodic reconciliation.
	go func() {
		ticker := time.NewTicker(reconcileInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-notifyCh:
				if ctx.Err() != nil {
					return
				}
				reloadCtx, cancel := context.WithTimeout(ctx, defaultGlobalFilterReloadTimeout)
				_ = g.Reload(reloadCtx)
				cancel()
			case <-ticker.C:
				if ctx.Err() != nil {
					return
				}
				reloadCtx, cancel := context.WithTimeout(ctx, defaultGlobalFilterReloadTimeout)
				_ = g.Reload(reloadCtx)
				cancel()
			}
		}
	}()

	if supportsReady {
		waitTimer := time.NewTimer(globalFilterSubscribeReadyTimeout)
		defer waitTimer.Stop()
		select {
		case <-readyCh:
		case <-ctx.Done():
		case <-waitTimer.C:
		}
	}

	return nil
}

func (g *GlobalFilterManager) logWarn(ctx context.Context, eventName, errorCode string) {
	if g == nil {
		return
	}
	logger := g.logger.Load()
	if logger == nil {
		logger = slog.Default()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	logger.WarnContext(ctx, eventName,
		slog.String("event.name", eventName),
		slog.String("error.code", errorCode),
		slog.Int64("retained_words", g.WordCount()),
		slog.Bool("ready", g.Ready()),
	)
}

func (g *GlobalFilterManager) handleReloadError(ctx context.Context, err error) {
	if g == nil {
		return
	}
	g.logWarn(ctx, "global_filter.reload.failed", "dependency_unavailable")
	if cb := g.onReloadErr.Load(); cb != nil && *cb != nil {
		(*cb)(err)
	}
}

// Contains reports whether the normalized word is currently present in the
// process-wide global default filter list using a lock-free atomic load.
func (g *GlobalFilterManager) Contains(normWord string) bool {
	if g == nil {
		return false
	}
	norm := NormalizeText(strings.TrimSpace(normWord))
	if norm == "" {
		return false
	}
	setPtr := g.wordSet.Load()
	if setPtr == nil {
		return false
	}
	_, ok := (*setPtr)[norm]
	return ok
}

// WordCount returns the number of unique normalized words currently compiled in L1.
func (g *GlobalFilterManager) WordCount() int64 {
	if g == nil {
		return 0
	}
	return g.wordCount.Load()
}

// Ready reports whether ReplaceWords has populated the L1 global filter at least once.
func (g *GlobalFilterManager) Ready() bool {
	if g == nil {
		return false
	}
	return g.ready.Load()
}

// MatchWithExclusions evaluates normText against the compiled global default
// matcher while skipping any matched word present in allow (whose keys must be
// normalized via NormalizeText, as stored in Snapshot.CustomAllow). It
// normalizes normText through NormalizeText to guarantee parity for direct
// callers.
func (g *GlobalFilterManager) MatchWithExclusions(normText string, allow map[string]struct{}) (string, bool) {
	if g == nil || normText == "" {
		return "", false
	}
	m := g.matcher.Load()
	if m == nil {
		return "", false
	}
	return m.matchFirstExcluding(NormalizeText(normText), allow)
}
