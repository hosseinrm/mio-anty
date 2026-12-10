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
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type contextKey struct{}

type traceContextKey struct{}

type traceContext struct {
	traceID string
	spanID  string
}

const (
	maxEventStringBytes   = 128
	maxHandlerStringBytes = 512
	maxMetricSeries       = 256
)

var (
	botTokenURLRe  = regexp.MustCompile(`/bot\d+:[A-Za-z0-9_-]{10,}`)
	botTokenBareRe = regexp.MustCompile(`\b\d{5,}:[A-Za-z0-9_-]{20,}\b`)
	credURLRe      = regexp.MustCompile(`(?i)\b(postgres|postgresql|redis|rediss|http|https)://[^:@/\s]*:[^@/\s]+@`)
	authHeaderRe   = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`)
	secretParamRe  = regexp.MustCompile(`(?i)\b(token|secret|password|passwd|api_key|apikey|key)=[^&\s]+`)
)

func Correlate(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if !ValidID(id) {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, id)
}

func CorrelationID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(contextKey{}).(string); ok && ValidID(id) {
		return id
	}
	return ""
}

func ParseTraceparent(header string) (traceID, spanID string, ok bool) {
	parts := strings.Split(strings.TrimSpace(header), "-")
	if len(parts) != 4 || parts[0] != "00" {
		return "", "", false
	}
	if !isValidHexID(parts[1], 32) || !isValidHexID(parts[2], 16) || !isLowerHex(parts[3], 2) {
		return "", "", false
	}
	return parts[1], parts[2], true
}

func WithTrace(ctx context.Context, traceID, spanID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if !isValidHexID(traceID, 32) || !isValidHexID(spanID, 16) {
		return ctx
	}
	return context.WithValue(ctx, traceContextKey{}, traceContext{traceID: traceID, spanID: spanID})
}

func TraceFromContext(ctx context.Context) (traceID, spanID string, ok bool) {
	if ctx == nil {
		return "", "", false
	}
	tc, ok := ctx.Value(traceContextKey{}).(traceContext)
	if !ok || !isValidHexID(tc.traceID, 32) || !isValidHexID(tc.spanID, 16) {
		return "", "", false
	}
	return tc.traceID, tc.spanID, true
}

func isLowerHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isValidHexID(s string, wantLen int) bool {
	if !isLowerHex(s, wantLen) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return true
		}
	}
	return false
}

func RequestID() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "entropy-unavailable"
	}
	return hex.EncodeToString(b[:])
}

// Redact scrubs credentials, bot tokens, auth headers, secret query parameters,
// and control characters (including newlines) to prevent secret leaks and log forgery.
func Redact(s string) string {
	if s == "" {
		return ""
	}
	s = botTokenURLRe.ReplaceAllString(s, "/bot[REDACTED]")
	s = botTokenBareRe.ReplaceAllString(s, "[REDACTED_TOKEN]")
	s = credURLRe.ReplaceAllString(s, "$1://[REDACTED]@")
	s = authHeaderRe.ReplaceAllString(s, "$1 [REDACTED]")
	s = secretParamRe.ReplaceAllString(s, "$1=[REDACTED]")
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && (s[n]&0xc0) == 0x80 {
		n--
	}
	return s[:n]
}

func sanitizeString(s string, maxBytes int) string {
	return truncateUTF8(Redact(s), maxBytes)
}

func Logger(w io.Writer, level string) *slog.Logger {
	if w == nil {
		w = io.Discard
	}
	l := slog.LevelInfo
	if normalized := strings.ToUpper(strings.TrimSpace(level)); normalized != "" {
		var parsed slog.Level
		if err := parsed.UnmarshalText([]byte(normalized)); err == nil {
			l = parsed
		}
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			a.Key = "timestamp"
			a.Value = slog.StringValue(a.Value.Time().UTC().Format(time.RFC3339Nano))
			return a
		}
		if a.Key == slog.MessageKey {
			a.Key = "message"
			a.Value = slog.StringValue(sanitizeString(a.Value.String(), maxHandlerStringBytes))
			return a
		}
		switch a.Value.Kind() {
		case slog.KindString:
			a.Value = slog.StringValue(sanitizeString(a.Value.String(), maxHandlerStringBytes))
		case slog.KindAny:
			if err, ok := a.Value.Any().(error); ok && err != nil {
				a.Value = slog.StringValue(sanitizeString(err.Error(), maxHandlerStringBytes))
			}
		}
		return a
	}})).With("service.name", "telegram-group-manager", "service.version", "v1")
}

// Events never accept arbitrary error strings, payloads, headers, or user text.
func Event(ctx context.Context, l *slog.Logger, level slog.Level, name, code string, attrs ...slog.Attr) {
	if l == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cleanName := sanitizeString(name, maxEventStringBytes)
	a := make([]slog.Attr, 0, len(attrs)+5)
	a = append(a, slog.String("event.name", cleanName))
	if cleanCode := sanitizeString(code, maxEventStringBytes); cleanCode != "" {
		a = append(a, slog.String("error.code", cleanCode))
	}
	if id := CorrelationID(ctx); id != "" {
		a = append(a, slog.String("request.id", id))
	}
	if traceID, spanID, ok := TraceFromContext(ctx); ok {
		a = append(a, slog.String("trace_id", traceID), slog.String("span_id", spanID))
	}
	for _, v := range attrs {
		switch v.Key {
		case "bot_id", "chat_id", "update_id", "job_id", "attempt", "revision", "duration_ms", "status", "operation", "terminal", "degraded", "http.request.method", "http.route", "http.response.status_code":
			switch v.Value.Kind() {
			case slog.KindString:
				a = append(a, slog.String(v.Key, sanitizeString(v.Value.String(), maxEventStringBytes)))
			case slog.KindInt64, slog.KindUint64, slog.KindFloat64, slog.KindBool, slog.KindDuration, slog.KindTime:
				a = append(a, v)
			}
		}
	}
	l.LogAttrs(ctx, level, cleanName, a...)
}

type Metrics struct {
	values                 sync.Map
	gauges                 sync.Map
	counterSeries          atomic.Int32
	gaugeSeries            atomic.Int32
	durationCount          atomic.Uint64
	durationNS             atomic.Uint64
	buckets                [8]atomic.Uint64
	globalFilterReloadsOK  atomic.Uint64
	globalFilterReloadsErr atomic.Uint64
}

func ValidMetricName(name string) bool {
	if len(name) < 1 || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == ':'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if i > 0 && !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

// Set is for bounded, application-defined metric names; identifiers and user
// strings must never be incorporated in names or labels.
func (m *Metrics) Set(name string, value int64) {
	if m == nil || !ValidMetricName(name) {
		return
	}
	if v, ok := m.gauges.Load(name); ok {
		v.(*atomic.Int64).Store(value)
		return
	}
	if m.gaugeSeries.Load() >= maxMetricSeries {
		return
	}
	v, loaded := m.gauges.LoadOrStore(name, &atomic.Int64{})
	if !loaded {
		m.gaugeSeries.Add(1)
	}
	v.(*atomic.Int64).Store(value)
}

func (m *Metrics) Inc(name string) {
	if m == nil || !ValidMetricName(name) {
		return
	}
	if v, ok := m.values.Load(name); ok {
		v.(*atomic.Uint64).Add(1)
		return
	}
	if m.counterSeries.Load() >= maxMetricSeries {
		return
	}
	v, loaded := m.values.LoadOrStore(name, &atomic.Uint64{})
	if !loaded {
		m.counterSeries.Add(1)
	}
	v.(*atomic.Uint64).Add(1)
}

var bounds = []float64{.000001, .00001, .0001, .001, .01, .1, 1, 10}

func (m *Metrics) Observe(d time.Duration) {
	if m == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	m.durationCount.Add(1)
	m.durationNS.Add(uint64(d))
	for i, b := range bounds {
		if d.Seconds() <= b {
			m.buckets[i].Add(1)
		}
	}
}

// IncGlobalFilterReload records a bounded global-filter L1 reload outcome
// exposed as tgm_global_filter_reloads_total{result="ok|error"}.
func (m *Metrics) IncGlobalFilterReload(ok bool) {
	if m == nil {
		return
	}
	if ok {
		m.globalFilterReloadsOK.Add(1)
		return
	}
	m.globalFilterReloadsErr.Add(1)
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m == nil {
		http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")

	counters := make([]string, 0, 32)
	m.values.Range(func(k, _ any) bool {
		counters = append(counters, k.(string))
		return true
	})
	sort.Strings(counters)
	for _, k := range counters {
		if v, ok := m.values.Load(k); ok {
			fmt.Fprintf(w, "%s %d\n", k, v.(*atomic.Uint64).Load())
		}
	}

	gauges := make([]string, 0, 16)
	m.gauges.Range(func(k, _ any) bool {
		gauges = append(gauges, k.(string))
		return true
	})
	sort.Strings(gauges)
	for _, k := range gauges {
		if v, ok := m.gauges.Load(k); ok {
			fmt.Fprintf(w, "%s %d\n", k, v.(*atomic.Int64).Load())
		}
	}

	for i, b := range bounds {
		fmt.Fprintf(w, "checker_evaluation_duration_seconds_bucket{le=\"%g\"} %d\n", b, m.buckets[i].Load())
	}
	fmt.Fprintf(w, "checker_evaluation_duration_seconds_bucket{le=\"+Inf\"} %d\nchecker_evaluation_duration_seconds_count %d\nchecker_evaluation_duration_seconds_sum %g\n", m.durationCount.Load(), m.durationCount.Load(), float64(m.durationNS.Load())/1e9)
	fmt.Fprintf(w, "tgm_global_filter_reloads_total{result=\"ok\"} %d\ntgm_global_filter_reloads_total{result=\"error\"} %d\n", m.globalFilterReloadsOK.Load(), m.globalFilterReloadsErr.Load())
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
