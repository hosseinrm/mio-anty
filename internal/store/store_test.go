package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"time"

	"groupmanager/internal/model"
)

func TestEmbeddedMigrationsOrderAndIntegrity(t *testing.T) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatalf("glob embedded migrations: %v", err)
	}
	sort.Strings(names)
	const expectedCount = 21
	if len(names) != expectedCount {
		t.Fatalf("embedded migration count = %d, want %d (%v)", len(names), expectedCount, names)
	}
	for i, name := range names {
		wantPrefix := fmt.Sprintf("migrations/%04d_", i+1)
		if !strings.HasPrefix(name, wantPrefix) {
			t.Fatalf("migration[%d] = %q, want prefix %q", i, name, wantPrefix)
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		if len(strings.TrimSpace(string(body))) == 0 {
			t.Fatalf("migration %s is empty", name)
		}
	}
}

func TestInviteLinkEncryptionAndTenantAAD(t *testing.T) {
	var s Store
	if s.EncryptionEnabled() {
		t.Fatal("encryption should start disabled")
	}
	if err := s.SetEncryptionKey(make([]byte, 31)); err == nil {
		t.Fatal("expected error for 31-byte key")
	}
	if err := s.SetEncryptionKey(make([]byte, 33)); err == nil {
		t.Fatal("expected error for 33-byte key")
	}

	key := bytes.Repeat([]byte{0x42}, 32)
	if err := s.SetEncryptionKey(key); err != nil {
		t.Fatalf("SetEncryptionKey(32 bytes): %v", err)
	}
	if !s.EncryptionEnabled() {
		t.Fatal("encryption should be enabled after SetEncryptionKey")
	}
	if err := s.SetEncryptionKey(key); !errors.Is(err, ErrConflict) {
		t.Fatalf("second SetEncryptionKey error = %v, want ErrConflict", err)
	}

	aead := s.getEncryption()
	sc := model.Scope{BotID: 100, ChatID: -1001}
	plain := "https://t.me/+TopSecretInvite"

	if _, err := encryptLink(nil, sc, plain); !errors.Is(err, ErrEncryptionUnavailable) {
		t.Fatalf("encryptLink(nil) error = %v, want ErrEncryptionUnavailable", err)
	}
	if _, err := decryptLink(nil, sc, []byte("TGL1abcdef")); !errors.Is(err, ErrEncryptionUnavailable) {
		t.Fatalf("decryptLink(nil) error = %v, want ErrEncryptionUnavailable", err)
	}

	enc, err := encryptLink(aead, sc, plain)
	if err != nil {
		t.Fatalf("encryptLink: %v", err)
	}
	if !strings.HasPrefix(string(enc), "TGL1") {
		t.Fatalf("ciphertext missing TGL1 prefix: %q", string(enc[:4]))
	}
	if strings.Contains(string(enc), "TopSecretInvite") {
		t.Fatal("plaintext invite leaked in ciphertext")
	}

	got, err := decryptLink(aead, sc, enc)
	if err != nil || got != plain {
		t.Fatalf("decryptLink = (%q, %v), want (%q, nil)", got, err, plain)
	}

	// Tenant AAD must block cross-chat and cross-bot ciphertext reuse.
	if _, err := decryptLink(aead, model.Scope{BotID: 100, ChatID: -1002}, enc); err == nil {
		t.Fatal("expected AAD authentication failure for different chat_id")
	}
	if _, err := decryptLink(aead, model.Scope{BotID: 200, ChatID: -1001}, enc); err == nil {
		t.Fatal("expected AAD authentication failure for different bot_id")
	}

	// Tampered ciphertext and invalid header must be rejected.
	tampered := append([]byte(nil), enc...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := decryptLink(aead, sc, tampered); err == nil {
		t.Fatal("expected error for tampered ciphertext")
	}
	badPrefix := append([]byte(nil), enc...)
	copy(badPrefix[:4], "BAD1")
	if _, err := decryptLink(aead, sc, badPrefix); err == nil {
		t.Fatal("expected error for invalid header prefix")
	}

	// protectActionText / hydrateAction round-trip for invite link replies.
	tx := &Tx{botID: 100, encryption: aead}
	inviteAction := Action{
		Scope:   sc,
		Method:  "sendMessage",
		Payload: json.RawMessage(`{"chat_id":-1001,"text":"Join here: https://t.me/+TopSecretInvite"}`),
	}
	if err := tx.protectActionText(&inviteAction); err != nil {
		t.Fatalf("protectActionText: %v", err)
	}
	if strings.Contains(string(inviteAction.Payload), "TopSecretInvite") {
		t.Fatal("invite text remained plaintext in action payload")
	}
	if !strings.Contains(string(inviteAction.Payload), `"_encrypted_text"`) {
		t.Fatal("expected _encrypted_text field after protectActionText")
	}
	if err := tx.hydrateAction(&inviteAction); err != nil {
		t.Fatalf("hydrateAction: %v", err)
	}
	var hydrated map[string]any
	if err := json.Unmarshal(inviteAction.Payload, &hydrated); err != nil {
		t.Fatalf("unmarshal hydrated payload: %v", err)
	}
	if hydrated["text"] != "Join here: https://t.me/+TopSecretInvite" {
		t.Fatalf("hydrated text = %v", hydrated["text"])
	}
	if _, exists := hydrated["_encrypted_text"]; exists {
		t.Fatal("_encrypted_text should be removed after hydrateAction")
	}

	// Ordinary messages without invite links remain untouched even without encryption.
	plainTx := &Tx{botID: 100}
	normal := Action{
		Scope:   sc,
		Method:  "sendMessage",
		Payload: json.RawMessage(`{"chat_id":-1001,"text":"hello group"}`),
	}
	if err := plainTx.protectActionText(&normal); err != nil {
		t.Fatalf("protectActionText on normal message: %v", err)
	}
	if !strings.Contains(string(normal.Payload), `"hello group"`) {
		t.Fatalf("normal message payload modified unexpectedly: %s", string(normal.Payload))
	}
}

func TestValidGroupLink(t *testing.T) {
	valid := []string{
		"https://t.me/+AbCdEf123456",
		"https://t.me/joinchat/AbCdEf123456",
		"https://telegram.me/+AbCdEf123456",
		"https://telegram.me/publicgroup",
	}
	for _, link := range valid {
		if !validGroupLink(link) {
			t.Errorf("validGroupLink(%q) = false, want true", link)
		}
	}

	invalid := []string{
		"",
		"http://t.me/+AbCdEf123456",
		"https://t.me/",
		"https://t.me",
		"https://t.me/+abc?start=1",
		"https://t.me/+abc#frag",
		"https://t.me:443/+abc",
		"https://user:pass@t.me/+abc",
		"https://t.me.evil.example/+abc",
		"https://evil.example/t.me/+abc",
		"https://t.me/+abc def",
		"https://t.me/+abc\n",
		"https://t.me/" + strings.Repeat("a", 2050),
	}
	for _, link := range invalid {
		if validGroupLink(link) {
			t.Errorf("validGroupLink(%q) = true, want false", link)
		}
	}
}

func TestActionIdentity(t *testing.T) {
	a := actionIdentity([]byte(`{"user_id":42,"chat_id":-1001,"_restriction_id":"r1","_restriction_version":1,"_encrypted_text":"abc"}`))
	b := actionIdentity([]byte(`{"chat_id":-1001,"user_id":42,"_restriction_id":"r2","_restriction_version":9}`))
	if len(a) == 0 || !bytes.Equal(a, b) {
		t.Fatalf("actionIdentity mismatch: %s vs %s", string(a), string(b))
	}

	withOption := actionIdentity([]byte(`{"chat_id":-1001,"user_id":42,"_delete_after_seconds":30}`))
	if bytes.Equal(a, withOption) {
		t.Fatal("caller-supplied _delete_after_seconds must remain part of actionIdentity")
	}

	if got := actionIdentity([]byte(`{not-json`)); got != nil {
		t.Fatalf("actionIdentity(invalid) = %q, want nil", string(got))
	}
}

func TestStoreNilSafetyAndScopeGuards(t *testing.T) {
	ctx := context.Background()

	// Nil and zero Store lifecycle safety.
	var nilStore *Store
	nilStore.Close()
	if err := nilStore.Ping(ctx); err == nil {
		t.Fatal("nilStore.Ping should return error")
	}
	if err := nilStore.InTx(ctx, func(*Tx) error { return nil }); err == nil {
		t.Fatal("nilStore.InTx should return error")
	}

	zeroStore := &Store{}
	zeroStore.Close()
	if err := zeroStore.Ping(ctx); err == nil {
		t.Fatal("zeroStore.Ping should return error")
	}
	if _, err := zeroStore.QueueStats(ctx); err == nil {
		t.Fatal("zeroStore.QueueStats should reject unconfigured BotID")
	}
	if err := Migrate(ctx, "   "); err == nil {
		t.Fatal("Migrate with empty URL should fail")
	}
	if _, err := Open(ctx, "postgres://user:pass@localhost:5432/db", 0); err == nil {
		t.Fatal("Open with non-positive pool size should fail")
	}

	// Fail-closed scope and parameter validation before touching Pool.
	s := &Store{BotID: 100}
	goodScope := model.Scope{BotID: 100, ChatID: -1001}
	wrongBot := model.Scope{BotID: 200, ChatID: -1001}
	positiveChat := model.Scope{BotID: 100, ChatID: 55}

	if err := s.validScope(goodScope); err != nil {
		t.Fatalf("validScope(goodScope) = %v, want nil", err)
	}
	if err := s.validScope(wrongBot); err == nil {
		t.Fatal("validScope should reject cross-bot scope")
	}
	if err := s.validScope(positiveChat); err == nil {
		t.Fatal("validScope should reject private/non-negative chat scope")
	}

	if err := s.Register(ctx, wrongBot, model.User{ID: 1}, "g", nil); err == nil {
		t.Fatal("Register should reject wrong bot scope")
	}
	if err := s.Register(ctx, positiveChat, model.User{ID: 1}, "g", nil); err == nil {
		t.Fatal("Register should reject positive chat scope")
	}
	if _, err := s.ListScopes(ctx, 200); err == nil {
		t.Fatal("ListScopes should reject wrong bot")
	}
	if _, err := s.ListPolicyHeads(ctx, 200); err == nil {
		t.Fatal("ListPolicyHeads should reject wrong bot")
	}
	if _, err := s.LoadPolicy(ctx, wrongBot); err == nil {
		t.Fatal("LoadPolicy should reject wrong bot scope")
	}
	if _, err := s.ChangePolicy(ctx, wrongBot, 1, "ev1", func(*model.Policy) error { return nil }); err == nil {
		t.Fatal("ChangePolicy should reject wrong bot scope")
	}
	if err := s.MarkPolicyPublished(ctx, wrongBot, 1); err == nil {
		t.Fatal("MarkPolicyPublished should reject wrong bot scope")
	}
	if err := s.MarkPolicyPublished(ctx, goodScope, 0); err == nil {
		t.Fatal("MarkPolicyPublished should reject revision < 1")
	}
	if _, err := s.Accept(ctx, 200, 1, -1001, []byte(`{}`)); err == nil {
		t.Fatal("Accept should reject wrong bot")
	}
	if _, err := s.Accept(ctx, 100, 1, -1001, []byte(`{bad`)); err == nil {
		t.Fatal("Accept should reject invalid JSON payload")
	}
	if _, err := s.ClaimInbox(ctx, "", time.Second); err == nil {
		t.Fatal("ClaimInbox should reject empty worker")
	}
	if err := s.ProcessInbox(ctx, Inbox{BotID: 200}, func(*Tx) error { return nil }); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("ProcessInbox wrong bot = %v, want ErrLeaseLost", err)
	}
	if err := s.RetryInbox(ctx, Inbox{BotID: 200}, "ERR", time.Now(), false); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("RetryInbox wrong bot = %v, want ErrLeaseLost", err)
	}
	if _, err := s.ClaimActions(ctx, "", time.Second, 1); err == nil {
		t.Fatal("ClaimActions should reject empty worker")
	}
	if err := s.FinishAction(ctx, Action{}, 1, ActionOutcome{Status: "BOGUS"}); err == nil {
		t.Fatal("FinishAction should reject invalid outcome status")
	}
	if err := s.FinishAction(ctx, Action{}, 1, ActionOutcome{Status: "RETRYABLE_FAILURE"}); err == nil {
		t.Fatal("FinishAction should require RetryAt for RETRYABLE_FAILURE")
	}
	if _, err := s.ClaimJobs(ctx, "", time.Second, 1); err == nil {
		t.Fatal("ClaimJobs should reject empty worker")
	}
	if _, err := s.ResolveUser(ctx, wrongBot, "alice"); err == nil {
		t.Fatal("ResolveUser should reject wrong bot scope")
	}
	if _, err := s.ListWarnings(ctx, wrongBot); err == nil {
		t.Fatal("ListWarnings should reject wrong bot scope")
	}
	if _, err := s.ListRestrictions(ctx, wrongBot, "BAN"); err == nil {
		t.Fatal("ListRestrictions should reject wrong bot scope")
	}
	if _, err := s.Stats(ctx, wrongBot, 0, time.Now(), time.Now()); err == nil {
		t.Fatal("Stats should reject wrong bot scope")
	}
	if _, err := s.CommandModeration(ctx, wrongBot, 1, 2, "ev", "BAN", 0); err == nil {
		t.Fatal("CommandModeration should reject wrong bot scope")
	}
	if err := s.RestoreMember(ctx, wrongBot, 1, 2, "ev", map[string]bool{"can_send_messages": true}); err == nil {
		t.Fatal("RestoreMember should reject wrong bot scope")
	}
	if err := s.RestoreMember(ctx, goodScope, 1, 2, "ev", nil); err == nil {
		t.Fatal("RestoreMember should reject empty permissions")
	}
	if _, err := s.RecentMessages(ctx, wrongBot, 10); err == nil {
		t.Fatal("RecentMessages should reject wrong bot scope")
	}
	if _, err := s.RecentMessages(ctx, goodScope, 1001); err == nil {
		t.Fatal("RecentMessages should reject count > 1000")
	}
	if _, err := s.ForceAddProgress(ctx, wrongBot, 1); err == nil {
		t.Fatal("ForceAddProgress should reject wrong bot scope")
	}
	if _, err := s.JoinedAt(ctx, wrongBot, 1); err == nil {
		t.Fatal("JoinedAt should reject wrong bot scope")
	}
	if _, err := s.KnownMessageIDs(ctx, wrongBot, 10); err == nil {
		t.Fatal("KnownMessageIDs should reject wrong bot scope")
	}
	if err := s.AuditDenied(ctx, wrongBot, 1, "OP"); err == nil {
		t.Fatal("AuditDenied should reject wrong bot scope")
	}
	if _, err := s.DeleteOwnASL(ctx, 200, 1); err == nil {
		t.Fatal("DeleteOwnASL should reject wrong bot")
	}
	if _, err := s.ListPacks(ctx, 200, 1); !errors.Is(err, ErrPackInput) {
		t.Fatalf("ListPacks wrong bot = %v, want ErrPackInput", err)
	}
	if _, err := s.RequestPackOperation(ctx, wrongBot, 1, "ev", "CREATE", "p_by_bot", StickerSpec{}); !errors.Is(err, ErrPackInput) {
		t.Fatalf("RequestPackOperation wrong bot = %v, want ErrPackInput", err)
	}
	if err := s.SetGroupLink(ctx, goodScope, 1, "", "https://t.me/+abc"); err == nil {
		t.Fatal("SetGroupLink should reject empty eventKey")
	}
	if err := s.DeleteGroupLink(ctx, goodScope, 1, ""); err == nil {
		t.Fatal("DeleteGroupLink should reject empty eventKey")
	}

	// Tx-level pre-SQL validation boundaries.
	tx := &Tx{botID: 100}
	if err := tx.PutJob(ctx, Job{Scope: wrongBot, Type: "DELETE_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: time.Now(), IdempotencyKey: "k"}); err == nil {
		t.Fatal("Tx.PutJob should reject cross-bot job")
	}
	if err := tx.EnqueueAction(ctx, Action{
		Scope:          goodScope,
		Method:         "banChatMember",
		IdempotencyKey: "cross-group",
		Payload:        json.RawMessage(`{"chat_id":-2002,"user_id":5}`),
	}); err == nil {
		t.Fatal("Tx.EnqueueAction should reject cross-group chat_id target")
	}
	if _, err := tx.RecordDecision(ctx, model.Decision{Scope: positiveChat, Revision: 1}); err == nil {
		t.Fatal("Tx.RecordDecision should reject non-group scope")
	}
	if err := tx.RunBuiltinJob(ctx, Job{Type: "UNSUPPORTED_JOB"}); err == nil {
		t.Fatal("Tx.RunBuiltinJob should reject unsupported job type")
	}
}

