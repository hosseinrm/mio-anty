package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"groupmanager/internal/store"
	"groupmanager/internal/telemetry"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type inboxStub struct {
	calls       int
	inserted    bool
	err         error
	lastBot     int64
	lastUpdate  int64
	lastChat    int64
	lastPayload []byte
}

func (s *inboxStub) Accept(_ context.Context, bot, update, chat int64, payload []byte) (bool, error) {
	s.calls++
	s.lastBot = bot
	s.lastUpdate = update
	s.lastChat = chat
	s.lastPayload = append([]byte(nil), payload...)
	return s.inserted, s.err
}

func TestWebhookDurabilityAndAuth(t *testing.T) {
	s := &inboxStub{inserted: true}
	metrics := &telemetry.Metrics{}
	h := (&HTTP{Inbox: s, BotID: 1, Secret: "synthetic-secret", Metrics: metrics, Logger: telemetry.Logger(io.Discard, "INFO"), Ready: func(context.Context) bool { return true }, Dependencies: func(context.Context) map[string]bool { return map[string]bool{"postgres": true} }}).Handler()
	for _, v := range []struct {
		body, secret string
		err          error
		status       int
	}{
		{`{"update_id":1}`, "wrong", nil, 401},
		{`{"update_id":1}`, "synthetic-secret", errors.New("secret db url"), 503},
		{`{"update_id":1}`, "synthetic-secret", nil, 200},
		{`{}`, "synthetic-secret", nil, 400},
		{`{"update_id":-1}`, "synthetic-secret", nil, 400},
		{`{"update_id":1.5}`, "synthetic-secret", nil, 400},
		{`{"update_id":1}{"update_id":2}`, "synthetic-secret", nil, 400},
		{`[{"update_id":1}]`, "synthetic-secret", nil, 400},
		{strings.Repeat("x", (1<<20)+1), "synthetic-secret", nil, 413},
	} {
		s.err = v.err
		r := httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(v.body))
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", v.secret)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != v.status {
			t.Fatalf("body=%q status %d expected %d", v.body[:min(len(v.body), 40)], w.Code, v.status)
		}
		if strings.Contains(w.Body.String(), "secret db url") {
			t.Fatal("sensitive error")
		}
	}
	if s.calls != 2 {
		t.Fatalf("inbox calls = %d, want 2 (invalid update reached persistence)", s.calls)
	}

	// Duplicate delivery must still ack 200 idempotently and record duplicate metric.
	s.err = nil
	s.inserted = false
	r := httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":1}`))
	r.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-secret")
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("duplicate status %d expected 200", w.Code)
	}
	mw := httptest.NewRecorder()
	metrics.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(mw.Body.String(), "telegram_updates_duplicate_total 1") {
		t.Fatalf("missing duplicate counter: %s", mw.Body.String())
	}
}

func TestWebhookPayloadMinimizationAndBackpressure(t *testing.T) {
	s := &inboxStub{inserted: true}
	metrics := &telemetry.Metrics{}
	var logs bytes.Buffer
	h := (&HTTP{
		Inbox:   s,
		BotID:   77,
		Secret:  "synthetic-secret",
		Metrics: metrics,
		Logger:  telemetry.Logger(&logs, "INFO"),
	}).Handler()

	// Ingress minimizes payload and extracts chat identity before calling durable inbox.
	raw := `{"update_id":55,"extra_top":"strip-me","message":{"message_id":9,"chat":{"id":-100999,"type":"supergroup"},"from":{"id":42,"username":"bob"},"text":"hi","contact":{"phone_number":"+15550001111"}}}`
	req := httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(raw))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-secret")
	req.Header.Set("Content-Type", "Application/JSON; charset=utf-8")
	req.Header.Set("X-Request-ID", "req-m04-valid-1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("minimized webhook status %d expected 200", w.Code)
	}
	if w.Header().Get("X-Request-ID") != "req-m04-valid-1" {
		t.Fatalf("X-Request-ID = %q, want req-m04-valid-1", w.Header().Get("X-Request-ID"))
	}
	if s.lastBot != 77 || s.lastUpdate != 55 || s.lastChat != -100999 {
		t.Fatalf("inbox received (%d, %d, %d), want (77, 55, -100999)", s.lastBot, s.lastUpdate, s.lastChat)
	}
	if !json.Valid(s.lastPayload) {
		t.Fatalf("stored payload invalid JSON: %s", string(s.lastPayload))
	}
	if strings.Contains(string(s.lastPayload), "strip-me") || strings.Contains(string(s.lastPayload), "+15550001111") {
		t.Fatalf("stored payload not minimized: %s", string(s.lastPayload))
	}

	// Backpressure returns 503 (never 200) and records backpressure counter + code.
	s.err = store.ErrBackpressure
	req = httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":56}`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-secret")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", "bad id with spaces")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("backpressure status %d expected 503", w.Code)
	}
	if got := w.Header().Get("X-Request-ID"); got == "" || got == "bad id with spaces" {
		t.Fatalf("invalid X-Request-ID was not replaced: %q", got)
	}
	mw := httptest.NewRecorder()
	metrics.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := mw.Body.String()
	if !strings.Contains(body, "webhook_backpressure_total 1") || !strings.Contains(body, "webhook_acceptance_failed_total 1") {
		t.Fatalf("missing backpressure metrics: %s", body)
	}
	if !strings.Contains(logs.String(), `"error.code":"backpressure"`) {
		t.Fatalf("expected backpressure error.code in logs: %s", logs.String())
	}
}

