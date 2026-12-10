package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAllowlistAndJSON(t *testing.T) {
	var b bytes.Buffer
	l := Logger(&b, "INFO")
	Event(Correlate(context.Background(), "test"), l, slog.LevelError, "update.failed", "dependency", slog.String("password", "canary"), slog.String("payload", "private-message"), slog.Int64("update_id", 1))
	if strings.Contains(b.String(), "canary") || strings.Contains(b.String(), "private-message") {
		t.Fatal("secret leak")
	}
	var v map[string]any
	if e := json.Unmarshal(b.Bytes(), &v); e != nil {
		t.Fatal(e)
	}
	if v["event.name"] != "update.failed" || v["request.id"] != "test" || v["error.code"] != "dependency" {
		t.Fatal(v)
	}
}

func TestAllowlistExtendedFieldsAndEmptyErrorCode(t *testing.T) {
	var b bytes.Buffer
	l := Logger(&b, "INFO")
	Event(
		Correlate(context.Background(), "req-ok-1"),
		l,
		slog.LevelInfo,
		"http.request.completed",
		"",
		slog.String("http.request.method", "POST"),
		slog.String("http.route", "/telegram/webhook"),
		slog.Int("http.response.status_code", 200),
		slog.Bool("terminal", true),
		slog.Bool("degraded", false),
		slog.Any("operation", struct{ Secret string }{Secret: "drop-struct"}),
	)
	var v map[string]any
	if err := json.Unmarshal(b.Bytes(), &v); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, b.String())
	}
	if _, hasErrCode := v["error.code"]; hasErrCode {
		t.Fatalf("empty error.code should be omitted: %v", v)
	}
	if v["http.request.method"] != "POST" || v["http.route"] != "/telegram/webhook" || v["terminal"] != true || v["degraded"] != false {
		t.Fatalf("extended allowlisted attrs missing: %v", v)
	}
	if strings.Contains(b.String(), "drop-struct") {
		t.Fatalf("non-scalar allowlisted attr leaked: %s", b.String())
	}
}

func TestRedactionAndHandlerFallback(t *testing.T) {
	samples := []struct {
		in     string
		secret string
	}{
		{"https://api.telegram.org/bot123456:AAFakeSecretToken_0123456789/getMe", "AAFakeSecretToken_0123456789"},
		{"token 987654321:BBAnotherSecretToken_abcdef123456", "BBAnotherSecretToken_abcdef123456"},
		{"postgres://appuser:SuperDbPass99@pg:5432/tgm", "SuperDbPass99"},
		{"rediss://default:RedisSecret42@redis:6379/0", "RedisSecret42"},
		{"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secretpayload.sig", "secretpayload"},
		{"https://example.test/hook?token=QuerySecret77&ok=1", "QuerySecret77"},
		{"line1\nforged_json\r\nline2\x00tail", "\n"},
	}
	for _, tc := range samples {
		out := Redact(tc.in)
		if strings.Contains(out, tc.secret) {
			t.Fatalf("Redact(%q) leaked %q -> %q", tc.in, tc.secret, out)
		}
		if strings.ContainsAny(out, "\r\n\x00") {
			t.Fatalf("Redact(%q) retained control char: %q", tc.in, out)
		}
	}

	// Direct slog writes (e.g. http.Server.ErrorLog) must still be scrubbed by ReplaceAttr.
	var b bytes.Buffer
	l := Logger(&b, "invalid-level-falls-back-to-info")
	l.Error("failed request to https://api.telegram.org/bot123456:AAFakeSecretToken_0123456789/sendMessage\nforged",
		slog.Any("err", errors.New("dial postgres://u:DbPassSecret@db:5432/tgm")),
	)
	raw := b.String()
	for _, forbidden := range []string{"AAFakeSecretToken_0123456789", "DbPassSecret"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("handler fallback leaked %q: %s", forbidden, raw)
		}
	}
	if strings.Count(strings.TrimSpace(raw), "\n") != 0 {
		t.Fatalf("handler emitted multi-line log forgery: %q", raw)
	}
}

