// Package redisstate is the sole adapter for shared, non-authoritative Redis state.
package redisstate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"groupmanager/internal/model"
	"groupmanager/internal/telemetry"
)

const (
	Channel         = "tgm:v1:policy:changed"
	maxSessionBytes = 64 * 1024
)

var (
	ErrConflict          = errors.New("runtime state conflict")
	ErrImmutableConflict = errors.New("immutable revision payload conflict")
	ErrSession           = errors.New("invalid or expired session")
)

type Client struct {
	R       *redis.Client
	Metrics *telemetry.Metrics
}

func New(addr, user, password string, pool int) *Client {
	ensureLogging()
	if pool < 0 {
		pool = 0
	}
	return &Client{R: redis.NewClient(&redis.Options{Addr: addr, Username: user, Password: password, PoolSize: pool, MinIdleConns: 1, DialTimeout: 2 * time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second, MaxRetries: 0, DisableIdentity: true})}
}
func (c *Client) Close() error {
	if c == nil || c.R == nil {
		return nil
	}
	return c.R.Close()
}
func (c *Client) Ping(ctx context.Context) error {
	if c == nil || c.R == nil {
		return errors.New("Redis client not initialized")
	}
	return c.R.Ping(ctx).Err()
}
func prefix(s model.Scope) string { return fmt.Sprintf("tgm:v1:policy:%d:%d", s.BotID, s.ChatID) }
func RevisionKey(s model.Scope, rev int64) string {
	return fmt.Sprintf("%s:revision:%020d", prefix(s), rev)
}
func ActiveKey(s model.Scope) string { return prefix(s) + ":active" }

// ParseNotification parses a policy-change Pub/Sub message of the form
// "<bot_id>:<chat_id>:<revision>".
func ParseNotification(payload string) (model.PolicyHead, error) {
	parts := strings.Split(payload, ":")
	if len(parts) != 3 {
		return model.PolicyHead{}, ErrConflict
	}
	botID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || botID <= 0 {
		return model.PolicyHead{}, ErrConflict
	}
	chatID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || chatID >= 0 {
		return model.PolicyHead{}, ErrConflict
	}
	rev, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || rev < 1 {
		return model.PolicyHead{}, ErrConflict
	}
	return model.PolicyHead{Scope: model.Scope{BotID: botID, ChatID: chatID}, Revision: rev}, nil
}

// Subscribe opens a Pub/Sub subscription to policy change notifications.
// The returned channel yields raw notification payloads and closes when ctx is
// canceled, closeFn is called, or the underlying Redis connection drops.
func (c *Client) Subscribe(ctx context.Context) (<-chan string, func() error, error) {
	if c == nil || c.R == nil {
		return nil, nil, errors.New("Redis client not initialized")
	}
	sub := c.R.Subscribe(ctx, Channel)
	if _, err := sub.Receive(ctx); err != nil {
		_ = sub.Close()
		return nil, nil, errors.New("Redis subscription unavailable")
	}
	raw := sub.Channel()
	out := make(chan string, 32)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-raw:
				if !ok {
					return
				}
				if msg == nil {
					continue
				}
				select {
				case out <- msg.Payload:
				default:
					// Escalate buffer overflow to a wildcard full reconciliation.
					select {
					case <-out:
					default:
					}
					select {
					case out <- "":
					default:
					}
				}
			}
		}
	}()
	return out, sub.Close, nil
}

// Complete payload, pointer switch and notification are one Redis operation. Old
// revisions expire after 24h; the active revision itself never expires.
const publishScript = `
local current=redis.call('GET',KEYS[1])
if current and current>ARGV[1] then return 0 end
local existing=redis.call('GET',KEYS[2])
if existing and existing~=ARGV[2] then return redis.error_reply('IMMUTABLE_REVISION_CONFLICT') end
if current==ARGV[1] and existing==ARGV[2] then return 1 end
redis.call('SET',KEYS[2],ARGV[2])
if current and current~=ARGV[1] then redis.call('PEXPIRE',ARGV[4]..current,86400000) end
redis.call('SET',KEYS[1],ARGV[1])
redis.call('PUBLISH',ARGV[3],ARGV[5])
return 1`

