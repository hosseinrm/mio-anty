package policy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/telemetry"
)

type stubRepo struct {
	mu        sync.Mutex
	heads     []model.PolicyHead
	headsErr  error
	policies  map[model.Scope]model.Policy
	loadErr   error
	loadCalls int
	published map[model.Scope]int64
	markErr   error
}

func (s *stubRepo) ListPolicyHeads(context.Context, int64) ([]model.PolicyHead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.headsErr != nil {
		return nil, s.headsErr
	}
	return append([]model.PolicyHead(nil), s.heads...), nil
}

func (s *stubRepo) LoadPolicy(_ context.Context, sc model.Scope) (model.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadCalls++
	if s.loadErr != nil {
		return model.Policy{}, s.loadErr
	}
	p, ok := s.policies[sc]
	if !ok {
		return model.Policy{}, errors.New("not found")
	}
	return p, nil
}

func (s *stubRepo) MarkPolicyPublished(_ context.Context, sc model.Scope, rev int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.markErr != nil {
		return s.markErr
	}
	if s.published == nil {
		s.published = map[model.Scope]int64{}
	}
	s.published[sc] = rev
	return nil
}

type stubCache struct {
	mu           sync.Mutex
	epoch        string
	epochErr     error
	currentErr   error
	publishErr   error
	loadErr      error
	policies     map[model.Scope]model.Policy
	subCh        chan string
	subErr       error
	subCount     int
	reconcileLog []string
}

func newStubCache(epoch string) *stubCache {
	return &stubCache{
		epoch:    epoch,
		policies: map[model.Scope]model.Policy{},
		subCh:    make(chan string, 16),
	}
}

func (c *stubCache) Publish(_ context.Context, p model.Policy) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.publishErr != nil {
		return c.publishErr
	}
	if old, ok := c.policies[p.Scope]; ok && old.Revision > p.Revision {
		return redisstate.ErrConflict
	}
	c.policies[p.Scope] = p
	return nil
}

func (c *stubCache) Load(_ context.Context, sc model.Scope) (model.Policy, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loadErr != nil {
		return model.Policy{}, c.loadErr
	}
	p, ok := c.policies[sc]
	if !ok {
		return model.Policy{}, errors.New("cache miss")
	}
	return p, nil
}

func (c *stubCache) CurrentPolicies(_ context.Context, heads []model.PolicyHead) (map[model.Scope]bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.currentErr != nil {
		return nil, c.currentErr
	}
	out := make(map[model.Scope]bool, len(heads))
	for _, h := range heads {
		p, ok := c.policies[h.Scope]
		out[h.Scope] = ok && p.Revision == h.Revision
	}
	return out, nil
}

func (c *stubCache) ServerEpoch(context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epochErr != nil {
		return "", c.epochErr
	}
	return c.epoch, nil
}

func (c *stubCache) Subscribe(context.Context) (<-chan string, func() error, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subErr != nil {
		return nil, nil, c.subErr
	}
	c.subCount++
	ch := c.subCh
	return ch, func() error { return nil }, nil
}

func sealedPolicy(sc model.Scope, rev int64) model.Policy {
	p := model.Policy{
		Scope:         sc,
		SchemaVersion: 1,
		Revision:      rev,
		Lifecycle:     "ACTIVE",
		OwnerID:       10,
	}
	_ = p.Seal()
	return p
}

func TestManagerReadyDefaultsAndRepoFailure(t *testing.T) {
	var nilManager *Manager
	if nilManager.Ready() {
		t.Fatal("nil manager must not report ready")
	}
	if err := nilManager.Reconcile(context.Background()); err == nil {
		t.Fatal("nil manager Reconcile must return error")
	}

	repoErr := errors.New("db down")
	m := &Manager{
		Store:    &stubRepo{headsErr: repoErr},
		Registry: checker.NewRegistry(),
		BotID:    100,
	}
	if m.Ready() {
		t.Fatal("new manager should not be ready before initial reconciliation")
	}
	if err := m.Reconcile(context.Background()); !errors.Is(err, repoErr) {
		t.Fatalf("expected repo error, got %v", err)
	}
	if m.Ready() {
		t.Fatal("manager should remain unready after failed reconciliation")
	}
}

