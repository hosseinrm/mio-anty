// Package config loads validated configuration without exposing secret values.
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr, DatabaseURL, MigrationDatabaseURL    string
	RedisAddr, RedisUser, RedisPassword            string
	BotToken, WebhookSecret, TelegramBaseURL       string
	DataEncryptionKey                              string
	BotID                                          int64
	SuperAdminIDs                                  []int64
	Workers, DBPoolSize, RedisPoolSize, MaxPending int
	ShutdownTimeout, ReconcileInterval             time.Duration
	LogLevel                                       string
}

// LogValue implements slog.LogValuer so accidental logging of Config never exposes secrets.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("http_addr", c.HTTPAddr),
		slog.String("redis_addr", c.RedisAddr),
		slog.String("redis_user", c.RedisUser),
		slog.String("telegram_base_url", c.TelegramBaseURL),
		slog.Int64("bot_id", c.BotID),
		slog.Int("superadmin_count", len(c.SuperAdminIDs)),
		slog.Int("workers", c.Workers),
		slog.Int("db_pool_size", c.DBPoolSize),
		slog.Int("redis_pool_size", c.RedisPoolSize),
		slog.Int("max_pending", c.MaxPending),
		slog.Duration("shutdown_timeout", c.ShutdownTimeout),
		slog.Duration("reconcile_interval", c.ReconcileInterval),
		slog.String("log_level", c.LogLevel),
		slog.Bool("database_url_set", c.DatabaseURL != ""),
		slog.Bool("migration_database_url_set", c.MigrationDatabaseURL != ""),
		slog.Bool("redis_password_set", c.RedisPassword != ""),
		slog.Bool("bot_token_set", c.BotToken != ""),
		slog.Bool("webhook_secret_set", c.WebhookSecret != ""),
		slog.Bool("data_encryption_key_set", c.DataEncryptionKey != ""),
	)
}

// String redacts all credential fields so formatting Config cannot leak secrets.
func (c Config) String() string {
	return fmt.Sprintf("Config{HTTPAddr:%q RedisAddr:%q BotID:%d Workers:%d DBPoolSize:%d RedisPoolSize:%d LogLevel:%q}", c.HTTPAddr, c.RedisAddr, c.BotID, c.Workers, c.DBPoolSize, c.RedisPoolSize, c.LogLevel)
}

func Value(name string) (string, error) {
	v, f := os.Getenv(name), os.Getenv(name+"_FILE")
	if v != "" && f != "" {
		return "", fmt.Errorf("configure only %s or its file", name)
	}
	if f != "" {
		b, e := os.ReadFile(f)
		if e != nil {
			return "", fmt.Errorf("cannot read %s file", name)
		}
		v = strings.TrimSpace(string(b))
	}
	return v, nil
}