func TestAuthorizeModeration(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1001}
	p := model.Policy{
		Scope:         sc,
		SchemaVersion: 1,
		Revision:      1,
		Lifecycle:     "ACTIVE",
		OwnerID:       10,
		Members: map[int64]model.Member{
			20: {Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_BANS": true}},
			21: {Role: "MODERATOR"},
			30: {Role: "REGULAR"},
		},
		Locks:    map[string]model.Lock{},
		Strict:   map[string]bool{},
		Settings: map[string]json.RawMessage{},
	}
	if err := p.Seal(); err != nil {
		t.Fatalf("seal policy: %v", err)
	}

	if err := authorizeModeration(p, 10, 20, "MANAGE_BANS"); err != nil {
		t.Fatalf("owner should be able to moderate moderator: %v", err)
	}
	if err := authorizeModeration(p, 20, 30, "MANAGE_BANS"); err != nil {
		t.Fatalf("authorized moderator should moderate regular user: %v", err)
	}
	if err := authorizeModeration(p, 20, 21, "MANAGE_BANS"); err == nil {
		t.Fatal("moderator must not moderate equal-rank moderator")
	}
	if err := authorizeModeration(p, 30, 20, "MANAGE_BANS"); err == nil {
		t.Fatal("regular user must be denied moderation authority")
	}
}

