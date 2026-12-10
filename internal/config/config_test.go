package config

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setValidServeEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://user:db-canary-pass@postgres:5432/tgm")
	t.Setenv("BOT_ID", "123")
	t.Setenv("REDIS_USER", "fixture")
	t.Setenv("REDIS_PASSWORD", "redis-canary-pass")
	t.Setenv("BOT_TOKEN", "123:bot-canary-token")
	t.Setenv("WEBHOOK_SECRET", "webhook-canary-secret-123456")
	t.Setenv("DATA_ENCRYPTION_KEY", strings.Repeat("ab", 32))
}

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
	setValidServeEnv(t)
	c, e := Load("serve")
	if e != nil {
		t.Fatal(e)
	}
	if c.BotID != 123 || c.LogLevel != "INFO" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	t.Setenv("WORKERS", "0")
	if _, e := Load("serve"); e == nil {
		t.Fatal("invalid workers accepted")
	}
}

func TestConfigEdgeValidation(t *testing.T) {
	t.Run("lowercase log level normalized", func(t *testing.T) {
		setValidServeEnv(t)
		t.Setenv("LOG_LEVEL", "debug")
		c, e := Load("serve")
		if e != nil || c.LogLevel != "DEBUG" {
			t.Fatalf("expected DEBUG, got %q err=%v", c.LogLevel, e)
		}
	})
	t.Run("migrate rejects invalid log level", func(t *testing.T) {
		t.Setenv("MIGRATION_DATABASE_URL", "postgres://migrator:pass@postgres:5432/tgm")
		t.Setenv("LOG_LEVEL", "TRACE")
		if _, e := Load("migrate"); e == nil {
			t.Fatal("invalid LOG_LEVEL accepted in migrate mode")
		}
	})
	t.Run("invalid HTTP_ADDR rejected", func(t *testing.T) {
		setValidServeEnv(t)
		t.Setenv("HTTP_ADDR", "not-a-host-port")
		if _, e := Load("serve"); e == nil {
			t.Fatal("invalid HTTP_ADDR accepted")
		}
	})
	t.Run("invalid REDIS_ADDR rejected", func(t *testing.T) {
		setValidServeEnv(t)
		t.Setenv("REDIS_ADDR", "redis-no-port")
		if _, e := Load("serve"); e == nil {
			t.Fatal("invalid REDIS_ADDR accepted")
		}
	})
	t.Run("mismatched BOT_TOKEN rejected without leaking secret", func(t *testing.T) {
		setValidServeEnv(t)
		t.Setenv("BOT_TOKEN", "999:secret-token-canary")
		_, e := Load("serve")
		if e == nil || strings.Contains(e.Error(), "secret-token-canary") {
			t.Fatalf("expected redacted token mismatch error, got %v", e)
		}
	})
	t.Run("empty BOT_TOKEN secret part rejected", func(t *testing.T) {
		setValidServeEnv(t)
		t.Setenv("BOT_TOKEN", "123:")
		if _, e := Load("serve"); e == nil {
			t.Fatal("empty token secret accepted")
		}
	})
}

func TestConfigRedaction(t *testing.T) {
	setValidServeEnv(t)
	c, e := Load("serve")
	if e != nil {
		t.Fatal(e)
	}
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("loaded", slog.Any("config", c))
	combined := fmt.Sprint(c) + "\n" + buf.String()
	for _, secret := range []string{
		"db-canary-pass",
		"redis-canary-pass",
		"bot-canary-token",
		"webhook-canary-secret-123456",
		strings.Repeat("ab", 32),
	} {
		if strings.Contains(combined, secret) {
			t.Fatalf("secret leaked in Config String/LogValue: %q", secret)
		}
	}
}

func TestConfigGlobalFilterMode(t *testing.T) {
	pwFile := filepath.Join(t.TempDir(), "redis_password")
	if err := os.WriteFile(pwFile, []byte("redis-file-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REDIS_ADDR", "redis:6379")
	t.Setenv("REDIS_USER", "tgm")
	t.Setenv("REDIS_PASSWORD_FILE", pwFile)

	c, err := Load("global-filter")
	if err != nil {
		t.Fatalf("global-filter Load failed: %v", err)
	}
	if c.RedisAddr != "redis:6379" || c.RedisUser != "tgm" || c.RedisPassword != "redis-file-secret" {
		t.Fatalf("unexpected redis config: addr=%q user=%q pw_set=%v", c.RedisAddr, c.RedisUser, c.RedisPassword != "")
	}

	t.Setenv("REDIS_ADDR", "bad-addr")
	if _, err := Load("global-filter"); err == nil {
		t.Fatal("invalid REDIS_ADDR accepted in global-filter mode")
	}
}

func TestConfigSuperAdminIDs(t *testing.T) {
	setValidServeEnv(t)
	t.Setenv("SUPERADMIN_IDS", "1001, 2002, 1001")
	c, err := Load("serve")
	if err != nil {
		t.Fatalf("serve Load with SUPERADMIN_IDS failed: %v", err)
	}
	if len(c.SuperAdminIDs) != 2 || c.SuperAdminIDs[0] != 1001 || c.SuperAdminIDs[1] != 2002 {
		t.Fatalf("unexpected SuperAdminIDs: %+v", c.SuperAdminIDs)
	}

	for _, bad := range []string{"0", "-5", "abc", "1001,,2002"} {
		t.Setenv("SUPERADMIN_IDS", bad)
		if _, err := Load("serve"); err == nil {
			t.Fatalf("invalid SUPERADMIN_IDS %q accepted", bad)
		}
	}
}