func (c *Client) Publish(ctx context.Context, p model.Policy) error {
	if c == nil || c.R == nil {
		return errors.New("Redis client not initialized")
	}
	if !p.Scope.Valid() || p.ChatID >= 0 || p.Revision < 1 || p.SchemaVersion != 1 {
		return ErrConflict
	}
	h, e := p.Hash()
	if e != nil || p.ContentHash == "" || h != p.ContentHash {
		return ErrConflict
	}
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	n, e := c.R.Eval(ctx, publishScript, []string{ActiveKey(p.Scope), RevisionKey(p.Scope, p.Revision)}, fmt.Sprintf("%020d", p.Revision), string(b), Channel, prefix(p.Scope)+":revision:", fmt.Sprintf("%d:%d:%d", p.BotID, p.ChatID, p.Revision)).Int()
	if e != nil {
		if strings.Contains(e.Error(), "IMMUTABLE_REVISION_CONFLICT") {
			return ErrImmutableConflict
		}
		return errors.New("Redis policy publication unavailable")
	}
	if n == 0 {
		return ErrConflict
	}
	return nil
}
func (c *Client) Load(ctx context.Context, s model.Scope) (model.Policy, error) {
	var p model.Policy
	if c == nil || c.R == nil {
		return p, errors.New("Redis client not initialized")
	}
	if !s.Valid() || s.ChatID >= 0 {
		return p, ErrConflict
	}
	rev, e := c.R.Get(ctx, ActiveKey(s)).Result()
	if e != nil {
		return p, e
	}
	n, e := strconv.ParseInt(rev, 10, 64)
	if e != nil || n < 1 {
		return p, ErrConflict
	}
	b, e := c.R.Get(ctx, RevisionKey(s, n)).Bytes()
	if e != nil {
		return p, e
	}
	if e = json.Unmarshal(b, &p); e != nil {
		return p, ErrConflict
	}
	h, e := p.Hash()
	if e != nil || p.Scope != s || p.Revision != n || p.SchemaVersion != 1 || p.ContentHash != h {
		return p, ErrConflict
	}
	return p, nil
}

// Redis TIME avoids client clock skew. A sorted set deduplicates durable inbox
// retries by update ID. Expiration bounds both cardinality and lifetime.
const counterScript = `
local t=redis.call('TIME')
local now=t[1]*1000+math.floor(t[2]/1000)
if ARGV[3]=='limit' then
 redis.call('ZADD',KEYS[1],'NX',now,ARGV[2])
 if redis.call('PTTL',KEYS[1])<0 then redis.call('PEXPIRE',KEYS[1],ARGV[1]) end
 return redis.call('ZCARD',KEYS[1])
end
redis.call('ZREMRANGEBYSCORE',KEYS[1],'-inf',now-ARGV[1])
redis.call('ZADD',KEYS[1],'NX',now,ARGV[2])
redis.call('PEXPIRE',KEYS[1],ARGV[1])
return redis.call('ZCARD',KEYS[1])`

func (c *Client) Increment(ctx context.Context, s model.Scope, user int64, kind string, rev int64, window time.Duration, event int64) (int64, error) {
	if c == nil || c.R == nil {
		return 0, errors.New("Redis client not initialized")
	}
	if !s.Valid() || s.ChatID >= 0 || user < 1 || rev < 1 || event < 0 || (kind != "flood" && kind != "limit") || window < time.Millisecond || window > 30*24*time.Hour {
		return 0, ErrConflict
	}
	key := fmt.Sprintf("tgm:v1:counter:%d:%d:%d:%s:%d", s.BotID, s.ChatID, user, kind, rev)
	if c.Metrics != nil {
		c.Metrics.Inc("checker_" + kind + "_counter_operations_total")
	}
	n, e := c.R.Eval(ctx, counterScript, []string{key}, window.Milliseconds(), event, kind).Int64()
	if e != nil {
		if c.Metrics != nil {
			c.Metrics.Inc("checker_stateful_dependency_failures_total")
		}
		return 0, errors.New("Redis counter unavailable")
	}
	return n, nil
}
func (c *Client) Cooldown(ctx context.Context, s model.Scope, trigger string, d time.Duration) (bool, error) {
	if c == nil || c.R == nil {
		return false, errors.New("Redis client not initialized")
	}
	if !s.Valid() || s.ChatID >= 0 || !telemetry.ValidID(trigger) || d < time.Second || d > 24*time.Hour {
		return false, ErrConflict
	}
	ok, e := c.R.SetNX(ctx, fmt.Sprintf("tgm:v1:cooldown:%d:%d:%s", s.BotID, s.ChatID, trigger), "1", d).Result()
	if e != nil {
		return false, errors.New("Redis cooldown unavailable")
	}
	return ok, nil
}

