package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"groupmanager/internal/checker"
	"groupmanager/internal/engagement"
	"groupmanager/internal/model"
	"groupmanager/internal/policy"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
)

const (
	defaultWorkerCount    = 1
	maxWorkerCount        = 64
	defaultActionWorkers  = 1
	maxActionWorkers      = 32
	defaultJobWorkers     = 1
	maxJobWorkers         = 16
	defaultInboxLease     = 30 * time.Second
	defaultActionLease    = 30 * time.Second
	defaultJobLease       = 30 * time.Second
	defaultProcessTimeout = 25 * time.Second
	defaultActionTimeout  = 15 * time.Second
	defaultJobTimeout     = 20 * time.Second
	defaultInboxIdlePoll  = 100 * time.Millisecond
	defaultJobIdlePoll    = 200 * time.Millisecond
	defaultInboxErrorPoll = time.Second
	defaultMaxAttempts    = 10
	maxBackoffDelay       = 256 * time.Second
	minBackoffDelay       = 500 * time.Millisecond
)

// ErrPermanentInbox marks an inbox update that cannot succeed on retry
// (for example malformed stored payload or bot/update identity mismatch)
// and must transition immediately to PERMANENT_FAILURE to avoid blocking
// subsequent ordered updates for the same group.
var ErrPermanentInbox = errors.New("permanent inbox processing failure")

// InboxStore is the minimal durable inbox contract used by inbox workers.
// *store.Store satisfies this interface directly.
type InboxStore interface {
	ClaimInbox(ctx context.Context, worker string, lease time.Duration) (*store.Inbox, error)
	ProcessInbox(ctx context.Context, item store.Inbox, fn func(*store.Tx) error) error
	RetryInbox(ctx context.Context, item store.Inbox, code string, next time.Time, terminal bool) error
	FinishInbox(ctx context.Context, item store.Inbox, status, code string) error
}

// ActionStore is the minimal durable outbound action contract used by the
// Telegram action executor. *store.Store satisfies this interface directly.
type ActionStore interface {
	ClaimActions(ctx context.Context, worker string, lease time.Duration, limit int) ([]store.Action, error)
	StartAttempt(ctx context.Context, a store.Action) (int, error)
	FinishAction(ctx context.Context, a store.Action, attempt int, result store.ActionOutcome) error
}

// JobStore is the minimal durable scheduled job contract used by the scheduler
// worker. *store.Store satisfies this interface directly.
type JobStore interface {
	ClaimJobs(ctx context.Context, worker string, lease time.Duration, limit int) ([]store.Job, error)
	ProcessJob(ctx context.Context, j store.Job, fn func(*store.Tx) error) error
	RetryJob(ctx context.Context, j store.Job, code string, next time.Time, terminal bool) error
}

type CommandFunc func(context.Context, telegram.Update) (bool, []store.Action, []store.Job, error)

type Runtime struct {
	Store             *store.Store
	Inbox             InboxStore
	Actions           ActionStore
	Jobs              JobStore
	Snapshots         *checker.Registry
	Checker           *checker.Engine
	Policies          *policy.Manager
	PolicyRefresher   func(context.Context, model.Scope) error
	Telegram          *telegram.Client
	Engagement        *engagement.Service
	Commands          CommandFunc
	Processor         func(context.Context, store.Inbox) error
	JobExecutor       func(context.Context, *store.Tx, store.Job) error
	Logger            *slog.Logger
	Metrics           *telemetry.Metrics
	BotID             int64
	Workers           int
	ActionWorkers     int
	JobWorkers        int
	LeaseDuration     time.Duration
	ActionLease       time.Duration
	JobLease          time.Duration
	ProcessTimeout    time.Duration
	ActionTimeout     time.Duration
	JobTimeout        time.Duration
	IdlePoll          time.Duration
	ActionIdlePoll    time.Duration
	JobIdlePoll       time.Duration
	ErrorPoll         time.Duration
	ActionErrorPoll   time.Duration
	JobErrorPoll      time.Duration
	MaxAttempts       int
	ActionMaxAttempts int
	JobMaxAttempts    int
	Now               func() time.Time
	RandFloat         func() float64

	inFlight       atomic.Int64
	actionInFlight atomic.Int64
	jobInFlight    atomic.Int64
}

func (r *Runtime) inbox() InboxStore {
	if r == nil {
		return nil
	}
	if r.Inbox != nil {
		return r.Inbox
	}
	if r.Store != nil {
		return r.Store
	}
	return nil
}

func (r *Runtime) actions() ActionStore {
	if r == nil {
		return nil
	}
	if r.Actions != nil {
		return r.Actions
	}
	if r.Store != nil {
		return r.Store
	}
	return nil
}

func (r *Runtime) jobs() JobStore {
	if r == nil {
		return nil
	}
	if r.Jobs != nil {
		return r.Jobs
	}
	if r.Store != nil {
		return r.Store
	}
	return nil
}

