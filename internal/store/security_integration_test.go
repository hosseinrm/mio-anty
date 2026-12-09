package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"groupmanager/internal/model"
)

func TestPostgresActionTargetsConflictAndPrivateExpiry(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	other := model.Scope{BotID: sc.BotID, ChatID: sc.ChatID - 1}
	if err := s.Register(ctx, other, model.User{ID: sc.BotID + 1}, "Other", nil); err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("target:%d", sc.BotID)
	payload := func(chat, user int64) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"chat_id": chat, "user_id": user})
		return b
	}
	a := Action{Scope: sc, UserID: sc.BotID + 2, Method: "banChatMember", Payload: payload(other.ChatID, sc.BotID+2), IdempotencyKey: key, SafeRetry: true}
	if err := s.EnqueueAction(ctx, a); err == nil {
		t.Fatal("foreign group target accepted")
	}
	a.Payload = payload(sc.ChatID, sc.BotID+3)
	if err := s.EnqueueAction(ctx, a); err == nil {
		t.Fatal("foreign user target accepted")
	}
	a.Payload = payload(sc.ChatID, a.UserID)
	if err := s.EnqueueAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.EnqueueAction(ctx, a); err != nil {
		t.Fatal("same operation must deduplicate", err)
	}
	a.Payload = payload(sc.ChatID, sc.BotID+3)
	a.UserID++
	if err := s.EnqueueAction(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal("changed user must conflict", err)
	}
	a.UserID--
	a.Payload = payload(other.ChatID, a.UserID)
	a.Scope = other
	if err := s.EnqueueAction(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal("changed tenant must conflict", err)
	}
	privateBody, _ := json.Marshal(map[string]any{"chat_id": sc.BotID + 1, "text": "Private", "_delete_after_seconds": 1})
	private := Action{Scope: sc, Method: "sendMessage", Payload: privateBody, IdempotencyKey: key + ":private"}
	if err := s.EnqueueAction(ctx, private); err != nil {
		t.Fatal(err)
	}
	// Change a meaningful option explicitly, independent of JSON key ordering.
	private.Payload, _ = json.Marshal(map[string]any{"chat_id": sc.BotID + 1, "text": "Private", "_delete_after_seconds": 2})
	if err := s.EnqueueAction(ctx, private); !errors.Is(err, ErrConflict) {
		t.Fatal("changed retention option must conflict", err)
	}
	actions, err := s.ClaimActions(ctx, "worker", time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	var claimed Action
	for _, a := range actions {
		if a.Method == "sendMessage" {
			claimed = a
		}
	}
	if claimed.ID == "" {
		t.Fatal("private panel was not claimed")
	}
	n, err := s.StartAttempt(ctx, claimed)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, claimed, n, ActionOutcome{Status: "SUCCEEDED", MessageID: 88}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE automation.scheduled_jobs SET run_at=now()-interval '1 second' WHERE bot_id=$1", sc.BotID); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.ClaimJobs(ctx, "job", time.Minute, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, len(jobs))
	}
	if err = s.ProcessJob(ctx, jobs[0], func(tx *Tx) error { return tx.RunBuiltinJob(ctx, jobs[0]) }); err != nil {
		t.Fatal("private timed deletion failed", err)
	}
	var destination int64
	if err = s.Pool.QueryRow(ctx, "SELECT (payload->>'chat_id')::bigint FROM telegram.action_jobs WHERE idempotency_key=$1", "job:"+jobs[0].ID).Scan(&destination); err != nil || destination != sc.BotID+1 {
		t.Fatal(destination, err)
	}
}

