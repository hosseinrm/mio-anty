package redisstate

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"groupmanager/internal/model"
)

const (
	GlobalFilterWordsKey  = "tgm:v1:global_filter:words"
	GlobalFilterSeededKey = "tgm:v1:global_filter:seeded"
	GlobalFilterChangedCh = "tgm:v1:global_filter:changed"

	globalFilterBatchSize     = 512
	maxGlobalFilterRunes      = 256
	globalFilterSubAckTimeout = 5 * time.Second
)

func sanitizeGlobalFilterErr(err error, fallback string) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New(fallback)
}

func normalizeGlobalFilterWords(rawWords []string) []string {
	if len(rawWords) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(rawWords))
	out := make([]string, 0, len(rawWords))
	for _, raw := range rawWords {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > maxGlobalFilterRunes {
			continue
		}
		norm := model.NormalizeText(trimmed)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

// EnsureSeeded atomically sets GlobalFilterSeededKey with NX and, only when NX
// succeeds on first-ever boot, inserts the normalized seed words into
// GlobalFilterWordsKey. Subsequent boots observe NX=false and never re-insert
// words that were intentionally removed by a SuperAdmin.
func (c *Client) EnsureSeeded(ctx context.Context, normWords []string) (seeded bool, count int64, err error) {
	if c == nil || c.R == nil {
		return false, 0, errors.New("Redis client not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	clean := normalizeGlobalFilterWords(normWords)

	ok, err := c.R.SetNX(ctx, GlobalFilterSeededKey, "1", 0).Result()
	if err != nil {
		return false, 0, sanitizeGlobalFilterErr(err, "Redis global filter seed unavailable")
	}
	if !ok {
		return false, 0, nil
	}
	if len(clean) == 0 {
		return true, 0, nil
	}

	var total int64
	for start := 0; start < len(clean); start += globalFilterBatchSize {
		end := start + globalFilterBatchSize
		if end > len(clean) {
			end = len(clean)
		}
		args := make([]any, end-start)
		for i, w := range clean[start:end] {
			args[i] = w
		}
		n, addErr := c.R.SAdd(ctx, GlobalFilterWordsKey, args...).Result()
		if addErr != nil {
			if total == 0 {
				// Best-effort rollback of the seed guard when nothing was written so
				// a transient write failure does not permanently freeze an empty set.
				_ = c.R.Del(ctx, GlobalFilterSeededKey).Err()
			}
			return false, total, sanitizeGlobalFilterErr(addErr, "Redis global filter seed write unavailable")
		}
		total += n
	}
	if total > 0 {
		// Best-effort notification so concurrently booting nodes reload promptly.
		_ = c.R.Publish(ctx, GlobalFilterChangedCh, strconv.FormatInt(time.Now().UTC().UnixNano(), 10)).Err()
	}
	return true, total, nil
}

// ListGlobalFilters returns all members of GlobalFilterWordsKey sorted in
// ascending lexicographical order.
func (c *Client) ListGlobalFilters(ctx context.Context) ([]string, error) {
	if c == nil || c.R == nil {
		return nil, errors.New("Redis client not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	words, err := c.R.SMembers(ctx, GlobalFilterWordsKey).Result()
	if err != nil {
		return nil, sanitizeGlobalFilterErr(err, "Redis global filter list unavailable")
	}
	slices.Sort(words)
	return words, nil
}

// AddGlobalFilters normalizes and adds words to GlobalFilterWordsKey. When at
// least one new word is added, it publishes a unix-nanosecond timestamp to
// GlobalFilterChangedCh.
func (c *Client) AddGlobalFilters(ctx context.Context, normWords ...string) (int64, error) {
	if c == nil || c.R == nil {
		return 0, errors.New("Redis client not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	clean := normalizeGlobalFilterWords(normWords)
	if len(clean) == 0 {
		return 0, nil
	}

	var added int64
	for start := 0; start < len(clean); start += globalFilterBatchSize {
		end := start + globalFilterBatchSize
		if end > len(clean) {
			end = len(clean)
		}
		args := make([]any, end-start)
		for i, w := range clean[start:end] {
			args[i] = w
		}
		n, err := c.R.SAdd(ctx, GlobalFilterWordsKey, args...).Result()
		if err != nil {
			if added > 0 {
				_ = c.R.Publish(ctx, GlobalFilterChangedCh, strconv.FormatInt(time.Now().UTC().UnixNano(), 10)).Err()
			}
			return added, sanitizeGlobalFilterErr(err, "Redis global filter write unavailable")
		}
		added += n
	}
	if added > 0 {
		if err := c.R.Publish(ctx, GlobalFilterChangedCh, strconv.FormatInt(time.Now().UTC().UnixNano(), 10)).Err(); err != nil {
			return added, sanitizeGlobalFilterErr(err, "Redis global filter notification unavailable")
		}
	}
	return added, nil
}

// RemoveGlobalFilters normalizes and removes words from GlobalFilterWordsKey.
// When at least one word is removed, it publishes a unix-nanosecond timestamp
// to GlobalFilterChangedCh.
func (c *Client) RemoveGlobalFilters(ctx context.Context, normWords ...string) (int64, error) {
	if c == nil || c.R == nil {
		return 0, errors.New("Redis client not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	clean := normalizeGlobalFilterWords(normWords)
	if len(clean) == 0 {
		return 0, nil
	}

	var removed int64
	for start := 0; start < len(clean); start += globalFilterBatchSize {
		end := start + globalFilterBatchSize
		if end > len(clean) {
			end = len(clean)
		}
		args := make([]any, end-start)
		for i, w := range clean[start:end] {
			args[i] = w
		}
		n, err := c.R.SRem(ctx, GlobalFilterWordsKey, args...).Result()
		if err != nil {
			if removed > 0 {
				_ = c.R.Publish(ctx, GlobalFilterChangedCh, strconv.FormatInt(time.Now().UTC().UnixNano(), 10)).Err()
			}
			return removed, sanitizeGlobalFilterErr(err, "Redis global filter delete unavailable")
		}
		removed += n
	}
	if removed > 0 {
		if err := c.R.Publish(ctx, GlobalFilterChangedCh, strconv.FormatInt(time.Now().UTC().UnixNano(), 10)).Err(); err != nil {
			return removed, sanitizeGlobalFilterErr(err, "Redis global filter notification unavailable")
		}
	}
	return removed, nil
}

// SubscribeGlobalFilterChanges subscribes to GlobalFilterChangedCh and invokes
// onChange on each received message until ctx is canceled or the underlying
// Redis Pub/Sub connection closes.
func (c *Client) SubscribeGlobalFilterChanges(ctx context.Context, onChange func()) error {
	return c.SubscribeGlobalFilterChangesReady(ctx, nil, onChange)
}

// SubscribeGlobalFilterChangesReady behaves like SubscribeGlobalFilterChanges
// and invokes onReady once Redis acknowledges SUBSCRIBE, allowing callers to
// synchronize startup before accepting concurrent mutations.
func (c *Client) SubscribeGlobalFilterChangesReady(ctx context.Context, onReady func(), onChange func()) error {
	if c == nil || c.R == nil {
		return errors.New("Redis client not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sub := c.R.Subscribe(ctx, GlobalFilterChangedCh)
	ackCtx, cancel := context.WithTimeout(ctx, globalFilterSubAckTimeout)
	_, err := sub.Receive(ackCtx)
	cancel()
	if err != nil {
		_ = sub.Close()
		return sanitizeGlobalFilterErr(err, "Redis global filter subscription unavailable")
	}
	defer func() { _ = sub.Close() }()
	if onReady != nil {
		onReady()
	}
	raw := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-raw:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return errors.New("Redis global filter subscription closed")
			}
			if msg == nil {
				continue
			}
			if onChange != nil {
				onChange()
			}
		}
	}
}
