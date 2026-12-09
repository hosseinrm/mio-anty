package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/policy"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
)

func runtimeTestSecret(t *testing.T, key string) string {
	t.Helper()
	v := os.Getenv(key)
	if p := os.Getenv(key + "_FILE"); p != "" {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal("cannot read synthetic test credential")
		}
		v = strings.TrimSpace(string(b))
	}
	return v
}

type runtimeFixture struct {
	r       *Runtime
	redis   *redisstate.Client
	scope   model.Scope
	owner   model.User
	calls   *sync.Map
	client  *http.Client
	webhook string
}

func newRuntimeFixture(t *testing.T) *runtimeFixture {
	t.Helper()
	database := runtimeTestSecret(t, "TEST_DATABASE_URL")
	migration := runtimeTestSecret(t, "TEST_MIGRATION_DATABASE_URL")
	addr := os.Getenv("TEST_REDIS_ADDR")
	if database == "" || migration == "" || addr == "" {
		t.Skip("requires isolated PostgreSQL/Redis and synthetic credentials")
	}
	ctx := context.Background()
	if e := store.Migrate(ctx, migration); e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(ctx, database, 8)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(s.Close)
	id := time.Now().UnixNano()%1000000000000000 + 100000
	scope := model.Scope{BotID: id, ChatID: -id}
	owner := model.User{ID: id + 1, FirstName: "Fixture owner"}
	if e = s.EnsureBot(ctx, id, "runtime_fixture"); e != nil {
		t.Fatal(e)
	}
	if e = s.Register(ctx, scope, owner, "Runtime fixture", map[string]bool{"DELETE_MESSAGES": true, "RESTRICT_MEMBERS": true, "PIN_MESSAGES": true}); e != nil {
		t.Fatal(e)
	}
	rd := redisstate.New(addr, os.Getenv("TEST_REDIS_USER"), runtimeTestSecret(t, "TEST_REDIS_PASSWORD"), 8)
	t.Cleanup(func() { rd.Close() })
	if e = rd.Ping(ctx); e != nil {
		t.Fatal(e)
	}
	registry := checker.NewRegistry()
	logger := telemetry.Logger(io.Discard, "ERROR")
	metrics := &telemetry.Metrics{}
	manager := &policy.Manager{Store: s, Redis: rd, Registry: registry, BotID: id, Logger: logger, Metrics: metrics}
	if e = manager.Reconcile(ctx); e != nil {
		t.Fatal(e)
	}
	calls := &sync.Map{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		var payload map[string]json.RawMessage
		if e := json.NewDecoder(req.Body).Decode(&payload); e != nil {
			t.Error("invalid API JSON")
			http.Error(w, "invalid", 400)
			return
		}
		var chat int64
		_ = json.Unmarshal(payload["chat_id"], &chat)
		if chat != scope.ChatID {
			t.Errorf("action crossed group: %d", chat)
		}
		for k := range payload {
			if strings.HasPrefix(k, "_") {
				t.Error("internal metadata leaked to Telegram")
			}
		}
		// Store one receipt per method; action_jobs verifies exact durable count.
		calls.Store(method, true)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(method, "send") {
			io.WriteString(w, `{"ok":true,"result":{"message_id":900}}`)
		} else {
			io.WriteString(w, `{"ok":true,"result":true}`)
		}
	}))
	t.Cleanup(api.Close)
	tg := telegram.New(fmt.Sprintf("%d:synthetic_test_token", id), api.URL)
	t.Cleanup(tg.Close)
	r := &Runtime{Store: s, Snapshots: registry, Checker: &checker.Engine{Provider: registry, Counters: rd}, Policies: manager, Telegram: tg, Logger: logger, Metrics: metrics, BotID: id, Workers: 2}
	h := &HTTP{Inbox: s, BotID: id, Secret: "synthetic-webhook-test-secret", Ready: func(context.Context) bool { return true }, Dependencies: func(context.Context) map[string]bool { return map[string]bool{"postgres": true, "redis": true} }, Logger: logger, Metrics: metrics}
	ingress := httptest.NewServer(h.Handler())
	t.Cleanup(ingress.Close)
	return &runtimeFixture{r: r, redis: rd, scope: scope, owner: owner, calls: calls, client: ingress.Client(), webhook: ingress.URL + "/telegram/webhook"}
}
func (f *runtimeFixture) message(update int64, text string) *telegram.Update {
	return &telegram.Update{ID: update, Message: &telegram.Message{ID: update + 100, Chat: telegram.Chat{ID: f.scope.ChatID, Type: "supergroup", Title: "Runtime fixture"}, From: &model.User{ID: f.scope.BotID + 2, FirstName: "Fixture member"}, Date: time.Now().Unix(), Text: text}}
}
func (f *runtimeFixture) accept(t *testing.T, u *telegram.Update) {
	t.Helper()
	b, e := json.Marshal(u)
	if e != nil {
		t.Fatal(e)
	}
	req, _ := http.NewRequest(http.MethodPost, f.webhook, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-webhook-test-secret")
	response, e := f.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 && response.StatusCode != 204 {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("webhook %d %s", response.StatusCode, body)
	}
}
func (f *runtimeFixture) claim(t *testing.T, lease time.Duration) *store.Inbox {
	t.Helper()
	item, e := f.r.Store.ClaimInbox(context.Background(), "runtime-test", lease)
	if e != nil || item == nil {
		t.Fatal("claim", e)
	}
	return item
}
func (f *runtimeFixture) change(t *testing.T, key string, fn func(*model.Policy) error) {
	t.Helper()
	_, e := f.r.Store.ChangePolicy(context.Background(), f.scope, f.owner.ID, key, fn)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.r.Policies.Refresh(context.Background(), f.scope); e != nil {
		t.Fatal(e)
	}
}
func (f *runtimeFixture) runActions(t *testing.T) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.r.actionLoop(ctx) }()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("action worker did not shut down")
		}
	}
}
func waitRuntime(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("runtime condition did not converge")
}

