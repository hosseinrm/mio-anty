package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secret")
	if e := os.WriteFile(p, []byte("canary-secret\n"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("TEST_SECRET_FILE", p)
	v, e := Value("TEST_SECRET")
	if e != nil || v != "canary-secret" {
		t.Fatal("secret loading")
	}
	t.Setenv("TEST_SECRET", "conflict")
	if _, e = Value("TEST_SECRET"); e == nil || strings.Contains(e.Error(), "canary-secret") {
		t.Fatal("conflict/redaction")
	}
}
func TestConfigValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("BOT_ID", "123")
	t.Setenv("REDIS_USER", "fixture")
	t.Setenv("REDIS_PASSWORD", "synthetic-password")
	t.Setenv("BOT_TOKEN", "123:canary")
	t.Setenv("WEBHOOK_SECRET", "canary-secret-123456789")
	if _, e := Load("serve"); e != nil {
		t.Fatal(e)
	}
	t.Setenv("WORKERS", "0")
	if _, e := Load("serve"); e == nil {
		t.Fatal("invalid workers accepted")
	}
}