func (r *Runtime) nowUTC() time.Time {
	if r != nil && r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *Runtime) effectiveWorkers() int {
	if r == nil || r.Workers <= 0 {
		return defaultWorkerCount
	}
	if r.Workers > maxWorkerCount {
		return maxWorkerCount
	}
	return r.Workers
}

func (r *Runtime) leaseDuration() time.Duration {
	if r == nil || r.LeaseDuration < time.Millisecond {
		return defaultInboxLease
	}
	return r.LeaseDuration
}

func (r *Runtime) processTimeout() time.Duration {
	if r == nil || r.ProcessTimeout <= 0 {
		return defaultProcessTimeout
	}
	return r.ProcessTimeout
}

func (r *Runtime) idlePoll() time.Duration {
	if r == nil || r.IdlePoll <= 0 {
		return defaultInboxIdlePoll
	}
	return r.IdlePoll
}

func (r *Runtime) errorPoll() time.Duration {
	if r == nil || r.ErrorPoll <= 0 {
		return defaultInboxErrorPoll
	}
	return r.ErrorPoll
}

func (r *Runtime) maxAttempts() int {
	if r == nil || r.MaxAttempts <= 0 {
		return defaultMaxAttempts
	}
	return r.MaxAttempts
}

func (r *Runtime) randFloat() float64 {
	if r != nil && r.RandFloat != nil {
		return r.RandFloat()
	}
	return rand.Float64()
}

// InFlight reports the number of inbox items currently being processed.
func (r *Runtime) InFlight() int64 {
	if r == nil {
		return 0
	}
	return r.inFlight.Load()
}

// ActionInFlight reports the number of outbound Telegram actions currently executing.
func (r *Runtime) ActionInFlight() int64 {
	if r == nil {
		return 0
	}
	return r.actionInFlight.Load()
}

// JobInFlight reports the number of scheduled jobs currently executing.
func (r *Runtime) JobInFlight() int64 {
	if r == nil {
		return 0
	}
	return r.jobInFlight.Load()
}

func (r *Runtime) effectiveActionWorkers() int {
	if r == nil || r.ActionWorkers <= 0 {
		return defaultActionWorkers
	}
	if r.ActionWorkers > maxActionWorkers {
		return maxActionWorkers
	}
	return r.ActionWorkers
}

func (r *Runtime) actionLease() time.Duration {
	if r == nil || r.ActionLease < time.Millisecond {
		return defaultActionLease
	}
	return r.ActionLease
}

func (r *Runtime) actionTimeout() time.Duration {
	if r == nil || r.ActionTimeout <= 0 {
		return defaultActionTimeout
	}
	return r.ActionTimeout
}

func (r *Runtime) actionIdlePoll() time.Duration {
	if r == nil || r.ActionIdlePoll <= 0 {
		return defaultInboxIdlePoll
	}
	return r.ActionIdlePoll
}

func (r *Runtime) actionErrorPoll() time.Duration {
	if r == nil || r.ActionErrorPoll <= 0 {
		return defaultInboxErrorPoll
	}
	return r.ActionErrorPoll
}

func (r *Runtime) actionMaxAttempts() int {
	if r == nil || r.ActionMaxAttempts <= 0 {
		return defaultMaxAttempts
	}
	return r.ActionMaxAttempts
}

func (r *Runtime) effectiveJobWorkers() int {
	if r == nil || r.JobWorkers <= 0 {
		return defaultJobWorkers
	}
	if r.JobWorkers > maxJobWorkers {
		return maxJobWorkers
	}
	return r.JobWorkers
}

func (r *Runtime) jobLease() time.Duration {
	if r == nil || r.JobLease < time.Millisecond {
		return defaultJobLease
	}
	return r.JobLease
}

func (r *Runtime) jobTimeout() time.Duration {
	if r == nil || r.JobTimeout <= 0 {
		return defaultJobTimeout
	}
	return r.JobTimeout
}

func (r *Runtime) jobIdlePoll() time.Duration {
	if r == nil || r.JobIdlePoll <= 0 {
		return defaultJobIdlePoll
	}
	return r.JobIdlePoll
}

func (r *Runtime) jobErrorPoll() time.Duration {
	if r == nil || r.JobErrorPoll <= 0 {
		return defaultInboxErrorPoll
	}
	return r.JobErrorPoll
}

func (r *Runtime) jobMaxAttempts() int {
	if r == nil || r.JobMaxAttempts <= 0 {
		return defaultMaxAttempts
	}
	return r.JobMaxAttempts
}

func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 8 {
		attempt = 8
	}
	return time.Duration(1<<uint(attempt-1)) * time.Second
}

// backoffWithJitter computes bounded exponential backoff with ±25% jitter
// to prevent synchronized retry storms after transient dependency outages.
func backoffWithJitter(attempt int, sample float64) time.Duration {
	base := backoff(attempt)
	if sample < 0 {
		sample = 0
	}
	if sample > 1 {
		sample = 1
	}
	// Map [0, 1] -> [0.75, 1.25]
	factor := 0.75 + 0.5*sample
	d := time.Duration(float64(base) * factor)
	if d < minBackoffDelay {
		return minBackoffDelay
	}
	if d > maxBackoffDelay {
		return maxBackoffDelay
	}
	return d
}

