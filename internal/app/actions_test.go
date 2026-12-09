package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
)

type memActionAttempt struct {
	AttemptNo    int
	Outcome      string
	TelegramCode int
	ErrorCode    string
}

type memActionRow struct {
	seq          int64
	action       store.Action
	status       string
	leaseOwner   string
	leaseToken   string
	leaseUntil   time.Time
	nextAttempt  time.Time
	lastErrCode  string
	messageID    int64
	inviteLink   string
	attempts     []memActionAttempt
}

// memActionStore mirrors PostgreSQL's telegram.action_jobs and
// telegram.action_attempts claiming, per-(chat_id, user_id) FIFO ordering,
// lease-token fencing, and unsafe-lease UNKNOWN quarantine semantics.
type memActionStore struct {
	mu        sync.Mutex
	rows      []*memActionRow
	seq       int64
	tokenSeq  int64
	fastRetry bool
}

func (m *memActionStore) add(a store.Action) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	if a.ID == "" {
		a.ID = fmt.Sprintf("act-%d", m.seq)
	}
	m.rows = append(m.rows, &memActionRow{
		seq:    m.seq,
		action: a,
		status: "PENDING",
	})
	return a.ID
}

func (m *memActionStore) expireLease(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.action.ID == id {
			r.leaseUntil = time.Now().UTC().Add(-time.Second)
		}
	}
}

func (m *memActionStore) snapshot(id string) (status, errCode, invite string, msgID int64, attempts []memActionAttempt) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.action.ID == id {
			out := make([]memActionAttempt, len(r.attempts))
			copy(out, r.attempts)
			return r.status, r.lastErrCode, r.inviteLink, r.messageID, out
		}
	}
	return "", "", "", 0, nil
}

func (m *memActionStore) ClaimActions(ctx context.Context, worker string, lease time.Duration, limit int) ([]store.Action, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if worker == "" || lease < time.Millisecond || limit < 1 {
		return nil, errors.New("invalid action lease")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()

	// Mirror PostgreSQL ClaimActions abandoned-lease sweeps.
	for _, r := range m.rows {
		if r.status == "PROCESSING" && !r.leaseUntil.After(now) {
			if len(r.attempts) > 0 && r.attempts[len(r.attempts)-1].Outcome == "STARTED" {
				r.attempts[len(r.attempts)-1].Outcome = "UNKNOWN"
				r.attempts[len(r.attempts)-1].ErrorCode = "LEASE_EXPIRED"
			}
			if !r.action.SafeRetry {
				r.status = "UNKNOWN"
				r.lastErrCode = "LEASE_EXPIRED"
				r.leaseOwner = ""
				r.leaseToken = ""
				r.leaseUntil = time.Time{}
			}
		}
	}

	var out []store.Action
	for _, r := range m.rows {
		if len(out) >= limit {
			break
		}
		eligible := (r.status == "PENDING" || r.status == "RETRYABLE_FAILURE") && !r.nextAttempt.After(now)
		reclaimable := r.status == "PROCESSING" && !r.leaseUntil.After(now) && r.action.SafeRetry
		if !eligible && !reclaimable {
			continue
		}
		blocked := false
		for _, prev := range m.rows {
			if prev.seq < r.seq && prev.action.BotID == r.action.BotID && prev.action.ChatID == r.action.ChatID && prev.action.UserID == r.action.UserID {
				if prev.status == "PENDING" || prev.status == "PROCESSING" || prev.status == "RETRYABLE_FAILURE" {
					blocked = true
					break
				}
			}
		}
		if blocked {
			continue
		}
		m.tokenSeq++
		r.status = "PROCESSING"
		r.leaseOwner = worker
		r.leaseToken = fmt.Sprintf("act-tok-%d", m.tokenSeq)
		r.leaseUntil = now.Add(lease)
		cp := r.action
		cp.Status = r.status
		cp.Token = r.leaseToken
		cp.Attempts = len(r.attempts)
		out = append(out, cp)
	}
	return out, nil
}

func (m *memActionStore) StartAttempt(_ context.Context, a store.Action) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for _, r := range m.rows {
		if r.action.ID != a.ID {
			continue
		}
		if r.status != "PROCESSING" || r.leaseToken != a.Token || !r.leaseUntil.After(now) {
			return 0, store.ErrLeaseLost
		}
		if len(r.attempts) > 0 && r.attempts[len(r.attempts)-1].Outcome == "STARTED" {
			return 0, store.ErrLeaseLost
		}
		n := len(r.attempts) + 1
		r.attempts = append(r.attempts, memActionAttempt{AttemptNo: n, Outcome: "STARTED"})
		return n, nil
	}
	return 0, store.ErrLeaseLost
}