func TestRefreshCompilesBeforePublishing(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1001}
	unsealed := model.Policy{
		Scope:         sc,
		SchemaVersion: 1,
		Revision:      1,
		Lifecycle:     "ACTIVE",
		OwnerID:       10,
	}
	inactive := sealedPolicy(sc, 2)
	inactive.Lifecycle = "INACTIVE"
	_ = inactive.Seal()

	for name, pol := range map[string]model.Policy{
		"unsealed": unsealed,
		"inactive": inactive,
	} {
		t.Run(name, func(t *testing.T) {
			repo := &stubRepo{policies: map[model.Scope]model.Policy{sc: pol}}
			m := &Manager{
				Store:    repo,
				Redis:    nil, // Refresh must fail compilation before touching Redis
				Registry: checker.NewRegistry(),
				BotID:    100,
			}
			if err := m.Refresh(context.Background(), sc); err == nil {
				t.Fatal("expected invalid policy to fail compilation before publication")
			}
			if len(repo.published) != 0 {
				t.Fatalf("unexpected publication receipt recorded: %+v", repo.published)
			}
		})
	}
}

func TestManagerReconcileActivationEvictionAndOutageSafety(t *testing.T) {
	ctx := context.Background()
	sc1 := model.Scope{BotID: 100, ChatID: -1001}
	sc2 := model.Scope{BotID: 100, ChatID: -1002}
	repo := &stubRepo{
		heads: []model.PolicyHead{
			{Scope: sc1, Revision: 1},
			{Scope: sc2, Revision: 3},
		},
		policies: map[model.Scope]model.Policy{
			sc1: sealedPolicy(sc1, 1),
			sc2: sealedPolicy(sc2, 3),
		},
	}
	cache := newStubCache("epoch-1")
	var logBuf bytes.Buffer
	m := &Manager{
		Store:    repo,
		Redis:    cache,
		Registry: checker.NewRegistry(),
		BotID:    100,
		Logger:   telemetry.Logger(&logBuf, "INFO"),
		Metrics:  &telemetry.Metrics{},
	}

	if err := m.Reconcile(ctx); err != nil {
		t.Fatalf("initial reconcile failed: %v", err)
	}
	if !m.Ready() {
		t.Fatal("expected ready after initial reconcile")
	}
	if m.Registry.Len() != 2 {
		t.Fatalf("active groups = %d, want 2", m.Registry.Len())
	}

	// Redis epoch change is detected and logged without losing snapshots.
	cache.mu.Lock()
	cache.epoch = "epoch-2"
	cache.mu.Unlock()
	if err := m.Reconcile(ctx); err != nil {
		t.Fatalf("reconcile after epoch change failed: %v", err)
	}
	if !strings.Contains(logBuf.String(), "redis.runtime.epoch.changed") {
		t.Fatal("expected redis.runtime.epoch.changed warning event")
	}

	// Redis outage preserves already loaded immutable snapshots and flips Ready=false.
	cache.mu.Lock()
	cache.epochErr = errors.New("redis down")
	cache.mu.Unlock()
	if err := m.Reconcile(ctx); err == nil {
		t.Fatal("expected error during Redis outage")
	}
	if m.Ready() {
		t.Fatal("expected Ready=false during Redis outage")
	}
	if m.Registry.Len() != 2 {
		t.Fatalf("Redis outage must not evict valid snapshots, got len=%d", m.Registry.Len())
	}

	// Recover Redis, then deactivate sc2 in PostgreSQL and confirm safe eviction.
	cache.mu.Lock()
	cache.epochErr = nil
	cache.mu.Unlock()
	pinnedOld, ok := m.Registry.Pin(sc2.BotID, sc2.ChatID)
	if !ok || pinnedOld.Revision() != 3 {
		t.Fatalf("expected sc2 pinned at rev 3, got ok=%t", ok)
	}
	repo.mu.Lock()
	repo.heads = []model.PolicyHead{{Scope: sc1, Revision: 1}}
	repo.mu.Unlock()

	if err := m.Reconcile(ctx); err != nil {
		t.Fatalf("reconcile after deactivation failed: %v", err)
	}
	if !m.Ready() || m.Registry.Len() != 1 {
		t.Fatalf("expected Ready=true and 1 active group after eviction, ready=%t len=%d", m.Ready(), m.Registry.Len())
	}
	if _, ok := m.Registry.Pin(sc2.BotID, sc2.ChatID); ok {
		t.Fatal("deactivated group sc2 should be evicted from Registry")
	}
	if pinnedOld.Revision() != 3 || pinnedOld.Scope() != sc2 {
		t.Fatal("already-pinned snapshot must remain immutable for in-flight readers after eviction")
	}

	// Re-activating sc2 at rev 4 works cleanly after eviction.
	repo.mu.Lock()
	repo.heads = []model.PolicyHead{{Scope: sc1, Revision: 1}, {Scope: sc2, Revision: 4}}
	repo.policies[sc2] = sealedPolicy(sc2, 4)
	repo.mu.Unlock()
	if err := m.Reconcile(ctx); err != nil {
		t.Fatalf("reconcile after re-activation failed: %v", err)
	}
	if snap, ok := m.Registry.Pin(sc2.BotID, sc2.ChatID); !ok || snap.Revision() != 4 {
		t.Fatalf("expected sc2 re-activated at rev 4, got ok=%t snap=%v", ok, snap)
	}
}

