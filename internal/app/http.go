package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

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
	mux := http.NewServeMux()
	mux.HandleFunc("POST /telegram/webhook", h.webhook)
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"alive": true}) })
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		ok := h.Ready(r.Context())
		status := 200
		if !ok {
			status = 503
		}
		writeJSON(w, status, map[string]bool{"ready": ok})
	})
	mux.HandleFunc("GET /health/dependencies", func(w http.ResponseWriter, r *http.Request) {
		v := h.Dependencies(r.Context())
		status := 200
		for _, ok := range v {
			if !ok {
				status = 503
			}
		}
		writeJSON(w, status, v)
	})
	mux.Handle("GET /metrics", h.Metrics)
	return h.middleware(mux)
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (h *HTTP) webhook(w http.ResponseWriter, r *http.Request) {
	secret := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
	if subtle.ConstantTimeCompare([]byte(secret), []byte(h.Secret)) != 1 {
		h.Metrics.Inc("webhook_auth_denied_total")
		telemetry.Event(r.Context(), h.Logger, slog.LevelWarn, "webhook.authentication.denied", "unauthorized")
		http.Error(w, "unauthorized", 401)
		return
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		http.Error(w, "JSON required", 415)
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		http.Error(w, "update too large", 413)
		return
	}
	var u telegram.Update
	if e = json.Unmarshal(b, &u); e != nil || u.ID < 0 {
		http.Error(w, "invalid update", 400)
		return
	}
	var identity struct {
		UpdateID *int64 `json:"update_id"`
	}
	_ = json.Unmarshal(b, &identity)
	if identity.UpdateID == nil {
		http.Error(w, "missing update identity", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	_, e = h.Inbox.Accept(ctx, h.BotID, u.ID, u.ChatID(), b)
	if e != nil {
		h.Metrics.Inc("webhook_acceptance_failed_total")
		telemetry.Event(ctx, h.Logger, slog.LevelError, "webhook.acceptance.failed", "persistence_unavailable", slog.Int64("update_id", u.ID))
		http.Error(w, "durable acceptance unavailable", 503)
		return
	}
	h.Metrics.Inc("telegram_updates_accepted_total")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

type response struct {
	http.ResponseWriter
	status int
}

func (w *response) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		w.ResponseWriter.WriteHeader(code)
	}
}
func (w *response) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}
func (h *HTTP) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !telemetry.ValidID(id) {
			id = telemetry.RequestID()
		}
		w.Header().Set("X-Request-ID", id)
		r = r.WithContext(telemetry.Correlate(r.Context(), id))
		rw := &response{ResponseWriter: w}
		start := time.Now()
		defer func() {
			if recover() != nil {
				h.Metrics.Inc("http_panics_total")
				telemetry.Event(r.Context(), h.Logger, slog.LevelError, "http.panic", "internal")
				if rw.status == 0 {
					http.Error(rw, "internal error", 500)
				}
			}
			if rw.status >= 500 || time.Since(start) > time.Second {
				telemetry.Event(r.Context(), h.Logger, slog.LevelWarn, "http.request.completed", "", slog.Int("status", rw.status), slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000))
			}
			h.Metrics.Inc("http_requests_total")
		}()
		next.ServeHTTP(rw, r)
	})
}