func TestRuntimeWebhookToConfirmedActionIntegration(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	f.change(t, "fixture:ban-filter", func(p *model.Policy) error {
		p.Filters = []model.Filter{{Term: "blocked", Normalized: "blocked", MatchMode: "SUBSTRING", Action: "BAN", Enabled: true}}
		return nil
	})
	u := f.message(1, "A BLOCKED message")
	f.accept(t, u)
	f.accept(t, u)
	var count int
	if e := f.r.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.update_inbox WHERE bot_id=$1 AND update_id=1", f.scope.BotID).Scan(&count); e != nil || count != 1 {
		t.Fatal("duplicate durable update", count, e)
	}
	item := f.claim(t, time.Second*30)
	if e := f.r.Process(ctx, *item); e != nil {
		t.Fatal(e)
	}
	var payloadPurged bool
	var status string
	if e := f.r.Store.Pool.QueryRow(ctx, "SELECT processing_status,payload IS NULL AND payload_purged_at IS NOT NULL FROM telegram.update_inbox WHERE bot_id=$1 AND update_id=1", f.scope.BotID).Scan(&status, &payloadPurged); e != nil || status != "PROCESSED" || !payloadPurged {
		t.Fatal("inbox completion/purge", status, payloadPurged, e)
	}
	if e := f.r.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.action_jobs WHERE bot_id=$1 AND status='PENDING'", f.scope.BotID).Scan(&count); e != nil || count != 2 {
		t.Fatal("decision not durably queued", count, e)
	}
	if e := f.r.Process(ctx, *item); !errors.Is(e, store.ErrLeaseLost) {
		t.Fatal("completed inbox was replayed", e)
	}
	stop := f.runActions(t)
	defer stop()
	waitRuntime(t, func() bool {
		var n int
		e := f.r.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.action_jobs WHERE bot_id=$1 AND status='SUCCEEDED'", f.scope.BotID).Scan(&n)
		return e == nil && n == 2
	})
	if _, ok := f.calls.Load("deleteMessage"); !ok {
		t.Fatal("delete never reached Bot API")
	}
	if _, ok := f.calls.Load("banChatMember"); !ok {
		t.Fatal("ban never reached Bot API")
	}
	if e := f.r.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.action_attempts a JOIN telegram.action_jobs j USING(action_id) WHERE j.bot_id=$1 AND a.outcome='SUCCEEDED' AND a.completed_at IS NOT NULL", f.scope.BotID).Scan(&count); e != nil || count != 2 {
		t.Fatal("attempt history missing", count, e)
	}
	var restriction string
	if e := f.r.Store.Pool.QueryRow(ctx, "SELECT status FROM moderation.member_restrictions WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3", f.scope.BotID, f.scope.ChatID, u.Message.From.ID).Scan(&restriction); e != nil || restriction != "ACTIVE" {
		t.Fatal("restriction before/after Telegram confirmation", restriction, e)
	}
	var messages int64
	if e := f.r.Store.Pool.QueryRow(ctx, "SELECT sum(messages) FROM analytics.group_daily_stats WHERE bot_id=$1 AND chat_id=$2", f.scope.BotID, f.scope.ChatID).Scan(&messages); e != nil || messages != 1 {
		t.Fatal("analytics duplicate", messages, e)
	}
}

