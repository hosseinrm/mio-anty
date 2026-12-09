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
type Manager struct {
	Store       Repository
	Redis       *redisstate.Client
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
	p, e := m.Store.LoadPolicy(ctx, s)
	if e != nil {
		return e
	}
	// Compilation before publication prevents invalid DB configuration activating.
	if _, e = checker.Compile(p); e != nil {
		return e
	}
	if e = m.Redis.Publish(ctx, p); e != nil {
		return e
	}
	loaded, e := m.Redis.Load(ctx, s)
	if e != nil {
		return e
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
	var maxRevision, maxLag int64
	for _, h := range heads {
		if h.Revision > maxRevision {
			maxRevision = h.Revision
		}
		if snap, ok := m.Registry.Pin(h.BotID, h.ChatID); ok {
			if snap.Revision() > h.Revision {
				e = errors.New("authoritative revision is behind local snapshot")
				setResult(e)
				return e
			}
			lag := h.Revision - snap.Revision()
			if lag > maxLag {
				maxLag = lag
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
	}
	m.Metrics.Set("checker_active_groups", int64(m.Registry.Len()))
	m.Metrics.Set("checker_snapshot_revision", maxRevision)
	m.Metrics.Set("checker_snapshot_revision_lag", maxLag)
	setResult(nil)
	return nil
}
func (m *Manager) Ready() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastErr == nil && !m.lastSuccess.IsZero()
}
func (m *Manager) Run(ctx context.Context, interval time.Duration) {
	// Subscribe before reconciliation. Every reconnect also reconciles. Pub/Sub is
	// advisory; periodic full authoritative comparison repairs losses and Redis loss.
	sub := m.Redis.R.Subscribe(ctx, redisstate.Channel)
	defer sub.Close()
	ch := sub.Channel()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ch:
			if !ok {
				ch = nil
			}
		case <-tick.C:
		}
		if ctx.Err() != nil {
			return
		}
		cycle, cancel := context.WithTimeout(ctx, 20*time.Second)
		e := m.Reconcile(cycle)
		cancel()
		if e != nil && !errors.Is(e, context.Canceled) {
			telemetry.Event(ctx, m.Logger, slog.LevelWarn, "policy.reconcile.failed", "dependency_unavailable")
		}
	}
}