func (m *memActionStore) FinishAction(_ context.Context, a store.Action, attempt int, result store.ActionOutcome) error {
	switch result.Status {
	case "SUCCEEDED", "RETRYABLE_FAILURE", "PERMANENT_FAILURE", "UNKNOWN":
	default:
		return errors.New("invalid action outcome")
	}
	if result.Status == "RETRYABLE_FAILURE" && result.RetryAt.IsZero() {
		return errors.New("retry requires next attempt time")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for _, r := range m.rows {
		if r.action.ID != a.ID {
			continue
		}
		if r.status != "PROCESSING" || r.leaseToken != a.Token || !r.leaseUntil.After(now) || len(r.attempts) != attempt {
			return store.ErrLeaseLost
		}
		cur := &r.attempts[attempt-1]
		if cur.Outcome != "STARTED" {
			return store.ErrConflict
		}
		cur.Outcome = result.Status
		cur.TelegramCode = result.TelegramCode
		cur.ErrorCode = result.ErrorCode
		r.status = result.Status
		r.lastErrCode = result.ErrorCode
		r.messageID = result.MessageID
		r.inviteLink = result.InviteLink
		r.leaseOwner = ""
		r.leaseToken = ""
		r.leaseUntil = time.Time{}
		if result.Status == "RETRYABLE_FAILURE" {
			if m.fastRetry {
				r.nextAttempt = now
			} else {
				r.nextAttempt = result.RetryAt
			}
		}
		return nil
	}
	return store.ErrLeaseLost
}

func testActionRegistry(t *testing.T, sc model.Scope, caps map[string]bool) *checker.Registry {
	t.Helper()
	p := model.Policy{
		Scope:         sc,
		SchemaVersion: 1,
		Revision:      1,
		Lifecycle:     "ACTIVE",
		OwnerID:       1,
		Capabilities:  caps,
		Members:       map[int64]model.Member{},
		Locks:         map[string]model.Lock{},
		Strict:        map[string]bool{},
		Settings:      map[string]json.RawMessage{},
	}
	if err := p.Seal(); err != nil {
		t.Fatal(err)
	}
	snap, err := checker.Compile(p)
	if err != nil {
		t.Fatal(err)
	}
	reg := checker.NewRegistry()
	reg.Activate(snap)
	return reg
}

func TestClassifyActionOutcome(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Confirmed success extracts message_id, invite_link, and sticker identity.
	ok := classifyActionOutcome(store.Action{SafeRetry: false}, 1, 10, telegram.Result{
		Status:          "SUCCEEDED",
		StickerFileID:   "sf",
		StickerUniqueID: "su",
		Data:            json.RawMessage(`{"message_id":77,"invite_link":"https://t.me/+abc"}`),
	}, now, 0.5)
	if ok.Status != "SUCCEEDED" || ok.MessageID != 77 || ok.InviteLink != "https://t.me/+abc" || ok.StickerFileID != "sf" || ok.StickerUniqueID != "su" {
		t.Fatalf("unexpected SUCCEEDED outcome: %+v", ok)
	}

	// Rate-limited RETRY honors RetryAfter and propagates TelegramCode.
	retry := classifyActionOutcome(store.Action{SafeRetry: false}, 1, 10, telegram.Result{
		Status:       "RETRY",
		ErrorCode:    "rate_limited",
		TelegramCode: 429,
		RetryAfter:   12 * time.Second,
	}, now, 0.5)
	if retry.Status != "RETRYABLE_FAILURE" || retry.TelegramCode != 429 || !retry.RetryAt.Equal(now.Add(12*time.Second)) {
		t.Fatalf("unexpected RETRY outcome: %+v", retry)
	}

	// RETRY at maxAttempts transitions to PERMANENT_FAILURE / retry_exhausted.
	exhausted := classifyActionOutcome(store.Action{SafeRetry: true}, 5, 5, telegram.Result{
		Status:       "RETRY",
		ErrorCode:    "rate_limited",
		TelegramCode: 429,
		RetryAfter:   2 * time.Second,
	}, now, 0.5)
	if exhausted.Status != "PERMANENT_FAILURE" || exhausted.ErrorCode != "retry_exhausted" || exhausted.TelegramCode != 429 {
		t.Fatalf("expected retry exhaustion, got %+v", exhausted)
	}

	// PERMANENT error is never retried and preserves TelegramCode.
	perm := classifyActionOutcome(store.Action{SafeRetry: true}, 1, 10, telegram.Result{
		Status:       "PERMANENT",
		ErrorCode:    "telegram_403",
		TelegramCode: 403,
	}, now, 0.5)
	if perm.Status != "PERMANENT_FAILURE" || perm.TelegramCode != 403 || perm.ErrorCode != "telegram_403" {
		t.Fatalf("unexpected PERMANENT outcome: %+v", perm)
	}

	// Unsafe UNKNOWN stays UNKNOWN and is never auto-retried.
	unsafeUnknown := classifyActionOutcome(store.Action{SafeRetry: false}, 1, 10, telegram.Result{
		Status:       "UNKNOWN",
		ErrorCode:    "server_ambiguous",
		TelegramCode: 500,
	}, now, 0.5)
	if unsafeUnknown.Status != "UNKNOWN" || unsafeUnknown.TelegramCode != 500 || !unsafeUnknown.RetryAt.IsZero() {
		t.Fatalf("unsafe UNKNOWN should stay UNKNOWN: %+v", unsafeUnknown)
	}

	// Safe UNKNOWN converts to RETRYABLE_FAILURE below maxAttempts, and stays UNKNOWN at maxAttempts.
	safeRetry := classifyActionOutcome(store.Action{SafeRetry: true}, 2, 10, telegram.Result{
		Status:       "UNKNOWN",
		ErrorCode:    "transport_ambiguous",
	}, now, 0.5)
	if safeRetry.Status != "RETRYABLE_FAILURE" || !safeRetry.RetryAt.After(now) {
		t.Fatalf("safe UNKNOWN below maxAttempts should retry: %+v", safeRetry)
	}
	safeFinal := classifyActionOutcome(store.Action{SafeRetry: true}, 10, 10, telegram.Result{
		Status:       "UNKNOWN",
		ErrorCode:    "transport_ambiguous",
	}, now, 0.5)
	if safeFinal.Status != "UNKNOWN" {
		t.Fatalf("safe UNKNOWN at maxAttempts must remain UNKNOWN, got %+v", safeFinal)
	}

	// Unexpected empty adapter status fails closed as UNKNOWN.
	bogus := classifyActionOutcome(store.Action{SafeRetry: false}, 1, 10, telegram.Result{Status: "BOGUS"}, now, 0.5)
	if bogus.Status != "UNKNOWN" || bogus.ErrorCode != "unexpected_adapter_status" {
		t.Fatalf("unexpected adapter status did not fail closed: %+v", bogus)
	}
}

func TestActionExecutorBotAPIOperationsAndMetadataStripping(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1001}
	reg := testActionRegistry(t, sc, map[string]bool{
		"DELETE_MESSAGES":  true,
		"RESTRICT_MEMBERS": true,
		"PIN_MESSAGES":     true,
		"INVITE_USERS":     true,
		"CHANGE_INFO":      true,
	})

	var photoBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.White)
	if err := png.Encode(&photoBuf, img); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	seen := map[string]int{}
	leakedInternal := atomic.Bool{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		mu.Lock()
		seen[route]++
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/photos/group.png") {
			_, _ = w.Write(photoBuf.Bytes())
			return
		}
		if route != "setChatPhoto" {
			body, _ := io.ReadAll(r.Body)
			if bytes.Contains(body, []byte(`"_restriction_id"`)) || bytes.Contains(body, []byte(`"_actor_user_id"`)) || bytes.Contains(body, []byte(`"_delete_after_seconds"`)) {
				leakedInternal.Store(true)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch route {
		case "getFile":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_path":"photos/group.png","file_size":100}}`)
		case "sendMessage":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":901}}`)
		case "createChatInviteLink":
			_, _ = io.WriteString(w, `{"ok":true,"result":{"invite_link":"https://t.me/+confirmed"}}`)
		default:
			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		}
	}))
	defer srv.Close()

	client := telegram.New("100:secret", srv.URL)
	defer client.Close()

	as := &memActionStore{fastRetry: true}
	msgID := as.add(store.Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"chat_id":-1001,"text":"hi","_delete_after_seconds":10}`), IdempotencyKey: "k1"})
	banID := as.add(store.Action{Scope: sc, UserID: 55, Method: "banChatMember", Payload: json.RawMessage(`{"chat_id":-1001,"user_id":55,"_restriction_id":"r1"}`), SafeRetry: true, IdempotencyKey: "k2"})
	muteID := as.add(store.Action{Scope: sc, UserID: 56, Method: "restrictChatMember", Payload: json.RawMessage(`{"chat_id":-1001,"user_id":56,"permissions":{"can_send_messages":false}}`), SafeRetry: true, IdempotencyKey: "k3"})
	delID := as.add(store.Action{Scope: sc, Method: "deleteMessage", Payload: json.RawMessage(`{"chat_id":-1001,"message_id":42}`), SafeRetry: true, IdempotencyKey: "k4"})
	pinID := as.add(store.Action{Scope: sc, Method: "pinChatMessage", Payload: json.RawMessage(`{"chat_id":-1001,"message_id":43}`), SafeRetry: true, IdempotencyKey: "k5"})
	linkID := as.add(store.Action{Scope: sc, Method: "createChatInviteLink", Payload: json.RawMessage(`{"chat_id":-1001,"_actor_user_id":1,"_reply_chat_id":-1001}`), SafeRetry: false, IdempotencyKey: "k6"})
	photoID := as.add(store.Action{Scope: sc, Method: "setChatPhoto", Payload: json.RawMessage(`{"chat_id":-1001,"photo_file_id":"pf1"}`), SafeRetry: true, IdempotencyKey: "k7"})

	metrics := &telemetry.Metrics{}
	rt := &Runtime{
		Actions:        as,
		Snapshots:      reg,
		Telegram:       client,
		Metrics:        metrics,
		BotID:          sc.BotID,
		ActionLease:    5 * time.Second,
		ActionIdlePoll: 5 * time.Millisecond,
		ActionTimeout:  2 * time.Second,
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.actionLoop(ctx)
	}()

	allIDs := []string{msgID, banID, muteID, delID, pinID, linkID, photoID}
	waitUntil(t, 2*time.Second, func() bool {
		for _, id := range allIDs {
			st, _, _, _, _ := as.snapshot(id)
			if st != "SUCCEEDED" {
				return false
			}
		}
		return true
	})
	cancel()
	<-done

	if leakedInternal.Load() {
		t.Fatal("internal underscore metadata leaked to Telegram Bot API")
	}
	if _, _, _, mid, _ := as.snapshot(msgID); mid != 901 {
		t.Fatalf("expected message_id 901, got %d", mid)
	}
	if _, _, inv, _, _ := as.snapshot(linkID); inv != "https://t.me/+confirmed" {
		t.Fatalf("expected confirmed invite link, got %q", inv)
	}
	mu.Lock()
	for _, method := range []string{"sendMessage", "banChatMember", "restrictChatMember", "deleteMessage", "pinChatMessage", "createChatInviteLink", "setChatPhoto"} {
		if seen[method] != 1 {
			t.Errorf("expected method %s called once, got %d", method, seen[method])
		}
	}
	mu.Unlock()
}

func TestActionExecutorCapabilityVsMissingSnapshot(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1002}
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	defer srv.Close()
	client := telegram.New("100:secret", srv.URL)
	defer client.Close()

	// 1. Missing local snapshot -> transient RETRYABLE_FAILURE (policy_unavailable), NOT permanent drop.
	as := &memActionStore{}
	actID := as.add(store.Action{Scope: sc, Method: "deleteMessage", Payload: json.RawMessage(`{"chat_id":-1002,"message_id":1}`), SafeRetry: true, IdempotencyKey: "cap-1"})
	rt := &Runtime{Actions: as, Snapshots: checker.NewRegistry(), Telegram: client, BotID: sc.BotID, ActionMaxAttempts: 5}
	claimed, err := as.ClaimActions(context.Background(), "w1", time.Minute, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	rt.executeAction(context.Background(), as, claimed[0])
	st, code, _, _, _ := as.snapshot(actID)
	if st != "RETRYABLE_FAILURE" || code != "policy_unavailable" || calls.Load() != 0 {
		t.Fatalf("missing snapshot should retry cleanly, got status=%s code=%s calls=%d", st, code, calls.Load())
	}

	// 2. Loaded snapshot explicitly lacking capability -> PERMANENT_FAILURE (missing_telegram_capability).
	reg := testActionRegistry(t, sc, map[string]bool{"DELETE_MESSAGES": false})
	as2 := &memActionStore{}
	actID2 := as2.add(store.Action{Scope: sc, Method: "deleteMessage", Payload: json.RawMessage(`{"chat_id":-1002,"message_id":2}`), SafeRetry: true, IdempotencyKey: "cap-2"})
	rt2 := &Runtime{Actions: as2, Snapshots: reg, Telegram: client, BotID: sc.BotID}
	claimed2, err := as2.ClaimActions(context.Background(), "w1", time.Minute, 1)
	if err != nil || len(claimed2) != 1 {
		t.Fatal(claimed2, err)
	}
	rt2.executeAction(context.Background(), as2, claimed2[0])
	st2, code2, _, _, _ := as2.snapshot(actID2)
	if st2 != "PERMANENT_FAILURE" || code2 != "missing_telegram_capability" || calls.Load() != 0 {
		t.Fatalf("missing capability should fail permanently without API call, got status=%s code=%s calls=%d", st2, code2, calls.Load())
	}
}

func TestActionExecutorRateLimitAndUnknownQuarantine(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1003}
	reg := testActionRegistry(t, sc, map[string]bool{"DELETE_MESSAGES": true})

	var msgCalls, delCalls, unsafeCalls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Text == "unsafe-500" {
				unsafeCalls.Add(1)
				w.WriteHeader(500)
				_, _ = io.WriteString(w, `{"ok":false,"error_code":500}`)
				return
			}
			if msgCalls.Add(1) == 1 {
				w.WriteHeader(429)
				_, _ = io.WriteString(w, `{"ok":false,"error_code":429,"parameters":{"retry_after":1}}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":500}}`)
		case strings.HasSuffix(r.URL.Path, "/deleteMessage"):
			if delCalls.Add(1) == 1 {
				w.WriteHeader(502)
				_, _ = io.WriteString(w, `bad gateway`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		}
	}))
	defer srv.Close()

	client := telegram.New("100:secret", srv.URL)
	defer client.Close()

	as := &memActionStore{fastRetry: true}
	rateID := as.add(store.Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"chat_id":-1003,"text":"rate-test"}`), SafeRetry: false, IdempotencyKey: "rl-1"})
	safeID := as.add(store.Action{Scope: sc, Method: "deleteMessage", Payload: json.RawMessage(`{"chat_id":-1003,"message_id":7}`), SafeRetry: true, IdempotencyKey: "safe-1"})
	unsafeID := as.add(store.Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"chat_id":-1003,"text":"unsafe-500"}`), SafeRetry: false, IdempotencyKey: "unsafe-1"})

	metrics := &telemetry.Metrics{}
	rt := &Runtime{
		Actions:        as,
		Snapshots:      reg,
		Telegram:       client,
		Metrics:        metrics,
		BotID:          sc.BotID,
		ActionIdlePoll: 5 * time.Millisecond,
		RandFloat:      func() float64 { return 0.5 },
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.actionLoop(ctx)
	}()

	waitUntil(t, 2*time.Second, func() bool {
		s1, _, _, _, _ := as.snapshot(rateID)
		s2, _, _, _, _ := as.snapshot(safeID)
		s3, _, _, _, _ := as.snapshot(unsafeID)
		return s1 == "SUCCEEDED" && s2 == "SUCCEEDED" && s3 == "UNKNOWN"
	})
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done

	_, _, _, _, rateAttempts := as.snapshot(rateID)
	if len(rateAttempts) != 2 || rateAttempts[0].Outcome != "RETRYABLE_FAILURE" || rateAttempts[0].TelegramCode != 429 || rateAttempts[1].Outcome != "SUCCEEDED" {
		t.Fatalf("unexpected 429 retry attempt history: %+v", rateAttempts)
	}
	_, _, _, _, safeAttempts := as.snapshot(safeID)
	if len(safeAttempts) != 2 || safeAttempts[0].Outcome != "RETRYABLE_FAILURE" || safeAttempts[0].TelegramCode != 502 || safeAttempts[1].Outcome != "SUCCEEDED" {
		t.Fatalf("unexpected safe UNKNOWN retry history: %+v", safeAttempts)
	}
	_, _, _, _, unsafeAttempts := as.snapshot(unsafeID)
	if len(unsafeAttempts) != 1 || unsafeAttempts[0].Outcome != "UNKNOWN" || unsafeAttempts[0].TelegramCode != 500 || unsafeCalls.Load() != 1 {
		t.Fatalf("unsafe UNKNOWN action must not be retried: calls=%d attempts=%+v", unsafeCalls.Load(), unsafeAttempts)
	}
	rec := httptest.NewRecorder()
	metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "action_unknown_total 1") {
		t.Fatalf("expected action_unknown_total 1, got %s", rec.Body.String())
	}
}

