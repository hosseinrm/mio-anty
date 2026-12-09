package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"groupmanager/internal/model"
	"groupmanager/internal/store"
	"groupmanager/internal/telemetry"
)

type memJobExecution struct {
	window    string
	outcome   string
	errorCode string
}

type memJobRow struct {
	job          store.Job
	occurrenceAt time.Time
	runAt        time.Time
	status       string
	leaseOwner   string
	leaseToken   string
	leaseUntil   time.Time
	executions   map[string]memJobExecution
}

// memJobStore mirrors PostgreSQL's automation.scheduled_jobs and
// automation.job_executions semantics: occurrence_at immutability,
// UNIQUE(job_id, execution_window) deduplication, lease-token fencing,
// and expired lease recovery using an injectable clock.
type memJobStore struct {
	mu       sync.Mutex
	nowFn    func() time.Time
	rows     []*memJobRow
	seq      int64
	tokenSeq int64
	claimErr error
}

func (m *memJobStore) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn().UTC()
	}
	return time.Now().UTC()
}

func (m *memJobStore) add(j store.Job) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	id := fmt.Sprintf("00000000-0000-0000-0000-%012d", m.seq)
	occ := j.RunAt.UTC().Truncate(time.Microsecond)
	j.ID = id
	j.RunAt = occ
	m.rows = append(m.rows, &memJobRow{
		job:          j,
		occurrenceAt: occ,
		runAt:        occ,
		status:       "PENDING",
		executions:   map[string]memJobExecution{},
	})
	return id
}

func (m *memJobStore) expireLease(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.job.ID == id {
			r.leaseUntil = m.now().Add(-time.Second)
		}
	}
}

func (m *memJobStore) snapshot(id string) (status string, attempts int, occ, nextRun time.Time, execs map[string]memJobExecution) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.job.ID == id {
			cp := make(map[string]memJobExecution, len(r.executions))
			for k, v := range r.executions {
				cp[k] = v
			}
			return r.status, r.job.Attempts, r.occurrenceAt, r.runAt, cp
		}
	}
	return "", 0, time.Time{}, time.Time{}, nil
}

func (m *memJobStore) ClaimJobs(ctx context.Context, worker string, lease time.Duration, limit int) ([]store.Job, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimErr != nil {
		return nil, m.claimErr
	}
	now := m.now()
	var out []store.Job
	for _, r := range m.rows {
		if len(out) >= limit {
			break
		}
		eligible := (r.status == "PENDING" || r.status == "RETRYABLE_FAILURE") && !r.runAt.After(now)
		expired := r.status == "PROCESSING" && !r.leaseUntil.After(now)
		if !eligible && !expired {
			continue
		}
		m.tokenSeq++
		r.status = "PROCESSING"
		r.job.Attempts++
		r.leaseOwner = worker
		r.leaseToken = fmt.Sprintf("job-lease-%d", m.tokenSeq)
		r.leaseUntil = now.Add(lease)
		claimed := r.job
		claimed.RunAt = r.occurrenceAt
		claimed.Token = r.leaseToken
		out = append(out, claimed)
	}
	return out, nil
}