func TestManagerRefreshConcurrentPublishConflictConverges(t *testing.T) {
	ctx := context.Background()
	sc := model.Scope{BotID: 100, ChatID: -1001}
	repo := &stubRepo{
		policies: map[model.Scope]model.Policy{
			sc: sealedPolicy(sc, 2),
		},
	}
	cache := newStubCache("epoch-1")
	// Simulate another publisher having already published rev 3 to Redis.
	cache.policies[sc] = sealedPolicy(sc, 3)

	m := &Manager{
		Store:    repo,
		Redis:    cache,
		Registry: checker.NewRegistry(),
		BotID:    100,
		Metrics:  &telemetry.Metrics{},
	}
	if err := m.Refresh(ctx, sc); err != nil {
		t.Fatalf("Refresh should converge when Redis already holds rev 3: %v", err)
	}
	if snap, ok := m.Registry.Pin(sc.BotID, sc.ChatID); !ok || snap.Revision() != 3 {
		t.Fatalf("expected converged rev 3, got ok=%t snap=%v", ok, snap)
	}
	if repo.published[sc] != 3 {
		t.Fatalf("expected published receipt for rev 3, got %d", repo.published[sc])
	}

	// Immutable payload conflict must fail closed.
	cache.publishErr = redisstate.ErrImmutableConflict
	if err := m.Refresh(ctx, sc); !errors.Is(err, redisstate.ErrImmutableConflict) {
		t.Fatalf("expected ErrImmutableConflict, got %v", err)
	}
}

func TestManagerRunPubSubFilterAndReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sc := model.Scope{BotID: 100, ChatID: -1001}
	repo := &stubRepo{
		heads: []model.PolicyHead{{Scope: sc, Revision: 1}},
		policies: map[model.Scope]model.Policy{
			sc: sealedPolicy(sc, 1),
		},
	}
	cache := newStubCache("epoch-1")
	m := &Manager{
		Store:    repo,
		Redis:    cache,
		Registry: checker.NewRegistry(),
		BotID:    100,
		Metrics:  &telemetry.Metrics{},
	}
	if err := m.Reconcile(ctx); err != nil {
		t.Fatalf("initial reconcile failed: %v", err)
	}
	repo.mu.Lock()
	loadsBefore := repo.loadCalls
	repo.mu.Unlock()

	done := make(chan struct{})
	go func() {
		m.Run(ctx, 25*time.Millisecond)
		close(done)
	}()

	// Wait until initial Subscribe occurred.
	deadline := time.Now().Add(time.Second)
	for {
		cache.mu.Lock()
		n := cache.subCount
		cache.mu.Unlock()
		if n >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run did not subscribe")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Cross-bot and duplicate/stale notifications must not trigger LoadPolicy.
	cache.subCh <- fmt.Sprintf("%d:%d:%d", 999, sc.ChatID, 5)
	cache.subCh <- fmt.Sprintf("%d:%d:%d", sc.BotID, sc.ChatID, 1)
	time.Sleep(15 * time.Millisecond)
	repo.mu.Lock()
	loadsAfterNoise := repo.loadCalls
	repo.mu.Unlock()
	if loadsAfterNoise != loadsBefore {
		t.Fatalf("cross-bot or stale notice triggered unexpected DB reload: %d -> %d", loadsBefore, loadsAfterNoise)
	}

	// Publish rev 2 and send targeted Pub/Sub notice.
	repo.mu.Lock()
	repo.heads = []model.PolicyHead{{Scope: sc, Revision: 2}}
	repo.policies[sc] = sealedPolicy(sc, 2)
	repo.mu.Unlock()
	cache.subCh <- fmt.Sprintf("%d:%d:%d", sc.BotID, sc.ChatID, 2)

	deadline = time.Now().Add(time.Second)
	for {
		if snap, ok := m.Registry.Pin(sc.BotID, sc.ChatID); ok && snap.Revision() == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run did not activate rev 2 from Pub/Sub notice")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Close Pub/Sub channel to simulate disconnect and verify tick reconnects.
	cache.mu.Lock()
	oldCh := cache.subCh
	cache.subCh = make(chan string, 16)
	cache.mu.Unlock()
	close(oldCh)

	deadline = time.Now().Add(time.Second)
	for {
		cache.mu.Lock()
		n := cache.subCount
		cache.mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run did not re-subscribe after channel close")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not exit promptly after context cancel")
	}
}