type inboxErrorDisposition struct {
	code      string
	terminal  bool
	skipRetry bool
}

func classifyInboxError(err error, attempts, maxAttempts int) inboxErrorDisposition {
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}
	if errors.Is(err, store.ErrLeaseLost) {
		return inboxErrorDisposition{code: "lease_lost", skipRetry: true}
	}
	if errors.Is(err, ErrPermanentInbox) {
		return inboxErrorDisposition{code: "permanent_invalid_update", terminal: true}
	}
	code := "processing_failed"
	switch {
	case errors.Is(err, checker.ErrPolicyUnavailable):
		code = "policy_unavailable"
	case errors.Is(err, checker.ErrDependencyUnavailable):
		code = "dependency_unavailable"
	case errors.Is(err, context.DeadlineExceeded):
		code = "processing_timeout"
	}
	if attempts >= maxAttempts {
		return inboxErrorDisposition{code: "retry_exhausted", terminal: true}
	}
	return inboxErrorDisposition{code: code, terminal: false}
}

func (r *Runtime) Run(ctx context.Context) {
	if r == nil {
		return
	}
	var wg sync.WaitGroup
	if r.inbox() != nil {
		workers := r.effectiveWorkers()
		r.Metrics.Set("worker_configured_concurrency", int64(workers))
		for i := 0; i < workers; i++ {
			wg.Go(func() { r.inboxLoop(ctx) })
		}
	}
	if r.actions() != nil {
		actionWorkers := r.effectiveActionWorkers()
		for i := 0; i < actionWorkers; i++ {
			wg.Go(func() { r.actionLoop(ctx) })
		}
	}
	if r.jobs() != nil {
		jobWorkers := r.effectiveJobWorkers()
		for i := 0; i < jobWorkers; i++ {
			wg.Go(func() { r.jobLoop(ctx) })
		}
	}
	wg.Wait()
}

func (r *Runtime) executeItem(ctx context.Context, item store.Inbox) (err error) {
	defer func() {
		if recover() != nil {
			r.Metrics.Inc("worker_panics_total")
			err = errors.New("worker panic recovered")
		}
	}()
	if r.Processor != nil {
		return r.Processor(ctx, item)
	}
	return r.Process(ctx, item)
}