func (m *memJobStore) ProcessJob(ctx context.Context, j store.Job, fn func(*store.Tx) error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.mu.Lock()
	var target *memJobRow
	for _, r := range m.rows {
		if r.job.ID == j.ID {
			target = r
			break
		}
	}
	if target == nil || target.status != "PROCESSING" || target.leaseToken != j.Token || !target.leaseUntil.After(m.now()) {
		m.mu.Unlock()
		return store.ErrLeaseLost
	}
	window := target.occurrenceAt.UTC().Format(time.RFC3339Nano)
	_, alreadyExecuted := target.executions[window]
	m.mu.Unlock()

	if !alreadyExecuted {
		if err := fn(nil); err != nil {
			return err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if target.status != "PROCESSING" || target.leaseToken != j.Token || !target.leaseUntil.After(m.now()) {
		return store.ErrLeaseLost
	}
	if !alreadyExecuted {
		target.executions[window] = memJobExecution{window: window, outcome: "SUCCEEDED"}
	}
	target.status = "SUCCEEDED"
	target.leaseOwner = ""
	target.leaseToken = ""
	target.leaseUntil = time.Time{}
	return nil
}

func (m *memJobStore) RetryJob(ctx context.Context, j store.Job, code string, next time.Time, terminal bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.job.ID != j.ID {
			continue
		}
		if r.status != "PROCESSING" || r.leaseToken != j.Token || !r.leaseUntil.After(m.now()) {
			return store.ErrLeaseLost
		}
		if terminal {
			r.status = "PERMANENT_FAILURE"
			window := r.occurrenceAt.UTC().Format(time.RFC3339Nano)
			if _, ok := r.executions[window]; !ok {
				r.executions[window] = memJobExecution{window: window, outcome: "PERMANENT_FAILURE", errorCode: code}
			}
		} else {
			r.status = "RETRYABLE_FAILURE"
		}
		r.runAt = next.UTC()
		r.leaseOwner = ""
		r.leaseToken = ""
		r.leaseUntil = time.Time{}
		return nil
	}
	return store.ErrLeaseLost
}

func TestClassifyJobError(t *testing.T) {
	if d := classifyJobError(store.ErrLeaseLost, 1, 10); !d.skipRetry || d.code != "lease_lost" {
		t.Fatalf("ErrLeaseLost disposition = %+v", d)
	}
	if d := classifyJobError(store.ErrPermanentJob, 1, 10); !d.terminal || d.code != "permanent_invalid_job" {
		t.Fatalf("ErrPermanentJob disposition = %+v", d)
	}
	if d := classifyJobError(store.ErrConflict, 1, 10); !d.terminal || d.code != "job_identity_conflict" {
		t.Fatalf("ErrConflict disposition = %+v", d)
	}
	if d := classifyJobError(store.ErrNotFound, 1, 10); !d.terminal || d.code != "job_scope_not_found" {
		t.Fatalf("ErrNotFound disposition = %+v", d)
	}
	if d := classifyJobError(store.ErrNotDue, 1, 10); d.terminal || !d.shortDelay || d.code != "job_not_yet_due" {
		t.Fatalf("ErrNotDue disposition = %+v", d)
	}
	if d := classifyJobError(store.ErrNotDue, 10, 10); !d.terminal || d.code != "retry_exhausted" {
		t.Fatalf("ErrNotDue exhausted disposition = %+v", d)
	}
	if d := classifyJobError(context.DeadlineExceeded, 2, 10); d.terminal || d.code != "job_timeout" {
		t.Fatalf("DeadlineExceeded disposition = %+v", d)
	}
	if d := classifyJobError(errors.New("transient db blip"), 3, 3); !d.terminal || d.code != "retry_exhausted" {
		t.Fatalf("exhausted transient disposition = %+v", d)
	}
}

func TestSchedulerOccurrenceDeduplicationAndRestartRecovery(t *testing.T) {
	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	now := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	sc := model.Scope{BotID: 100, ChatID: -1001}
	js := &memJobStore{nowFn: now}
	dueAt := curTime.Add(5 * time.Second)
	id := js.add(store.Job{
		Scope:          sc,
		Type:           "DELETE_MESSAGE",
		Payload:        json.RawMessage(`{"chat_id":-1001,"message_id":77}`),
		RunAt:          dueAt,
		IdempotencyKey: "sched:del:77",
	})

	// Before dueAt, nothing should be claimed.
	if claimed, err := js.ClaimJobs(context.Background(), "w1", 30*time.Second, 1); err != nil || len(claimed) != 0 {
		t.Fatalf("claimed future job prematurely: %+v %v", claimed, err)
	}

	// Advance fake clock to dueAt; worker 1 claims then crashes (lease expires before completion).
	advance(5 * time.Second)
	first, err := js.ClaimJobs(context.Background(), "w1", 30*time.Second, 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("expected claim at dueAt: %+v %v", first, err)
	}
	js.expireLease(id)

	// Stale worker 1 must be fenced out on both ProcessJob and RetryJob.
	if err := js.ProcessJob(context.Background(), first[0], func(*store.Tx) error { return nil }); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale ProcessJob = %v, want ErrLeaseLost", err)
	}
	if err := js.RetryJob(context.Background(), first[0], "TIMEOUT", now().Add(time.Second), false); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale RetryJob = %v, want ErrLeaseLost", err)
	}

	// Restarted worker 2 reclaims and fails once transiently; verify occurrence_at does not drift.
	second, err := js.ClaimJobs(context.Background(), "w2", 30*time.Second, 1)
	if err != nil || len(second) != 1 || second[0].Token == first[0].Token {
		t.Fatalf("reclaim failed: %+v %v", second, err)
	}
	if err := js.RetryJob(context.Background(), second[0], "TRANSIENT", now().Add(2*time.Second), false); err != nil {
		t.Fatalf("RetryJob transient: %v", err)
	}
	st, attempts, occ, nextRun, execs := js.snapshot(id)
	if st != "RETRYABLE_FAILURE" || attempts != 2 || !occ.Equal(dueAt) || !nextRun.Equal(now().Add(2*time.Second)) || len(execs) != 0 {
		t.Fatalf("retry state mismatch: st=%s attempts=%d occ=%v next=%v execs=%+v", st, attempts, occ, nextRun, execs)
	}

	// Advance fake clock past backoff; worker 3 completes cleanly and records exactly one execution window.
	advance(2 * time.Second)
	var runs atomic.Int32
	metrics := &telemetry.Metrics{}
	rt := &Runtime{
		Jobs:        js,
		Metrics:     metrics,
		Now:         now,
		JobIdlePoll: 5 * time.Millisecond,
		JobExecutor: func(ctx context.Context, tx *store.Tx, j store.Job) error {
			if !j.RunAt.Equal(dueAt) {
				t.Errorf("logical occurrence_at drifted: got %v want %v", j.RunAt, dueAt)
			}
			runs.Add(1)
			return nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.jobLoop(ctx)
	}()
	waitUntil(t, 2*time.Second, func() bool {
		status, _, _, _, _ := js.snapshot(id)
		return status == "SUCCEEDED"
	})
	cancel()
	<-done

	if runs.Load() != 1 {
		t.Fatalf("handler executions = %d, want 1", runs.Load())
	}
	st, _, _, _, execs = js.snapshot(id)
	if st != "SUCCEEDED" || len(execs) != 1 {
		t.Fatalf("completed job state mismatch: st=%s execs=%+v", st, execs)
	}
}