type Session struct {
	model.Scope
	ID            string          `json:"id"`
	UserID        int64           `json:"user_id"`
	ContextChatID int64           `json:"context_chat_id"`
	Version       int             `json:"version"`
	Kind          string          `json:"kind"`
	Step          string          `json:"step"`
	Data          json.RawMessage `json:"data,omitempty"`
	ExpiresAt     time.Time       `json:"expires_at"`
}

func sessionIndex(bot, user, contextChat int64) string {
	return fmt.Sprintf("tgm:v1:session-index:%d:%d:%d", bot, user, contextChat)
}
func sessionKey(s Session) string {
	return fmt.Sprintf("tgm:v1:session:%d:%d:%d:%d", s.BotID, s.ChatID, s.UserID, s.ContextChatID)
}
func Token() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic("OS entropy unavailable")
	}
	return hex.EncodeToString(b[:])
}

const startSessionScript = `local old=redis.call('GET',KEYS[1]); if old then redis.call('DEL',old) end; redis.call('SET',KEYS[2],ARGV[1],'PX',ARGV[2]); redis.call('SET',KEYS[1],KEYS[2],'PX',ARGV[2]); return 1`

func (c *Client) StartSession(ctx context.Context, s Session) (Session, error) {
	if c == nil || c.R == nil {
		return s, errors.New("Redis client not initialized")
	}
	if !s.Scope.Valid() || s.UserID < 1 || s.ContextChatID == 0 || s.Kind == "" || s.Step == "" {
		return s, ErrSession
	}
	s.ID = Token()
	s.Version = 1
	s.ExpiresAt = time.Now().UTC().Add(15 * time.Minute)
	b, e := json.Marshal(s)
	if e != nil || len(b) > maxSessionBytes {
		return s, ErrSession
	}
	if e = c.R.Eval(ctx, startSessionScript, []string{sessionIndex(s.BotID, s.UserID, s.ContextChatID), sessionKey(s)}, string(b), int64(15*time.Minute/time.Millisecond)).Err(); e != nil {
		return s, errors.New("Redis session unavailable")
	}
	return s, nil
}
func (c *Client) GetSession(ctx context.Context, bot, user, contextChat int64) (Session, error) {
	var s Session
	if c == nil || c.R == nil {
		return s, errors.New("Redis client not initialized")
	}
	if bot <= 0 || user <= 0 || contextChat == 0 {
		return s, ErrSession
	}
	key, e := c.R.Get(ctx, sessionIndex(bot, user, contextChat)).Result()
	if e != nil {
		return s, ErrSession
	}
	b, e := c.R.Get(ctx, key).Bytes()
	if e != nil {
		return s, ErrSession
	}
	if e = json.Unmarshal(b, &s); e != nil || s.BotID != bot || s.UserID != user || s.ContextChatID != contextChat || !s.ExpiresAt.After(time.Now().UTC()) || sessionKey(s) != key {
		return Session{}, ErrSession
	}
	return s, nil
}

const advanceScript = `local old=redis.call('GET',KEYS[1]);if not old then return 0 end;local s=cjson.decode(old);if s.id~=ARGV[1] or s.version~=tonumber(ARGV[2]) then return 0 end;redis.call('SET',KEYS[1],ARGV[3],'KEEPTTL');return 1`

func (c *Client) Advance(ctx context.Context, s Session, step string, data json.RawMessage) (Session, error) {
	if c == nil || c.R == nil {
		return s, errors.New("Redis client not initialized")
	}
	if !s.Scope.Valid() || s.ID == "" || s.UserID < 1 || s.ContextChatID == 0 || s.Version < 1 || step == "" || (!s.ExpiresAt.IsZero() && !s.ExpiresAt.After(time.Now().UTC())) {
		return s, ErrSession
	}
	old := s.Version
	s.Version++
	s.Step = step
	s.Data = data
	b, e := json.Marshal(s)
	if e != nil || len(b) > maxSessionBytes {
		return s, ErrSession
	}
	n, e := c.R.Eval(ctx, advanceScript, []string{sessionKey(s)}, s.ID, old, string(b)).Int()
	if e != nil {
		return s, errors.New("Redis session unavailable")
	}
	if n != 1 {
		return s, ErrSession
	}
	return s, nil
}