func TestStoreHelpers(t *testing.T) {
	if got := sanitizedCode("bad-code/1.2 test"); got != "BAD_CODE_1.2_TEST" {
		t.Fatalf("sanitizedCode = %q, want BAD_CODE_1.2_TEST", got)
	}
	longCode := strings.Repeat("a", 120)
	if got := sanitizedCode(longCode); len(got) != 80 {
		t.Fatalf("sanitizedCode truncation length = %d, want 80", len(got))
	}

	if nullableID(0) != nil || nullableID(7) != int64(7) {
		t.Fatal("nullableID unexpected result")
	}
	if nullableText("") != nil || nullableText("ok") != "ok" {
		t.Fatal("nullableText unexpected result")
	}

	if got := eventNumber("12345"); got != 12345 {
		t.Fatalf("eventNumber(12345) = %d, want 12345", got)
	}
	nonNumericA := eventNumber("cmd:abc:1")
	nonNumericB := eventNumber("cmd:abc:1")
	if nonNumericA >= 0 || nonNumericA != nonNumericB {
		t.Fatalf("eventNumber non-numeric = (%d, %d), want deterministic negative int64", nonNumericA, nonNumericB)
	}

	methods := []string{"sendPhoto", "sendVideo", "sendAudio", "sendVoice", "sendAnimation", "sendSticker", "sendDocument", "sendVideoNote"}
	for _, method := range methods {
		typ := mediaType(method)
		if typ == "" {
			t.Fatalf("mediaType(%q) returned empty", method)
		}
		gotMethod, gotField := mediaAPI(typ)
		if gotMethod != method || gotField == "" {
			t.Fatalf("mediaAPI(%q) = (%q, %q), want (%q, non-empty)", typ, gotMethod, gotField, method)
		}
	}
	if mediaType("sendMessage") != "" {
		t.Fatal("mediaType(sendMessage) should be empty")
	}

	rawTime := time.Date(2026, 12, 9, 12, 0, 0, 123456789, time.FixedZone("X", 3600))
	got := expiryValue(map[string]time.Time{"k": rawTime}, "k")
	want := rawTime.UTC().Truncate(time.Microsecond)
	if ts, ok := got.(time.Time); !ok || !ts.Equal(want) || ts.Location() != time.UTC {
		t.Fatalf("expiryValue = %v, want %v UTC", got, want)
	}
	if expiryValue(map[string]time.Time{"z": {}}, "z") != nil {
		t.Fatal("expiryValue(zero) should return nil")
	}
	if expiryValue(nil, "missing") != nil {
		t.Fatal("expiryValue(missing) should return nil")
	}
}

