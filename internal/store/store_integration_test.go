package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"groupmanager/internal/model"
)

func testURL(t testing.TB, key string) string {
	t.Helper()
	v := os.Getenv(key)
	if p := os.Getenv(key + "_FILE"); p != "" {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		v = strings.TrimSpace(string(b))
	}
	return v
}
func testStore(t testing.TB) (*Store, model.Scope) {
	t.Helper()
	url := testURL(t, "TEST_DATABASE_URL")
	migration := testURL(t, "TEST_MIGRATION_DATABASE_URL")
	if url == "" || migration == "" {
		t.Skip("requires isolated PostgreSQL runtime and migrator URLs")
	}
	ctx := context.Background()
	if err := Migrate(ctx, migration); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, migration); err != nil {
		t.Fatal("second migration:", err)
	}
	s, err := Open(ctx, url, 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	sc := model.Scope{BotID: time.Now().UnixNano()%1000000000000000 + 100, ChatID: -(time.Now().UnixNano()%1000000000000000 + 100)}
	if err = s.EnsureBot(ctx, sc.BotID, "fixture"); err != nil {
		t.Fatal(err)
	}
	if err = s.Register(ctx, sc, model.User{ID: sc.BotID + 1}, "Fixture", map[string]bool{"DELETE_MESSAGES": true, "RESTRICT_MEMBERS": true}); err != nil {
		t.Fatal(err)
	}
	return s, sc
}
func TestPostgresPolicyTransactionsAndTenancy(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	p, err := s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	if p.Revision != 1 || p.ContentHash == "" {
		t.Fatalf("bad initial projection: %+v", p)
	}
	p, err = s.ChangePolicy(ctx, sc, p.OwnerID, "test:filter", func(p *model.Policy) error {
		p.Filters = append(p.Filters, model.Filter{Term: "bad", Normalized: "bad", MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Revision != 2 || len(p.Filters) != 1 {
		t.Fatal("mutation missing")
	}
	again, err := s.ChangePolicy(ctx, sc, p.OwnerID, "test:filter", func(*model.Policy) error { t.Fatal("duplicate mutation invoked"); return nil })
	if err != nil || again.Revision != 2 {
		t.Fatalf("duplicate receipt %v %+v", err, again)
	}
	_, err = s.ChangePolicy(ctx, sc, p.OwnerID, "test:rollback", func(p *model.Policy) error { p.MaxChars = 44; return errors.New("reject") })
	if err == nil {
		t.Fatal("rollback unexpectedly succeeded")
	}
	after, _ := s.LoadPolicy(ctx, sc)
	if after.MaxChars != 0 || after.Revision != 2 {
		t.Fatal("partial mutation escaped rollback")
	}
	other := model.Scope{BotID: sc.BotID, ChatID: sc.ChatID - 1}
	if err = s.Register(ctx, other, model.User{ID: p.OwnerID}, "Other", nil); err != nil {
		t.Fatal(err)
	}
	var id string
	if err = s.Pool.QueryRow(ctx, "INSERT INTO moderation.moderation_cases(bot_id,chat_id,user_id,update_id,policy_revision,decision_code) VALUES($1,$2,$3,1,1,'DELETE') RETURNING case_id::text", sc.BotID, sc.ChatID, p.OwnerID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	_, err = s.Pool.Exec(ctx, "INSERT INTO moderation.case_violations(case_id,bot_id,chat_id,checker_code,violation_type,violation_key) VALUES($1::uuid,$2,$3,'LINK','LINK','x')", id, other.BotID, other.ChatID)
	if err == nil {
		t.Fatal("cross-group case reference accepted")
	}
	var privilege bool
	if err = s.Pool.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname=current_user").Scan(&privilege); err != nil || privilege {
		t.Fatal("runtime must not be superuser", err)
	}
	_, err = s.Pool.Exec(ctx, "DELETE FROM audit.audit_events WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID)
	if err == nil {
		t.Fatal("runtime deleted audit history")
	}
}
func TestPostgresInboxOrderingFencingAndAtomicCompletion(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	b := []byte(`{"update_id":1}`)
	var wg sync.WaitGroup
	var accepted int
	var mu sync.Mutex
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, e := s.Accept(ctx, sc.BotID, 1, sc.ChatID, b)
			if e != nil {
				t.Error(e)
			}
			if ok {
				mu.Lock()
				accepted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if accepted != 1 {
		t.Fatal("duplicate acceptance", accepted)
	}
	if _, err := s.Accept(ctx, sc.BotID, 2, sc.ChatID, b); err != nil {
		t.Fatal(err)
	}
	first, err := s.ClaimInbox(ctx, "one", time.Second)
	if err != nil || first == nil || first.UpdateID != 1 {
		t.Fatalf("claim %v %+v", err, first)
	}
	if next, e := s.ClaimInbox(ctx, "two", time.Second); e != nil || next != nil {
		t.Fatalf("same group overtook first: %+v %v", next, e)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE telegram.update_inbox SET lease_until=now()-interval '1 second' WHERE bot_id=$1 AND update_id=1", sc.BotID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := s.ClaimInbox(ctx, "two", time.Minute)
	if err != nil || reclaimed == nil || reclaimed.Token == first.Token {
		t.Fatal("reclaim failed", err)
	}
	if err = s.ProcessInbox(ctx, *first, func(*Tx) error { return nil }); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("old worker was not fenced", err)
	}
	action := Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"text":"safe"}`), IdempotencyKey: "atomic:" + reclaimed.Token}
	err = s.ProcessInbox(ctx, *reclaimed, func(tx *Tx) error {
		if e := tx.EnqueueAction(ctx, action); e != nil {
			return e
		}
		return errors.New("rollback")
	})
	if err == nil {
		t.Fatal("expected rollback")
	}
	var count int
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.action_jobs WHERE idempotency_key=$1", action.IdempotencyKey).Scan(&count); err != nil || count != 0 {
		t.Fatal("action escaped rollback", err)
	}
	if err = s.ProcessInbox(ctx, *reclaimed, func(tx *Tx) error { return tx.EnqueueAction(ctx, action) }); err != nil {
		t.Fatal(err)
	}
	next, err := s.ClaimInbox(ctx, "two", time.Minute)
	if err != nil || next == nil || next.UpdateID != 2 {
		t.Fatal("ordered lane did not progress", err)
	}
}
func TestPostgresActionsAndJobs(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	a := Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"text":"fixture","_delete_after_seconds":1}`), IdempotencyKey: "unsafe:" + time.Now().Format(time.RFC3339Nano)}
	if err := s.EnqueueAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.EnqueueAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	actions, err := s.ClaimActions(ctx, "worker", time.Minute, 1)
	if err != nil || len(actions) != 1 {
		t.Fatal("claim actions", err, len(actions))
	}
	claimed := actions[0]
	n, err := s.StartAttempt(ctx, claimed)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, claimed, n, ActionOutcome{Status: "SUCCEEDED", MessageID: 55}); err != nil {
		t.Fatal(err)
	}
	var jobCount int
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM automation.scheduled_jobs WHERE idempotency_key=$1", "action-delete:"+claimed.ID).Scan(&jobCount); err != nil || jobCount != 1 {
		t.Fatal("success deletion schedule not durable", err)
	}
	a.IdempotencyKey += "unknown"
	if err = s.EnqueueAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	actions, err = s.ClaimActions(ctx, "worker", time.Minute, 1)
	if err != nil || len(actions) != 1 {
		t.Fatal(err)
	}
	unknown := actions[0]
	if _, err = s.StartAttempt(ctx, unknown); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE telegram.action_jobs SET lease_until=now()-interval '1 second' WHERE action_id=$1::uuid", unknown.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimActions(ctx, "worker", time.Minute, 1); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = s.Pool.QueryRow(ctx, "SELECT status FROM telegram.action_jobs WHERE action_id=$1::uuid", unknown.ID).Scan(&status); err != nil || status != "UNKNOWN" {
		t.Fatal("unsafe action replayed", status, err)
	}
}