func TestWebhookFailClosedAndMediaType(t *testing.T) {
	// Empty configured secret must fail closed even if header is omitted.
	emptySecret := (&HTTP{Inbox: &inboxStub{inserted: true}, BotID: 1, Secret: ""}).Handler()
	req := httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":1}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	emptySecret.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("empty secret accepted request: %d", w.Code)
	}

	// Wrong HTTP method on webhook route must be rejected (405).
	h := (&HTTP{Inbox: &inboxStub{inserted: true}, BotID: 1, Secret: "synthetic-secret"}).Handler()
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/telegram/webhook", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /telegram/webhook status %d expected 405", w.Code)
	}

	// Non-JSON and prefix-spoofed content types must return 415.
	for _, ct := range []string{"", "text/plain", "application/json-evil", "application/json; invalid=="} {
		req = httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":1}`))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-secret")
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("Content-Type %q status %d expected 415", ct, w.Code)
		}
	}

	// Unconfigured Inbox or invalid BotID returns 503 safely without panic.
	for _, cfg := range []*HTTP{
		{BotID: 1, Secret: "synthetic-secret"},
		{Inbox: &inboxStub{inserted: true}, BotID: 0, Secret: "synthetic-secret"},
	} {
		req = httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":1}`))
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-secret")
		req.Header.Set("Content-Type", "application/json")
		w = httptest.NewRecorder()
		cfg.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("unconfigured handler status %d expected 503", w.Code)
		}
	}
}

func TestHealthEndpointsAndNilSafety(t *testing.T) {
	ready := true
	deps := map[string]bool{"postgres": true, "redis": true, "snapshots": true}
	h := (&HTTP{
		Metrics:      &telemetry.Metrics{},
		Ready:        func(context.Context) bool { return ready },
		Dependencies: func(context.Context) map[string]bool { return deps },
	}).Handler()

	for _, path := range []string{"/health/live", "/healthz", "/health/ready", "/readyz", "/health/dependencies", "/metrics"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d expected 200", path, w.Code)
		}
	}

	ready = false
	deps["redis"] = false
	for _, path := range []string{"/health/ready", "/readyz", "/health/dependencies"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("degraded %s returned %d expected 503", path, w.Code)
		}
	}

	// Zero-value HTTP must not panic on probe or metrics endpoints.
	zero := (&HTTP{}).Handler()
	for _, path := range []string{"/health/ready", "/readyz", "/health/dependencies", "/metrics"} {
		w := httptest.NewRecorder()
		zero.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("zero handler %s returned %d expected 503", path, w.Code)
		}
	}
}

func TestMiddlewarePanicRecoveryRedacted(t *testing.T) {
	var logs bytes.Buffer
	metrics := &telemetry.Metrics{}
	h := &HTTP{Logger: telemetry.Logger(&logs, "INFO"), Metrics: metrics}
	wrapped := h.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("secret-panic-token")
	}))
	w := httptest.NewRecorder()
	wrapped.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("panic status %d expected 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret-panic-token") || strings.Contains(logs.String(), "secret-panic-token") {
		t.Fatal("panic value leaked")
	}
	mw := httptest.NewRecorder()
	metrics.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(mw.Body.String(), "http_panics_total 1") {
		t.Fatalf("missing panic metric: %s", mw.Body.String())
	}
}

func TestHTTPTraceparentSecurityHeadersAndRouteTemplate(t *testing.T) {
	// Nil *HTTP receiver must still serve safely without panic.
	var nilHTTP *HTTP
	nh := nilHTTP.Handler()
	w := httptest.NewRecorder()
	nh.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("nil HTTP /healthz = %d, want 200", w.Code)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing security headers on /healthz: %v", w.Header())
	}
	w = httptest.NewRecorder()
	nh.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil HTTP /readyz = %d, want 503", w.Code)
	}

	// Valid traceparent propagates into 5xx structured logs with bounded route template and zero query secret leaks.
	var logs bytes.Buffer
	h := (&HTTP{
		Inbox:   &inboxStub{err: errors.New("db-down")},
		BotID:   1,
		Secret:  "synthetic-secret",
		Logger:  telemetry.Logger(&logs, "INFO"),
		Metrics: &telemetry.Metrics{},
	}).Handler()

	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	const spanID = "00f067aa0ba902b7"
	req := httptest.NewRequest(http.MethodPost, "/telegram/webhook?token=secret-query-canary", strings.NewReader(`{"update_id":99}`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-secret")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("traceparent", "00-"+traceID+"-"+spanID+"-01")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("webhook failure status = %d, want 503", w.Code)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header on webhook error: %v", w.Header())
	}
	logged := logs.String()
	if strings.Contains(logged, "secret-query-canary") {
		t.Fatalf("query secret leaked in logs: %s", logged)
	}
	if !strings.Contains(logged, `"trace_id":"`+traceID+`"`) || !strings.Contains(logged, `"span_id":"`+spanID+`"`) {
		t.Fatalf("traceparent not propagated to logs: %s", logged)
	}
	if !strings.Contains(logged, `"http.route":"/telegram/webhook"`) || !strings.Contains(logged, `"http.request.method":"POST"`) {
		t.Fatalf("bounded OTel HTTP route/method missing: %s", logged)
	}

	// Invalid traceparent must NOT cause fabricated trace IDs.
	logs.Reset()
	req = httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(`{"update_id":100}`))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "synthetic-secret")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("traceparent", "00-00000000000000000000000000000000-0000000000000000-01")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if strings.Contains(logs.String(), `"trace_id"`) {
		t.Fatalf("invalid traceparent produced fabricated trace_id: %s", logs.String())
	}
}

