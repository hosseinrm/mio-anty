// Package telemetry owns bounded metrics and allowlisted structured operational events.
package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type contextKey struct{}

func Correlate(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}
func RequestID() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "entropy-unavailable"
	}
	return hex.EncodeToString(b[:])
}
func Logger(w io.Writer, level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			a.Key = "timestamp"
			a.Value = slog.StringValue(a.Value.Time().UTC().Format(time.RFC3339Nano))
		}
		if a.Key == slog.MessageKey {
			a.Key = "message"
		}
		return a
	}})).With("service.name", "telegram-group-manager", "service.version", "v1")
}

// Events never accept arbitrary error strings, payloads, headers, or user text.
func Event(ctx context.Context, l *slog.Logger, level slog.Level, name, code string, attrs ...slog.Attr) {
	a := []slog.Attr{slog.String("event.name", name), slog.String("error.code", code)}
	if id, ok := ctx.Value(contextKey{}).(string); ok {
		a = append(a, slog.String("request.id", id))
	}
	for _, v := range attrs {
		switch v.Key {
		case "bot_id", "chat_id", "update_id", "job_id", "attempt", "revision", "duration_ms", "status", "operation":
			a = append(a, v)
		}
	}
	l.LogAttrs(ctx, level, name, a...)
}

type Metrics struct {
	values        sync.Map
	gauges        sync.Map
	durationCount atomic.Uint64
	durationNS    atomic.Uint64
	buckets       [8]atomic.Uint64
}

// Set is for bounded, application-defined metric names; identifiers and user
// strings must never be incorporated in names or labels.
func (m *Metrics) Set(name string, value int64) {
	v, _ := m.gauges.LoadOrStore(name, &atomic.Int64{})
	v.(*atomic.Int64).Store(value)
}

func (m *Metrics) Inc(name string) {
	v, _ := m.values.LoadOrStore(name, &atomic.Uint64{})
	v.(*atomic.Uint64).Add(1)
}

var bounds = []float64{.000001, .00001, .0001, .001, .01, .1, 1, 10}

func (m *Metrics) Observe(d time.Duration) {
	m.durationCount.Add(1)
	m.durationNS.Add(uint64(d))
	for i, b := range bounds {
		if d.Seconds() <= b {
			m.buckets[i].Add(1)
		}
	}
}
func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	m.values.Range(func(k, v any) bool { fmt.Fprintf(w, "%s %d\n", k.(string), v.(*atomic.Uint64).Load()); return true })
	m.gauges.Range(func(k, v any) bool { fmt.Fprintf(w, "%s %d\n", k.(string), v.(*atomic.Int64).Load()); return true })
	for i, b := range bounds {
		fmt.Fprintf(w, "checker_evaluation_duration_seconds_bucket{le=\"%g\"} %d\n", b, m.buckets[i].Load())
	}
	fmt.Fprintf(w, "checker_evaluation_duration_seconds_bucket{le=\"+Inf\"} %d\nchecker_evaluation_duration_seconds_count %d\nchecker_evaluation_duration_seconds_sum %g\n", m.durationCount.Load(), m.durationCount.Load(), float64(m.durationNS.Load())/1e9)
	var s runtime.MemStats
	runtime.ReadMemStats(&s)
	fmt.Fprintf(w, "go_goroutines %d\ngo_memstats_heap_alloc_bytes %d\n", runtime.NumGoroutine(), s.HeapAlloc)
}
func ValidID(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_", r) {
			return false
		}
	}
	return true
}