func TestRuntimeLostPublicationColdRestartAndCounterFailure(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	old, _ := f.r.Snapshots.Pin(f.scope.BotID, f.scope.ChatID)
	p, e := f.r.Store.ChangePolicy(ctx, f.scope, f.owner.ID, "fixture:missed", func(p *model.Policy) error {
		p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "DELETE"}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if current, _ := f.r.Snapshots.Pin(f.scope.BotID, f.scope.ChatID); current.Revision() != old.Revision() {
		t.Fatal("unpublished database update changed snapshot")
	}
	// No subscription runs: periodic reconciliation must repair the missed event.
	if e = f.r.Policies.Reconcile(ctx); e != nil {
		t.Fatal(e)
	}
	if current, _ := f.r.Snapshots.Pin(f.scope.BotID, f.scope.ChatID); current.Revision() != p.Revision {
		t.Fatal("missed event not repaired")
	}
	if e = f.redis.R.Del(ctx, redisstate.ActiveKey(f.scope), redisstate.RevisionKey(f.scope, p.Revision)).Err(); e != nil {
		t.Fatal(e)
	}
	cold := checker.NewRegistry()
	f.r.Policies.Registry = cold
	if e = f.r.Policies.Reconcile(ctx); e != nil {
		t.Fatal("cold Redis/Go reconstruction", e)
	}
	recovered, ok := cold.Pin(f.scope.BotID, f.scope.ChatID)
	if !ok || recovered.Revision() != p.Revision {
		t.Fatal("cold snapshots missing")
	}
	f.r.Snapshots = cold
	f.r.Checker.Provider = cold
	f.change(t, "fixture:flood", func(p *model.Policy) error {
		p.Flood = model.CounterPolicy{Enabled: true, Count: 10, WindowMS: 3000, Action: "BAN"}
		return nil
	})
	u := f.message(2, "regular message")
	f.accept(t, u)
	item := f.claim(t, 30*time.Second)
	unavailable := redisstate.New("127.0.0.1:1", "", "", 1)
	defer unavailable.Close()
	f.r.Checker.Counters = unavailable
	if e = f.r.Process(ctx, *item); !errors.Is(e, checker.ErrDependencyUnavailable) {
		t.Fatal("counter failure became clean success", e)
	}
	var status string
	var cases int
	if e = f.r.Store.Pool.QueryRow(ctx, "SELECT processing_status FROM telegram.update_inbox WHERE bot_id=$1 AND update_id=2", f.scope.BotID).Scan(&status); e != nil || status != "PROCESSING" {
		t.Fatal("failed check completed inbox", status, e)
	}
	if e = f.r.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM moderation.moderation_cases WHERE bot_id=$1", f.scope.BotID).Scan(&cases); e != nil || cases != 0 {
		t.Fatal("unavailable check produced confirmed decision", cases, e)
	}
	f.r.Checker.Counters = f.redis
	if e = f.r.Process(ctx, *item); e != nil {
		t.Fatal("counter recovery did not process retained inbox", e)
	}
}