func TestPostgresEngagementProjectionAndScheduledExpiry(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	p, err := s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().Add(75 * time.Millisecond)
	p, err = s.ChangePolicy(ctx, sc, p.OwnerID, "engagement-fixture", func(p *model.Policy) error {
		p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "DELETE", ExpiresAt: &expiry}
		p.Settings["WELCOME"] = json.RawMessage(`{"enabled":true,"text":"Hello !firstname","delete_after_seconds":10,"media_method":"","media_field":"","media_file_id":""}`)
		p.Settings["FORCE_ADD"] = json.RawMessage(`{"enabled":true,"required_count":2,"scope":"NEW","notification_text":"Add members","delete_after_seconds":5}`)
		p.Settings["AUTO_ANSWERS"] = json.RawMessage(`[{"trigger":"HELLO","audience":"ALL_USERS","cooldown_seconds":3,"responses":[{"text":"hi","method":"sendMessage","field":"text","file_id":""}]}]`)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var welcome WelcomeConfig
	if err = json.Unmarshal(p.Settings["WELCOME"], &welcome); err != nil || !welcome.Enabled || welcome.Text != "Hello !firstname" {
		t.Fatal("welcome projection", err)
	}
	var answers []AutoAnswer
	if err = json.Unmarshal(p.Settings["AUTO_ANSWERS"], &answers); err != nil || len(answers) != 1 || answers[0].ID == "" || answers[0].Trigger != "hello" {
		t.Fatal("AutoAnswer relational projection", err)
	}
	var opaque int
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM engagement.group_options WHERE bot_id=$1 AND chat_id=$2 AND option_code IN ('WELCOME','AUTO_ANSWERS','FORCE_ADD')", sc.BotID, sc.ChatID).Scan(&opaque); err != nil || opaque != 0 {
		t.Fatal("named config stored as opaque JSON", err)
	}
	if err = s.InTx(ctx, func(tx *Tx) error {
		u := model.User{ID: p.OwnerID + 10}
		if e := tx.MembershipEvent(ctx, sc, u, "JOINED", p.OwnerID, 5); e != nil {
			return e
		}
		return tx.MembershipEvent(ctx, sc, u, "JOINED", p.OwnerID, 5)
	}); err != nil {
		t.Fatal(err)
	}
	credit, err := s.ForceAddProgress(ctx, sc, p.OwnerID)
	if err != nil || credit != 1 {
		t.Fatal("duplicate membership credited", credit, err)
	}
	time.Sleep(100 * time.Millisecond)
	jobs, err := s.ClaimJobs(ctx, "jobs", time.Minute, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("durable expiry missing", len(jobs), err)
	}
	if err = s.ProcessJob(ctx, jobs[0], func(tx *Tx) error { return tx.RunBuiltinJob(ctx, jobs[0]) }); err != nil {
		t.Fatal(err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil || p.Locks["PHOTO"].Enabled || p.Revision != 3 {
		t.Fatal("expiry failed", p.Revision, err)
	}
	// A repeated stale execution cannot alter a newer explicit lock.
	p, err = s.ChangePolicy(ctx, sc, p.OwnerID, "relock", func(p *model.Policy) error {
		p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "DELETE"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.InTx(ctx, func(tx *Tx) error { return tx.RunBuiltinJob(ctx, jobs[0]) }); err != nil {
		t.Fatal(err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil || !p.Locks["PHOTO"].Enabled || p.Revision != 4 {
		t.Fatal("stale expiry reverted newer lock", err)
	}
}
func TestPostgresBackpressureAndActionTenant(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	s.MaxPending = 1
	if ok, err := s.Accept(ctx, sc.BotID, 1, sc.ChatID, []byte(`{"update_id":1}`)); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, err := s.Accept(ctx, sc.BotID, 1, sc.ChatID, []byte(`{"update_id":1}`)); err != nil || ok {
		t.Fatal("duplicate rejected under saturation", err)
	}
	if _, err := s.Accept(ctx, sc.BotID, 2, sc.ChatID, []byte(`{"update_id":2}`)); !errors.Is(err, ErrBackpressure) {
		t.Fatal("bounded intake failed", err)
	}
	item, err := s.ClaimInbox(ctx, "worker", time.Minute)
	if err != nil || item == nil {
		t.Fatal(err)
	}
	if err = s.ProcessInbox(ctx, *item, func(*Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Accept(ctx, sc.BotID, 2, sc.ChatID, []byte(`{"update_id":2}`)); err != nil || !ok {
		t.Fatal("capacity not released", err)
	}
	bad := Action{Scope: model.Scope{BotID: sc.BotID, ChatID: sc.ChatID - 100}, Method: "deleteMessage", Payload: json.RawMessage(`{"message_id":1}`), IdempotencyKey: "wrong-tenant:" + time.Now().String()}
	if err = s.EnqueueAction(ctx, bad); err == nil {
		t.Fatal("nonexistent action tenant accepted")
	}
	private := Action{Scope: model.Scope{BotID: sc.BotID, ChatID: sc.BotID}, Method: "sendMessage", Payload: json.RawMessage(`{"text":"private"}`), IdempotencyKey: "private:" + time.Now().String()}
	if err = s.EnqueueAction(ctx, private); err != nil {
		t.Fatal("private action should have null tenant", err)
	}
}

func TestPostgresExemptRolePersistenceAndPromotion(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	member := owner + 1
	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)

	if _, err := s.ChangePolicy(ctx, sc, owner, "exempt-grant", func(p *model.Policy) error {
		if p.Members == nil {
			p.Members = map[int64]model.Member{}
		}
		p.Members[member] = model.Member{
			Role: "EXEMPT",
			Exemptions: map[string]bool{
				"FORCE_ADD":     true,
				"FORCE_JOIN":    true,
				"MESSAGE_LIMIT": true,
			},
			ExemptionExpires: map[string]time.Time{
				"MESSAGE_LIMIT": expires,
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("persist EXEMPT member: %v", err)
	}

	loaded, err := s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatalf("reload policy after EXEMPT grant: %v", err)
	}
	m := loaded.Members[member]
	if m.Role != "EXEMPT" {
		t.Fatalf("reloaded role = %q, want EXEMPT", m.Role)
	}
	for _, feature := range []string{"FORCE_ADD", "FORCE_JOIN", "MESSAGE_LIMIT"} {
		if !m.Exemptions[feature] {
			t.Fatalf("reloaded EXEMPT member missing exemption %q: %+v", feature, m.Exemptions)
		}
	}
	if !m.ExemptionExpires["MESSAGE_LIMIT"].Equal(expires) {
		t.Fatalf("reloaded MESSAGE_LIMIT expiry = %v, want %v", m.ExemptionExpires["MESSAGE_LIMIT"], expires)
	}
	var roleCode string
	if err = s.Pool.QueryRow(ctx, "SELECT role_code FROM identity.group_role_assignments WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND revoked_at IS NULL", sc.BotID, sc.ChatID, member).Scan(&roleCode); err != nil || roleCode != "EXEMPT" {
		t.Fatalf("relational role_code = %q (err=%v), want EXEMPT", roleCode, err)
	}

	if _, err := s.ChangePolicy(ctx, sc, owner, "exempt-promote-vip", func(p *model.Policy) error {
		cur := p.Members[member]
		cur.Role = "VIP"
		cur.Exemptions = nil
		cur.ExemptionExpires = nil
		p.Members[member] = cur
		return nil
	}); err != nil {
		t.Fatalf("promote EXEMPT member to VIP: %v", err)
	}

	promoted, err := s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatalf("reload policy after VIP promotion: %v", err)
	}
	pm := promoted.Members[member]
	if pm.Role != "VIP" {
		t.Fatalf("promoted role = %q, want VIP", pm.Role)
	}
	if len(pm.Exemptions) != 0 || len(pm.ExemptionExpires) != 0 {
		t.Fatalf("promoted VIP retained stale exemptions: %+v", pm)
	}
	var activeExemptions int
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM identity.user_exemptions WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND revoked_at IS NULL", sc.BotID, sc.ChatID, member).Scan(&activeExemptions); err != nil || activeExemptions != 0 {
		t.Fatalf("active relational exemptions after promotion = %d (err=%v), want 0", activeExemptions, err)
	}
	if err = s.Pool.QueryRow(ctx, "SELECT role_code FROM identity.group_role_assignments WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND revoked_at IS NULL", sc.BotID, sc.ChatID, member).Scan(&roleCode); err != nil || roleCode != "VIP" {
		t.Fatalf("relational role_code after promotion = %q (err=%v), want VIP", roleCode, err)
	}
}

func TestPostgresFilterOverridesAndDefaultToggle(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()

	// Confirm the runtime role (tgm_app) is not a superuser.
	var isSuper bool
	if err := s.Pool.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname=current_user").Scan(&isSuper); err != nil || isSuper {
		t.Fatalf("runtime role must be non-superuser: isSuper=%v err=%v", isSuper, err)
	}

	// 1. Newly registered groups default use_default_filter to true.
	p, err := s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatalf("initial LoadPolicy: %v", err)
	}
	if p.UseDefaultFilter == nil || !*p.UseDefaultFilter || !p.DefaultFilterEnabled() {
		t.Fatalf("expected initial use_default_filter=true, got %+v", p.UseDefaultFilter)
	}
	if len(p.CustomDeny) != 0 || len(p.CustomAllow) != 0 {
		t.Fatalf("expected empty initial custom filter splits, got deny=%v allow=%v", p.CustomDeny, p.CustomAllow)
	}

	// 2. Toggle use_default_filter false -> true and verify persistence + revision bump.
	if err := s.SetUseDefaultFilter(ctx, sc, false); err != nil {
		t.Fatalf("SetUseDefaultFilter(false): %v", err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatalf("LoadPolicy after disable default filter: %v", err)
	}
	if p.UseDefaultFilter == nil || *p.UseDefaultFilter || p.DefaultFilterEnabled() {
		t.Fatalf("expected use_default_filter=false, got %v", p.UseDefaultFilter)
	}
	if p.Revision != 2 {
		t.Fatalf("expected revision=2 after toggle, got %d", p.Revision)
	}
	if err := s.SetUseDefaultFilter(ctx, sc, true); err != nil {
		t.Fatalf("SetUseDefaultFilter(true): %v", err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil || !p.DefaultFilterEnabled() || p.Revision != 3 {
		t.Fatalf("expected use_default_filter=true rev=3, got enabled=%v rev=%d err=%v", p.DefaultFilterEnabled(), p.Revision, err)
	}

	// 3. Upsert word as DENY -> verify 1 row and split into CustomDeny.
	if err := s.UpsertGroupFilterWord(ctx, sc, "BadWord", "BadWord", "DENY"); err != nil {
		t.Fatalf("UpsertGroupFilterWord DENY: %v", err)
	}
	var count int
	var dbAction string
	if err := s.Pool.QueryRow(ctx, "SELECT count(*), min(action) FROM moderation.filter_terms WHERE bot_id=$1 AND chat_id=$2 AND normalized_term=$3", sc.BotID, sc.ChatID, "badword").Scan(&count, &dbAction); err != nil || count != 1 || dbAction != "DENY" {
		t.Fatalf("expected 1 DENY row, got count=%d action=%q err=%v", count, dbAction, err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatalf("LoadPolicy after DENY upsert: %v", err)
	}
	if len(p.CustomDeny) != 1 || p.CustomDeny[0] != "badword" || len(p.CustomAllow) != 0 {
		t.Fatalf("unexpected filter split after DENY: deny=%v allow=%v", p.CustomDeny, p.CustomAllow)
	}
	if len(p.Filters) != 1 || p.Filters[0].Action != "DELETE" || !p.Filters[0].Enabled {
		t.Fatalf("expected DENY mapped to DELETE in Policy.Filters, got %+v", p.Filters)
	}

	// 4. Upsert same word as ALLOW -> flips action in place without duplicate rows.
	if err := s.UpsertGroupFilterWord(ctx, sc, "BadWord", "badword", "ALLOW"); err != nil {
		t.Fatalf("UpsertGroupFilterWord ALLOW: %v", err)
	}
	if err := s.Pool.QueryRow(ctx, "SELECT count(*), min(action) FROM moderation.filter_terms WHERE bot_id=$1 AND chat_id=$2 AND normalized_term=$3", sc.BotID, sc.ChatID, "badword").Scan(&count, &dbAction); err != nil || count != 1 || dbAction != "ALLOW" {
		t.Fatalf("expected 1 ALLOW row without duplicates, got count=%d action=%q err=%v", count, dbAction, err)
	}
	if err := s.UpsertGroupFilterWord(ctx, sc, "SecondBad", "secondbad", "DENY"); err != nil {
		t.Fatalf("UpsertGroupFilterWord second DENY: %v", err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatalf("LoadPolicy after ALLOW flip + second DENY: %v", err)
	}
	if len(p.CustomAllow) != 1 || p.CustomAllow[0] != "badword" || len(p.CustomDeny) != 1 || p.CustomDeny[0] != "secondbad" {
		t.Fatalf("unexpected filter split: deny=%v allow=%v", p.CustomDeny, p.CustomAllow)
	}

	// 5. Delete removes the row cleanly and leaves other words intact.
	if err := s.DeleteGroupFilterWord(ctx, sc, "badword"); err != nil {
		t.Fatalf("DeleteGroupFilterWord: %v", err)
	}
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM moderation.filter_terms WHERE bot_id=$1 AND chat_id=$2 AND normalized_term=$3", sc.BotID, sc.ChatID, "badword").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expected 0 rows after delete, got count=%d err=%v", count, err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatalf("LoadPolicy after delete: %v", err)
	}
	if len(p.CustomAllow) != 0 || len(p.CustomDeny) != 1 || p.CustomDeny[0] != "secondbad" {
		t.Fatalf("unexpected filter split after delete: deny=%v allow=%v", p.CustomDeny, p.CustomAllow)
	}
	// Idempotent delete on missing word does not bump revision or fail.
	revBefore := p.Revision
	if err := s.DeleteGroupFilterWord(ctx, sc, "nonexistent"); err != nil {
		t.Fatalf("idempotent DeleteGroupFilterWord: %v", err)
	}
	p, err = s.LoadPolicy(ctx, sc)
	if err != nil || p.Revision != revBefore {
		t.Fatalf("idempotent delete changed revision: got %d want %d (err=%v)", p.Revision, revBefore, err)
	}

	// 6. Database CHECK constraint rejects invalid actions even on direct SQL.
	if _, err := s.Pool.Exec(ctx, "INSERT INTO moderation.filter_terms(bot_id,chat_id,original_term,normalized_term,action) VALUES($1,$2,'x','x','BOGUS')", sc.BotID, sc.ChatID); err == nil {
		t.Fatal("expected filter_terms_action_check to reject BOGUS action")
	}
}