func (r *Runtime) inboxLoop(ctx context.Context) {
	inbox := r.inbox()
	if inbox == nil {
		return
	}
	worker := "inbox-" + telemetry.RequestID()
	lease := r.leaseDuration()
	timeout := r.processTimeout()
	idle := r.idlePoll()
	errWait := r.errorPoll()
	maxAttempts := r.maxAttempts()
	var lastLog time.Time

	for ctx.Err() == nil {
		item, e := inbox.ClaimInbox(ctx, worker, lease)
		if e != nil {
			if ctx.Err() != nil {
				return
			}
			if time.Since(lastLog) > 30*time.Second {
				telemetry.Event(ctx, r.Logger, slog.LevelError, "inbox.claim.failed", "database_unavailable")
				lastLog = time.Now()
			}
			r.Metrics.Inc("worker_claim_failures_total")
			if !pause(ctx, errWait) {
				return
			}
			continue
		}
		if item == nil {
			if !pause(ctx, idle) {
				return
			}
			continue
		}
		// Detach cancellation once an update is claimed so graceful shutdown stops
		// new claims while allowing in-flight work to finish within its bounded timeout.
		cur := r.inFlight.Add(1)
		r.Metrics.Set("worker_inflight", cur)
		workBase := telemetry.Correlate(context.WithoutCancel(ctx), fmt.Sprintf("update-%d-%d", item.BotID, item.UpdateID))
		workctx, cancel := context.WithTimeout(workBase, timeout)
		e = r.executeItem(workctx, *item)
		cancel()
		cur = r.inFlight.Add(-1)
		r.Metrics.Set("worker_inflight", cur)

		if e != nil {
			r.Metrics.Inc("telegram_update_failures_total")
			disp := classifyInboxError(e, item.Attempts, maxAttempts)
			if disp.skipRetry {
				r.Metrics.Inc("worker_lease_lost_total")
				if time.Since(lastLog) > 30*time.Second {
					telemetry.Event(workBase, r.Logger, slog.LevelWarn, "inbox.processing.failed", disp.code, slog.Int64("update_id", item.UpdateID), slog.Int("attempt", item.Attempts))
					lastLog = time.Now()
				}
				continue
			}
			nextAt := time.Now().UTC()
			if !disp.terminal {
				nextAt = nextAt.Add(backoffWithJitter(item.Attempts, r.randFloat()))
			} else {
				r.Metrics.Inc("telegram_update_permanent_failures_total")
			}
			cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
			retryErr := inbox.RetryInbox(cleanup, *item, disp.code, nextAt, disp.terminal)
			done()
			if errors.Is(retryErr, store.ErrLeaseLost) {
				r.Metrics.Inc("worker_lease_lost_total")
				disp.code = "lease_lost"
			}
			if disp.terminal || time.Since(lastLog) > 30*time.Second {
				telemetry.Event(workBase, r.Logger, slog.LevelWarn, "inbox.processing.failed", disp.code, slog.Int64("update_id", item.UpdateID), slog.Int("attempt", item.Attempts), slog.Bool("terminal", disp.terminal))
				lastLog = time.Now()
			}
		} else {
			r.Metrics.Inc("telegram_updates_processed_total")
		}
	}
}
func (r *Runtime) Process(ctx context.Context, item store.Inbox) error {
	if r == nil || r.Store == nil {
		return errors.New("runtime store unconfigured")
	}
	var u telegram.Update
	if e := json.Unmarshal(item.Payload, &u); e != nil {
		return fmt.Errorf("%w: %v", ErrPermanentInbox, e)
	}
	if u.ID != item.UpdateID || item.BotID != r.BotID || r.BotID <= 0 {
		return fmt.Errorf("%w: inbox identity mismatch", ErrPermanentInbox)
	}
	var actions []store.Action
	var jobs []store.Job
	var handled bool
	var e error
	m, isMessage := telegram.Normalize(r.BotID, u)
	var snap *checker.Snapshot
	var decision model.Decision
	if isMessage && m.ChatID < 0 {
		snap, _ = r.Snapshots.Pin(m.BotID, m.ChatID)
		if snap == nil {
			if p, err := r.Store.LoadPolicy(ctx, m.Scope); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			} else if err == nil && p.Lifecycle == "ACTIVE" {
				return checker.ErrPolicyUnavailable
			}
		}
		if snap != nil && m.UserID > 0 {
			decision, e = r.evaluate(ctx, &m, snap)
			if e != nil {
				return e
			}
		}
	}
	// Content and shared quotas apply before recognized group commands can cause
	// effects. Private workflows remain the management route when group text is locked.
	if r.Commands != nil && (snap == nil || m.UserID <= 0 || decision.Action == "ALLOW") {
		handled, actions, jobs, e = r.Commands(ctx, u)
		if e != nil {
			return e
		}
	}
	if handled {
		return r.Store.ProcessInbox(ctx, item, func(tx *store.Tx) error {
			if snap != nil && m.UserID > 0 {
				if m.User != nil {
					if e := tx.UpsertUser(ctx, *m.User); e != nil {
						return e
					}
				}
				if e := tx.Aggregate(ctx, m, decision); e != nil {
					return e
				}
			}
			for _, a := range actions {
				if e := tx.EnqueueAction(ctx, a); e != nil {
					return e
				}
			}
			for _, j := range jobs {
				if e := tx.PutJob(ctx, j); e != nil {
					return e
				}
			}
			return nil
		})
	}
	if member := u.Member; member != nil {
		sc := model.Scope{BotID: r.BotID, ChatID: member.Chat.ID}
		if sc.ChatID >= 0 {
			return r.Store.FinishInbox(ctx, item, "PROCESSED", "")
		}
		if _, ok := r.Snapshots.Pin(sc.BotID, sc.ChatID); !ok {
			if p, err := r.Store.LoadPolicy(ctx, sc); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			} else if err == nil && p.Lifecycle == "ACTIVE" {
				return checker.ErrPolicyUnavailable
			}
			return r.Store.FinishInbox(ctx, item, "PROCESSED", "")
		}
		return r.Store.ProcessInbox(ctx, item, func(tx *store.Tx) error {
			if e := tx.UpsertUser(ctx, member.From); e != nil {
				return e
			}
			if e := tx.ObserveMember(ctx, sc, member.New.User, membership(member.New.Status), strings.ToUpper(member.New.Status), u.ID); e != nil {
				return e
			}
			event := memberEvent(member.Old.Status, member.New.Status)
			if event != "" {
				return tx.MembershipEvent(ctx, sc, member.New.User, event, member.From.ID, u.ID)
			}
			return nil
		})
	}
	if member := u.MyMember; member != nil {
		sc := model.Scope{BotID: r.BotID, ChatID: member.Chat.ID}
		if sc.ChatID >= 0 {
			return r.Store.FinishInbox(ctx, item, "PROCESSED", "")
		}
		if _, ok := r.Snapshots.Pin(sc.BotID, sc.ChatID); !ok {
			if p, err := r.Store.LoadPolicy(ctx, sc); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			} else if err == nil && p.Lifecycle == "ACTIVE" {
				return checker.ErrPolicyUnavailable
			}
			return r.Store.FinishInbox(ctx, item, "PROCESSED", "")
		}
		if e = r.Store.UpsertUser(ctx, member.From); e != nil {
			return e
		}
		_, e = r.Store.ChangePolicy(ctx, sc, member.From.ID, fmt.Sprintf("bot-membership:%d", u.ID), func(p *model.Policy) error { p.Capabilities = telegram.Capabilities(member.New); return nil })
		if e != nil {
			return e
		}
		if r.Policies != nil {
			refreshCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = r.Policies.Refresh(refreshCtx, sc)
			cancel()
		}
		return r.Store.FinishInbox(ctx, item, "PROCESSED", "")
	}
	if !isMessage || m.ChatID >= 0 || snap == nil {
		return r.Store.FinishInbox(ctx, item, "PROCESSED", "")
	}
	if m.UserID <= 0 {
		return r.Store.ProcessInbox(ctx, item, func(tx *store.Tx) error {
			return tx.Audit(ctx, m.Scope, 0, "UNSUPPORTED_SENDER", "IGNORED", map[string]any{"update_id": m.UpdateID})
		})
	}
	actions = DecisionActions(decision)
	if r.Engagement != nil && decision.Action == "ALLOW" {
		extra, e := r.Engagement.Build(ctx, u, m, snap)
		if e != nil {
			return e
		}
		actions = append(actions, extra...)
	}
	now := r.nowUTC()
	if lock, on := snap.Lock("TMEDIA", now); on && m.MessageID > 0 && (m.Photo || m.Video || m.Audio || m.Voice || m.Document || m.Animation || m.Sticker || m.VideoNote) {
		var parameters struct {
			Minutes            int `json:"minutes"`
			DeleteAfterSeconds int `json:"delete_after_seconds"`
		}
		_ = json.Unmarshal(lock.Parameters, &parameters)
		delay := parameters.DeleteAfterSeconds
		if delay <= 0 {
			delay = parameters.Minutes * 60
		}
		if delay > 0 {
			b, _ := json.Marshal(map[string]int64{"chat_id": m.ChatID, "message_id": m.MessageID})
			jobs = append(jobs, store.Job{Scope: m.Scope, Type: "DELETE_MESSAGE", Payload: b, RunAt: now.Add(time.Duration(delay) * time.Second), IdempotencyKey: fmt.Sprintf("temporary-media:%d:%d:%d", m.BotID, m.ChatID, m.MessageID)})
		}
	}
	if _, on := snap.Lock("BOT", time.Now()); on {
		for _, user := range m.NewMembers {
			if user.IsBot && user.ID != r.BotID {
				b, _ := json.Marshal(map[string]int64{"chat_id": m.ChatID, "user_id": user.ID})
				actions = append(actions, store.Action{Scope: m.Scope, UserID: user.ID, Method: "banChatMember", Payload: b, SafeRetry: true, IdempotencyKey: fmt.Sprintf("remove-bot:%d:%d:%d", m.BotID, m.UpdateID, user.ID)})
			}
		}
	}
	if _, on := snap.Lock("PIN", time.Now()); on && m.IsAutomaticForward {
		b, _ := json.Marshal(map[string]int64{"chat_id": m.ChatID, "message_id": m.MessageID})
		actions = append(actions, store.Action{Scope: m.Scope, Method: "unpinChatMessage", Payload: b, SafeRetry: true, IdempotencyKey: fmt.Sprintf("unpin:%d:%d", m.BotID, m.UpdateID)})
	}
	return r.Store.ProcessInbox(ctx, item, func(tx *store.Tx) error {
		user := model.User{ID: m.UserID}
		if m.User != nil {
			user = *m.User
			if e := tx.UpsertUser(ctx, user); e != nil {
				return e
			}
		}
		if e := tx.ObserveMember(ctx, m.Scope, user, "MEMBER", "UNKNOWN", m.UpdateID); e != nil {
			return e
		}
		for _, user := range m.NewMembers {
			if e := tx.MembershipEvent(ctx, m.Scope, user, "JOINED", m.UserID, m.UpdateID); e != nil {
				return e
			}
		}
		if wire := u.EffectiveMessage(); wire != nil && wire.LeftMember != nil {
			if e := tx.MembershipEvent(ctx, m.Scope, *wire.LeftMember, "LEFT", m.UserID, m.UpdateID); e != nil {
				return e
			}
		}
		if _, e := tx.RecordDecision(ctx, decision); e != nil {
			return e
		}
		if e := tx.Aggregate(ctx, m, decision); e != nil {
			return e
		}
		for _, a := range actions {
			if e := tx.EnqueueAction(ctx, a); e != nil {
				return e
			}
		}
		for _, j := range jobs {
			if e := tx.PutJob(ctx, j); e != nil {
				return e
			}
		}
		return nil
	})
}
func membership(status string) string {
	switch status {
	case "creator":
		return "CREATOR"
	case "administrator":
		return "ADMINISTRATOR"
	case "left":
		return "LEFT"
	case "kicked":
		return "BANNED"
	case "restricted":
		return "RESTRICTED"
	default:
		return "MEMBER"
	}
}
func DecisionActions(d model.Decision) []store.Action {
	var out []store.Action
	add := func(method string, payload map[string]any, user int64, suffix string, safe bool) {
		b, _ := json.Marshal(payload)
		out = append(out, store.Action{Scope: d.Scope, UserID: user, Method: method, Payload: b, SafeRetry: safe, IdempotencyKey: fmt.Sprintf("decision:%d:%d:%s", d.BotID, d.UpdateID, suffix)})
	}
	if d.Delete {
		add("deleteMessage", map[string]any{"chat_id": d.ChatID, "message_id": d.MessageID}, 0, "delete", true)
	}
	switch d.Action {
	case "WARN":
		add("sendMessage", map[string]any{"chat_id": d.ChatID, "text": fmt.Sprintf("A group policy warning has been recorded for user %d.", d.UserID)}, 0, "warn", false)
	case "BAN", "MUTE", "RESTRICT":
		p := map[string]any{"chat_id": d.ChatID, "user_id": d.UserID}
		method := "banChatMember"
		if d.Action != "BAN" {
			method = "restrictChatMember"
			p["permissions"] = map[string]bool{"can_send_messages": false}
			p["use_independent_chat_permissions"] = true
		}
		if d.DurationSeconds >= 30 {
			p["until_date"] = time.Now().Add(time.Duration(d.DurationSeconds) * time.Second).Unix()
		}
		add(method, p, d.UserID, "punish", true)
	}
	return out
}
func requiredCapability(method string) string {
	switch method {
	case "deleteMessage", "deleteMessages":
		return "DELETE_MESSAGES"
	case "banChatMember", "unbanChatMember", "restrictChatMember", "setChatPermissions":
		return "RESTRICT_MEMBERS"
	case "pinChatMessage", "unpinChatMessage":
		return "PIN_MESSAGES"
	case "createChatInviteLink":
		return "INVITE_USERS"
	case "setChatPhoto":
		return "CHANGE_INFO"
	}
	return ""
}
func classifyActionOutcome(a store.Action, attempt, maxAttempts int, result telegram.Result, now time.Time, jitterSample float64) store.ActionOutcome {
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}
	outcome := store.ActionOutcome{
		Status:          result.Status,
		ErrorCode:       result.ErrorCode,
		TelegramCode:    result.TelegramCode,
		StickerFileID:   result.StickerFileID,
		StickerUniqueID: result.StickerUniqueID,
	}
	switch result.Status {
	case "SUCCEEDED":
		var message struct {
			ID         int64  `json:"message_id"`
			InviteLink string `json:"invite_link"`
		}
		_ = json.Unmarshal(result.Data, &message)
		outcome.MessageID = message.ID
		outcome.InviteLink = message.InviteLink
	case "RETRY":
		outcome.Status = "RETRYABLE_FAILURE"
		delay := result.RetryAfter
		if delay <= 0 {
			delay = backoffWithJitter(attempt, jitterSample)
		}
		outcome.RetryAt = now.Add(delay)
	case "PERMANENT":
		outcome.Status = "PERMANENT_FAILURE"
	case "UNKNOWN":
		if a.SafeRetry && attempt < maxAttempts {
			outcome.Status = "RETRYABLE_FAILURE"
			outcome.RetryAt = now.Add(backoffWithJitter(attempt, jitterSample))
		}
	default:
		outcome.Status = "UNKNOWN"
		if outcome.ErrorCode == "" {
			outcome.ErrorCode = "unexpected_adapter_status"
		}
	}
	if attempt >= maxAttempts && outcome.Status == "RETRYABLE_FAILURE" {
		outcome.Status = "PERMANENT_FAILURE"
		outcome.ErrorCode = "retry_exhausted"
		outcome.RetryAt = time.Time{}
	}
	return outcome
}

