package app

import (
	"context"
	"errors"
	"groupmanager/internal/telemetry"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type inboxStub struct {
	calls int
	err   error
}

func (s *inboxStub) Accept(context.Context, int64, int64, int64, []byte) (bool, error) {
	s.calls++
	return true, s.err
}
func TestWebhookDurabilityAndAuth(t *testing.T) {
	s := &inboxStub{}
	h := (&HTTP{Inbox: s, BotID: 1, Secret: "synthetic-secret", Metrics: &telemetry.Metrics{}, Logger: telemetry.Logger(io.Discard, "INFO"), Ready: func(context.Context) bool { return true }, Dependencies: func(context.Context) map[string]bool { return map[string]bool{"postgres": true} }}).Handler()
	for _, v := range []struct {
		body, secret string
		err          error
		status       int
	}{{`{"update_id":1}`, "wrong", nil, 401}, {`{"update_id":1}`, "synthetic-secret", errors.New("secret db url"), 503}, {`{"update_id":1}`, "synthetic-secret", nil, 200}, {`{}`, "synthetic-secret", nil, 400}, {`{"update_id":-1}`, "synthetic-secret", nil, 400}, {strings.Repeat("x", (1<<20)+1), "synthetic-secret", nil, 413}} {
		s.err = v.err
		r := httptest.NewRequest(http.MethodPost, "/telegram/webhook", strings.NewReader(v.body))
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", v.secret)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != v.status {
			t.Fatalf("status %d expected %d", w.Code, v.status)
		}
		if strings.Contains(w.Body.String(), "secret db url") {
			t.Fatal("sensitive error")
		}
	}
	if s.calls != 2 {
		t.Fatal("invalid update reached persistence")
	}
}
