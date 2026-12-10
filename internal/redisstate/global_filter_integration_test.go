package redisstate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"groupmanager/internal/checker"
	"groupmanager/internal/telemetry"
)

func resetGlobalFilterKeys(t *testing.T, c *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.R.Del(ctx, GlobalFilterWordsKey, GlobalFilterSeededKey).Err(); err != nil {
		t.Fatalf("reset global filter keys failed: %v", err)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", timeout, desc)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGlobalFilterClientNilAndNormalizationGuards(t *testing.T) {
	ctx := context.Background()
	for _, c := range []*Client{nil, {}} {
		if _, _, err := c.EnsureSeeded(ctx, []string{"spam"}); err == nil {
			t.Fatal("EnsureSeeded must fail closed on uninitialized client")
		}
		if _, err := c.ListGlobalFilters(ctx); err == nil {
			t.Fatal("ListGlobalFilters must fail closed on uninitialized client")
		}
		if _, err := c.AddGlobalFilters(ctx, "spam"); err == nil {
			t.Fatal("AddGlobalFilters must fail closed on uninitialized client")
		}
		if _, err := c.RemoveGlobalFilters(ctx, "spam"); err == nil {
			t.Fatal("RemoveGlobalFilters must fail closed on uninitialized client")
		}
		if err := c.SubscribeGlobalFilterChanges(ctx, func() {}); err == nil {
			t.Fatal("SubscribeGlobalFilterChanges must fail closed on uninitialized client")
		}
	}

	normalized := normalizeGlobalFilterWords([]string{
		"  ",
		"SpamWord",
		"spamword",
		"CAFE\u0301",
		"café",
		"می\u200cخواهم",
		string([]byte{0xff, 0xfe}),
		strings.Repeat("a", maxGlobalFilterRunes+1),
	})
	want := []string{
		checker.NormalizeText("SpamWord"),
		checker.NormalizeText("café"),
		checker.NormalizeText("می\u200cخواهم"),
	}
	if !slices.Equal(normalized, want) {
		t.Fatalf("normalizeGlobalFilterWords = %v, want %v", normalized, want)
	}
}

func TestGlobalFilterIdempotentSeeding(t *testing.T) {
	c := testClient(t)
	resetGlobalFilterKeys(t, c)
	t.Cleanup(func() { resetGlobalFilterKeys(t, c) })

	seedWords := []string{"SeedAlpha", "SeedBeta", "SeedGamma", "CAFE\u0301"}

	// Boot 1: seeds Redis atomically via SET NX and loads L1 RAM.
	ctx1, cancel1 := context.WithCancel(context.Background())
	mgr1 := checker.NewGlobalFilterManager()
	if err := mgr1.StartSync(ctx1, c, seedWords, 5*time.Minute); err != nil {
		cancel1()
		t.Fatalf("first StartSync failed: %v", err)
	}

	if !mgr1.Ready() || mgr1.WordCount() != 4 {
		cancel1()
		t.Fatalf("mgr1 state = (ready=%v, count=%d), want (true, 4)", mgr1.Ready(), mgr1.WordCount())
	}
	for _, w := range []string{"seedalpha", "seedbeta", "seedgamma", "café"} {
		if !mgr1.Contains(w) {
			cancel1()
			t.Fatalf("mgr1 missing seeded word %q", w)
		}
	}

	flag, err := c.R.Get(ctx1, GlobalFilterSeededKey).Result()
	if err != nil || flag != "1" {
		cancel1()
		t.Fatalf("seeded flag = (%q, %v), want (\"1\", nil)", flag, err)
	}

	listed, err := c.ListGlobalFilters(ctx1)
	if err != nil {
		cancel1()
		t.Fatalf("ListGlobalFilters failed: %v", err)
	}
	if !slices.IsSorted(listed) || len(listed) != 4 {
		cancel1()
		t.Fatalf("ListGlobalFilters = %v, want sorted slice of 4 words", listed)
	}

	// SuperAdmin removes one seeded word.
	removed, err := c.RemoveGlobalFilters(ctx1, "SeedBeta")
	if err != nil || removed != 1 {
		cancel1()
		t.Fatalf("RemoveGlobalFilters = (%d, %v), want (1, nil)", removed, err)
	}
	cancel1()

	// Boot 2: recreate manager with the exact same seedWords; removed word must NOT return.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()

	seededAgain, addedAgain, err := c.EnsureSeeded(ctx2, seedWords)
	if err != nil || seededAgain || addedAgain != 0 {
		t.Fatalf("second EnsureSeeded = (seeded=%v, count=%d, err=%v), want (false, 0, nil)", seededAgain, addedAgain, err)
	}

	mgr2 := checker.NewGlobalFilterManager()
	if err := mgr2.StartSync(ctx2, c, seedWords, 5*time.Minute); err != nil {
		t.Fatalf("second StartSync failed: %v", err)
	}
	if !mgr2.Ready() || mgr2.WordCount() != 3 {
		t.Fatalf("mgr2 state = (ready=%v, count=%d), want (true, 3)", mgr2.Ready(), mgr2.WordCount())
	}
	if mgr2.Contains("seedbeta") {
		t.Fatal("removed seeded word reappeared after restart")
	}
	for _, w := range []string{"seedalpha", "seedgamma", "café"} {
		if !mgr2.Contains(w) {
			t.Fatalf("mgr2 missing retained seeded word %q", w)
		}
	}
}

func TestGlobalFilterCrossNodePubSubSync(t *testing.T) {
	clientA := testClient(t)
	clientB := testClient(t)
	resetGlobalFilterKeys(t, clientA)
	t.Cleanup(func() { resetGlobalFilterKeys(t, clientA) })

	seedWords := []string{"baseline-one", "baseline-two"}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Long reconcileInterval guarantees live updates arrive via Pub/Sub, not the fallback ticker.
	mgrA := checker.NewGlobalFilterManager()
	if err := mgrA.StartSync(ctx, clientA, seedWords, 5*time.Minute); err != nil {
		t.Fatalf("mgrA StartSync failed: %v", err)
	}
	mgrB := checker.NewGlobalFilterManager()
	if err := mgrB.StartSync(ctx, clientB, seedWords, 5*time.Minute); err != nil {
		t.Fatalf("mgrB StartSync failed: %v", err)
	}

	if !mgrA.Contains("baseline-one") || !mgrB.Contains("baseline-one") {
		t.Fatal("managers did not load initial seed words")
	}

	// Add via node A -> node B L1 RAM must update within < 1s.
	added, err := clientA.AddGlobalFilters(ctx, "LivePubSubTerm", "می\u200cخواهم")
	if err != nil || added != 2 {
		t.Fatalf("AddGlobalFilters = (%d, %v), want (2, nil)", added, err)
	}
	waitUntil(t, time.Second, func() bool {
		return mgrA.Contains("livepubsubterm") &&
			mgrB.Contains("livepubsubterm") &&
			mgrB.Contains("می\u200cخواهم")
	}, "node B L1 RAM to receive added global filter words via Pub/Sub")

	if matched, ok := mgrB.MatchWithExclusions("hello LIVEPUBSUBTERM world", nil); !ok || matched != "livepubsubterm" {
		t.Fatalf("mgrB MatchWithExclusions = (%q, %v), want (\"livepubsubterm\", true)", matched, ok)
	}

	// Duplicate add is a no-op.
	if dupAdded, err := clientA.AddGlobalFilters(ctx, "livepubsubterm"); err != nil || dupAdded != 0 {
		t.Fatalf("duplicate AddGlobalFilters = (%d, %v), want (0, nil)", dupAdded, err)
	}

	// Remove via node A -> node B L1 RAM must drop the word within < 1s.
	removed, err := clientA.RemoveGlobalFilters(ctx, "LivePubSubTerm")
	if err != nil || removed != 1 {
		t.Fatalf("RemoveGlobalFilters = (%d, %v), want (1, nil)", removed, err)
	}
	waitUntil(t, time.Second, func() bool {
		return !mgrA.Contains("livepubsubterm") && !mgrB.Contains("livepubsubterm")
	}, "node B L1 RAM to remove global filter word via Pub/Sub")

	if matched, ok := mgrB.MatchWithExclusions("hello LIVEPUBSUBTERM world", nil); ok || matched != "" {
		t.Fatalf("mgrB MatchWithExclusions after removal = (%q, %v), want (\"\", false)", matched, ok)
	}
	if !mgrB.Contains("می\u200cخواهم") {
		t.Fatal("unrelated global filter word unexpectedly removed on node B")
	}

	// Removing a non-existent word is a no-op.
	if missingRemoved, err := clientA.RemoveGlobalFilters(ctx, "never-existed-word"); err != nil || missingRemoved != 0 {
		t.Fatalf("missing RemoveGlobalFilters = (%d, %v), want (0, nil)", missingRemoved, err)
	}
}

func TestGlobalFilterReloadFailSafe(t *testing.T) {
	mgr := checker.NewGlobalFilterManager()

	var logBuf bytes.Buffer
	mgr.SetLogger(telemetry.Logger(&logBuf, "WARN"))

	var reloadOKCount atomic.Int64
	var reloadErrCount atomic.Int64
	mgr.SetOnReload(func(wordCount int64) {
		reloadOKCount.Add(1)
	})
	mgr.SetOnReloadError(func(err error) {
		if err != nil {
			reloadErrCount.Add(1)
		}
	})

	// Seed L1 either from live Redis (when TEST_REDIS_ADDR is configured) or via ReplaceWords.
	if os.Getenv("TEST_REDIS_ADDR") != "" {
		live := testClient(t)
		resetGlobalFilterKeys(t, live)
		t.Cleanup(func() { resetGlobalFilterKeys(t, live) })

		ctx, cancel := context.WithCancel(context.Background())
		err := mgr.StartSync(ctx, live, []string{"failsafe-alpha", "failsafe-beta"}, 5*time.Minute)
		cancel()
		if err != nil {
			t.Fatalf("StartSync with live Redis failed: %v", err)
		}
		if reloadOKCount.Load() < 1 {
			t.Fatalf("expected onReloadOK callback on initial load, got %d", reloadOKCount.Load())
		}
	} else {
		mgr.ReplaceWords([]string{"failsafe-alpha", "failsafe-beta"})
	}

	if !mgr.Ready() || mgr.WordCount() != 2 || !mgr.Contains("failsafe-alpha") {
		t.Fatalf("precondition failed: ready=%v count=%d", mgr.Ready(), mgr.WordCount())
	}

	// Switch to an unreachable Redis client carrying a password canary to verify
	// both fail-safe L1 retention and strict secret hygiene in warnings/errors.
	const secretCanary = "TopSecretRedisCanary987654"
	broken := New("127.0.0.1:1", "tgm", secretCanary, 1)
	defer broken.Close()
	mgr.SetStore(broken)

	reloadCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := mgr.Reload(reloadCtx)
	if err == nil {
		t.Fatal("Reload against unreachable Redis unexpectedly succeeded")
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected context.Canceled error: %v", err)
	}
	if strings.Contains(err.Error(), secretCanary) {
		t.Fatal("Reload error leaked Redis password")
	}
	if reloadErrCount.Load() != 1 {
		t.Fatalf("onReloadErr count = %d, want 1", reloadErrCount.Load())
	}

	logOutput := logBuf.String()
	if !strings.Contains(logOutput, "global_filter.reload.failed") {
		t.Fatalf("expected structured slog.Warn event global_filter.reload.failed, got: %s", logOutput)
	}
	if strings.Contains(logOutput, secretCanary) {
		t.Fatalf("structured warning leaked Redis password: %s", logOutput)
	}

	// Critical Fail-Safe assertion: previous L1 matcher MUST remain intact.
	if !mgr.Ready() || mgr.WordCount() != 2 {
		t.Fatalf("L1 state corrupted after failed reload: ready=%v count=%d", mgr.Ready(), mgr.WordCount())
	}
	if !mgr.Contains("failsafe-alpha") || !mgr.Contains("failsafe-beta") {
		t.Fatal("L1 wordSet lost entries after failed reload")
	}
	if matched, ok := mgr.MatchWithExclusions("message containing failsafe-beta", nil); !ok || matched != "failsafe-beta" {
		t.Fatalf("L1 matcher lost matching capability after failed reload: (%q, %v)", matched, ok)
	}
}