func TestManagerReconcileAndRefreshWithRedis(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("real Redis integration requires TEST_REDIS_ADDR")
	}
	password := os.Getenv("TEST_REDIS_PASSWORD")
	if f := os.Getenv("TEST_REDIS_PASSWORD_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		password = strings.TrimSpace(string(b))
	}
	rc := redisstate.New(addr, os.Getenv("TEST_REDIS_USER"), password, 5)
	defer func() { _ = rc.Close() }()
	ctx := context.Background()
	if err := rc.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	sc := model.Scope{BotID: 777001, ChatID: -time.Now().UnixNano()}
	t.Cleanup(func() {
		_ = rc.R.Del(context.Background(), redisstate.ActiveKey(sc), redisstate.RevisionKey(sc, 1), redisstate.RevisionKey(sc, 2)).Err()
	})

	repo := &stubRepo{
		heads: []model.PolicyHead{{Scope: sc, Revision: 1}},
		policies: map[model.Scope]model.Policy{
			sc: sealedPolicy(sc, 1),
		},
	}
	m := &Manager{
		Store:    repo,
		Redis:    rc,
		Registry: checker.NewRegistry(),
		BotID:    sc.BotID,
		Metrics:  &telemetry.Metrics{},
	}

	if err := m.Reconcile(ctx); err != nil {
		t.Fatalf("initial reconcile failed: %v", err)
	}
	if !m.Ready() {
		t.Fatal("expected manager to be ready after reconciliation")
	}
	if snap, ok := m.Registry.Pin(sc.BotID, sc.ChatID); !ok || snap.Revision() != 1 {
		t.Fatalf("expected active revision 1, got ok=%t snap=%v", ok, snap)
	}
	if repo.published[sc] != 1 {
		t.Fatalf("expected published revision 1, got %d", repo.published[sc])
	}

	// Advance authoritative revision to 2 and verify Reconcile picks it up.
	repo.heads = []model.PolicyHead{{Scope: sc, Revision: 2}}
	repo.policies[sc] = sealedPolicy(sc, 2)
	if err := m.Reconcile(ctx); err != nil {
		t.Fatalf("second reconcile failed: %v", err)
	}
	if snap, ok := m.Registry.Pin(sc.BotID, sc.ChatID); !ok || snap.Revision() != 2 {
		t.Fatalf("expected active revision 2, got ok=%t snap=%v", ok, snap)
	}

	// Activate revision 3 directly in registry and ensure behind-head reconciliation errors and marks unready.
	snap3, err := checker.Compile(sealedPolicy(sc, 3))
	if err != nil {
		t.Fatal(err)
	}
	m.Registry.Activate(snap3)
	if err := m.Reconcile(ctx); err == nil {
		t.Fatal("expected stale authoritative head to return an error")
	}
	if m.Ready() {
		t.Fatal("expected manager to become unready when authoritative revision is behind local snapshot")
	}
}