func (r *Runtime) executeAction(baseCtx context.Context, actions ActionStore, a store.Action) {
	cur := r.actionInFlight.Add(1)
	r.Metrics.Set("action_executor_inflight", cur)
	defer func() {
		cur := r.actionInFlight.Add(-1)
		r.Metrics.Set("action_executor_inflight", cur)
	}()

	attempt, e := actions.StartAttempt(baseCtx, a)
	if e != nil {
		if errors.Is(e, store.ErrLeaseLost) {
			r.Metrics.Inc("action_lease_lost_total")
		}
		return
	}

	var outcome store.ActionOutcome
	calledTelegram := false
	func() {
		defer func() {
			if recover() != nil {
				r.Metrics.Inc("action_panics_total")
				outcome = store.ActionOutcome{Status: "UNKNOWN", ErrorCode: "action_executor_panic"}
			}
		}()

		var payload map[string]json.RawMessage
		if err := json.Unmarshal(a.Payload, &payload); err != nil || payload == nil {
			outcome = store.ActionOutcome{Status: "PERMANENT_FAILURE", ErrorCode: "invalid_action_payload"}
			return
		}
		for key := range payload {
			if strings.HasPrefix(key, "_") {
				delete(payload, key)
			}
		}

		result := telegram.Result{}
		capability := requiredCapability(a.Method)
		if a.ChatID < 0 && capability != "" {
			snap, ok := r.Snapshots.Pin(a.BotID, a.ChatID)
			if !ok {
				result = telegram.Result{Status: "RETRY", ErrorCode: "policy_unavailable", RetryAfter: time.Second}
			} else if !snap.Capability(capability) {
				result = telegram.Result{Status: "PERMANENT", ErrorCode: "missing_telegram_capability"}
			}
		}
		if result.Status == "" {
			if r.Telegram == nil {
				result = telegram.Result{Status: "RETRY", ErrorCode: "telegram_unconfigured", RetryAfter: time.Second}
			} else {
				calledTelegram = true
				callctx, cancel := context.WithTimeout(baseCtx, r.actionTimeout())
				result = r.Telegram.Call(callctx, a.Method, payload)
				cancel()
			}
		}
		outcome = classifyActionOutcome(a, attempt, r.actionMaxAttempts(), result, time.Now().UTC(), r.randFloat())
	}()

	cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
	e = actions.FinishAction(cleanup, a, attempt, outcome)
	done()
	if calledTelegram {
		r.Metrics.Inc("telegram_api_requests_total")
	}
	if errors.Is(e, store.ErrLeaseLost) {
		r.Metrics.Inc("action_lease_lost_total")
	}
	if outcome.Status == "UNKNOWN" {
		r.Metrics.Inc("action_unknown_total")
	}
	if e != nil || outcome.Status != "SUCCEEDED" {
		r.Metrics.Inc("checker_action_failures_total")
		telemetry.Event(baseCtx, r.Logger, slog.LevelWarn, "action.execution.incomplete", outcome.ErrorCode, slog.String("job_id", a.ID), slog.Int("attempt", attempt), slog.String("status", outcome.Status))
	}
}

