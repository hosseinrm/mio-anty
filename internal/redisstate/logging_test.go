package redisstate

import (
	"bytes"
	"context"
	"groupmanager/internal/telemetry"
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
