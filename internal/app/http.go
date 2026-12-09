package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"
)

const maxWebhookBodyBytes = 1 << 20

type Acceptor interface {
	Accept(context.Context, int64, int64, int64, []byte) (bool, error)
}
type HTTP struct {
	Inbox        Acceptor
	BotID        int64
	Secret       string
	Ready        func(context.Context) bool
	Dependencies func(context.Context) map[string]bool
	Logger       *slog.Logger
	Metrics      *telemetry.Metrics
}

func (h *HTTP) Handler() http.Handler {
	if h == nil {
		h = &HTTP{}
	}
	mux := http.NewServeMux()
	live := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"alive": true})
	}
	ready := func(w http.ResponseWriter, r *http.Request) {
		ok := h.Ready != nil && h.Ready(r.Context())
		status := http.StatusOK
		if !ok {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]bool{"ready": ok})
	}
	mux.HandleFunc("POST /telegram/webhook", h.webhook)
	mux.HandleFunc("GET /health/live", live)
	mux.HandleFunc("GET /healthz", live)
	mux.HandleFunc("GET /health/ready", ready)
	mux.HandleFunc("GET /readyz", ready)
	mux.HandleFunc("GET /health/dependencies", func(w http.ResponseWriter, r *http.Request) {
		if h.Dependencies == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]bool{"dependencies": false})
			return
		}
		v := h.Dependencies(r.Context())
		status := http.StatusOK
		if len(v) == 0 {
			status = http.StatusServiceUnavailable
		}
		for _, ok := range v {
			if !ok {
				status = http.StatusServiceUnavailable
			}
		}
		writeJSON(w, status, v)
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		if h.Metrics == nil {
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
			return
		}
		h.Metrics.ServeHTTP(w, r)
	})
	return h.middleware(mux)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *HTTP) webhook(w http.ResponseWriter, r *http.Request) {
	secret := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
	if h.Secret == "" || subtle.ConstantTimeCompare([]byte(secret), []byte(h.Secret)) != 1 {
		h.Metrics.Inc("webhook_auth_denied_total")
		telemetry.Event(r.Context(), h.Logger, slog.LevelWarn, "webhook.authentication.denied", "unauthorized")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "JSON required", http.StatusUnsupportedMediaType)
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	if e != nil {
		var maxErr *http.MaxBytesError
		if errors.As(e, &maxErr) {
			http.Error(w, "update too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	u, payload, e := telegram.ParseUpdate(b)
	if e != nil {
		if errors.Is(e, telegram.ErrMissingUpdateIdentity) {
			http.Error(w, "missing update identity", http.StatusBadRequest)
			return
		}
		http.Error(w, "invalid update", http.StatusBadRequest)
		return
	}
	if h.Inbox == nil || h.BotID <= 0 {
		h.Metrics.Inc("webhook_acceptance_failed_total")
		telemetry.Event(r.Context(), h.Logger, slog.LevelError, "webhook.acceptance.failed", "inbox_unconfigured", slog.Int64("update_id", u.ID))
		http.Error(w, "durable acceptance unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	inserted, e := h.Inbox.Accept(ctx, h.BotID, u.ID, u.ChatID(), payload)
	if e != nil {
		h.Metrics.Inc("webhook_acceptance_failed_total")
		code := "persistence_unavailable"
		if errors.Is(e, store.ErrBackpressure) {
			h.Metrics.Inc("webhook_backpressure_total")
			code = "backpressure"
		}
		telemetry.Event(ctx, h.Logger, slog.LevelError, "webhook.acceptance.failed", code, slog.Int64("update_id", u.ID))
		http.Error(w, "durable acceptance unavailable", http.StatusServiceUnavailable)
		return
	}
	h.Metrics.Inc("telegram_updates_accepted_total")
	if !inserted {
		h.Metrics.Inc("telegram_updates_duplicate_total")
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type response struct {
	http.ResponseWriter
	status int
}

func (w *response) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *response) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *response) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func routeTemplate(pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return "unmatched"
	}
	if _, path, ok := strings.Cut(pattern, " "); ok {
		path = strings.TrimSpace(path)
		if path != "" {
			return path
		}
	}
	return pattern
}

func (h *HTTP) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		id := r.Header.Get("X-Request-ID")
		if !telemetry.ValidID(id) {
			id = telemetry.RequestID()
		}
		w.Header().Set("X-Request-ID", id)
		ctx := telemetry.Correlate(r.Context(), id)
		if traceID, spanID, ok := telemetry.ParseTraceparent(r.Header.Get("traceparent")); ok {
			ctx = telemetry.WithTrace(ctx, traceID, spanID)
		}
		r = r.WithContext(ctx)
		rw := &response{ResponseWriter: w}
		start := time.Now()
		defer func() {
			route := routeTemplate(r.Pattern)
			if recover() != nil {
				h.Metrics.Inc("http_panics_total")
				telemetry.Event(r.Context(), h.Logger, slog.LevelError, "http.panic", "internal",
					slog.String("http.request.method", r.Method),
					slog.String("http.route", route),
				)
				if rw.status == 0 {
					http.Error(rw, "internal error", http.StatusInternalServerError)
				}
			}
			if rw.status >= 500 || time.Since(start) > time.Second {
				telemetry.Event(r.Context(), h.Logger, slog.LevelWarn, "http.request.completed", "",
					slog.String("http.request.method", r.Method),
					slog.String("http.route", route),
					slog.Int("http.response.status_code", rw.status),
					slog.Int("status", rw.status),
					slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
				)
			}
			h.Metrics.Inc("http_requests_total")
		}()
		next.ServeHTTP(rw, r)
	})
}