func TestSchedulerRetryBackoffNotDueAndPermanentFailure(t *testing.T) {
	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	now := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	sc := model.Scope{BotID: 100, ChatID: -1002}
	js := &memJobStore{nowFn: now}
	notDueID := js.add(store.Job{Scope: sc, Type: "EXPIRE_ROLE", Payload: json.RawMessage(`{}`), RunAt: curTime, IdempotencyKey: "k-notdue"})
	permID := js.add(store.Job{Scope: sc, Type: "DELETE_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: curTime, IdempotencyKey: "k-perm"})
	exhaustID := js.add(store.Job{Scope: sc, Type: "UNPIN_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: curTime, IdempotencyKey: "k-exhaust"})

	var notDueCalls atomic.Int32
	metrics := &telemetry.Metrics{}
	rt := &Runtime{
		Jobs:           js,
		Metrics:        metrics,
		Now:            now,
		RandFloat:      func() float64 { return 0.5 },
		JobMaxAttempts: 2,
		JobExecutor: func(ctx context.Context, tx *store.Tx, j store.Job) error {
			switch j.ID {
			case notDueID:
				if notDueCalls.Add(1) == 1 {
					return store.ErrNotDue
				}
				return nil
			case permID:
				return store.ErrPermanentJob
			default:
				return errors.New("db lock timeout")
			}
		},
	}

	// Process all 3 initial claims deterministically.
	for i := 0; i < 3; i++ {
		claimed, err := js.ClaimJobs(context.Background(), "w1", 30*time.Second, 1)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("claim %d failed: %+v %v", i, claimed, err)
		}
		rt.executeJob(context.Background(), js, claimed[0])
	}

	stPerm, attPerm, _, _, execPerm := js.snapshot(permID)
	if stPerm != "PERMANENT_FAILURE" || attPerm != 1 || len(execPerm) != 1 {
		t.Fatalf("permanent job should fail immediately on attempt 1: st=%s att=%d exec=%+v", stPerm, attPerm, execPerm)
	}
	stNotDue, _, _, nextNotDue, _ := js.snapshot(notDueID)
	if stNotDue != "RETRYABLE_FAILURE" || !nextNotDue.Equal(curTime.Add(minBackoffDelay)) {
		t.Fatalf("ErrNotDue should reschedule with short delay: st=%s next=%v", stNotDue, nextNotDue)
	}
	stExh, attExh, _, nextExh, _ := js.snapshot(exhaustID)
	if stExh != "RETRYABLE_FAILURE" || attExh != 1 || !nextExh.After(curTime) {
		t.Fatalf("transient error should retry: st=%s att=%d next=%v", stExh, attExh, nextExh)
	}

	// Advance fake clock past backoff and run second pass.
	advance(5 * time.Second)
	for i := 0; i < 2; i++ {
		claimed, err := js.ClaimJobs(context.Background(), "w1", 30*time.Second, 1)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("second pass claim %d failed: %+v %v", i, claimed, err)
		}
		rt.executeJob(context.Background(), js, claimed[0])
	}

	stNotDue, _, _, _, _ = js.snapshot(notDueID)
	if stNotDue != "SUCCEEDED" {
		t.Fatalf("notDue job did not succeed after clock advance: %s", stNotDue)
	}
	stExh, attExh, _, _, execExh := js.snapshot(exhaustID)
	if stExh != "PERMANENT_FAILURE" || attExh != 2 || len(execExh) != 1 {
		t.Fatalf("exhausted job should reach PERMANENT_FAILURE at maxAttempts: st=%s att=%d exec=%+v", stExh, attExh, execExh)
	}

	rec := httptest.NewRecorder()
	metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{"scheduler_executions_total 1", "scheduler_permanent_failures_total 2", "scheduler_failures_total 4"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing metric %q in:\n%s", want, body)
		}
	}
}

func TestSchedulerPolicyRefreshOnExpiryAndPanicContainment(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1003}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	js := &memJobStore{nowFn: func() time.Time { return now }}
	roleID := js.add(store.Job{Scope: sc, Type: "EXPIRE_ROLE", Payload: json.RawMessage(`{}`), RunAt: now, IdempotencyKey: "k-role"})
	lockID := js.add(store.Job{Scope: sc, Type: "UNLOCK_LOCK", Payload: json.RawMessage(`{}`), RunAt: now, IdempotencyKey: "k-lock"})
	delID := js.add(store.Job{Scope: sc, Type: "DELETE_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: now, IdempotencyKey: "k-del"})
	panicID := js.add(store.Job{Scope: sc, Type: "EXPIRE_RESTRICTION", Payload: json.RawMessage(`{}`), RunAt: now, IdempotencyKey: "k-panic"})

	var refreshed []model.Scope
	metrics := &telemetry.Metrics{}
	rt := &Runtime{
		Jobs:    js,
		Metrics: metrics,
		Now:     func() time.Time { return now },
		PolicyRefresher: func(ctx context.Context, got model.Scope) error {
			refreshed = append(refreshed, got)
			return nil
		},
		JobExecutor: func(ctx context.Context, tx *store.Tx, j store.Job) error {
			if j.ID == panicID {
				panic("simulated scheduler bug")
			}
			return nil
		},
	}

	for _, expectedID := range []string{roleID, lockID, delID, panicID} {
		claimed, err := js.ClaimJobs(context.Background(), "w1", 30*time.Second, 1)
		if err != nil || len(claimed) != 1 || claimed[0].ID != expectedID {
			t.Fatalf("unexpected claim: %+v %v (want %s)", claimed, err, expectedID)
		}
		rt.executeJob(context.Background(), js, claimed[0])
	}

	if len(refreshed) != 2 || refreshed[0] != sc || refreshed[1] != sc {
		t.Fatalf("PolicyRefresher calls = %+v, want 2 calls for %+v", refreshed, sc)
	}
	stPanic, _, _, _, _ := js.snapshot(panicID)
	if stPanic != "RETRYABLE_FAILURE" {
		t.Fatalf("panicked job status = %s, want RETRYABLE_FAILURE", stPanic)
	}
	rec := httptest.NewRecorder()
	metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "scheduler_panics_total 1") {
		t.Fatalf("expected scheduler_panics_total 1 in:\n%s", rec.Body.String())
	}
}

func TestSchedulerGracefulDrainAndLeaseFencing(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1004}
	js := &memJobStore{}
	drainID := js.add(store.Job{Scope: sc, Type: "DELETE_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: time.Now().UTC().Add(-time.Second), IdempotencyKey: "drain-job"})

	started := make(chan struct{})
	release := make(chan struct{})
	rt := &Runtime{
		Jobs:        js,
		JobIdlePoll: 5 * time.Millisecond,
		JobTimeout:  2 * time.Second,
		JobExecutor: func(ctx context.Context, tx *store.Tx, j store.Job) error {
			close(started)
			<-release
			return nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.jobLoop(ctx)
	}()
	<-started
	if rt.JobInFlight() != 1 {
		t.Fatalf("JobInFlight = %d, want 1", rt.JobInFlight())
	}
	cancel()
	select {
	case <-done:
		t.Fatal("jobLoop exited before in-flight job completed")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("jobLoop did not exit after in-flight job completed")
	}
	if rt.JobInFlight() != 0 {
		t.Fatalf("JobInFlight after drain = %d, want 0", rt.JobInFlight())
	}
	st, _, _, _, _ := js.snapshot(drainID)
	if st != "SUCCEEDED" {
		t.Fatalf("drained job status = %s, want SUCCEEDED", st)
	}

	// Verify ErrLeaseLost increments scheduler_lease_lost_total without calling RetryJob.
	metrics := &telemetry.Metrics{}
	staleID := js.add(store.Job{Scope: sc, Type: "DELETE_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: time.Now().UTC().Add(-time.Second), IdempotencyKey: "stale-job"})
	claimed, err := js.ClaimJobs(context.Background(), "w1", time.Minute, 1)
	if err != nil || len(claimed) != 1 || claimed[0].ID != staleID {
		t.Fatalf("claim stale job: %+v %v", claimed, err)
	}
	js.expireLease(staleID)
	rt2 := &Runtime{Jobs: js, Metrics: metrics}
	rt2.executeJob(context.Background(), js, claimed[0])
	rec := httptest.NewRecorder()
	metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "scheduler_lease_lost_total 1") {
		t.Fatalf("expected scheduler_lease_lost_total 1 in:\n%s", rec.Body.String())
	}
}