func TestInboxValidationAndUpdateType(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		payload string
		want    string
	}{
		{`{"update_id":1,"message":{"chat":{"id":-100}}}`, "MESSAGE"},
		{`{"update_id":2,"edited_message":{"chat":{"id":-100}}}`, "EDITED_MESSAGE"},
		{`{"update_id":3,"callback_query":{"id":"cb"}}`, "CALLBACK_QUERY"},
		{`{"update_id":4,"my_chat_member":{"chat":{"id":-100}}}`, "MY_CHAT_MEMBER"},
		{`{"update_id":5,"chat_member":{"chat":{"id":-100}}}`, "CHAT_MEMBER"},
		{`{"update_id":6,"message":null}`, "UPDATE"},
		{`{"update_id":7}`, "UPDATE"},
		{`not-json`, "UPDATE"},
	}
	for _, tc := range cases {
		if got := detectUpdateType([]byte(tc.payload)); got != tc.want {
			t.Fatalf("detectUpdateType(%s) = %q, want %q", tc.payload, got, tc.want)
		}
	}

	var nilStore *Store
	if _, err := nilStore.Accept(ctx, 100, 1, -1001, []byte(`{"update_id":1}`)); err == nil {
		t.Fatal("nil Store.Accept should fail")
	}
	if _, err := nilStore.ClaimInbox(ctx, "w1", time.Second); err == nil {
		t.Fatal("nil Store.ClaimInbox should fail")
	}
	if err := nilStore.ProcessInbox(ctx, Inbox{BotID: 100, Token: "tok"}, func(*Tx) error { return nil }); err == nil {
		t.Fatal("nil Store.ProcessInbox should fail")
	}
	if err := nilStore.RetryInbox(ctx, Inbox{BotID: 100, Token: "tok"}, "ERR", time.Now(), false); err == nil {
		t.Fatal("nil Store.RetryInbox should fail")
	}

	s := &Store{BotID: 100}
	if _, err := s.Accept(ctx, 100, -1, -1001, []byte(`{"update_id":1}`)); err == nil {
		t.Fatal("Accept should reject negative update_id")
	}
	if _, err := s.Accept(ctx, 100, 1, -1001, nil); err == nil {
		t.Fatal("Accept should reject empty payload")
	}
	oversized := []byte(`{"update_id":1,"text":"` + strings.Repeat("a", maxInboxPayloadBytes) + `"}`)
	if _, err := s.Accept(ctx, 100, 1, -1001, oversized); err == nil {
		t.Fatal("Accept should reject payload exceeding maxInboxPayloadBytes")
	}
	if _, err := s.ClaimInbox(ctx, "w1", 500*time.Microsecond); err == nil {
		t.Fatal("ClaimInbox should reject sub-millisecond lease")
	}
	if err := s.ProcessInbox(ctx, Inbox{BotID: 100}, func(*Tx) error { return nil }); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("ProcessInbox empty token = %v, want ErrLeaseLost", err)
	}
	if err := s.ProcessInbox(ctx, Inbox{BotID: 100, Token: "tok"}, nil); err == nil {
		t.Fatal("ProcessInbox nil callback should fail")
	}
	if err := s.RetryInbox(ctx, Inbox{BotID: 100}, "ERR", time.Now(), false); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("RetryInbox empty token = %v, want ErrLeaseLost", err)
	}
	if err := s.FinishInbox(ctx, Inbox{BotID: 100, Token: "tok"}, "BOGUS", "ERR"); err == nil {
		t.Fatal("FinishInbox should reject unknown status")
	}
}