func (r *Runtime) actionLoop(ctx context.Context) {
	actions := r.actions()
	if actions == nil {
		return
	}
	worker := "actions-" + telemetry.RequestID()
	lease := r.actionLease()
	idle := r.actionIdlePoll()
	errWait := r.actionErrorPoll()
	var lastLog time.Time
	for ctx.Err() == nil {
		claimed, e := actions.ClaimActions(ctx, worker, lease, 1)
		if e != nil {
			if ctx.Err() != nil {
				return
			}
			r.Metrics.Inc("action_claim_failures_total")
			if time.Since(lastLog) > 30*time.Second {
				telemetry.Event(ctx, r.Logger, slog.LevelError, "action.claim.failed", "database_unavailable")
				lastLog = time.Now()
			}
			if !pause(ctx, errWait) {
				return
			}
			continue
		}
		if len(claimed) == 0 {
			if !pause(ctx, idle) {
				return
			}
			continue
		}
		baseCtx := context.WithoutCancel(ctx)
		for _, a := range claimed {
			r.executeAction(baseCtx, actions, a)
		}
	}
}

type jobErrorDisposition struct {
	code       string
	terminal   bool
	skipRetry  bool
	shortDelay bool
}

func classifyJobError(err error, attempts, maxAttempts int) jobErrorDisposition {
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}
	if errors.Is(err, store.ErrLeaseLost) {
		return jobErrorDisposition{code: "lease_lost", skipRetry: true}
	}
	if errors.Is(err, store.ErrPermanentJob) {
		return jobErrorDisposition{code: "permanent_invalid_job", terminal: true}
	}
	if errors.Is(err, store.ErrConflict) {
		return jobErrorDisposition{code: "job_identity_conflict", terminal: true}
	}
	if errors.Is(err, store.ErrNotFound) {
		return jobErrorDisposition{code: "job_scope_not_found", terminal: true}
	}
	if errors.Is(err, store.ErrNotDue) {
		if attempts >= maxAttempts {
			return jobErrorDisposition{code: "retry_exhausted", terminal: true}
		}
		return jobErrorDisposition{code: "job_not_yet_due", shortDelay: true}
	}
	code := "job_failed"
	if errors.Is(err, context.DeadlineExceeded) {
		code = "job_timeout"
	}
	if attempts >= maxAttempts {
		return jobErrorDisposition{code: "retry_exhausted", terminal: true}
	}
	return jobErrorDisposition{code: code}
}

