// Package policy reconciles authoritative revisions through Redis before activation.
package policy

import (
	"context"
	"errors"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/telemetry"
	"log/slog"
	"sync"
	"time"
)

type Repository interface {
	ListPolicyHeads(context.Context, int64) ([]model.PolicyHead, error)
	LoadPolicy(context.Context, model.Scope) (model.Policy, error)
	MarkPolicyPublished(context.Context, model.Scope, int64) error
}

type Cache interface {
	Publish(context.Context, model.Policy) error
	Load(context.Context, model.Scope) (model.Policy, error)
	CurrentPolicies(context.Context, []model.PolicyHead) (map[model.Scope]bool, error)
	ServerEpoch(context.Context) (string, error)
	Subscribe(context.Context) (<-chan string, func() error, error)
}

type Manager struct {
	Store       Repository
	Redis       Cache
	Registry    *checker.Registry
	BotID       int64
	Logger      *slog.Logger
	Metrics     *telemetry.Metrics
	mu          sync.RWMutex
	reconcileMu sync.Mutex
	lastErr     error
	lastSuccess time.Time
	redisEpoch  string
}

func (m *Manager) Refresh(ctx context.Context, s model.Scope) error {
	if m == nil || m.Store == nil || m.Registry == nil {
		return errors.New("policy manager not initialized")
	}
	if !s.Valid() || s.ChatID >= 0 || (m.BotID > 0 && s.BotID != m.BotID) {
		return errors.New("invalid policy refresh scope")
	}
	p, e := m.Store.LoadPolicy(ctx, s)
	if e != nil {
		return e
	}
	// Compilation before publication prevents invalid DB configuration activating.
	if _, e = checker.Compile(p); e != nil {
		return e
	}
	if m.Redis == nil {
		return errors.New("policy cache not initialized")
	}
	if e = m.Redis.Publish(ctx, p); e != nil {
		if !errors.Is(e, redisstate.ErrConflict) {
			return e
		}
		// Another publisher already advanced Redis past p.Revision; converge to
		// the strictly newer published revision if it validates cleanly.
		loaded, loadErr := m.Redis.Load(ctx, s)
		if loadErr != nil || loaded.Revision <= p.Revision {
			return e
		}
		return m.activateLoaded(ctx, s, loaded)
	}
	loaded, e := m.Redis.Load(ctx, s)
	if e != nil {
		return e
	}
	if loaded.Revision < p.Revision {
		return redisstate.ErrConflict
	}
	return m.activateLoaded(ctx, s, loaded)
}

func (m *Manager) activateLoaded(ctx context.Context, s model.Scope, loaded model.Policy) error {
	if loaded.Scope != s {
		return redisstate.ErrConflict
	}
	compiled, e := checker.Compile(loaded)
	if e != nil {
		return e
	}
	if m.Registry.Activate(compiled) {
		m.Metrics.Inc("checker_snapshot_activation_total")
		telemetry.Event(ctx, m.Logger, slog.LevelInfo, "policy.activated", "", slog.Int64("bot_id", s.BotID), slog.Int64("chat_id", s.ChatID), slog.Int64("revision", loaded.Revision))
	}
	return m.Store.MarkPolicyPublished(ctx, s, loaded.Revision)
}

