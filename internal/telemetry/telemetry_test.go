package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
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
	if v["event.name"] != "update.failed" || v["request.id"] != "test" {
		t.Fatal(v)
	}
}
func TestIDs(t *testing.T) {
	if !ValidID(RequestID()) || ValidID("\nforged") || ValidID(strings.Repeat("x", 65)) {
		t.Fatal("request ids")
	}
}