func (r *Runtime) executeJob(baseCtx context.Context, jobs JobStore, j store.Job) {
	cur := r.jobInFlight.Add(1)
	r.Metrics.Set("scheduler_inflight", cur)
	defer func() {
		cur := r.jobInFlight.Add(-1)
		r.Metrics.Set("scheduler_inflight", cur)
	}()

	workBase := telemetry.Correlate(baseCtx, fmt.Sprintf("job-%s", j.ID))
	work, cancel := context.WithTimeout(workBase, r.jobTimeout())
	var e error
	func() {
		defer func() {
			if recover() != nil {
				r.Metrics.Inc("scheduler_panics_total")
				e = errors.New("scheduler panic recovered")
			}
		}()
		e = jobs.ProcessJob(work, j, func(tx *store.Tx) error {
			if r.JobExecutor != nil {
				return r.JobExecutor(work, tx, j)
			}
			return tx.RunBuiltinJobAt(work, j, r.nowUTC())
		})
	}()
	cancel()

	if e != nil {
		r.Metrics.Inc("scheduler_failures_total")
		disp := classifyJobError(e, j.Attempts, r.jobMaxAttempts())
		if disp.skipRetry {
			r.Metrics.Inc("scheduler_lease_lost_total")
			telemetry.Event(workBase, r.Logger, slog.LevelWarn, "scheduler.execution.failed", disp.code, slog.String("job_id", j.ID), slog.Int("attempt", j.Attempts))
			return
		}
		now := r.nowUTC()
		nextAt := now
		if disp.terminal {
			r.Metrics.Inc("scheduler_permanent_failures_total")
		} else if disp.shortDelay {
			nextAt = now.Add(minBackoffDelay)
		} else {
			nextAt = now.Add(backoffWithJitter(j.Attempts, r.randFloat()))
		}
		cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
		retryErr := jobs.RetryJob(cleanup, j, disp.code, nextAt, disp.terminal)
		done()
		if errors.Is(retryErr, store.ErrLeaseLost) {
			r.Metrics.Inc("scheduler_lease_lost_total")
			disp.code = "lease_lost"
		}
		telemetry.Event(workBase, r.Logger, slog.LevelWarn, "scheduler.execution.failed", disp.code, slog.String("job_id", j.ID), slog.Int("attempt", j.Attempts), slog.Bool("terminal", disp.terminal))
		return
	}

	r.Metrics.Inc("scheduler_executions_total")
	if j.Type == "EXPIRE_ROLE" || j.Type == "UNLOCK_LOCK" {
		refresh := r.PolicyRefresher
		if refresh == nil && r.Policies != nil {
			refresh = r.Policies.Refresh
		}
		if refresh != nil {
			refreshCtx, refreshCancel := context.WithTimeout(workBase, 5*time.Second)
			_ = refresh(refreshCtx, j.Scope)
			refreshCancel()
		}
	}
}