func TestActionExecutorAbandonedLeaseFencingAndGracefulDrain(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1004}
	as := &memActionStore{fastRetry: true}

	// 1. Unsafe action lease expires -> quarantined to UNKNOWN, stale worker fenced with ErrLeaseLost.
	unsafeID := as.add(store.Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"chat_id":-1004,"text":"hi"}`), SafeRetry: false, IdempotencyKey: "lease-unsafe"})
	claimed, err := as.ClaimActions(context.Background(), "w1", time.Second, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	attempt, err := as.StartAttempt(context.Background(), claimed[0])
	if err != nil || attempt != 1 {
		t.Fatal(attempt, err)
	}
	as.expireLease(unsafeID)
	reclaimed, err := as.ClaimActions(context.Background(), "w2", time.Second, 1)
	if err != nil || len(reclaimed) != 0 {
		t.Fatalf("expired unsafe action was reclaimed: %+v %v", reclaimed, err)
	}
	if err := as.FinishAction(context.Background(), claimed[0], attempt, store.ActionOutcome{Status: "SUCCEEDED"}); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale unsafe worker not fenced: %v", err)
	}
	st, code, _, _, attempts := as.snapshot(unsafeID)
	if st != "UNKNOWN" || code != "LEASE_EXPIRED" || len(attempts) != 1 || attempts[0].Outcome != "UNKNOWN" {
		t.Fatalf("unsafe lease expiry state wrong: st=%s code=%s attempts=%+v", st, code, attempts)
	}

	// 2. Graceful drain: cancelling context while an HTTP call is in-flight waits for FinishAction to commit.
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":444}}`)
	}))
	defer srv.Close()
	client := telegram.New("100:secret", srv.URL)
	defer client.Close()

	as2 := &memActionStore{}
	drainID := as2.add(store.Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"chat_id":-1004,"text":"drain"}`), SafeRetry: false, IdempotencyKey: "drain-1"})
	rt := &Runtime{Actions: as2, Telegram: client, BotID: sc.BotID, ActionIdlePoll: 5 * time.Millisecond, ActionTimeout: 2 * time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.actionLoop(ctx)
	}()
	<-started
	if rt.ActionInFlight() != 1 {
		t.Fatalf("expected ActionInFlight == 1, got %d", rt.ActionInFlight())
	}
	cancel()
	select {
	case <-done:
		t.Fatal("actionLoop exited before in-flight Telegram request finished")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("actionLoop did not exit after releasing in-flight request")
	}
	if rt.ActionInFlight() != 0 {
		t.Fatalf("expected ActionInFlight == 0 after drain, got %d", rt.ActionInFlight())
	}
	st, _, _, mid, _ := as2.snapshot(drainID)
	if st != "SUCCEEDED" || mid != 444 {
		t.Fatalf("drained action did not commit cleanly: st=%s mid=%d", st, mid)
	}
}

func TestActionExecutorMalformedPayloadAndNilTelegram(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1005}
	as := &memActionStore{}
	badID := as.add(store.Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`not-json`), IdempotencyKey: "bad-1"})
	nilTgID := as.add(store.Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"chat_id":-1005,"text":"hi"}`), IdempotencyKey: "niltg-1"})

	rt := &Runtime{Actions: as, Telegram: nil, BotID: sc.BotID}
	claimed, err := as.ClaimActions(context.Background(), "w1", time.Minute, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatal(claimed, err)
	}
	rt.executeAction(context.Background(), as, claimed[0])
	st, code, _, _, _ := as.snapshot(badID)
	if st != "PERMANENT_FAILURE" || code != "invalid_action_payload" {
		t.Fatalf("malformed payload should fail permanently: st=%s code=%s", st, code)
	}

	claimed2, err := as.ClaimActions(context.Background(), "w1", time.Minute, 1)
	if err != nil || len(claimed2) != 1 {
		t.Fatal(claimed2, err)
	}
	rt.executeAction(context.Background(), as, claimed2[0])
	st2, code2, _, _, _ := as.snapshot(nilTgID)
	if st2 != "RETRYABLE_FAILURE" || code2 != "telegram_unconfigured" {
		t.Fatalf("nil Telegram client should retry: st=%s code=%s", st2, code2)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not satisfied within %s", timeout)
}

