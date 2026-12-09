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

type logTarget struct {
	logger  *slog.Logger
	metrics *telemetry.Metrics
}

var (
	loggingOnce        sync.Once
	activeClientLogger = &clientLogger{}
)

type clientLogger struct {
	logger  *slog.Logger
	metrics *telemetry.Metrics
	target  atomic.Pointer[logTarget]
	last    atomic.Int64
}

// Library messages contain arbitrary dependency strings. The application owns
// full operation outcomes; here retain bounded reconnect notices without ever
// serializing the library format string, credentials, URLs or error arguments.
func (l *clientLogger) Printf(ctx context.Context, _ string, _ ...interface{}) {
	if l == nil {
		return
	}
	logger, metrics := l.logger, l.metrics
	if t := l.target.Load(); t != nil {
		logger, metrics = t.logger, t.metrics
	}
	if metrics != nil {
		metrics.Inc("redis_client_notices_total")
	}
	now := time.Now().Unix()
	old := l.last.Load()
	if now-old >= 30 && l.last.CompareAndSwap(old, now) {
		telemetry.Event(ctx, logger, slog.LevelWarn, "redis.client.notice", "client_connection_notice")
	}
}

func ConfigureLogging(l *slog.Logger, m *telemetry.Metrics) {
	if l == nil {
		l = telemetry.Logger(os.Stderr, "WARN")
	}
	activeClientLogger.target.Store(&logTarget{logger: l, metrics: m})
	loggingOnce.Do(func() { redis.SetLogger(activeClientLogger) })
}

func ensureLogging() {
	if activeClientLogger.target.Load() == nil {
		activeClientLogger.target.CompareAndSwap(nil, &logTarget{logger: telemetry.Logger(os.Stderr, "WARN")})
	}
	loggingOnce.Do(func() { redis.SetLogger(activeClientLogger) })
}

