package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/store"
	"groupmanager/internal/telemetry"
)

type memInboxRow struct {
	botID       int64
	updateID    int64
	chatID      int64
	payload     []byte
	status      string
	attempts    int
	leaseOwner  string
	leaseToken  string
	leaseUntil  time.Time
	nextAttempt time.Time
	lastErrCode string
	retryTimes  []time.Time
}

// memInboxStore mirrors PostgreSQL's telegram.update_inbox claiming,
// per-group strict ordering, lease expiry, and lease-token fencing semantics.
type memInboxStore struct {
	mu        sync.Mutex
	rows      []*memInboxRow
	tokenSeq  int64
	fastRetry bool
	claimErr  error
	claims    int64
}

func (m *memInboxStore) add(bot, update, chat int64, payload []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append(m.rows, &memInboxRow{
		botID:    bot,
		updateID: update,
		chatID:   chat,
		payload:  append([]byte(nil), payload...),
		status:   "PENDING",
	})
}

func (m *memInboxStore) statusOf(update int64) (string, int, string, []time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.updateID == update {
			return r.status, r.attempts, r.lastErrCode, slices.Clone(r.retryTimes)
		}
	}
	return "", 0, "", nil
}

func (m *memInboxStore) allTerminal() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.status != "PROCESSED" && r.status != "PERMANENT_FAILURE" {
			return false
		}
	}
	return true
}