func TestTraceparentAndCorrelationSafety(t *testing.T) {
	const validTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	const validSpan = "00f067aa0ba902b7"
	tid, sid, ok := ParseTraceparent("00-" + validTrace + "-" + validSpan + "-01")
	if !ok || tid != validTrace || sid != validSpan {
		t.Fatalf("ParseTraceparent valid = (%q, %q, %v)", tid, sid, ok)
	}

	invalid := []string{
		"",
		"01-" + validTrace + "-" + validSpan + "-01",
		"00-00000000000000000000000000000000-" + validSpan + "-01",
		"00-" + validTrace + "-0000000000000000-01",
		"00-" + strings.ToUpper(validTrace) + "-" + validSpan + "-01",
		"00-short-span-01",
	}
	for _, hdr := range invalid {
		if _, _, ok := ParseTraceparent(hdr); ok {
			t.Fatalf("ParseTraceparent(%q) should fail", hdr)
		}
	}

	var b bytes.Buffer
	l := Logger(&b, "INFO")
	// Invalid correlation ID must be ignored; valid traceparent attached.
	ctx := Correlate(nil, "\nforged-id")
	ctx = WithTrace(ctx, validTrace, validSpan)
	Event(ctx, l, slog.LevelInfo, "trace.checked", "")
	var v map[string]any
	if err := json.Unmarshal(b.Bytes(), &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, hasReq := v["request.id"]; hasReq {
		t.Fatalf("forged request.id should not be emitted: %v", v)
	}
	if v["trace_id"] != validTrace || v["span_id"] != validSpan {
		t.Fatalf("trace context missing: %v", v)
	}

	// Without incoming traceparent, trace_id/span_id must NOT be fabricated.
	b.Reset()
	Event(nil, l, slog.LevelInfo, "no.trace", "")
	v = nil
	if err := json.Unmarshal(b.Bytes(), &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, hasTrace := v["trace_id"]; hasTrace {
		t.Fatalf("trace_id must never be fabricated: %v", v)
	}
}

func TestIDs(t *testing.T) {
	if !ValidID(RequestID()) || ValidID("\nforged") || ValidID(strings.Repeat("x", 65)) {
		t.Fatal("request ids")
	}
}

func TestNilGuards(t *testing.T) {
	_ = Logger(nil, "INFO")
	Event(nil, nil, slog.LevelError, "ignored", "none")
	var m *Metrics
	m.Set("gauge", 1)
	m.Inc("counter")
	m.Observe(time.Millisecond)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil metrics status %d expected 503", w.Code)
	}
}

func TestObserveClampsNegativeDuration(t *testing.T) {
	m := &Metrics{}
	m.Observe(-5 * time.Second)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := w.Body.String()
	if !strings.Contains(body, "checker_evaluation_duration_seconds_count 1") || !strings.Contains(body, "checker_evaluation_duration_seconds_sum 0\n") {
		t.Fatalf("negative duration corrupted histogram: %s", body)
	}
}

func TestMetricsCardinalityValidationAndSortedOutput(t *testing.T) {
	m := &Metrics{}
	// Invalid metric names must be ignored.
	for _, bad := range []string{"", "1starts_with_digit", "has space", "bad{label=\"x\"}", strings.Repeat("a", 129)} {
		if ValidMetricName(bad) {
			t.Fatalf("ValidMetricName(%q) = true, want false", bad)
		}
		m.Inc(bad)
		m.Set(bad, 5)
	}

	m.Inc("z_metric_total")
	m.Inc("a_metric_total")
	m.Set("z_gauge", 9)
	m.Set("a_gauge", 3)

	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing security headers on /metrics: %v", w.Header())
	}
	body := w.Body.String()
	if strings.Index(body, "a_metric_total 1") > strings.Index(body, "z_metric_total 1") {
		t.Fatalf("counters not deterministically sorted:\n%s", body)
	}
	if strings.Index(body, "a_gauge 3") > strings.Index(body, "z_gauge 9") {
		t.Fatalf("gauges not deterministically sorted:\n%s", body)
	}

	// Enforce bounded series cap.
	capped := &Metrics{}
	for i := 0; i < maxMetricSeries+25; i++ {
		capped.Inc(fmt.Sprintf("series_%03d", i))
	}
	capped.Inc("series_000") // existing series still updates
	var count int
	capped.values.Range(func(_, _ any) bool {
		count++
		return true
	})
	if count != maxMetricSeries {
		t.Fatalf("counter series = %d, want cap %d", count, maxMetricSeries)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func TestConcurrentLoggingSafety(t *testing.T) {
	buf := &lockedBuffer{}
	l := Logger(buf, "INFO")
	m := &Metrics{}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ctx := Correlate(context.Background(), fmt.Sprintf("req_%d", id))
			for i := 0; i < 20; i++ {
				Event(ctx, l, slog.LevelInfo, "concurrent.event", "", slog.Int("attempt", i))
				m.Inc("concurrent_events_total")
				m.Set("concurrent_worker_active", int64(id))
				m.Observe(time.Microsecond)
			}
		}(g)
	}
	wg.Wait()
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(w.Body.String(), "concurrent_events_total 160") {
		t.Fatalf("unexpected concurrent count: %s", w.Body.String())
	}
}

func TestGlobalFilterMetrics(t *testing.T) {
	var nilMetrics *Metrics
	nilMetrics.IncGlobalFilterReload(true)
	nilMetrics.IncGlobalFilterReload(false)

	m := &Metrics{}
	m.Set("tgm_global_filter_words_total", 128)
	m.IncGlobalFilterReload(true)
	m.IncGlobalFilterReload(true)
	m.IncGlobalFilterReload(false)

	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := w.Body.String()
	for _, want := range []string{
		"tgm_global_filter_words_total 128\n",
		"tgm_global_filter_reloads_total{result=\"ok\"} 2\n",
		"tgm_global_filter_reloads_total{result=\"error\"} 1\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing metric line %q in:\n%s", want, body)
		}
	}
}
