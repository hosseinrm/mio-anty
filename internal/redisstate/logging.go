package redisstate

import (
	"context"
	"github.com/redis/go-redis/v9"
	"groupmanager/internal/telemetry"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

var loggingOnce sync.Once

type clientLogger struct {
	logger  *slog.Logger
	metrics *telemetry.Metrics
	last    atomic.Int64
}

// Library messages contain arbitrary dependency strings. The application owns
// full operation outcomes; here retain bounded reconnect notices without ever
// serializing the library format string, credentials, URLs or error arguments.
func (l *clientLogger) Printf(ctx context.Context, _ string, _ ...interface{}) {
	if l.metrics != nil {
		l.metrics.Inc("redis_client_notices_total")
	}
	now := time.Now().Unix()
	old := l.last.Load()
	if now-old >= 30 && l.last.CompareAndSwap(old, now) {
		telemetry.Event(ctx, l.logger, slog.LevelWarn, "redis.client.notice", "client_connection_notice")
	}
}
func ConfigureLogging(l *slog.Logger, m *telemetry.Metrics) {
	loggingOnce.Do(func() { redis.SetLogger(&clientLogger{logger: l, metrics: m}) })
}
func ensureLogging() { ConfigureLogging(telemetry.Logger(os.Stderr, "WARN"), nil) }