func (m *Manager) Reconcile(ctx context.Context) error {
	if m == nil || m.Store == nil || m.Registry == nil || m.BotID <= 0 {
		return errors.New("policy manager not initialized")
	}
	m.reconcileMu.Lock()
	defer m.reconcileMu.Unlock()
	setResult := func(e error) {
		m.mu.Lock()
		m.lastErr = e
		if e == nil {
			m.lastSuccess = time.Now()
		}
		m.mu.Unlock()
	}
	heads, e := m.Store.ListPolicyHeads(ctx, m.BotID)
	if e != nil {
		setResult(e)
		return e
	}
	if m.Redis == nil {
		e = errors.New("policy cache not initialized")
		setResult(e)
		return e
	}
	epoch, e := m.Redis.ServerEpoch(ctx)
	if e != nil {
		setResult(e)
		return e
	}
	if m.redisEpoch != "" && m.redisEpoch != epoch {
		m.Metrics.Inc("redis_runtime_epoch_changes_total")
		telemetry.Event(ctx, m.Logger, slog.LevelWarn, "redis.runtime.epoch.changed", "counter_continuity_unknown")
	}
	m.redisEpoch = epoch
	current, e := m.Redis.CurrentPolicies(ctx, heads)
	if e != nil {
		setResult(e)
		return e
	}
	active := make(map[model.Scope]struct{}, len(heads))
	var maxRevision, maxLag int64
	for _, h := range heads {
		active[h.Scope] = struct{}{}
		if h.Revision > maxRevision {
			maxRevision = h.Revision
		}
		if snap, ok := m.Registry.Pin(h.BotID, h.ChatID); ok {
			if snap.Revision() > h.Revision {
				e = errors.New("authoritative revision is behind local snapshot")
				setResult(e)
				return e
			}
			if snap.Revision() == h.Revision && current[h.Scope] {
				continue
			}
		}
		if e = m.Refresh(ctx, h.Scope); e != nil {
			setResult(e)
			m.Metrics.Inc("checker_snapshot_load_failures_total")
			return e
		}
		if snap, ok := m.Registry.Pin(h.BotID, h.ChatID); ok && h.Revision > snap.Revision() {
			if lag := h.Revision - snap.Revision(); lag > maxLag {
				maxLag = lag
			}
		}
	}
	// Only evict groups no longer active in PostgreSQL after full reconciliation
	// succeeds so transient DB or Redis outages never drop valid snapshots.
	for _, sc := range m.Registry.Scopes() {
		if sc.BotID != m.BotID {
			continue
		}
		if _, ok := active[sc]; !ok {
			if m.Registry.Evict(sc) {
				m.Metrics.Inc("checker_snapshot_eviction_total")
				telemetry.Event(ctx, m.Logger, slog.LevelInfo, "policy.evicted", "", slog.Int64("bot_id", sc.BotID), slog.Int64("chat_id", sc.ChatID))
			}
		}
	}
	m.Metrics.Set("checker_active_groups", int64(m.Registry.Len()))
	m.Metrics.Set("checker_snapshot_revision", maxRevision)
	m.Metrics.Set("checker_snapshot_revision_lag", maxLag)
	setResult(nil)
	return nil
}

func (m *Manager) Ready() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastErr == nil && !m.lastSuccess.IsZero()
}

func (m *Manager) Run(ctx context.Context, interval time.Duration) {
	if m == nil || m.Store == nil || m.Redis == nil || m.Registry == nil {
		return
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}
	var ch <-chan string
	var closeSub func() error
	subscribe := func() {
		if closeSub != nil {
			_ = closeSub()
			closeSub = nil
		}
		c, closer, err := m.Redis.Subscribe(ctx)
		if err != nil {
			ch = nil
			return
		}
		ch = c
		closeSub = closer
	}
	defer func() {
		if closeSub != nil {
			_ = closeSub()
		}
	}()
	// Subscribe before reconciliation. Every reconnect also reconciles. Pub/Sub is
	// advisory; periodic full authoritative comparison repairs losses and Redis loss.
	subscribe()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	reconcileCycle := func() {
		cycle, cancel := context.WithTimeout(ctx, 20*time.Second)
		e := m.Reconcile(cycle)
		cancel()
		if e != nil && !errors.Is(e, context.Canceled) {
			telemetry.Event(ctx, m.Logger, slog.LevelWarn, "policy.reconcile.failed", "dependency_unavailable")
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case payload, ok := <-ch:
			if !ok {
				ch = nil
				if closeSub != nil {
					_ = closeSub()
					closeSub = nil
				}
				if ctx.Err() != nil {
					return
				}
				reconcileCycle()
				continue
			}
			if ctx.Err() != nil {
				return
			}
			if payload != "" {
				if head, err := redisstate.ParseNotification(payload); err == nil {
					if head.BotID != m.BotID {
						continue
					}
					if snap, pinned := m.Registry.Pin(head.BotID, head.ChatID); pinned && snap.Revision() >= head.Revision {
						continue
					}
					cycle, cancel := context.WithTimeout(ctx, 20*time.Second)
					e := m.Refresh(cycle, head.Scope)
					cancel()
					if e == nil {
						m.Metrics.Set("checker_active_groups", int64(m.Registry.Len()))
						continue
					}
					if errors.Is(e, context.Canceled) {
						return
					}
					telemetry.Event(ctx, m.Logger, slog.LevelWarn, "policy.refresh.failed", "dependency_unavailable", slog.Int64("bot_id", head.BotID), slog.Int64("chat_id", head.ChatID))
				}
			}
			reconcileCycle()
		case <-tick.C:
			if ctx.Err() != nil {
				return
			}
			if ch == nil {
				subscribe()
			}
			reconcileCycle()
		}
	}
}