func TestPostgresOwnedStickerPackConfirmedLifecycle(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	name := fmt.Sprintf("fixture_%d_by_fixturebot", sc.BotID)
	spec := StickerSpec{FileID: "fixture-file-1", UniqueID: "fixture-unique-1", Format: "static", Emoji: "🙂"}
	if _, err := s.RequestPackOperation(ctx, sc, owner+10, "denied", "CREATE", name, spec); !errors.Is(err, ErrPackInput) {
		t.Fatal("regular actor created pack", err)
	}
	actions, err := s.RequestPackOperation(ctx, sc, owner, "create", "CREATE", name, spec)
	if err != nil || len(actions) != 1 {
		t.Fatal(err, len(actions))
	}
	packs, err := s.ListPacks(ctx, sc.BotID, owner)
	if err != nil || len(packs) != 1 || packs[0].Status != "CREATING" {
		t.Fatal("unconfirmed pack active", packs, err)
	}
	if _, err = s.RequestPackOperation(ctx, sc, owner, "pending-add", "ADD", name, spec); !errors.Is(err, ErrPackPending) {
		t.Fatal("concurrent pack request accepted", err)
	}
	as, err := s.ClaimActions(ctx, "pack", time.Minute, 10)
	if err != nil || len(as) != 1 || as[0].SafeRetry {
		t.Fatal(err, as)
	}
	n, err := s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED"}); err != nil {
		t.Fatal(err)
	}
	packs, err = s.ListPacks(ctx, sc.BotID, owner)
	if err != nil || packs[0].Status != "ACTIVE" {
		t.Fatal(packs, err)
	}
	var count int
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM engagement.sticker_pack_items WHERE pack_id=$1::uuid", packs[0].ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("confirmed item missing", count, err)
	}
	if duplicate, err := s.RequestPackOperation(ctx, sc, owner, "create", "CREATE", name, spec); err != nil || len(duplicate) != 0 {
		t.Fatal("duplicate create repeated", err)
	}
	if _, err = s.RequestPackOperation(ctx, sc, owner+10, "foreign-delete", "DELETE_PACK", name, StickerSpec{}); !errors.Is(err, ErrPackInput) {
		t.Fatal("foreign user deleted pack", err)
	}
	spec.FileID = "photo-source"
	spec.UniqueID = ""
	spec.Photo = true
	if _, err = s.RequestPackOperation(ctx, sc, owner, "photo-add", "ADD", name, spec); err != nil {
		t.Fatal(err)
	}
	as, err = s.ClaimActions(ctx, "photo", time.Minute, 1)
	if err != nil || len(as) != 1 {
		t.Fatal(err)
	}
	var wire struct {
		Sticker struct {
			Photo bool `json:"_source_photo"`
		} `json:"sticker"`
	}
	if err = json.Unmarshal(as[0].Payload, &wire); err != nil || !wire.Sticker.Photo {
		t.Fatal("photo conversion marker missing from nested InputSticker", err)
	}
	n, err = s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED"}); err == nil {
		t.Fatal("photo added with invented file identity")
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED", StickerFileID: "converted-file", StickerUniqueID: "converted-unique"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM engagement.sticker_pack_items WHERE pack_id=$1::uuid AND telegram_file_id='converted-file' AND file_unique_id='converted-unique'", packs[0].ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("uploaded identity not persisted", count, err)
	}
	if _, err = s.RequestPackOperation(ctx, sc, owner, "delete-pack", "DELETE_PACK", name, StickerSpec{}); err != nil {
		t.Fatal(err)
	}
	as, err = s.ClaimActions(ctx, "delete", time.Minute, 1)
	if err != nil || len(as) != 1 {
		t.Fatal(err)
	}
	n, err = s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED"}); err != nil {
		t.Fatal(err)
	}
	packs, err = s.ListPacks(ctx, sc.BotID, owner)
	if err != nil || packs[0].Status != "DISABLED" {
		t.Fatal("pack not retired after confirmed delete", packs, err)
	}
}