func TestActionStoreGuards(t *testing.T) {
	ctx := context.Background()
	var nilStore *Store
	if _, err := nilStore.ClaimActions(ctx, "w1", time.Second, 1); err == nil {
		t.Fatal("nil Store.ClaimActions should fail")
	}
	if _, err := nilStore.StartAttempt(ctx, Action{ID: "a1", Token: "t1"}); err == nil {
		t.Fatal("nil Store.StartAttempt should fail")
	}
	if err := nilStore.FinishAction(ctx, Action{ID: "a1", Token: "t1"}, 1, ActionOutcome{Status: "SUCCEEDED"}); err == nil {
		t.Fatal("nil Store.FinishAction should fail")
	}

	s := &Store{BotID: 100}
	if _, err := s.ClaimActions(ctx, "w1", 500*time.Microsecond, 1); err == nil {
		t.Fatal("ClaimActions should reject sub-millisecond lease")
	}
	if _, err := s.StartAttempt(ctx, Action{Token: "t1"}); err == nil {
		t.Fatal("StartAttempt should reject empty action ID")
	}
	if _, err := s.StartAttempt(ctx, Action{ID: "a1"}); err == nil {
		t.Fatal("StartAttempt should reject empty lease token")
	}
	if err := s.FinishAction(ctx, Action{ID: "a1"}, 1, ActionOutcome{Status: "SUCCEEDED"}); err == nil {
		t.Fatal("FinishAction should reject empty lease token")
	}
	if err := s.FinishAction(ctx, Action{ID: "a1", Token: "t1"}, 0, ActionOutcome{Status: "SUCCEEDED"}); err == nil {
		t.Fatal("FinishAction should reject attempt < 1")
	}

	tx := &Tx{botID: 100}
	if err := tx.EnqueueAction(ctx, Action{
		Scope:          model.Scope{BotID: 100, ChatID: -1001},
		Method:         "setChatPhoto",
		IdempotencyKey: "cross-group-photo",
		Payload:        json.RawMessage(`{"chat_id":-2002,"photo_file_id":"f1"}`),
	}); err == nil {
		t.Fatal("Tx.EnqueueAction should reject cross-group setChatPhoto target")
	}
}

