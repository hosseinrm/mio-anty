package redisstate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"groupmanager/internal/model"
)

func TestKeyFormattingAndNotificationParsing(t *testing.T) {
	sc := model.Scope{BotID: 100, ChatID: -1001234}
	if got := ActiveKey(sc); got != "tgm:v1:policy:100:-1001234:active" {
		t.Fatalf("ActiveKey = %q", got)
	}
	r1 := RevisionKey(sc, 9007199254740992)
	r2 := RevisionKey(sc, 9007199254740993)
	if r1 >= r2 {
		t.Fatalf("20-digit revision keys must order monotonically above 2^53: %q vs %q", r1, r2)
	}
	if !strings.HasSuffix(r2, ":revision:00009007199254740993") {
		t.Fatalf("RevisionKey format unexpected: %q", r2)
	}

	tok1, tok2 := Token(), Token()
	if len(tok1) != 32 || tok1 == tok2 {
		t.Fatalf("Token must produce unique 32-char hex tokens: %q %q", tok1, tok2)
	}

	head, err := ParseNotification("100:-1001234:9007199254740993")
	if err != nil {
		t.Fatalf("ParseNotification valid payload failed: %v", err)
	}
	if head.BotID != 100 || head.ChatID != -1001234 || head.Revision != 9007199254740993 {
		t.Fatalf("ParseNotification unexpected head: %+v", head)
	}

	invalid := []string{
		"",
		"100:-1001",
		"100:-1001:1:extra",
		"0:-1001:1",
		"-5:-1001:1",
		"100:0:1",
		"100:42:1",
		"100:-1001:0",
		"100:-1001:-3",
		"abc:-1001:1",
		"100:abc:1",
		"100:-1001:abc",
	}
	for _, payload := range invalid {
		if _, err := ParseNotification(payload); !errors.Is(err, ErrConflict) {
			t.Errorf("ParseNotification(%q) error = %v, want ErrConflict", payload, err)
		}
	}
}