func TestPostgresUnknownStickerPackNeverReplayed(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	name := fmt.Sprintf("unknown_%d_by_fixturebot", sc.BotID)
	if _, err := s.RequestPackOperation(ctx, sc, owner, "unknown-create", "CREATE", name, StickerSpec{FileID: "file", UniqueID: "unique", Format: "static", Emoji: "🙂"}); err != nil {
		t.Fatal(err)
	}
	as, err := s.ClaimActions(ctx, "worker", time.Minute, 1)
	if err != nil || len(as) != 1 {
		t.Fatal(err)
	}
	if _, err = s.StartAttempt(ctx, as[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE telegram.action_jobs SET lease_until=now()-interval '1 second' WHERE action_id=$1::uuid", as[0].ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ClaimActions(ctx, "recovery", time.Minute, 1); err != nil || len(got) != 0 {
		t.Fatal("unsafe pack action replayed", got, err)
	}
	packs, err := s.ListPacks(ctx, sc.BotID, owner)
	if err != nil || len(packs) != 1 || packs[0].Status != "UNKNOWN" {
		t.Fatal("lost pack result not protected", packs, err)
	}
	if _, err = s.RequestPackOperation(ctx, sc, owner, "after-unknown", "ADD", name, StickerSpec{FileID: "file2", UniqueID: "unique2", Format: "static", Emoji: "🙂"}); !errors.Is(err, ErrPackPending) {
		t.Fatal("unknown pack accepted new mutation", err)
	}
}

func TestPostgresExpiredLeasesAndJobIdentity(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	if _, err := s.Accept(ctx, sc.BotID, 1, sc.ChatID, []byte(`{"update_id":1}`)); err != nil {
		t.Fatal(err)
	}
	item, err := s.ClaimInbox(ctx, "worker", time.Minute)
	if err != nil || item == nil {
		t.Fatal(err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE telegram.update_inbox SET lease_until=now()-interval '1 second' WHERE bot_id=$1", sc.BotID); err != nil {
		t.Fatal(err)
	}
	if err = s.RetryInbox(ctx, *item, "FAIL", time.Now(), true); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("expired retry changed quota", err)
	}
	stats, err := s.QueueStats(ctx)
	if err != nil || stats.InboxPending != 1 {
		t.Fatal(stats, err)
	}
	j := Job{Scope: sc, Type: "DELETE_MESSAGE", Payload: json.RawMessage(fmt.Sprintf(`{"chat_id":%d,"message_id":1}`, sc.ChatID)), RunAt: time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond), IdempotencyKey: fmt.Sprintf("job:%d", sc.BotID)}
	if err = s.PutJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err = s.PutJob(ctx, j); err != nil {
		t.Fatal("duplicate job", err)
	}
	changed := j
	changed.Type = "UNPIN_MESSAGE"
	if err = s.PutJob(ctx, changed); !errors.Is(err, ErrConflict) {
		t.Fatal("job type collision", err)
	}
	jobs, err := s.ClaimJobs(ctx, "job", time.Minute, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	if err = s.RetryJob(ctx, jobs[0], "BACKOFF", time.Now().Add(-time.Second), false); err != nil {
		t.Fatal(err)
	}
	if err = s.PutJob(ctx, j); err != nil {
		t.Fatal("retry changed logical occurrence", err)
	}
	jobs, err = s.ClaimJobs(ctx, "job2", time.Minute, 1)
	if err != nil || len(jobs) != 1 || !jobs[0].RunAt.Equal(j.RunAt) {
		t.Fatal("occurrence identity drift", err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE automation.scheduled_jobs SET lease_until=now()-interval '1 second' WHERE job_id=$1::uuid", jobs[0].ID); err != nil {
		t.Fatal(err)
	}
	if err = s.RetryJob(ctx, jobs[0], "EXPIRED", time.Now(), true); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("expired job retry accepted", err)
	}
	a := Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"text":"unsafe"}`), IdempotencyKey: fmt.Sprintf("unsafe-expired:%d", sc.BotID)}
	if err = s.EnqueueAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	as, err := s.ClaimActions(ctx, "action", time.Minute, 1)
	if err != nil || len(as) != 1 {
		t.Fatal(err)
	}
	n, err := s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.StartAttempt(ctx, as[0]); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("duplicate attempt start accepted", err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE telegram.action_jobs SET lease_until=now()-interval '1 second' WHERE action_id=$1::uuid", as[0].ID); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED"}); !errors.Is(err, ErrLeaseLost) {
		t.Fatal("expired action completion accepted", err)
	}
	if as, err = s.ClaimActions(ctx, "recovery", time.Minute, 1); err != nil || len(as) != 0 {
		t.Fatal("unsafe replayed", err)
	}
}

func TestPostgresRestrictionSupersessionAndKickOrder(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	target := owner + 1
	if _, err := s.CommandModeration(ctx, sc, owner, target, "ban-original", "BAN", 0); err != nil {
		t.Fatal(err)
	}
	as, err := s.ClaimActions(ctx, "worker", time.Minute, 10)
	if err != nil || len(as) != 1 {
		t.Fatal(err, len(as))
	}
	n, err := s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "RETRYABLE_FAILURE", RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CommandModeration(ctx, sc, owner, target, "unban-new", "UNBAN", 0); err != nil {
		t.Fatal(err)
	}
	as, err = s.ClaimActions(ctx, "worker2", time.Minute, 10)
	if err != nil || len(as) != 1 || as[0].Method != "unbanChatMember" {
		t.Fatal("superseded ban blocked/overtook unban", err, as)
	}
	var status string
	if err = s.Pool.QueryRow(ctx, "SELECT status FROM telegram.action_jobs WHERE bot_id=$1 AND action_type='banChatMember'", sc.BotID).Scan(&status); err != nil || status != "CANCELLED" {
		t.Fatal(status, err)
	}
	var restrictionStatus string
	var revokedAt *time.Time
	if err = s.Pool.QueryRow(ctx, "SELECT status,revoked_at FROM moderation.member_restrictions WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND restriction_type='BAN'", sc.BotID, sc.ChatID, target).Scan(&restrictionStatus, &revokedAt); err != nil || restrictionStatus != "REVOKING" || revokedAt != nil {
		t.Fatalf("expected REVOKING before Telegram confirmation, got status=%q revokedAt=%v err=%v", restrictionStatus, revokedAt, err)
	}
	n, err = s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Pool.QueryRow(ctx, "SELECT status,revoked_at FROM moderation.member_restrictions WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND restriction_type='BAN'", sc.BotID, sc.ChatID, target).Scan(&restrictionStatus, &revokedAt); err != nil || restrictionStatus != "REVOKED" || revokedAt == nil {
		t.Fatalf("expected REVOKED after Telegram confirmation, got status=%q revokedAt=%v err=%v", restrictionStatus, revokedAt, err)
	}
	if _, err = s.CommandModeration(ctx, sc, owner, target, "kick", "KICK", 0); err != nil {
		t.Fatal(err)
	}
	as, err = s.ClaimActions(ctx, "kick", time.Minute, 10)
	if err != nil || len(as) != 1 || as[0].Method != "banChatMember" {
		t.Fatal("kick initial order", err, as)
	}
	if next, e := s.ClaimActions(ctx, "parallel", time.Minute, 10); e != nil || len(next) != 0 {
		t.Fatal("kick unban overtook leased ban", e, next)
	}
	n, err = s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED"}); err != nil {
		t.Fatal(err)
	}
	as, err = s.ClaimActions(ctx, "kick", time.Minute, 10)
	if err != nil || len(as) != 1 || as[0].Method != "unbanChatMember" {
		t.Fatal("kick unban missing", err, as)
	}
}

func TestPostgresEncryptedLinksAndConfirmedActionResult(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	const link = "https://t.me/+synthetic_private_fixture"
	if err := s.SetGroupLink(ctx, sc, owner, "no-key", link); !errors.Is(err, ErrEncryptionUnavailable) {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{17}, 32)
	if err := s.SetEncryptionKey(key); err != nil {
		t.Fatal(err)
	}
	key[0] = 99
	if err := s.SetEncryptionKey(key); !errors.Is(err, ErrConflict) {
		t.Fatal("mutable encryption key accepted", err)
	}
	if err := s.SetGroupLink(ctx, sc, owner, "set", link); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetGroupLink(ctx, sc, owner)
	if err != nil || got != link {
		t.Fatal(got, err)
	}
	if _, err = s.GetGroupLink(ctx, sc, owner+100); err == nil {
		t.Fatal("unauthorized link read")
	}
	var encrypted []byte
	if err = s.Pool.QueryRow(ctx, "SELECT encrypted_invite_link FROM engagement.group_links WHERE bot_id=$1 AND chat_id=$2 AND is_primary", sc.BotID, sc.ChatID).Scan(&encrypted); err != nil || bytes.Contains(encrypted, []byte(link)) {
		t.Fatal("plaintext link persisted", err)
	}
	if _, err = decryptLink(s.getEncryption(), model.Scope{BotID: sc.BotID, ChatID: sc.ChatID - 1}, encrypted); err == nil {
		t.Fatal("ciphertext accepted in foreign tenant")
	}
	p, err := s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	if bytes.Contains(b, []byte(link)) {
		t.Fatal("sensitive link entered snapshot")
	}
	body, _ := json.Marshal(map[string]any{"chat_id": sc.ChatID, "_actor_user_id": owner, "_reply_chat_id": owner})
	a := Action{Scope: sc, Method: "createChatInviteLink", Payload: body, IdempotencyKey: fmt.Sprintf("create-link:%d", sc.BotID)}
	if err = s.EnqueueAction(ctx, a); err != nil {
		t.Fatal(err)
	}
	as, err := s.ClaimActions(ctx, "create", time.Minute, 10)
	if err != nil || len(as) != 1 {
		t.Fatal(err, len(as))
	}
	n, err := s.StartAttempt(ctx, as[0])
	if err != nil {
		t.Fatal(err)
	}
	newLink := link + "2"
	if err = s.FinishAction(ctx, as[0], n, ActionOutcome{Status: "SUCCEEDED", InviteLink: newLink}); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetGroupLink(ctx, sc, owner)
	if err != nil || got != newLink {
		t.Fatal("confirmed result not stored", got, err)
	}
	var stored []byte
	if err = s.Pool.QueryRow(ctx, "SELECT payload FROM telegram.action_jobs WHERE idempotency_key=$1", "invite-result:"+as[0].ID).Scan(&stored); err != nil || bytes.Contains(stored, []byte(newLink)) {
		t.Fatal("response queue leaked invite", err)
	}
	as, err = s.ClaimActions(ctx, "reply", time.Minute, 1)
	if err != nil || len(as) != 1 || !bytes.Contains(as[0].Payload, []byte(newLink)) {
		t.Fatal("encrypted reply not hydrated", err, as)
	}
	if err = s.DeleteGroupLink(ctx, sc, owner, "delete"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetGroupLink(ctx, sc, owner); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted link accessible", err)
	}
}

func TestPostgresSelfProfileDeletionAndRuntimeIntegrity(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	if err := s.CheckRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, testURL(t, "TEST_MIGRATION_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if err = s.UpsertUser(ctx, model.User{ID: owner + 1}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []int64{owner, owner + 1} {
		if _, err = admin.Exec(ctx, `INSERT INTO profile.bot_user_profile_attributes(bot_id,user_id,attribute_code,encrypted_value,encryption_key_version,consented_at,created_by) VALUES($1,$2,'ASL','\x010203',1,now(),$2)`, sc.BotID, u); err != nil {
			t.Fatal(err)
		}
		if _, err = admin.Exec(ctx, `INSERT INTO profile.group_user_profile_attributes(bot_id,chat_id,user_id,attribute_code,encrypted_value,encryption_key_version,consented_at,created_by) VALUES($1,$2,$3,'GLOBAL_ASL','\x010203',1,now(),$3)`, sc.BotID, sc.ChatID, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Pool.Exec(ctx, "SELECT * FROM profile.bot_user_profile_attributes"); err == nil {
		t.Fatal("runtime can read private profile")
	}
	n, err := s.DeleteOwnASL(ctx, sc.BotID, owner)
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	var left int
	if err = admin.QueryRow(ctx, "SELECT count(*) FROM profile.bot_user_profile_attributes WHERE bot_id=$1", sc.BotID).Scan(&left); err != nil || left != 1 {
		t.Fatal("deletion affected foreign subject", left, err)
	}
	if n, err = s.DeleteOwnASL(ctx, sc.BotID, owner); err != nil || n != 0 {
		t.Fatal("repeat deletion not idempotent", n, err)
	}
	if err = s.AuditDenied(ctx, sc, owner, "MANAGE_GROUP"); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresInboxOriginRepliesAndAtomicGroupPermissions(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	unregistered := sc.ChatID - 99
	if _, err := s.Accept(ctx, sc.BotID, 1, unregistered, []byte(`{"update_id":1}`)); err != nil {
		t.Fatal(err)
	}
	item, err := s.ClaimInbox(ctx, "setup", time.Minute)
	if err != nil || item == nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"chat_id": unregistered, "text": "Group ID"})
	a := Action{Scope: model.Scope{BotID: sc.BotID}, Method: "sendMessage", Payload: body, IdempotencyKey: fmt.Sprintf("origin:%d", sc.BotID)}
	if err = s.EnqueueAction(ctx, a); err == nil {
		t.Fatal("unbound unregistered reply accepted")
	}
	if err = s.ProcessInbox(ctx, *item, func(tx *Tx) error { return tx.EnqueueAction(ctx, a) }); err != nil {
		t.Fatal("origin reply rejected", err)
	}
	p, err := s.ChangePolicy(ctx, sc, owner, "lock-group", func(p *model.Policy) error {
		p.Locks["GROUP"] = model.Lock{Enabled: true, Action: "DELETE", Parameters: json.RawMessage(`{"previous_permissions":{"can_send_messages":true,"can_send_photos":true}}`)}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var actions int
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.action_jobs WHERE bot_id=$1 AND action_type='setChatPermissions'", sc.BotID).Scan(&actions); err != nil || actions != 1 {
		t.Fatal("policy committed without action", actions, err)
	}
	p, err = s.ChangePolicy(ctx, sc, owner, "unlock-group", func(p *model.Policy) error {
		l := p.Locks["GROUP"]
		l.Enabled = false
		p.Locks["GROUP"] = l
		return nil
	})
	if err != nil || p.Revision != 3 {
		t.Fatal(err)
	}
	if err = s.Pool.QueryRow(ctx, "SELECT count(*) FROM telegram.action_jobs WHERE bot_id=$1 AND action_type='setChatPermissions'", sc.BotID).Scan(&actions); err != nil || actions != 2 {
		t.Fatal("unlock intent missing", actions, err)
	}
	if _, err = s.Pool.Exec(ctx, "UPDATE runtime.policy_outbox SET status='SUPERSEDED' WHERE bot_id=$1", sc.BotID); err != nil {
		t.Fatal(err)
	}
	stats, err := s.QueueStats(ctx)
	if err != nil || stats.PolicyOutboxPending != 0 || stats.OldestPolicyOutboxSeconds != 0 {
		t.Fatal("superseded policy counted pending", stats, err)
	}
}

func TestPostgresOverlayExpirySurvivesPolicyMutation(t *testing.T) {
	s, sc := testStore(t)
	ctx := context.Background()
	owner := sc.BotID + 1
	user := owner + 1
	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	p, err := s.ChangePolicy(ctx, sc, owner, "temporary-overlays", func(p *model.Policy) error {
		p.Members[user] = model.Member{Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_LOCKS": true}, PermissionExpires: map[string]time.Time{"MANAGE_LOCKS": expires}, Exemptions: map[string]bool{"MESSAGE_LIMIT": true}, ExemptionExpires: map[string]time.Time{"MESSAGE_LIMIT": expires}, Restrictions: map[string]bool{"PHOTO": true}, RestrictionExpires: map[string]time.Time{"PHOTO": expires}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Members[user].PermissionExpires["MANAGE_LOCKS"].Equal(expires) || !p.Members[user].ExemptionExpires["MESSAGE_LIMIT"].Equal(expires) || !p.Members[user].RestrictionExpires["PHOTO"].Equal(expires) {
		t.Fatal("expiry lost on initial persistence")
	}
	p, err = s.ChangePolicy(ctx, sc, owner, "unrelated-setting", func(p *model.Policy) error { p.MaxChars = 200; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !p.Members[user].PermissionExpires["MANAGE_LOCKS"].Equal(expires) || !p.Members[user].ExemptionExpires["MESSAGE_LIMIT"].Equal(expires) || !p.Members[user].RestrictionExpires["PHOTO"].Equal(expires) {
		t.Fatal("unrelated policy change made temporary overlay permanent")
	}
	var actual time.Time
	if err = s.Pool.QueryRow(ctx, "SELECT expires_at FROM identity.user_permission_overrides WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND permission_code='MANAGE_LOCKS'", sc.BotID, sc.ChatID, user).Scan(&actual); err != nil || !actual.Equal(expires) {
		t.Fatal("expiry not authoritative in relational row", actual, err)
	}
	// Expired overlays remain in the immutable projection so its content hash
	// stays stable at a fixed revision; the checker evaluates each timestamp.
	if _, err = s.Pool.Exec(ctx, "UPDATE identity.user_permission_overrides SET expires_at=now()-interval '1 second' WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID); err != nil {
		t.Fatal(err)
	}
	before, err := s.LoadPolicy(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	after, err := s.LoadPolicy(ctx, sc)
	if err != nil || after.ContentHash != before.ContentHash || len(after.Members[user].PermissionExpires) != 1 {
		t.Fatal("expired overlay/hash drift", err)
	}
}

func TestPostgresTenantIsolationAndAuditImmutability(t *testing.T) {
	s, scA := testStore(t)
	ctx := context.Background()
	ownerA := scA.BotID + 1
	ownerB := scA.BotID + 50
	memberB := scA.BotID + 51
	scB := model.Scope{BotID: scA.BotID, ChatID: scA.ChatID - 7}

	if err := s.Register(ctx, scB, model.User{ID: ownerB}, "Group B", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEncryptionKey(bytes.Repeat([]byte{23}, 32)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGroupLink(ctx, scB, ownerB, "link-b", "https://t.me/+GroupBPrivateLink"); err != nil {
		t.Fatal(err)
	}

	// Cross-group authorization isolation: Group A owner has zero authority in Group B.
	if _, err := s.CommandModeration(ctx, scB, ownerA, memberB, "cross-ban", "BAN", 0); err == nil {
		t.Fatal("group A owner moderated group B member")
	}
	if _, err := s.GetGroupLink(ctx, scB, ownerA); err == nil {
		t.Fatal("group A owner read group B private invite link")
	}

	// Record durable DENIED audit event and verify append-only immutability for runtime DB role.
	if err := s.AuditDenied(ctx, scB, ownerA, "CROSS_TENANT_ACCESS"); err != nil {
		t.Fatal(err)
	}
	var deniedCount int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM audit.audit_events WHERE bot_id=$1 AND chat_id=$2 AND actor_user_id=$3 AND action_code='CROSS_TENANT_ACCESS' AND outcome='DENIED'", scB.BotID, scB.ChatID, ownerA).Scan(&deniedCount); err != nil || deniedCount != 1 {
		t.Fatalf("denied audit event missing: count=%d err=%v", deniedCount, err)
	}
	for _, stmt := range []string{
		"UPDATE audit.audit_events SET outcome='SUCCESS' WHERE bot_id=$1",
		"DELETE FROM audit.audit_events WHERE bot_id=$1",
	} {
		if _, err := s.Pool.Exec(ctx, stmt, scB.BotID); err == nil {
			t.Fatalf("runtime role mutated append-only audit log with %q", stmt)
		}
	}
	if _, err := s.Pool.Exec(ctx, "TRUNCATE audit.audit_events"); err == nil {
		t.Fatal("runtime role truncated append-only audit log")
	}
}

