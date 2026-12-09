package redisstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"groupmanager/internal/model"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("real Redis integration requires TEST_REDIS_ADDR")
	}
	password := os.Getenv("TEST_REDIS_PASSWORD")
	if f := os.Getenv("TEST_REDIS_PASSWORD_FILE"); f != "" {
		b, e := os.ReadFile(f)
		if e != nil {
			t.Fatal("cannot read synthetic Redis credential")
		}
		password = strings.TrimSpace(string(b))
	}
	c := New(addr, os.Getenv("TEST_REDIS_USER"), password, 10)
	t.Cleanup(func() { _ = c.Close() })
	if e := c.Ping(context.Background()); e != nil {
		t.Fatal("Redis unavailable")
	}
	return c
}
func TestRealAtomicCounters(t *testing.T) {
	c := testClient(t)
	ctx := context.Background()
	scope := model.Scope{BotID: 987654, ChatID: -time.Now().UnixNano()}
	var wg sync.WaitGroup
	errs := make(chan error, 100)
	for i := range 100 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, e := c.Increment(ctx, scope, 5, "flood", 1, time.Second, int64(i))
			if e != nil {
				errs <- e
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
	n, e := c.Increment(ctx, scope, 5, "flood", 1, time.Second, 99)
	if e != nil || n != 100 {
		t.Fatalf("atomic dedup count %d", n)
	}
	n, e = c.Increment(ctx, scope, 6, "flood", 1, time.Second, 99)
	if e != nil || n != 1 {
		t.Fatal("cross-user leak")
	}
	key := fmt.Sprintf("tgm:v1:counter:%d:%d:%d:flood:1", scope.BotID, scope.ChatID, 5)
	ttl, e := c.R.PTTL(ctx, key).Result()
	if e != nil || ttl <= 0 || ttl > time.Second {
		t.Fatal("missing bounded expiration")
	}
	time.Sleep(1100 * time.Millisecond)
	n, e = c.Increment(ctx, scope, 5, "flood", 1, time.Second, 101)
	if e != nil || n != 1 {
		t.Fatal("counter did not expire")
	}
}
func TestRealPublicationAndSessions(t *testing.T) {
	c := testClient(t)
	ctx := context.Background()
	scope := model.Scope{BotID: 987655, ChatID: -time.Now().UnixNano()}
	p := model.Policy{Scope: scope, SchemaVersion: 1, Revision: 9007199254740993, Lifecycle: "ACTIVE", OwnerID: 4}
	if e := p.Seal(); e != nil {
		t.Fatal(e)
	}
	if e := c.Publish(ctx, p); e != nil {
		t.Fatal(e)
	}
	q, e := c.Load(ctx, scope)
	if e != nil || q.Revision != p.Revision {
		t.Fatal("large int revision lost")
	}
	p.Revision--
	_ = p.Seal()
	if e = c.Publish(ctx, p); !errors.Is(e, ErrConflict) {
		t.Fatal("stale revision accepted")
	}
	s, e := c.StartSession(ctx, Session{Scope: scope, UserID: 4, ContextChatID: 4, Kind: "FILTER", Step: "words"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.GetSession(ctx, scope.BotID, 5, 4); !errors.Is(e, ErrSession) {
		t.Fatal("cross-user session")
	}
	a, e := c.Advance(ctx, s, "done", json.RawMessage(`{}`))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Advance(ctx, s, "stale", nil); !errors.Is(e, ErrSession) {
		t.Fatal("stale session advanced")
	}
	if e = c.EndSession(ctx, a); e != nil {
		t.Fatal(e)
	}
	if _, e = c.GetSession(ctx, scope.BotID, 4, 4); !errors.Is(e, ErrSession) {
		t.Fatal("completed session alive")
	}
	_ = c.R.Del(ctx, ActiveKey(scope), RevisionKey(scope, q.Revision)).Err()
}
func TestUnavailableCountersExplicit(t *testing.T) {
	c := New("127.0.0.1:1", "", "", 1)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, e := c.Increment(ctx, model.Scope{BotID: 1, ChatID: -1}, 1, "flood", 1, time.Second, 1); e == nil {
		t.Fatal("failure fabricated success")
	}
}

func TestRealMessageLimitUsesFixedWindow(t *testing.T) {
	c := testClient(t)
	ctx := context.Background()
	scope := model.Scope{BotID: 987656, ChatID: -time.Now().UnixNano()}
	window := 800 * time.Millisecond
	if n, e := c.Increment(ctx, scope, 5, "limit", 1, window, 1); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	time.Sleep(300 * time.Millisecond)
	if n, e := c.Increment(ctx, scope, 5, "limit", 1, window, 2); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	key := fmt.Sprintf("tgm:v1:counter:%d:%d:5:limit:1", scope.BotID, scope.ChatID)
	ttl, e := c.R.PTTL(ctx, key).Result()
	if e != nil || ttl > 650*time.Millisecond {
		t.Fatal("fixed limit window was extended by new messages")
	}
	time.Sleep(550 * time.Millisecond)
	if n, e := c.Increment(ctx, scope, 5, "limit", 1, window, 3); e != nil || n != 1 {
		t.Fatal("message limit did not reset at original expiry", n, e)
	}
}