func TestRuntimeMissingRegisteredSnapshotAndLeaseRecovery(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	f.accept(t, f.message(3, "ordinary"))
	first := f.claim(t, 30*time.Millisecond)
	f.r.Snapshots = checker.NewRegistry()
	if e := f.r.Process(ctx, *first); !errors.Is(e, checker.ErrPolicyUnavailable) {
		t.Fatal("registered group missing snapshot discarded", e)
	}
	time.Sleep(45 * time.Millisecond)
	second := f.claim(t, 30*time.Second)
	if first.Token == second.Token {
		t.Fatal("abandoned inbox lease reused token")
	}
	if e := f.r.Store.FinishInbox(ctx, *first, "PROCESSED", ""); !errors.Is(e, store.ErrLeaseLost) {
		t.Fatal("stale worker committed", e)
	}
	if e := f.r.Policies.Reconcile(ctx); e != nil {
		t.Fatal(e)
	}
	f.r.Snapshots = f.r.Policies.Registry
	if e := f.r.Process(ctx, *second); e != nil {
		t.Fatal(e)
	}
}

func TestRuntimeTemporaryMediaSchedulerRecovery(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	f.change(t, "fixture:tmedia", func(p *model.Policy) error {
		p.Locks["TMEDIA"] = model.Lock{Enabled: true, Action: "DELETE", Parameters: json.RawMessage(`{"delete_after_seconds":1}`)}
		return nil
	})
	u := f.message(4, "")
	u.Message.Photo = []telegram.File{{ID: "synthetic-photo"}}
	f.accept(t, u)
	if e := f.r.Process(ctx, *f.claim(t, 30*time.Second)); e != nil {
		t.Fatal(e)
	}
	var key string
	var payload []byte
	if e := f.r.Store.Pool.QueryRow(ctx, "SELECT idempotency_key,payload FROM automation.scheduled_jobs WHERE bot_id=$1", f.scope.BotID).Scan(&key, &payload); e != nil {
		t.Fatal(e)
	}
	var target struct {
		ChatID    int64 `json:"chat_id"`
		MessageID int64 `json:"message_id"`
	}
	if e := json.Unmarshal(payload, &target); e != nil || target.ChatID != f.scope.ChatID || target.MessageID != u.Message.ID {
		t.Fatal("scheduled media target not bound to group", e)
	}
	// Advance only this fixture's durable due time to avoid real minute waits.
	if _, e := f.r.Store.Pool.Exec(ctx, "UPDATE automation.scheduled_jobs SET run_at=now()-interval '1 second' WHERE bot_id=$1 AND idempotency_key=$2", f.scope.BotID, key); e != nil {
		t.Fatal(e)
	}
	jobs, e := f.r.Store.ClaimJobs(ctx, "restarted-scheduler", 30*time.Second, 1)
	if e != nil || len(jobs) != 1 {
		t.Fatal("restart-safe due claim", e)
	}
	if e = f.r.Store.ProcessJob(ctx, jobs[0], func(tx *store.Tx) error { return tx.RunBuiltinJob(ctx, jobs[0]) }); e != nil {
		t.Fatal("scheduled delete failed", e)
	}
	if e = f.r.Store.ProcessJob(ctx, jobs[0], func(tx *store.Tx) error { t.Fatal("duplicate occurrence executed"); return nil }); !errors.Is(e, store.ErrLeaseLost) {
		t.Fatal("completed occurrence replayed", e)
	}
	stop := f.runActions(t)
	defer stop()
	waitRuntime(t, func() bool {
		var n int
		e := f.r.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.action_jobs WHERE bot_id=$1 AND status='SUCCEEDED'", f.scope.BotID).Scan(&n)
		return e == nil && n == 1
	})
}

