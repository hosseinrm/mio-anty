package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"groupmanager/internal/checker"
	"groupmanager/internal/engagement"
	"groupmanager/internal/model"
	"groupmanager/internal/policy"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
)

type CommandFunc func(context.Context, telegram.Update) (bool, []store.Action, []store.Job, error)
type Runtime struct {
	Store      *store.Store
	Snapshots  *checker.Registry
	Checker    *checker.Engine
	Policies   *policy.Manager
	Telegram   *telegram.Client
	Engagement *engagement.Service
	Commands   CommandFunc
	Logger     *slog.Logger
	Metrics    *telemetry.Metrics
	BotID      int64
	Workers    int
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
func (r *Runtime) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for i := 0; i < r.Workers; i++ {
		wg.Go(func() { r.inboxLoop(ctx) })
	}
	wg.Go(func() { r.actionLoop(ctx) })
	wg.Go(func() { r.jobLoop(ctx) })
	wg.Wait()
}
func (r *Runtime) inboxLoop(ctx context.Context) {
	worker := "inbox-" + telemetry.RequestID()
	var lastLog time.Time
	for ctx.Err() == nil {
		item, e := r.Store.ClaimInbox(ctx, worker, 30*time.Second)
		if e != nil {
			if time.Since(lastLog) > 30*time.Second {
				telemetry.Event(ctx, r.Logger, slog.LevelError, "inbox.claim.failed", "database_unavailable")
				lastLog = time.Now()
			}
			r.Metrics.Inc("worker_claim_failures_total")
			if !pause(ctx, time.Second) {
				return
			}
			continue
		}
		if item == nil {
			if !pause(ctx, 100*time.Millisecond) {
				return
			}
			continue
		}
		workctx, cancel := context.WithTimeout(telemetry.Correlate(ctx, fmt.Sprintf("update-%d-%d", item.BotID, item.UpdateID)), 25*time.Second)
		e = r.Process(workctx, *item)
		cancel()
		if e != nil {
			r.Metrics.Inc("telegram_update_failures_total")
			cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
			retry := r.Store.RetryInbox(cleanup, *item, "PROCESSING_FAILED", time.Now().Add(backoff(item.Attempts)), item.Attempts >= 10)
			done()
			if time.Since(lastLog) > 30*time.Second {
				code := "processing_failed"
				if errors.Is(e, store.ErrLeaseLost) || errors.Is(retry, store.ErrLeaseLost) {
					code = "lease_lost"
				}
				telemetry.Event(ctx, r.Logger, slog.LevelWarn, "inbox.processing.failed", code, slog.Int64("update_id", item.UpdateID), slog.Int("attempt", item.Attempts))
				lastLog = time.Now()
			}
		} else {
			r.Metrics.Inc("telegram_updates_processed_total")
		}
	}
}
func (r *Runtime) Process(ctx context.Context, item store.Inbox) error {
	var u telegram.Update
	if e := json.Unmarshal(item.Payload, &u); e != nil {
		return e
	}
	if u.ID != item.UpdateID || item.BotID != r.BotID {
		return errors.New("inbox identity mismatch")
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
		if _, ok := r.Snapshots.Pin(sc.BotID, sc.ChatID); !ok {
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
		if _, ok := r.Snapshots.Pin(sc.BotID, sc.ChatID); !ok {
			return r.Store.FinishInbox(ctx, item, "PROCESSED", "")
		}
		if e = r.Store.UpsertUser(ctx, member.From); e != nil {
			return e
		}
		_, e = r.Store.ChangePolicy(ctx, sc, member.From.ID, fmt.Sprintf("bot-membership:%d", u.ID), func(p *model.Policy) error { p.Capabilities = telegram.Capabilities(member.New); return nil })
		if e != nil {
			return e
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
	if lock, on := snap.Lock("TMEDIA", time.Now()); on && (m.Photo || m.Video || m.Audio || m.Voice || m.Document || m.Animation || m.Sticker || m.VideoNote) {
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
			jobs = append(jobs, store.Job{Scope: m.Scope, Type: "DELETE_MESSAGE", Payload: b, RunAt: time.Now().Add(time.Duration(delay) * time.Second), IdempotencyKey: fmt.Sprintf("temporary-media:%d:%d:%d", m.BotID, m.ChatID, m.MessageID)})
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
		if m.User != nil {
			if e := tx.UpsertUser(ctx, *m.User); e != nil {
				return e
			}
		}
		if e := tx.ObserveMember(ctx, m.Scope, *m.User, "MEMBER", "UNKNOWN", m.UpdateID); e != nil {
			return e
		}
		for _, user := range m.NewMembers {
			if e := tx.MembershipEvent(ctx, m.Scope, user, "JOINED", m.UserID, m.UpdateID); e != nil {
				return e
			}
		}
		if wire := u.EffectiveMessage(); wire.LeftMember != nil {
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
func (r *Runtime) actionLoop(ctx context.Context) {
	worker := "actions-" + telemetry.RequestID()
	var lastLog time.Time
	for ctx.Err() == nil {
		actions, e := r.Store.ClaimActions(ctx, worker, 30*time.Second, 1)
		if e != nil {
			r.Metrics.Inc("action_claim_failures_total")
			if time.Since(lastLog) > 30*time.Second {
				telemetry.Event(ctx, r.Logger, slog.LevelError, "action.claim.failed", "database_unavailable")
				lastLog = time.Now()
			}
			if !pause(ctx, time.Second) {
				return
			}
			continue
		}
		if len(actions) == 0 {
			if !pause(ctx, 100*time.Millisecond) {
				return
			}
			continue
		}
		for _, a := range actions {
			attempt, e := r.Store.StartAttempt(ctx, a)
			if e != nil {
				continue
			}
			var payload map[string]json.RawMessage
			if e = json.Unmarshal(a.Payload, &payload); e != nil {
				continue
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
				if !ok || !snap.Capability(capability) {
					result = telegram.Result{Status: "PERMANENT", ErrorCode: "missing_telegram_capability"}
				}
			}
			if result.Status == "" {
				callctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				result = r.Telegram.Call(callctx, a.Method, payload)
				cancel()
			}
			outcome := store.ActionOutcome{Status: result.Status, ErrorCode: result.ErrorCode, StickerFileID: result.StickerFileID, StickerUniqueID: result.StickerUniqueID}
			switch result.Status {
			case "RETRY":
				outcome.Status = "RETRYABLE_FAILURE"
				outcome.RetryAt = time.Now().Add(result.RetryAfter)
			case "PERMANENT":
				outcome.Status = "PERMANENT_FAILURE"
			case "UNKNOWN":
				if a.SafeRetry && attempt < 10 {
					outcome.Status = "RETRYABLE_FAILURE"
					outcome.RetryAt = time.Now().Add(backoff(attempt))
				}
			}
			if attempt >= 10 && outcome.Status == "RETRYABLE_FAILURE" {
				outcome.Status = "PERMANENT_FAILURE"
				outcome.ErrorCode = "retry_exhausted"
			}
			if result.Status == "SUCCEEDED" {
				var message struct {
					ID         int64  `json:"message_id"`
					InviteLink string `json:"invite_link"`
				}
				_ = json.Unmarshal(result.Data, &message)
				outcome.MessageID = message.ID
				outcome.InviteLink = message.InviteLink
			}
			cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
			e = r.Store.FinishAction(cleanup, a, attempt, outcome)
			done()
			r.Metrics.Inc("telegram_api_requests_total")
			if e != nil || outcome.Status != "SUCCEEDED" {
				r.Metrics.Inc("checker_action_failures_total")
				telemetry.Event(ctx, r.Logger, slog.LevelWarn, "action.execution.incomplete", outcome.ErrorCode, slog.String("job_id", a.ID), slog.Int("attempt", attempt), slog.String("status", outcome.Status))
			}
		}
	}
}
func (r *Runtime) jobLoop(ctx context.Context) {
	worker := "jobs-" + telemetry.RequestID()
	for ctx.Err() == nil {
		jobs, e := r.Store.ClaimJobs(ctx, worker, 30*time.Second, 1)
		if e != nil {
			r.Metrics.Inc("scheduler_claim_failures_total")
			if !pause(ctx, time.Second) {
				return
			}
			continue
		}
		if len(jobs) == 0 {
			if !pause(ctx, 200*time.Millisecond) {
				return
			}
			continue
		}
		for _, j := range jobs {
			work, cancel := context.WithTimeout(ctx, 20*time.Second)
			e = r.Store.ProcessJob(work, j, func(tx *store.Tx) error { return tx.RunBuiltinJob(work, j) })
			cancel()
			if e != nil {
				r.Metrics.Inc("scheduler_failures_total")
				cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
				_ = r.Store.RetryJob(cleanup, j, "JOB_FAILED", time.Now().Add(backoff(j.Attempts)), j.Attempts >= 10)
				done()
				telemetry.Event(ctx, r.Logger, slog.LevelWarn, "scheduler.execution.failed", "job_failed", slog.String("job_id", j.ID), slog.Int("attempt", j.Attempts))
			} else {
				r.Metrics.Inc("scheduler_executions_total")
			}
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
	hasBot := false
	for _, u := range m.NewMembers {
		hasBot = hasBot || u.IsBot
	}
	if _, on := snap.Lock("BOTADDER", time.Now()); on && hasBot {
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