func TestScheduledJobExpiryAndGuards(t *testing.T) {
	ctx := context.Background()
	sc := model.Scope{BotID: 100, ChatID: -1001}
	baseNow := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	expAt := baseNow.Add(10 * time.Minute)

	// 1. Temporary Moderator expiry: ErrNotDue before expiry, clears Role/ExpiresAt/Permissions at expiry.
	p := model.Policy{
		Scope:   sc,
		OwnerID: 10,
		Members: map[int64]model.Member{
			20: {
				Role:              "MODERATOR",
				ExpiresAt:         &expAt,
				Permissions:       map[string]bool{"MANAGE_LOCKS": true, "MANAGE_BANS": true},
				PermissionExpires: map[string]time.Time{"MANAGE_LOCKS": expAt},
			},
		},
		Locks: map[string]model.Lock{
			"GROUP": {
				Enabled:    true,
				Action:     "DELETE",
				ExpiresAt:  &expAt,
				Parameters: json.RawMessage(`{"previous_permissions":{"can_send_messages":true,"can_send_polls":false}}`),
			},
		},
	}
	rolePayload, _ := json.Marshal(map[string]any{"user_id": 20, "role": "MODERATOR", "expires_at": expAt})
	roleJob := Job{ID: "job-role-1", Scope: sc, Type: "EXPIRE_ROLE", Payload: rolePayload, RunAt: expAt}

	if changed, _, err := applyPolicyExpiry(&p, roleJob, baseNow); changed || !errors.Is(err, ErrNotDue) {
		t.Fatalf("EXPIRE_ROLE before due = (%v, %v), want (false, ErrNotDue)", changed, err)
	}
	if changed, _, err := applyPolicyExpiry(&p, roleJob, expAt); err != nil || !changed {
		t.Fatalf("EXPIRE_ROLE at due = (%v, %v), want (true, nil)", changed, err)
	}
	if m := p.Members[20]; m.Role != "REGULAR" || m.ExpiresAt != nil || len(m.Permissions) != 0 || len(m.PermissionExpires) != 0 {
		t.Fatalf("expired temporary moderator retained stale state: %+v", m)
	}
	// Superseded / already expired role job is a clean no-op.
	if changed, _, err := applyPolicyExpiry(&p, roleJob, expAt.Add(time.Minute)); err != nil || changed {
		t.Fatalf("replayed EXPIRE_ROLE = (%v, %v), want (false, nil)", changed, err)
	}

	// 2. Temporary Group Lock expiry: ErrNotDue before expiry, restores previous_permissions via setChatPermissions at expiry.
	lockPayload, _ := json.Marshal(map[string]any{"lock": "GROUP", "expires_at": expAt})
	lockJob := Job{ID: "job-lock-1", Scope: sc, Type: "UNLOCK_LOCK", Payload: lockPayload, RunAt: expAt}

	if changed, _, err := applyPolicyExpiry(&p, lockJob, baseNow); changed || !errors.Is(err, ErrNotDue) {
		t.Fatalf("UNLOCK_LOCK before due = (%v, %v), want (false, ErrNotDue)", changed, err)
	}
	changed, actions, err := applyPolicyExpiry(&p, lockJob, expAt)
	if err != nil || !changed || len(actions) != 1 {
		t.Fatalf("UNLOCK_LOCK at due = (%v, %+v, %v)", changed, actions, err)
	}
	if actions[0].Method != "setChatPermissions" || actions[0].IdempotencyKey != "job:job-lock-1" || !actions[0].SafeRetry {
		t.Fatalf("unexpected group restore action: %+v", actions[0])
	}
	if !strings.Contains(string(actions[0].Payload), `"can_send_messages":true`) || !strings.Contains(string(actions[0].Payload), `"use_independent_chat_permissions":true`) {
		t.Fatalf("group restore payload missing prior permissions: %s", string(actions[0].Payload))
	}
	if rule := p.Locks["GROUP"]; rule.Enabled || rule.ExpiresAt != nil || string(rule.Parameters) != "{}" {
		t.Fatalf("unlocked GROUP lock retained stale fields: %+v", rule)
	}

	// Missing previous_permissions fails permanently.
	p.Locks["GROUP"] = model.Lock{Enabled: true, ExpiresAt: &expAt, Parameters: json.RawMessage(`{}`)}
	if _, _, err := applyPolicyExpiry(&p, lockJob, expAt); !errors.Is(err, ErrPermanentJob) {
		t.Fatalf("UNLOCK_LOCK without previous_permissions = %v, want ErrPermanentJob", err)
	}

	// 3. DELETE_MESSAGE / UNPIN_MESSAGE / EXPIRE_RESTRICTION payload validation.
	if err := validateDeleteMessageJob(Job{Scope: sc, Payload: json.RawMessage(`{"chat_id":-1001,"message_id":9}`)}); err != nil {
		t.Fatalf("valid DELETE_MESSAGE rejected: %v", err)
	}
	if err := validateDeleteMessageJob(Job{Scope: sc, Payload: json.RawMessage(`{"chat_id":555,"message_id":9}`)}); err != nil {
		t.Fatalf("private timed deletion rejected: %v", err)
	}
	if err := validateDeleteMessageJob(Job{Scope: sc, Payload: json.RawMessage(`{"chat_id":-2002,"message_id":9}`)}); !errors.Is(err, ErrPermanentJob) {
		t.Fatalf("cross-group DELETE_MESSAGE = %v, want ErrPermanentJob", err)
	}
	if err := validateDeleteMessageJob(Job{Scope: model.Scope{}, Payload: json.RawMessage(`{"chat_id":-1001,"message_id":9}`)}); !errors.Is(err, ErrPermanentJob) {
		t.Fatalf("scopeless DELETE_MESSAGE targeting group = %v, want ErrPermanentJob", err)
	}
	if err := validateDeleteMessageJob(Job{Scope: model.Scope{}, Payload: json.RawMessage(`{"chat_id":555,"message_id":9}`)}); err != nil {
		t.Fatalf("scopeless private timed deletion rejected: %v", err)
	}
	if err := validateDeleteMessageJob(Job{Scope: model.Scope{BotID: 100, ChatID: 5}, Payload: json.RawMessage(`{"chat_id":5,"message_id":9}`)}); !errors.Is(err, ErrPermanentJob) {
		t.Fatalf("positive job scope = %v, want ErrPermanentJob", err)
	}
	if err := validateUnpinMessageJob(Job{Scope: sc, Payload: json.RawMessage(`{"chat_id":-1001,"message_id":9}`)}); err != nil {
		t.Fatalf("valid UNPIN_MESSAGE rejected: %v", err)
	}
	if err := validateUnpinMessageJob(Job{Scope: sc, Payload: json.RawMessage(`{"chat_id":-2002,"message_id":9}`)}); !errors.Is(err, ErrPermanentJob) {
		t.Fatalf("cross-group UNPIN_MESSAGE = %v, want ErrPermanentJob", err)
	}
	_, perms, err := parseExpireRestrictionJob(Job{Scope: sc, Payload: json.RawMessage(`{"restriction_id":"r1","state_version":1,"user_id":5,"restriction_type":"MUTE","permissions":null}`)})
	if err != nil || perms != nil {
		t.Fatalf("null permissions should parse cleanly as nil: perms=%+v err=%v", perms, err)
	}
	if _, _, err := parseExpireRestrictionJob(Job{Scope: sc, Payload: json.RawMessage(`{"restriction_id":"","state_version":0,"user_id":5}`)}); !errors.Is(err, ErrPermanentJob) {
		t.Fatalf("invalid EXPIRE_RESTRICTION = %v, want ErrPermanentJob", err)
	}

	// 4. Store/Tx nil, lease, scope, and engagement validation guards.
	var nilStore *Store
	if err := nilStore.PutJob(ctx, roleJob); err == nil {
		t.Fatal("nil Store.PutJob should fail")
	}
	if _, err := nilStore.ClaimJobs(ctx, "w1", time.Second, 1); err == nil {
		t.Fatal("nil Store.ClaimJobs should fail")
	}
	if err := nilStore.ProcessJob(ctx, roleJob, func(*Tx) error { return nil }); err == nil {
		t.Fatal("nil Store.ProcessJob should fail")
	}
	if err := nilStore.RetryJob(ctx, roleJob, "ERR", baseNow, false); err == nil {
		t.Fatal("nil Store.RetryJob should fail")
	}
	if _, err := nilStore.ForceAddProgress(ctx, sc, 1); err == nil {
		t.Fatal("nil Store.ForceAddProgress should fail")
	}
	if _, err := nilStore.JoinedAt(ctx, sc, 1); err == nil {
		t.Fatal("nil Store.JoinedAt should fail")
	}
	if _, err := nilStore.KnownMessageIDs(ctx, sc, 10); err == nil {
		t.Fatal("nil Store.KnownMessageIDs should fail")
	}
	if err := nilStore.CheckRuntime(ctx); err == nil {
		t.Fatal("nil Store.CheckRuntime should fail")
	}

	s := &Store{BotID: 100}
	if _, err := s.ClaimJobs(ctx, "w1", 500*time.Microsecond, 1); err == nil {
		t.Fatal("ClaimJobs should reject sub-millisecond lease")
	}
	tx := &Tx{botID: 100}
	if err := tx.PutJob(ctx, Job{Scope: model.Scope{BotID: 100, ChatID: 55}, Type: "DELETE_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: baseNow, IdempotencyKey: "k-pos"}); err == nil {
		t.Fatal("Tx.PutJob should reject positive chat_id")
	}
	if err := tx.RunBuiltinJob(ctx, Job{Type: "UNSUPPORTED_JOB"}); !errors.Is(err, ErrPermanentJob) {
		t.Fatalf("unsupported job = %v, want ErrPermanentJob", err)
	}
	if err := tx.MembershipEvent(ctx, model.Scope{BotID: 200, ChatID: -1001}, model.User{ID: 1}, "JOINED", 0, 1); err == nil {
		t.Fatal("Tx.MembershipEvent should reject cross-bot scope")
	}
	if err := tx.MembershipEvent(ctx, sc, model.User{ID: 0}, "JOINED", 0, 1); err == nil {
		t.Fatal("Tx.MembershipEvent should reject invalid user_id")
	}

	// 5. Engagement config validation helpers.
	if _, err := validateWelcomeConfig(WelcomeConfig{DeleteAfterSeconds: -1}); err == nil {
		t.Fatal("validateWelcomeConfig should reject negative delete_after_seconds")
	}
	if _, err := normalizeForceAddConfig(ForceAddConfig{RequiredCount: 2, Scope: "BOGUS"}); err == nil {
		t.Fatal("normalizeForceAddConfig should reject invalid scope")
	}
	if _, err := normalizeForceAddConfig(ForceAddConfig{RequiredCount: 2, Scope: "new", DeleteAfterSeconds: -5}); err == nil {
		t.Fatal("normalizeForceAddConfig should reject negative delete_after_seconds")
	}
	if _, err := validateWarningConfig(WarningConfig{Threshold: 0, Action: "BAN"}); err == nil {
		t.Fatal("validateWarningConfig should reject non-positive threshold")
	}
	if _, err := validateWarningConfig(WarningConfig{Threshold: 3, Action: "KICK"}); err == nil {
		t.Fatal("validateWarningConfig should reject unsupported punishment action")
	}
	if _, err := normalizeAutoAnswerAudience("ADMINS"); err == nil {
		t.Fatal("normalizeAutoAnswerAudience should reject unsupported audience")
	}
}

func TestObservabilityGuards(t *testing.T) {
	ctx := context.Background()
	sc := model.Scope{BotID: 100, ChatID: -1001}

	var nilStore *Store
	if _, err := nilStore.QueueStats(ctx); err == nil {
		t.Fatal("nil Store.QueueStats should fail")
	}
	if err := nilStore.AuditDenied(ctx, sc, 1, "MANAGE_GROUP"); err == nil {
		t.Fatal("nil Store.AuditDenied should fail")
	}
	if _, err := nilStore.DeleteOwnASL(ctx, 100, 1); err == nil {
		t.Fatal("nil Store.DeleteOwnASL should fail")
	}

	s := &Store{BotID: 100}
	if _, err := s.QueueStats(ctx); err == nil {
		t.Fatal("uninitialized Pool QueueStats should fail")
	}
	if err := s.AuditDenied(ctx, sc, 0, "MANAGE_GROUP"); err == nil {
		t.Fatal("AuditDenied should reject non-positive actor")
	}
	if err := s.AuditDenied(ctx, sc, 1, "   "); err == nil {
		t.Fatal("AuditDenied should reject blank operation")
	}
	if err := s.AuditDenied(ctx, sc, 1, "MANAGE_GROUP"); err == nil {
		t.Fatal("uninitialized Pool AuditDenied should fail")
	}
	if _, err := s.DeleteOwnASL(ctx, 100, 0); err == nil {
		t.Fatal("DeleteOwnASL should reject non-positive user")
	}
	if _, err := s.DeleteOwnASL(ctx, 100, 1); err == nil {
		t.Fatal("uninitialized Pool DeleteOwnASL should fail")
	}
}

func TestRemediationNilGuardsRevocationAndCaptionEncryption(t *testing.T) {
	ctx := context.Background()
	sc := model.Scope{BotID: 100, ChatID: -1001}
	now := time.Now().UTC()

	// T-H01: revocation status transitions never finalize REVOKED before Telegram confirmation.
	if status, setAt, ok := revocationRestrictionStatus("SUCCEEDED"); !ok || status != "REVOKED" || !setAt {
		t.Fatalf("SUCCEEDED transition = (%q, %v, %v), want (REVOKED, true, true)", status, setAt, ok)
	}
	if status, setAt, ok := revocationRestrictionStatus("RETRYABLE_FAILURE"); ok || status != "" || setAt {
		t.Fatalf("RETRYABLE_FAILURE transition = (%q, %v, %v), want no-op", status, setAt, ok)
	}
	for _, failStatus := range []string{"PERMANENT_FAILURE", "UNKNOWN"} {
		if status, setAt, ok := revocationRestrictionStatus(failStatus); !ok || status != "UNKNOWN" || setAt {
			t.Fatalf("%s transition = (%q, %v, %v), want (UNKNOWN, false, true)", failStatus, status, setAt, ok)
		}
	}

	// actionIdentity strips _revoke_restrictions and _encrypted_caption alongside internal keys.
	withInternal := []byte(`{"chat_id":-1001,"user_id":9,"only_if_banned":true,"_revoke_restrictions":[{"id":"r1","version":2}],"_encrypted_caption":"AA=="}`)
	plain := []byte(`{"chat_id":-1001,"user_id":9,"only_if_banned":true}`)
	if !bytes.Equal(actionIdentity(withInternal), actionIdentity(plain)) {
		t.Fatalf("actionIdentity did not strip internal revocation/caption fields: %s vs %s", actionIdentity(withInternal), actionIdentity(plain))
	}

	// protectActionText/hydrateAction encrypt and decrypt sensitive invite links in caption payloads.
	keyStore := &Store{BotID: 100}
	if err := keyStore.SetEncryptionKey(bytes.Repeat([]byte{0x42}, 32)); err != nil {
		t.Fatalf("SetEncryptionKey: %v", err)
	}
	tx := &Tx{botID: 100, encryption: keyStore.getEncryption()}
	captionAction := Action{
		Scope:   sc,
		Method:  "sendPhoto",
		Payload: json.RawMessage(`{"chat_id":-1001,"photo":"file-1","caption":"Welcome! Join https://t.me/+secretInvite123"}`),
	}
	if err := tx.protectActionText(&captionAction); err != nil {
		t.Fatalf("protectActionText caption: %v", err)
	}
	if strings.Contains(string(captionAction.Payload), "secretInvite123") || !strings.Contains(string(captionAction.Payload), "_encrypted_caption") {
		t.Fatalf("caption invite link was not encrypted at rest: %s", captionAction.Payload)
	}
	if err := tx.hydrateAction(&captionAction); err != nil {
		t.Fatalf("hydrateAction caption: %v", err)
	}
	if !strings.Contains(string(captionAction.Payload), "https://t.me/+secretInvite123") || strings.Contains(string(captionAction.Payload), "_encrypted_caption") {
		t.Fatalf("caption invite link did not hydrate cleanly: %s", captionAction.Payload)
	}

	// T-B03: nil receiver and nil Pool must return errors without panicking across all store methods.
	var nilStore *Store
	if nilStore.EncryptionEnabled() || nilStore.getEncryption() != nil {
		t.Fatal("nil Store reported encryption enabled")
	}
	if err := nilStore.SetEncryptionKey(bytes.Repeat([]byte{0x01}, 32)); err == nil {
		t.Fatal("nil Store.SetEncryptionKey should fail")
	}
	for _, s := range []*Store{nilStore, {BotID: 100}} {
		if _, err := s.LoadPolicy(ctx, sc); err == nil {
			t.Fatal("LoadPolicy should fail on nil store/pool")
		}
		if err := s.MarkPolicyPublished(ctx, sc, 1); err == nil {
			t.Fatal("MarkPolicyPublished should fail on nil store/pool")
		}
		if _, err := s.ResolveUser(ctx, sc, "alice"); err == nil {
			t.Fatal("ResolveUser should fail on nil store/pool")
		}
		if _, err := s.ListWarnings(ctx, sc); err == nil {
			t.Fatal("ListWarnings should fail on nil store/pool")
		}
		if _, err := s.ListRestrictions(ctx, sc, "BAN"); err == nil {
			t.Fatal("ListRestrictions should fail on nil store/pool")
		}
		if _, err := s.Stats(ctx, sc, 0, now.Add(-time.Hour), now); err == nil {
			t.Fatal("Stats should fail on nil store/pool")
		}
		if _, err := s.RecentMessages(ctx, sc, 10); err == nil {
			t.Fatal("RecentMessages should fail on nil store/pool")
		}
		if _, err := s.ListPolicyHeads(ctx, 100); err == nil {
			t.Fatal("ListPolicyHeads should fail on nil store/pool")
		}
		if _, err := s.ListScopes(ctx, 100); err == nil {
			t.Fatal("ListScopes should fail on nil store/pool")
		}
		if _, err := s.ListPacks(ctx, 100, 1); err == nil {
			t.Fatal("ListPacks should fail on nil store/pool")
		}
		if _, err := s.RequestPackOperation(ctx, sc, 1, "ev1", "CREATE", "p_by_bot", StickerSpec{}); err == nil {
			t.Fatal("RequestPackOperation should fail on nil store/pool")
		}
		if _, err := s.ActiveGroupLink(ctx, sc); err == nil {
			t.Fatal("ActiveGroupLink should fail on nil store/pool")
		}
		if err := s.UpsertGroupFilterWord(ctx, sc, "spam", "spam", "DENY"); err == nil {
			t.Fatal("UpsertGroupFilterWord should fail on nil store/pool")
		}
		if err := s.DeleteGroupFilterWord(ctx, sc, "spam"); err == nil {
			t.Fatal("DeleteGroupFilterWord should fail on nil store/pool")
		}
		if err := s.SetUseDefaultFilter(ctx, sc, false); err == nil {
			t.Fatal("SetUseDefaultFilter should fail on nil store/pool")
		}
	}

	guardStore := &Store{BotID: 100}
	if err := guardStore.UpsertGroupFilterWord(ctx, sc, "", "spam", "DENY"); err == nil {
		t.Fatal("UpsertGroupFilterWord should reject empty raw word")
	}
	if err := guardStore.UpsertGroupFilterWord(ctx, sc, "spam", "   ", "DENY"); err == nil {
		t.Fatal("UpsertGroupFilterWord should reject blank normalized word")
	}
	if err := guardStore.UpsertGroupFilterWord(ctx, sc, "spam", "spam", "BOGUS"); err == nil {
		t.Fatal("UpsertGroupFilterWord should reject invalid filter action")
	}
	if err := guardStore.DeleteGroupFilterWord(ctx, sc, "   "); err == nil {
		t.Fatal("DeleteGroupFilterWord should reject blank normalized word")
	}
	if err := guardStore.SetUseDefaultFilter(ctx, model.Scope{BotID: 200, ChatID: -1001}, false); err == nil {
		t.Fatal("SetUseDefaultFilter should reject cross-bot scope")
	}
}