func TestRuntimeActionTenantPayloadBoundary(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	wrongGroup, _ := json.Marshal(map[string]any{"chat_id": f.scope.ChatID - 1, "message_id": 100})
	if e := f.r.Store.EnqueueAction(ctx, store.Action{Scope: f.scope, Method: "deleteMessage", Payload: wrongGroup, IdempotencyKey: fmt.Sprintf("fixture:%d:wrong-group", f.scope.BotID), SafeRetry: true}); e == nil {
		t.Error("group-A action row accepted group-B Telegram target")
	}
	wrongUser, _ := json.Marshal(map[string]any{"chat_id": f.scope.ChatID, "user_id": f.owner.ID + 1, "permissions": map[string]bool{"can_send_messages": false}})
	if e := f.r.Store.EnqueueAction(ctx, store.Action{Scope: f.scope, UserID: f.owner.ID, Method: "restrictChatMember", Payload: wrongUser, IdempotencyKey: fmt.Sprintf("fixture:%d:wrong-user", f.scope.BotID), SafeRetry: true}); e == nil {
		t.Error("action user identity differs from Telegram target")
	}
	key := fmt.Sprintf("fixture:%d:immutable-action", f.scope.BotID)
	initial, _ := json.Marshal(map[string]any{"chat_id": f.scope.ChatID, "text": "First response"})
	action := store.Action{Scope: f.scope, Method: "sendMessage", Payload: initial, IdempotencyKey: key}
	if e := f.r.Store.EnqueueAction(ctx, action); e != nil {
		t.Fatal(e)
	}
	if e := f.r.Store.EnqueueAction(ctx, action); e != nil {
		t.Fatal("identical idempotent enqueue rejected", e)
	}
	changed, _ := json.Marshal(map[string]any{"chat_id": f.scope.ChatID, "text": "Different response"})
	action.Payload = changed
	if e := f.r.Store.EnqueueAction(ctx, action); e == nil {
		t.Error("conflicting payload reused immutable action identity")
	}
}

func TestRuntimeChecksApplyBeforeRecognizedCommands(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	f.change(t, "fixture:command-filter", func(p *model.Policy) error {
		p.Filters = []model.Filter{{Term: "blocked", Normalized: "blocked", MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true}}
		return nil
	})
	var calls atomic.Int64
	f.r.Commands = func(context.Context, telegram.Update) (bool, []store.Action, []store.Job, error) {
		calls.Add(1)
		return true, nil, nil, nil
	}
	f.accept(t, f.message(1, "font blocked"))
	if e := f.r.Process(ctx, *f.claim(t, 30*time.Second)); e != nil {
		t.Fatal(e)
	}
	if calls.Load() != 0 {
		t.Fatal("recognized command bypassed content filtering")
	}
	var methods []string
	rows, e := f.r.Store.Pool.Query(ctx, "SELECT action_type FROM telegram.action_jobs WHERE bot_id=$1", f.scope.BotID)
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	for rows.Next() {
		var method string
		if e = rows.Scan(&method); e != nil {
			t.Fatal(e)
		}
		methods = append(methods, method)
	}
	if len(methods) != 1 || methods[0] != "deleteMessage" {
		t.Fatal("wrong filtered command actions", methods)
	}
	f.accept(t, f.message(2, "plain command"))
	if e = f.r.Process(ctx, *f.claim(t, 30*time.Second)); e != nil {
		t.Fatal(e)
	}
	if calls.Load() != 1 {
		t.Fatal("allowed command never dispatched")
	}
}