func parseSuperAdminIDs(raw string) ([]int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[int64]struct{}, len(parts))
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			return nil, errors.New("invalid SUPERADMIN_IDS")
		}
		id, err := strconv.ParseInt(token, 10, 64)
		if err != nil || id <= 0 {
			return nil, errors.New("invalid SUPERADMIN_IDS")
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func Load(mode string) (Config, error) {
	c := Config{HTTPAddr: ":8080", RedisAddr: "redis:6379", TelegramBaseURL: "https://api.telegram.org", Workers: 4, DBPoolSize: 20, RedisPoolSize: 10, MaxPending: 100000, ShutdownTimeout: 30 * time.Second, ReconcileInterval: 5 * time.Second, LogLevel: "INFO"}
	if mode == "global-filter" {
		for k, p := range map[string]*string{"REDIS_ADDR": &c.RedisAddr, "REDIS_USER": &c.RedisUser, "REDIS_PASSWORD": &c.RedisPassword, "LOG_LEVEL": &c.LogLevel} {
			v, e := Value(k)
			if e != nil {
				return c, e
			}
			if v != "" {
				*p = v
			}
		}
		if v := os.Getenv("REDIS_POOL_SIZE"); v != "" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 1000 {
				return c, errors.New("invalid REDIS_POOL_SIZE")
			}
			c.RedisPoolSize = n
		}
		c.LogLevel = strings.ToUpper(strings.TrimSpace(c.LogLevel))
		if c.LogLevel != "INFO" && c.LogLevel != "WARN" && c.LogLevel != "ERROR" && c.LogLevel != "DEBUG" {
			return c, errors.New("invalid LOG_LEVEL")
		}
		if _, _, e := net.SplitHostPort(c.RedisAddr); e != nil {
			return c, errors.New("invalid REDIS_ADDR")
		}
		if c.RedisUser == "" || c.RedisPassword == "" {
			return c, errors.New("REDIS_USER and REDIS_PASSWORD required")
		}
		return c, nil
	}
	for k, p := range map[string]*string{"HTTP_ADDR": &c.HTTPAddr, "DATABASE_URL": &c.DatabaseURL, "MIGRATION_DATABASE_URL": &c.MigrationDatabaseURL, "REDIS_ADDR": &c.RedisAddr, "REDIS_USER": &c.RedisUser, "REDIS_PASSWORD": &c.RedisPassword, "BOT_TOKEN": &c.BotToken, "WEBHOOK_SECRET": &c.WebhookSecret, "TELEGRAM_BASE_URL": &c.TelegramBaseURL, "LOG_LEVEL": &c.LogLevel, "DATA_ENCRYPTION_KEY": &c.DataEncryptionKey} {
		v, e := Value(k)
		if e != nil {
			return c, e
		}
		if v != "" {
			*p = v
		}
	}
	rawSuperAdmins, e := Value("SUPERADMIN_IDS")
	if e != nil {
		return c, e
	}
	superAdmins, e := parseSuperAdminIDs(rawSuperAdmins)
	if e != nil {
		return c, e
	}
	c.SuperAdminIDs = superAdmins
	for k, p := range map[string]*int{"WORKERS": &c.Workers, "DB_POOL_SIZE": &c.DBPoolSize, "REDIS_POOL_SIZE": &c.RedisPoolSize, "MAX_PENDING_UPDATES": &c.MaxPending} {
		if v := os.Getenv(k); v != "" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 1000000 {
				return c, fmt.Errorf("invalid %s", k)
			}
			*p = n
		}
	}
	if v := os.Getenv("BOT_ID"); v != "" {
		n, e := strconv.ParseInt(v, 10, 64)
		if e != nil || n <= 0 {
			return c, errors.New("invalid BOT_ID")
		}
		c.BotID = n
	}
	c.LogLevel = strings.ToUpper(strings.TrimSpace(c.LogLevel))
	if c.LogLevel != "INFO" && c.LogLevel != "WARN" && c.LogLevel != "ERROR" && c.LogLevel != "DEBUG" {
		return c, errors.New("invalid LOG_LEVEL")
	}
	if c.MigrationDatabaseURL == "" {
		c.MigrationDatabaseURL = c.DatabaseURL
	}
	if mode == "migrate" {
		if c.MigrationDatabaseURL == "" {
			return c, errors.New("MIGRATION_DATABASE_URL is required")
		}
		return c, nil
	}
	if c.DatabaseURL == "" || c.BotToken == "" || c.BotID == 0 || len(c.WebhookSecret) < 16 {
		return c, errors.New("DATABASE_URL, BOT_TOKEN, positive BOT_ID and WEBHOOK_SECRET (16+ characters) required")
	}
	if _, _, e := net.SplitHostPort(c.HTTPAddr); e != nil {
		return c, errors.New("invalid HTTP_ADDR")
	}
	if _, _, e := net.SplitHostPort(c.RedisAddr); e != nil {
		return c, errors.New("invalid REDIS_ADDR")
	}
	if strings.ContainsAny(c.WebhookSecret, "\r\n ") || strings.ContainsAny(c.BotToken, "\r\n ") {
		return c, errors.New("invalid Telegram secret format")
	}
	tokenPrefix, tokenSecret, hasColon := strings.Cut(c.BotToken, ":")
	tokenBotID, tokenErr := strconv.ParseInt(tokenPrefix, 10, 64)
	if !hasColon || tokenErr != nil || tokenBotID != c.BotID || tokenSecret == "" {
		return c, errors.New("BOT_TOKEN does not match BOT_ID format")
	}
	if c.Workers > 128 || c.DBPoolSize > 1000 || c.RedisPoolSize > 1000 {
		return c, errors.New("configured concurrency exceeds supported bound")
	}
	u, e := url.Parse(c.TelegramBaseURL)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return c, errors.New("TELEGRAM_BASE_URL requires HTTPS (loopback HTTP allowed for tests)")
	}
	if c.RedisUser == "" || c.RedisPassword == "" {
		return c, errors.New("REDIS_USER and REDIS_PASSWORD required")
	}
	if len(c.WebhookSecret) > 256 {
		return c, errors.New("WEBHOOK_SECRET exceeds 256 characters")
	}
	for _, r := range c.WebhookSecret {
		if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-", r) {
			return c, errors.New("WEBHOOK_SECRET has unsupported characters")
		}
	}
	if c.DataEncryptionKey != "" {
		key, e := hex.DecodeString(c.DataEncryptionKey)
		if e != nil || len(key) != 32 {
			return c, errors.New("invalid DATA_ENCRYPTION_KEY")
		}
	}
	for k, p := range map[string]*time.Duration{"SHUTDOWN_TIMEOUT": &c.ShutdownTimeout, "RECONCILE_INTERVAL": &c.ReconcileInterval} {
		if v := os.Getenv(k); v != "" {
			d, e := time.ParseDuration(v)
			if e != nil || d < time.Second || d > 5*time.Minute {
				return c, fmt.Errorf("invalid %s", k)
			}
			*p = d
		}
	}
	return c, nil
}
