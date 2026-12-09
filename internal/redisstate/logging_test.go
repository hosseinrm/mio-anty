package redisstate

import (
	"bytes"
	"context"
	"groupmanager/internal/telemetry"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLibraryLoggingCannotLeak(t *testing.T) {
	var b bytes.Buffer
	l := &clientLogger{logger: telemetry.Logger(&b, "INFO")}
	l.Printf(context.Background(), "secret-canary %s", "postgres://private:password@host")
	l.Printf(context.Background(), "other error")
	if strings.Contains(b.String(), "secret-canary") || strings.Contains(b.String(), "password") {
		t.Fatal("dependency diagnostic leaked")
	}
	if strings.Count(b.String(), "redis.client.notice") != 2 {
		t.Fatal("notice suppression/JSON event missing")
	}
}

func TestConfigureLoggingAfterEnsureUpdatesTargetAndMetrics(t *testing.T) {
	var nilLogger *clientLogger
	nilLogger.Printf(context.Background(), "ignored %s", "secret")

	ensureLogging()
	var b bytes.Buffer
	metrics := &telemetry.Metrics{}
	ConfigureLogging(telemetry.Logger(&b, "INFO"), metrics)
	// Calling ensureLogging after ConfigureLogging must not overwrite the configured target.
	ensureLogging()

	activeClientLogger.last.Store(0)
	activeClientLogger.Printf(context.Background(), "dial rediss://default:TopSecretRedis@redis:6379/0")
	activeClientLogger.Printf(context.Background(), "second notice within suppression window")

	if strings.Contains(b.String(), "TopSecretRedis") {
		t.Fatalf("redis credentials leaked: %s", b.String())
	}
	if strings.Count(b.String(), "redis.client.notice") != 2 {
		t.Fatalf("expected single suppressed JSON notice, got: %s", b.String())
	}
	w := httptest.NewRecorder()
	metrics.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(w.Body.String(), "redis_client_notices_total 2") {
		t.Fatalf("expected redis_client_notices_total 2, got: %s", w.Body.String())
	}
}