const endScript = `local old=redis.call('GET',KEYS[1]);if not old then return 0 end;local s=cjson.decode(old);if s.id~=ARGV[1] then return 0 end;redis.call('DEL',KEYS[1]);if redis.call('GET',KEYS[2])==KEYS[1] then redis.call('DEL',KEYS[2]) end;return 1`

func (c *Client) EndSession(ctx context.Context, s Session) error {
	if c == nil || c.R == nil {
		return errors.New("Redis client not initialized")
	}
	if !s.Scope.Valid() || s.ID == "" || s.UserID < 1 || s.ContextChatID == 0 {
		return ErrSession
	}
	n, e := c.R.Eval(ctx, endScript, []string{sessionKey(s), sessionIndex(s.BotID, s.UserID, s.ContextChatID)}, s.ID).Int()
	if e != nil {
		return errors.New("Redis session unavailable")
	}
	if n != 1 {
		return ErrSession
	}
	return nil
}

const cooldownScript = `local old=redis.call('GET',KEYS[1]);if old==ARGV[1] then return 1 end;if old then return 0 end;redis.call('SET',KEYS[1],ARGV[1],'PX',ARGV[2]);return 1`

// CooldownFor lets the same durable update retry without losing its response if
// the process died between reserving a cooldown and committing its action job.
func (c *Client) CooldownFor(ctx context.Context, s model.Scope, trigger string, event int64, d time.Duration) (bool, error) {
	if c == nil || c.R == nil {
		return false, errors.New("Redis client not initialized")
	}
	if !s.Valid() || s.ChatID >= 0 || !telemetry.ValidID(trigger) || event < 0 || d < time.Second || d > 24*time.Hour {
		return false, ErrConflict
	}
	n, e := c.R.Eval(ctx, cooldownScript, []string{fmt.Sprintf("tgm:v1:cooldown:%d:%d:%s", s.BotID, s.ChatID, trigger)}, event, d.Milliseconds()).Int()
	if e != nil {
		return false, errors.New("Redis cooldown unavailable")
	}
	return n == 1, nil
}

// CurrentPolicies pipelines revision/complete-payload presence checks. It is
// exclusively control-plane traffic, and avoids serial per-group round trips.
func (c *Client) CurrentPolicies(ctx context.Context, heads []model.PolicyHead) (map[model.Scope]bool, error) {
	if c == nil || c.R == nil {
		return nil, errors.New("Redis client not initialized")
	}
	if len(heads) == 0 {
		return map[model.Scope]bool{}, nil
	}
	for _, h := range heads {
		if !h.Scope.Valid() || h.ChatID >= 0 || h.Revision < 1 {
			return nil, ErrConflict
		}
	}
	type check struct {
		rev     *redis.StringCmd
		payload *redis.IntCmd
	}
	checks := make([]check, len(heads))
	_, e := c.R.Pipelined(ctx, func(p redis.Pipeliner) error {
		for i, h := range heads {
			checks[i] = check{p.Get(ctx, ActiveKey(h.Scope)), p.Exists(ctx, RevisionKey(h.Scope, h.Revision))}
		}
		return nil
	})
	if e != nil && !errors.Is(e, redis.Nil) {
		return nil, errors.New("Redis revision reconciliation unavailable")
	}
	out := make(map[model.Scope]bool, len(heads))
	for i, h := range heads {
		if checks[i].payload.Err() != nil {
			return nil, errors.New("Redis payload reconciliation unavailable")
		}
		if e := checks[i].rev.Err(); e != nil && !errors.Is(e, redis.Nil) {
			return nil, errors.New("Redis active reconciliation unavailable")
		}
		out[h.Scope] = checks[i].rev.Val() == fmt.Sprintf("%020d", h.Revision) && checks[i].payload.Val() == 1
	}
	return out, nil
}
func (c *Client) ServerEpoch(ctx context.Context) (string, error) {
	if c == nil || c.R == nil {
		return "", errors.New("Redis client not initialized")
	}
	info, e := c.R.Info(ctx, "server").Result()
	if e != nil {
		return "", errors.New("Redis server state unavailable")
	}
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(line, "run_id:") {
			if id := strings.TrimSpace(strings.TrimPrefix(line, "run_id:")); id != "" {
				return id, nil
			}
		}
	}
	return "", errors.New("Redis server epoch unavailable")
}