func TestRedisClientNilAndValidationGuards(t *testing.T) {
	ctx := context.Background()
	sc := model.Scope{BotID: 100, ChatID: -1001}
	positiveScope := model.Scope{BotID: 100, ChatID: 55}

	// Nil and zero-value Client must fail closed without panicking.
	for _, c := range []*Client{nil, {}} {
		if err := c.Close(); err != nil {
			t.Fatalf("Close on uninitialized client returned error: %v", err)
		}
		if err := c.Ping(ctx); err == nil {
			t.Fatal("Ping should fail on uninitialized client")
		}
		if err := c.Publish(ctx, model.Policy{Scope: sc, SchemaVersion: 1, Revision: 1}); err == nil {
			t.Fatal("Publish should fail on uninitialized client")
		}
		if _, err := c.Load(ctx, sc); err == nil {
			t.Fatal("Load should fail on uninitialized client")
		}
		if _, err := c.Increment(ctx, sc, 1, "flood", 1, time.Second, 1); err == nil {
			t.Fatal("Increment should fail on uninitialized client")
		}
		if _, err := c.Cooldown(ctx, sc, "trig-1", time.Second); err == nil {
			t.Fatal("Cooldown should fail on uninitialized client")
		}
		if _, err := c.CooldownFor(ctx, sc, "trig-1", 1, time.Second); err == nil {
			t.Fatal("CooldownFor should fail on uninitialized client")
		}
		if _, err := c.StartSession(ctx, Session{Scope: sc, UserID: 1, ContextChatID: 1, Kind: "K", Step: "S"}); err == nil {
			t.Fatal("StartSession should fail on uninitialized client")
		}
		if _, err := c.GetSession(ctx, 100, 1, 1); err == nil {
			t.Fatal("GetSession should fail on uninitialized client")
		}
		if _, err := c.Advance(ctx, Session{Scope: sc, ID: "id", UserID: 1, ContextChatID: 1, Version: 1}, "next", nil); err == nil {
			t.Fatal("Advance should fail on uninitialized client")
		}
		if err := c.EndSession(ctx, Session{Scope: sc, ID: "id", UserID: 1, ContextChatID: 1}); err == nil {
			t.Fatal("EndSession should fail on uninitialized client")
		}
		if _, err := c.CurrentPolicies(ctx, nil); err == nil {
			t.Fatal("CurrentPolicies should fail on uninitialized client")
		}
		if _, err := c.ServerEpoch(ctx); err == nil {
			t.Fatal("ServerEpoch should fail on uninitialized client")
		}
		if _, _, err := c.Subscribe(ctx); err == nil {
			t.Fatal("Subscribe should fail on uninitialized client")
		}
	}

	// Client with a non-dialing handle verifies pre-Redis validation boundaries.
	c := &Client{R: redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})}
	defer c.Close()

	// Publish validation.
	unsealed := model.Policy{Scope: sc, SchemaVersion: 1, Revision: 1, Lifecycle: "ACTIVE", OwnerID: 10}
	if err := c.Publish(ctx, unsealed); !errors.Is(err, ErrConflict) {
		t.Fatalf("Publish(unsealed) = %v, want ErrConflict", err)
	}
	badSchema := unsealed
	badSchema.SchemaVersion = 2
	_ = badSchema.Seal()
	if err := c.Publish(ctx, badSchema); !errors.Is(err, ErrConflict) {
		t.Fatalf("Publish(schema=2) = %v, want ErrConflict", err)
	}
	privatePol := unsealed
	privatePol.Scope = positiveScope
	_ = privatePol.Seal()
	if err := c.Publish(ctx, privatePol); !errors.Is(err, ErrConflict) {
		t.Fatalf("Publish(positive chat_id) = %v, want ErrConflict", err)
	}

	// Load validation.
	if _, err := c.Load(ctx, positiveScope); !errors.Is(err, ErrConflict) {
		t.Fatalf("Load(positive chat_id) = %v, want ErrConflict", err)
	}

	// Counter validation.
	if _, err := c.Increment(ctx, positiveScope, 1, "flood", 1, time.Second, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("Increment(positive chat) = %v, want ErrConflict", err)
	}
	if _, err := c.Increment(ctx, sc, 1, "unknown", 1, time.Second, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("Increment(bad kind) = %v, want ErrConflict", err)
	}
	if _, err := c.Increment(ctx, sc, 1, "flood", 1, time.Microsecond, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("Increment(sub-ms window) = %v, want ErrConflict", err)
	}
	if _, err := c.Increment(ctx, sc, 1, "flood", 1, time.Second, -1); !errors.Is(err, ErrConflict) {
		t.Fatalf("Increment(negative event) = %v, want ErrConflict", err)
	}

	// Cooldown validation (including Redis key injection rejection).
	for _, badTrigger := range []string{"", "bad:key", "has space", strings.Repeat("a", 65)} {
		if _, err := c.Cooldown(ctx, sc, badTrigger, time.Second); !errors.Is(err, ErrConflict) {
			t.Errorf("Cooldown(%q) = %v, want ErrConflict", badTrigger, err)
		}
		if _, err := c.CooldownFor(ctx, sc, badTrigger, 1, time.Second); !errors.Is(err, ErrConflict) {
			t.Errorf("CooldownFor(%q) = %v, want ErrConflict", badTrigger, err)
		}
	}
	if _, err := c.CooldownFor(ctx, sc, "trig-1", -1, time.Second); !errors.Is(err, ErrConflict) {
		t.Fatalf("CooldownFor(negative event) = %v, want ErrConflict", err)
	}
	if _, err := c.Cooldown(ctx, sc, "trig-1", 500*time.Millisecond); !errors.Is(err, ErrConflict) {
		t.Fatalf("Cooldown(<1s) = %v, want ErrConflict", err)
	}

	// Session validation & size bounds.
	if _, err := c.StartSession(ctx, Session{Scope: sc, UserID: 1, ContextChatID: 1, Kind: "", Step: "S"}); !errors.Is(err, ErrSession) {
		t.Fatalf("StartSession(empty kind) = %v, want ErrSession", err)
	}
	oversized := json.RawMessage(`{"blob":"` + strings.Repeat("x", maxSessionBytes+16) + `"}`)
	if _, err := c.StartSession(ctx, Session{Scope: sc, UserID: 1, ContextChatID: 1, Kind: "K", Step: "S", Data: oversized}); !errors.Is(err, ErrSession) {
		t.Fatalf("StartSession(oversized) = %v, want ErrSession", err)
	}
	if _, err := c.GetSession(ctx, 0, 1, 1); !errors.Is(err, ErrSession) {
		t.Fatalf("GetSession(bot=0) = %v, want ErrSession", err)
	}
	expired := Session{Scope: sc, ID: "tok", UserID: 1, ContextChatID: 1, Version: 1, ExpiresAt: time.Now().UTC().Add(-time.Second)}
	if _, err := c.Advance(ctx, expired, "next", nil); !errors.Is(err, ErrSession) {
		t.Fatalf("Advance(expired) = %v, want ErrSession", err)
	}
	if err := c.EndSession(ctx, Session{Scope: sc, UserID: 1, ContextChatID: 1}); !errors.Is(err, ErrSession) {
		t.Fatalf("EndSession(empty ID) = %v, want ErrSession", err)
	}

	// CurrentPolicies empty fast-path and invalid head rejection.
	empty, err := c.CurrentPolicies(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("CurrentPolicies(nil) = (%v, %v), want empty map and nil error", empty, err)
	}
	if _, err := c.CurrentPolicies(ctx, []model.PolicyHead{{Scope: positiveScope, Revision: 1}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("CurrentPolicies(positive chat) = %v, want ErrConflict", err)
	}
	if _, err := c.CurrentPolicies(ctx, []model.PolicyHead{{Scope: sc, Revision: 0}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("CurrentPolicies(rev=0) = %v, want ErrConflict", err)
	}
}

func TestLuaScriptsContractSanity(t *testing.T) {
	checks := map[string][]string{
		"publishScript":      {"IMMUTABLE_REVISION_CONFLICT", "PEXPIRE", "PUBLISH"},
		"counterScript":      {"TIME", "ZREMRANGEBYSCORE", "ZADD", "PEXPIRE", "ZCARD"},
		"startSessionScript": {"DEL", "SET", "PX"},
		"advanceScript":      {"cjson.decode", "KEEPTTL"},
		"endScript":          {"cjson.decode", "DEL"},
		"cooldownScript":     {"GET", "SET", "PX"},
	}
	scripts := map[string]string{
		"publishScript":      publishScript,
		"counterScript":      counterScript,
		"startSessionScript": startSessionScript,
		"advanceScript":      advanceScript,
		"endScript":          endScript,
		"cooldownScript":     cooldownScript,
	}
	for name, tokens := range checks {
		body := scripts[name]
		for _, tok := range tokens {
			if !strings.Contains(body, tok) {
				t.Errorf("%s missing expected Lua token %q", name, tok)
			}
		}
	}
}