func (r *Runtime) jobLoop(ctx context.Context) {
	jobs := r.jobs()
	if jobs == nil {
		return
	}
	worker := "jobs-" + telemetry.RequestID()
	lease := r.jobLease()
	idle := r.jobIdlePoll()
	errWait := r.jobErrorPoll()
	var lastLog time.Time
	for ctx.Err() == nil {
		claimed, e := jobs.ClaimJobs(ctx, worker, lease, 1)
		if e != nil {
			if ctx.Err() != nil {
				return
			}
			r.Metrics.Inc("scheduler_claim_failures_total")
			if time.Since(lastLog) > 30*time.Second {
				telemetry.Event(ctx, r.Logger, slog.LevelError, "scheduler.claim.failed", "database_unavailable")
				lastLog = time.Now()
			}
			if !pause(ctx, errWait) {
				return
			}
			continue
		}
		if len(claimed) == 0 {
			if !pause(ctx, idle) {
				return
			}
			continue
		}
		baseCtx := context.WithoutCancel(ctx)
		for _, j := range claimed {
			r.executeJob(baseCtx, jobs, j)
		}
	}
}

func memberEvent(old, current string) string {
	if old == current {
		return ""
	}
	switch current {
	case "left", "kicked":
		return "LEFT"
	case "administrator":
		return "PROMOTED"
	case "restricted":
		return "RESTRICTED"
	case "member":
		switch old {
		case "left", "kicked":
			return "JOINED"
		case "administrator":
			return "DEMOTED"
		case "restricted":
			return "UNRESTRICTED"
		}
	}
	return ""
}

// evaluate receives the one pinned snapshot and performs no ordinary policy read.
func (r *Runtime) evaluate(ctx context.Context, m *model.Message, snap *checker.Snapshot) (model.Decision, error) {
	if r == nil || r.Checker == nil {
		return model.Decision{}, checker.ErrPolicyUnavailable
	}
	hasBot := false
	for _, u := range m.NewMembers {
		hasBot = hasBot || u.IsBot
	}
	if _, on := snap.Lock("BOTADDER", time.Now()); on && hasBot {
		if r.Telegram == nil {
			return model.Decision{}, checker.ErrDependencyUnavailable
		}
		var status telegram.MemberStatus
		if e := r.Telegram.Get(ctx, "getChatMember", map[string]int64{"chat_id": m.ChatID, "user_id": m.UserID}, &status); e != nil {
			return model.Decision{}, e
		}
		if status.User.ID != m.UserID {
			return model.Decision{}, errors.New("Telegram adder identity mismatch")
		}
		m.TelegramAdminKnown = true
		m.IsTelegramAdmin = status.Status == "administrator" || status.Status == "creator"
	}
	start := time.Now()
	d, e := r.Checker.EvaluatePinned(ctx, *m, snap)
	r.Metrics.Observe(time.Since(start))
	r.Metrics.Inc("checker_messages_processed_total")
	r.Metrics.Inc("checker_snapshot_lookups_total")
	if e != nil {
		if errors.Is(e, checker.ErrPolicyUnavailable) {
			r.Metrics.Inc("checker_policy_unavailable_total")
		}
		return d, e
	}
	if d.Status != "COMPLETE" {
		return d, checker.ErrPolicyUnavailable
	}
	if len(d.Violations) > 0 {
		r.Metrics.Inc("checker_violations_total")
		for _, v := range d.Violations {
			if v.Checker == "FILTER" {
				r.Metrics.Inc("checker_filter_matches_total")
			}
		}
	}
	r.Metrics.Inc("checker_decisions_total")
	return d, nil
}