func (m *memInboxStore) ClaimInbox(ctx context.Context, worker string, lease time.Duration) (*store.Inbox, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimErr != nil {
		return nil, m.claimErr
	}
	now := time.Now().UTC()
	for _, r := range m.rows {
		eligible := (r.status == "PENDING" || r.status == "RETRYABLE_FAILURE") && !r.nextAttempt.After(now)
		expired := r.status == "PROCESSING" && !r.leaseUntil.After(now)
		if !eligible && !expired {
			continue
		}
		blocked := false
		for _, earlier := range m.rows {
			if earlier.botID == r.botID && earlier.chatID == r.chatID && earlier.updateID < r.updateID &&
				(earlier.status == "PENDING" || earlier.status == "RETRYABLE_FAILURE" || earlier.status == "PROCESSING") {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		m.tokenSeq++
		m.claims++
		r.status = "PROCESSING"
		r.attempts++
		r.leaseOwner = worker
		r.leaseToken = fmt.Sprintf("lease-%d", m.tokenSeq)
		r.leaseUntil = now.Add(lease)
		return &store.Inbox{
			BotID:    r.botID,
			UpdateID: r.updateID,
			ChatID:   r.chatID,
			Payload:  append([]byte(nil), r.payload...),
			Token:    r.leaseToken,
			Attempts: r.attempts,
		}, nil
	}
	return nil, nil
}

func (m *memInboxStore) ProcessInbox(_ context.Context, item store.Inbox, fn func(*store.Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for _, r := range m.rows {
		if r.botID == item.BotID && r.updateID == item.UpdateID {
			if r.status != "PROCESSING" || r.leaseToken != item.Token || !r.leaseUntil.After(now) {
				return store.ErrLeaseLost
			}
			if fn != nil {
				if err := fn(nil); err != nil {
					return err
				}
			}
			r.status = "PROCESSED"
			r.payload = nil
			r.leaseOwner = ""
			r.leaseToken = ""
			r.leaseUntil = time.Time{}
			r.lastErrCode = ""
			return nil
		}
	}
	return store.ErrLeaseLost
}

func (m *memInboxStore) RetryInbox(_ context.Context, item store.Inbox, code string, next time.Time, terminal bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for _, r := range m.rows {
		if r.botID == item.BotID && r.updateID == item.UpdateID {
			if r.status != "PROCESSING" || r.leaseToken != item.Token || !r.leaseUntil.After(now) {
				return store.ErrLeaseLost
			}
			r.lastErrCode = code
			r.leaseOwner = ""
			r.leaseToken = ""
			r.leaseUntil = time.Time{}
			r.retryTimes = append(r.retryTimes, next)
			if terminal {
				r.status = "PERMANENT_FAILURE"
				r.payload = nil
			} else {
				r.status = "RETRYABLE_FAILURE"
				if m.fastRetry {
					r.nextAttempt = now
				} else {
					r.nextAttempt = next
				}
			}
			return nil
		}
	}
	return store.ErrLeaseLost
}

func (m *memInboxStore) FinishInbox(ctx context.Context, item store.Inbox, status, code string) error {
	switch status {
	case "PROCESSED":
		return m.ProcessInbox(ctx, item, nil)
	case "RETRYABLE_FAILURE":
		return m.RetryInbox(ctx, item, code, time.Now().UTC(), false)
	case "PERMANENT_FAILURE":
		return m.RetryInbox(ctx, item, code, time.Now().UTC(), true)
	default:
		return errors.New("invalid inbox completion status")
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition did not converge before timeout")
}

func TestBackoffAndJitterBounds(t *testing.T) {
	if backoff(0) != time.Second || backoff(1) != time.Second || backoff(2) != 2*time.Second || backoff(8) != 128*time.Second || backoff(99) != 128*time.Second {
		t.Fatalf("unexpected deterministic backoff values: 0=%v 1=%v 2=%v 8=%v 99=%v", backoff(0), backoff(1), backoff(2), backoff(8), backoff(99))
	}

	for _, attempt := range []int{0, 1, 2, 5, 8, 20} {
		base := backoff(attempt)
		lo := backoffWithJitter(attempt, 0)
		mid := backoffWithJitter(attempt, 0.5)
		hi := backoffWithJitter(attempt, 1)
		if lo < minBackoffDelay || hi > maxBackoffDelay {
			t.Fatalf("attempt %d jitter out of global bounds: lo=%v hi=%v", attempt, lo, hi)
		}
		if !(lo < mid && mid < hi) {
			t.Fatalf("attempt %d jitter not strictly monotonic across sample: lo=%v mid=%v hi=%v", attempt, lo, mid, hi)
		}
		if mid != base {
			t.Fatalf("attempt %d mid jitter = %v, want base %v", attempt, mid, base)
		}
		// Out-of-range random samples clamp safely.
		if backoffWithJitter(attempt, -5) != lo || backoffWithJitter(attempt, 5) != hi {
			t.Fatalf("attempt %d out-of-range sample did not clamp", attempt)
		}
	}
}

func TestClassifyInboxError(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		attempts  int
		max       int
		wantCode  string
		terminal  bool
		skipRetry bool
	}{
		{"lease_lost", store.ErrLeaseLost, 1, 10, "lease_lost", false, true},
		{"permanent_immediately", fmt.Errorf("%w: bad json", ErrPermanentInbox), 1, 10, "permanent_invalid_update", true, false},
		{"policy_unavailable", checker.ErrPolicyUnavailable, 2, 10, "policy_unavailable", false, false},
		{"dependency_unavailable", checker.ErrDependencyUnavailable, 3, 10, "dependency_unavailable", false, false},
		{"timeout", context.DeadlineExceeded, 1, 10, "processing_timeout", false, false},
		{"generic_retryable", errors.New("boom"), 9, 10, "processing_failed", false, false},
		{"retry_exhausted", checker.ErrDependencyUnavailable, 10, 10, "retry_exhausted", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyInboxError(tc.err, tc.attempts, tc.max)
			if got.code != tc.wantCode || got.terminal != tc.terminal || got.skipRetry != tc.skipRetry {
				t.Fatalf("classifyInboxError() = %+v, want {code:%q terminal:%v skipRetry:%v}", got, tc.wantCode, tc.terminal, tc.skipRetry)
			}
		})
	}
}

func TestRuntimeEffectiveDefaultsAndNilSafety(t *testing.T) {
	var nilRuntime *Runtime
	nilRuntime.Run(context.Background())
	if nilRuntime.InFlight() != 0 {
		t.Fatal("nil Runtime.InFlight should be 0")
	}
	if err := nilRuntime.Process(context.Background(), store.Inbox{}); err == nil {
		t.Fatal("nil Runtime.Process should return error")
	}

	if got := (&Runtime{Workers: 0}).effectiveWorkers(); got != defaultWorkerCount {
		t.Fatalf("Workers=0 effectiveWorkers = %d, want %d", got, defaultWorkerCount)
	}
	if got := (&Runtime{Workers: 500}).effectiveWorkers(); got != maxWorkerCount {
		t.Fatalf("Workers=500 effectiveWorkers = %d, want %d", got, maxWorkerCount)
	}

	// Process classifies malformed payload and identity mismatch as permanent errors.
	r := &Runtime{Store: &store.Store{BotID: 100}, BotID: 100}
	if err := r.Process(context.Background(), store.Inbox{BotID: 100, UpdateID: 1, Payload: []byte(`{bad`)}); !errors.Is(err, ErrPermanentInbox) {
		t.Fatalf("malformed payload err = %v, want ErrPermanentInbox", err)
	}
	if err := r.Process(context.Background(), store.Inbox{BotID: 100, UpdateID: 1, Payload: []byte(`{"update_id":2}`)}); !errors.Is(err, ErrPermanentInbox) {
		t.Fatalf("update_id mismatch err = %v, want ErrPermanentInbox", err)
	}
	if err := r.Process(context.Background(), store.Inbox{BotID: 999, UpdateID: 1, Payload: []byte(`{"update_id":1}`)}); !errors.Is(err, ErrPermanentInbox) {
		t.Fatalf("bot_id mismatch err = %v, want ErrPermanentInbox", err)
	}
}

func TestRuntimePerGroupOrderingAndCrossGroupParallelism(t *testing.T) {
	inbox := &memInboxStore{}
	for _, id := range []int64{1, 2, 3, 4} {
		inbox.add(10, id, -1001, []byte(fmt.Sprintf(`{"update_id":%d}`, id)))
	}
	for _, id := range []int64{10, 11, 12, 13} {
		inbox.add(10, id, -1002, []byte(fmt.Sprintf(`{"update_id":%d}`, id)))
	}

	var mu sync.Mutex
	orderByChat := map[int64][]int64{}
	activeByChat := map[int64]int{}
	var overlapErr atomic.Bool
	var curConc, maxConc atomic.Int64

	// Deterministic rendezvous proving group -1001 and group -1002 run concurrently.
	groupAReady := make(chan struct{})
	groupBReady := make(chan struct{})
	var crossGroupParallel atomic.Bool

	metrics := &telemetry.Metrics{}
	r := &Runtime{
		Inbox:         inbox,
		BotID:         10,
		Workers:       3,
		LeaseDuration: 5 * time.Second,
		IdlePoll:      5 * time.Millisecond,
		ErrorPoll:     10 * time.Millisecond,
		Metrics:       metrics,
		Logger:        telemetry.Logger(io.Discard, "ERROR"),
		Processor: func(ctx context.Context, item store.Inbox) error {
			c := curConc.Add(1)
			for {
				prev := maxConc.Load()
				if c <= prev || maxConc.CompareAndSwap(prev, c) {
					break
				}
			}
			defer curConc.Add(-1)

			mu.Lock()
			activeByChat[item.ChatID]++
			if activeByChat[item.ChatID] > 1 {
				overlapErr.Store(true)
			}
			mu.Unlock()

			if item.UpdateID == 1 {
				close(groupAReady)
				select {
				case <-groupBReady:
					crossGroupParallel.Store(true)
				case <-time.After(2 * time.Second):
				}
			} else if item.UpdateID == 10 {
				close(groupBReady)
				select {
				case <-groupAReady:
					crossGroupParallel.Store(true)
				case <-time.After(2 * time.Second):
				}
			} else {
				time.Sleep(5 * time.Millisecond)
			}

			mu.Lock()
			orderByChat[item.ChatID] = append(orderByChat[item.ChatID], item.UpdateID)
			activeByChat[item.ChatID]--
			mu.Unlock()
			return inbox.FinishInbox(ctx, item, "PROCESSED", "")
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()

	waitForCondition(t, 5*time.Second, inbox.allTerminal)
	cancel()
	<-done

	if overlapErr.Load() {
		t.Fatal("same-group updates executed concurrently")
	}
	if !crossGroupParallel.Load() {
		t.Fatal("different groups failed to execute concurrently")
	}
	if maxConc.Load() > 3 {
		t.Fatalf("concurrency %d exceeded configured worker bound 3", maxConc.Load())
	}
	if !slices.Equal(orderByChat[-1001], []int64{1, 2, 3, 4}) {
		t.Fatalf("group -1001 order = %v, want [1 2 3 4]", orderByChat[-1001])
	}
	if !slices.Equal(orderByChat[-1002], []int64{10, 11, 12, 13}) {
		t.Fatalf("group -1002 order = %v, want [10 11 12 13]", orderByChat[-1002])
	}
}

func TestRuntimePermanentVsTransientFailureAndExhaustion(t *testing.T) {
	inbox := &memInboxStore{fastRetry: true}
	// Group A: permanent failure on 1 must NOT block 2.
	inbox.add(10, 1, -1001, []byte(`{"update_id":1}`))
	inbox.add(10, 2, -1001, []byte(`{"update_id":2}`))
	// Group B: transient failures on attempts 1 & 2, succeeds on attempt 3.
	inbox.add(10, 10, -1002, []byte(`{"update_id":10}`))
	// Group C: always fails transiently -> exhausts MaxAttempts=3 -> PERMANENT_FAILURE.
	inbox.add(10, 20, -1003, []byte(`{"update_id":20}`))
	// Group D: panics on attempt 1, recovers and succeeds on attempt 2.
	inbox.add(10, 30, -1004, []byte(`{"update_id":30}`))

	metrics := &telemetry.Metrics{}
	startTime := time.Now().UTC()
	r := &Runtime{
		Inbox:         inbox,
		BotID:         10,
		Workers:       2,
		MaxAttempts:   3,
		LeaseDuration: 5 * time.Second,
		IdlePoll:      5 * time.Millisecond,
		ErrorPoll:     10 * time.Millisecond,
		RandFloat:     func() float64 { return 0.5 },
		Metrics:       metrics,
		Logger:        telemetry.Logger(io.Discard, "ERROR"),
		Processor: func(ctx context.Context, item store.Inbox) error {
			switch item.UpdateID {
			case 1:
				return fmt.Errorf("%w: bad json", ErrPermanentInbox)
			case 10:
				if item.Attempts < 3 {
					return checker.ErrDependencyUnavailable
				}
				return inbox.FinishInbox(ctx, item, "PROCESSED", "")
			case 20:
				return checker.ErrPolicyUnavailable
			case 30:
				if item.Attempts == 1 {
					panic("synthetic worker bug")
				}
				return inbox.FinishInbox(ctx, item, "PROCESSED", "")
			default:
				return inbox.FinishInbox(ctx, item, "PROCESSED", "")
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()

	waitForCondition(t, 5*time.Second, inbox.allTerminal)
	cancel()
	<-done

	if st, att, code, _ := inbox.statusOf(1); st != "PERMANENT_FAILURE" || att != 1 || code != "permanent_invalid_update" {
		t.Fatalf("update 1 = (%s, attempts=%d, code=%s), want (PERMANENT_FAILURE, 1, permanent_invalid_update)", st, att, code)
	}
	if st, att, _, _ := inbox.statusOf(2); st != "PROCESSED" || att != 1 {
		t.Fatalf("update 2 = (%s, attempts=%d), want (PROCESSED, 1)", st, att)
	}
	if st, att, _, retries := inbox.statusOf(10); st != "PROCESSED" || att != 3 || len(retries) != 2 || !retries[0].After(startTime) {
		t.Fatalf("update 10 = (%s, attempts=%d, retries=%v), want PROCESSED after 2 backoff retries", st, att, retries)
	}
	if st, att, code, _ := inbox.statusOf(20); st != "PERMANENT_FAILURE" || att != 3 || code != "retry_exhausted" {
		t.Fatalf("update 20 = (%s, attempts=%d, code=%s), want (PERMANENT_FAILURE, 3, retry_exhausted)", st, att, code)
	}
	if st, att, _, _ := inbox.statusOf(30); st != "PROCESSED" || att != 2 {
		t.Fatalf("update 30 (panic recovery) = (%s, attempts=%d), want (PROCESSED, 2)", st, att)
	}

	mw := httptest.NewRecorder()
	metrics.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := mw.Body.String()
	for _, want := range []string{"worker_panics_total 1", "telegram_update_permanent_failures_total 2", "telegram_updates_processed_total 3"} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics missing %q:\n%s", want, body)
		}
	}
}

func TestRuntimeAbandonedLeaseRecoveryAndFencing(t *testing.T) {
	inbox := &memInboxStore{}
	inbox.add(10, 1, -1001, []byte(`{"update_id":1}`))

	// Simulate worker 1 claiming with a short lease and crashing before completion.
	stale, err := inbox.ClaimInbox(context.Background(), "crashed-worker", 20*time.Millisecond)
	if err != nil || stale == nil {
		t.Fatalf("initial claim failed: %v", err)
	}
	time.Sleep(35 * time.Millisecond)

	// Restarted runtime reclaims the expired lease and completes the update.
	metrics := &telemetry.Metrics{}
	var reclaimedToken string
	r := &Runtime{
		Inbox:         inbox,
		BotID:         10,
		Workers:       1,
		LeaseDuration: 5 * time.Second,
		IdlePoll:      5 * time.Millisecond,
		Metrics:       metrics,
		Logger:        telemetry.Logger(io.Discard, "ERROR"),
		Processor: func(ctx context.Context, item store.Inbox) error {
			reclaimedToken = item.Token
			return inbox.FinishInbox(ctx, item, "PROCESSED", "")
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()

	waitForCondition(t, 5*time.Second, inbox.allTerminal)
	cancel()
	<-done

	if reclaimedToken == "" || reclaimedToken == stale.Token {
		t.Fatalf("expected fresh lease token, got %q vs stale %q", reclaimedToken, stale.Token)
	}
	if err := inbox.ProcessInbox(context.Background(), *stale, nil); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale worker ProcessInbox = %v, want ErrLeaseLost", err)
	}
	if err := inbox.RetryInbox(context.Background(), *stale, "ERR", time.Now(), false); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale worker RetryInbox = %v, want ErrLeaseLost", err)
	}
}

func TestRuntimeGracefulShutdownDrainsInFlight(t *testing.T) {
	inbox := &memInboxStore{}
	inbox.add(10, 1, -1001, []byte(`{"update_id":1}`))
	inbox.add(10, 2, -1001, []byte(`{"update_id":2}`))
	inbox.add(10, 3, -1001, []byte(`{"update_id":3}`))

	started := make(chan struct{})
	release := make(chan struct{})
	var workCtxCanceled atomic.Bool

	r := &Runtime{
		Inbox:          inbox,
		BotID:          10,
		Workers:        2,
		LeaseDuration:  5 * time.Second,
		ProcessTimeout: 5 * time.Second,
		IdlePoll:       5 * time.Millisecond,
		Logger:         telemetry.Logger(io.Discard, "ERROR"),
		Processor: func(ctx context.Context, item store.Inbox) error {
			if item.UpdateID == 1 {
				close(started)
				<-release
				if ctx.Err() != nil {
					workCtxCanceled.Store(true)
				}
			}
			return inbox.FinishInbox(ctx, item, "PROCESSED", "")
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()

	<-started
	if r.InFlight() != 1 {
		t.Fatalf("InFlight = %d, want 1", r.InFlight())
	}

	// Trigger graceful shutdown while update 1 is in flight.
	cancel()
	time.Sleep(25 * time.Millisecond)

	// Run must still be waiting for in-flight update 1 to complete.
	select {
	case <-done:
		t.Fatal("Run exited before in-flight work completed")
	default:
	}

	// Allow in-flight update 1 to finish.
	close(release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not exit after in-flight work drained")
	}

	if workCtxCanceled.Load() {
		t.Fatal("graceful shutdown prematurely canceled in-flight execution context")
	}
	if r.InFlight() != 0 {
		t.Fatalf("InFlight after shutdown = %d, want 0", r.InFlight())
	}
	if st, _, _, _ := inbox.statusOf(1); st != "PROCESSED" {
		t.Fatalf("in-flight update 1 status = %s, want PROCESSED", st)
	}
	if st, _, _, _ := inbox.statusOf(2); st != "PENDING" {
		t.Fatalf("update 2 was claimed after shutdown began: status = %s", st)
	}
	if st, _, _, _ := inbox.statusOf(3); st != "PENDING" {
		t.Fatalf("update 3 was claimed after shutdown began: status = %s", st)
	}
}

func TestDecisionActionsMembershipAndCapabilities(t *testing.T) {
	sc := model.Scope{BotID: 1, ChatID: -1001}
	banActions := DecisionActions(model.Decision{
		Scope:           sc,
		UpdateID:        5,
		MessageID:       55,
		UserID:          99,
		Delete:          true,
		Action:          "BAN",
		DurationSeconds: 120,
	})
	if len(banActions) != 2 || banActions[0].Method != "deleteMessage" || banActions[1].Method != "banChatMember" {
		t.Fatalf("unexpected BAN actions: %+v", banActions)
	}
	var payload map[string]any
	if err := json.Unmarshal(banActions[1].Payload, &payload); err != nil || payload["until_date"] == nil {
		t.Fatalf("BAN duration >= 30s should set until_date: %s (%v)", string(banActions[1].Payload), err)
	}

	muteActions := DecisionActions(model.Decision{Scope: sc, UpdateID: 6, UserID: 99, Action: "MUTE", DurationSeconds: 10})
	if len(muteActions) != 1 || muteActions[0].Method != "restrictChatMember" {
		t.Fatalf("unexpected MUTE actions: %+v", muteActions)
	}
	payload = nil
	if err := json.Unmarshal(muteActions[0].Payload, &payload); err != nil || payload["until_date"] != nil {
		t.Fatalf("MUTE duration < 30s should omit until_date: %s (%v)", string(muteActions[0].Payload), err)
	}

	warnActions := DecisionActions(model.Decision{Scope: sc, UpdateID: 7, UserID: 99, Action: "WARN"})
	if len(warnActions) != 1 || warnActions[0].Method != "sendMessage" || warnActions[0].SafeRetry {
		t.Fatalf("WARN action mismatch: %+v", warnActions)
	}

	if membership("creator") != "CREATOR" || membership("administrator") != "ADMINISTRATOR" || membership("kicked") != "BANNED" || membership("unknown") != "MEMBER" {
		t.Fatal("membership mapping mismatch")
	}
	if memberEvent("left", "member") != "JOINED" || memberEvent("member", "administrator") != "PROMOTED" || memberEvent("administrator", "member") != "DEMOTED" || memberEvent("restricted", "member") != "UNRESTRICTED" || memberEvent("member", "kicked") != "LEFT" || memberEvent("member", "member") != "" {
		t.Fatal("memberEvent transition mismatch")
	}
	if requiredCapability("deleteMessage") != "DELETE_MESSAGES" || requiredCapability("banChatMember") != "RESTRICT_MEMBERS" || requiredCapability("pinChatMessage") != "PIN_MESSAGES" || requiredCapability("createChatInviteLink") != "INVITE_USERS" || requiredCapability("setChatPhoto") != "CHANGE_INFO" || requiredCapability("sendMessage") != "" {
		t.Fatal("requiredCapability mismatch")
	}
}
