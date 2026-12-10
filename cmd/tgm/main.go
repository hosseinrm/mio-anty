// Command tgm runs the monolith, migrations, and local operational probes.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"groupmanager/internal/app"
	"groupmanager/internal/checker"
	"groupmanager/internal/commands"
	"groupmanager/internal/config"
	"groupmanager/internal/engagement"
	"groupmanager/internal/policy"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	if e := run(); e != nil {
		l := telemetry.Logger(os.Stderr, "INFO")
		telemetry.Event(context.Background(), l, slog.LevelError, "application.failed", safeCode(e))
		os.Exit(1)
	}
}
func safeCode(e error) string {
	switch {
	case errors.Is(e, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(e, context.Canceled):
		return "cancelled"
	}
	return "startup_or_operation_failed"
}
func run() error {
	mode := "serve"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	if mode == "healthcheck" {
		c := &http.Client{Timeout: 2 * time.Second}
		port := "8080"
		if addr := os.Getenv("HTTP_ADDR"); addr != "" {
			_, p, err := net.SplitHostPort(addr)
			if err != nil {
				return errors.New("invalid HTTP_ADDR")
			}
			port = p
		}
		resp, e := c.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/health/live")
		if e != nil {
			return errors.New("liveness unavailable")
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return errors.New("liveness unavailable")
		}
		return nil
	}
	if mode != "serve" && mode != "migrate" && mode != "telegram-check" && mode != "webhook-set" && mode != "global-filter" {
		return errors.New("unknown command")
	}
	c, e := config.Load(mode)
	if e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if mode == "global-filter" {
		redisstate.ConfigureLogging(telemetry.Logger(os.Stderr, c.LogLevel), nil)
		redis := redisstate.New(c.RedisAddr, c.RedisUser, c.RedisPassword, c.RedisPoolSize)
		defer redis.Close()
		cliCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if e = redis.Ping(cliCtx); e != nil {
			return e
		}
		return runGlobalFilterCLI(cliCtx, os.Args[2:], os.Stdin, os.Stdout, redis)
	}
	logger := telemetry.Logger(os.Stdout, c.LogLevel)
	if mode == "migrate" {
		mctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if e = store.Migrate(mctx, c.MigrationDatabaseURL); e != nil {
			return e
		}
		telemetry.Event(ctx, logger, slog.LevelInfo, "database.migrated", "")
		return nil
	}
	prefix, _, _ := strings.Cut(c.BotToken, ":")
	id, e := strconv.ParseInt(prefix, 10, 64)
	if e != nil || id != c.BotID {
		return errors.New("BOT_ID does not match token identity")
	}
	api := telegram.New(c.BotToken, c.TelegramBaseURL)
	defer api.Close()
	if mode == "telegram-check" {
		var me struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		}
		if e = api.Get(ctx, "getMe", map[string]any{}, &me); e != nil {
			return e
		}
		if me.ID != c.BotID {
			return errors.New("Telegram identity mismatch")
		}
		telemetry.Event(ctx, logger, slog.LevelInfo, "telegram.identity.verified", "", slog.Int64("bot_id", me.ID))
		return nil
	}
	if mode == "webhook-set" {
		endpoint := os.Getenv("PUBLIC_WEBHOOK_URL")
		if !strings.HasPrefix(endpoint, "https://") {
			return errors.New("PUBLIC_WEBHOOK_URL requires HTTPS")
		}
		result := api.Call(ctx, "setWebhook", map[string]any{"url": endpoint, "secret_token": c.WebhookSecret, "allowed_updates": []string{"message", "edited_message", "callback_query", "chat_member", "my_chat_member"}})
		if result.Status != "SUCCEEDED" {
			return errors.New(result.ErrorCode)
		}
		telemetry.Event(ctx, logger, slog.LevelInfo, "telegram.webhook.configured", "")
		return nil
	}
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, e := store.Open(startup, c.DatabaseURL, int32(c.DBPoolSize))
	if e != nil {
		return e
	}
	defer db.Close()
	db.MaxPending = int64(c.MaxPending)
	if c.DataEncryptionKey != "" {
		key, decodeErr := hex.DecodeString(c.DataEncryptionKey)
		if decodeErr != nil || len(key) != 32 {
			return errors.New("invalid DATA_ENCRYPTION_KEY")
		}
		if e = db.SetEncryptionKey(key); e != nil {
			return e
		}
	}
	if e = db.CheckRuntime(startup); e != nil {
		return e
	}
	if e = db.EnsureBot(startup, c.BotID, ""); e != nil {
		return e
	}
	metrics := &telemetry.Metrics{}
	redisstate.ConfigureLogging(logger, metrics)
	redis := redisstate.New(c.RedisAddr, c.RedisUser, c.RedisPassword, c.RedisPoolSize)
	redis.Metrics = metrics
	defer redis.Close()
	if e = redis.Ping(startup); e != nil {
		return e
	}
	workers, wcancel := context.WithCancel(context.Background())
	defer wcancel()
	globalFilter := checker.NewGlobalFilterManager()
	globalFilter.SetLogger(logger)
	globalFilter.SetOnReload(func(count int64) {
		metrics.Set("tgm_global_filter_words_total", count)
		metrics.IncGlobalFilterReload(true)
	})
	globalFilter.SetOnReloadError(func(error) {
		metrics.IncGlobalFilterReload(false)
	})
	if e = globalFilter.StartSync(workers, redis, checker.DefaultSeedWords(), c.ReconcileInterval); e != nil {
		return e
	}
	metrics.Set("tgm_global_filter_words_total", globalFilter.WordCount())
	registry := checker.NewRegistry()
	manager := &policy.Manager{Store: db, Redis: redis, Registry: registry, BotID: c.BotID, Logger: logger, Metrics: metrics}
	if e = manager.Reconcile(startup); e != nil {
		return e
	}
	superAdmins := make(map[int64]bool, len(c.SuperAdminIDs))
	for _, uid := range c.SuperAdminIDs {
		superAdmins[uid] = true
	}
	command := &commands.Engine{Store: db, Redis: redis, GlobalFilter: globalFilter, Snapshots: registry, Telegram: api, BotID: c.BotID, SuperAdmins: superAdmins, Activate: manager.Refresh, Logger: logger, Metrics: metrics}
	runtime := &app.Runtime{Store: db, Snapshots: registry, Checker: &checker.Engine{Provider: registry, Counters: redis, GlobalFilter: globalFilter}, Policies: manager, Telegram: api, Engagement: &engagement.Service{Redis: redis, Links: db}, Logger: logger, Metrics: metrics, BotID: c.BotID, Workers: c.Workers, Commands: func(ctx context.Context, u telegram.Update) (bool, []store.Action, []store.Job, error) {
		v, e := command.Handle(ctx, u)
		return v.Handled, v.Actions, v.Jobs, e
	}}
	dependencies := func(parent context.Context) map[string]bool {
		dctx, done := context.WithTimeout(parent, time.Second)
		defer done()
		pgOK := db.Ping(dctx) == nil
		pool := db.Pool.Stat()
		metrics.Set("postgres_pool_acquired_connections", int64(pool.AcquiredConns()))
		metrics.Set("postgres_pool_total_connections", int64(pool.TotalConns()))
		metrics.Set("postgres_pool_acquire_wait_nanoseconds_total", int64(pool.AcquireDuration()))
		rp := redis.R.PoolStats()
		metrics.Set("redis_pool_total_connections", int64(rp.TotalConns))
		metrics.Set("redis_pool_idle_connections", int64(rp.IdleConns))
		if pgOK {
			if q, err := db.QueueStats(dctx); err == nil {
				metrics.Set("worker_queue_depth", q.InboxPending)
				metrics.Set("telegram_action_queue_depth", q.ActionPending)
				metrics.Set("telegram_actions_unknown", q.ActionUnknown)
				metrics.Set("scheduler_queue_depth", q.JobsPending)
				metrics.Set("policy_outbox_pending", q.PolicyOutboxPending)
				metrics.Set("policy_outbox_oldest_seconds", q.OldestPolicyOutboxSeconds)
			}
		}
		globalFilterReady := globalFilter.Ready()
		metrics.Set("tgm_global_filter_words_total", globalFilter.WordCount())
		return map[string]bool{"postgres": pgOK, "redis": redis.Ping(dctx) == nil, "snapshots": manager.Ready(), "global_filter_ready": globalFilterReady}
	}
	h := &app.HTTP{Inbox: db, BotID: c.BotID, Secret: c.WebhookSecret, Logger: logger, Metrics: metrics, Dependencies: dependencies, Ready: func(parent context.Context) bool {
		v := dependencies(parent)
		return v["postgres"] && v["redis"] && v["snapshots"] && v["global_filter_ready"]
	}}
	server := &http.Server{Addr: c.HTTPAddr, Handler: h.Handler(), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError)}
	workerDone := make(chan struct{})
	go func() { runtime.Run(workers); close(workerDone) }()
	policyDone := make(chan struct{})
	go func() { manager.Run(workers, c.ReconcileInterval); close(policyDone) }()
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.ListenAndServe() }()
	telemetry.Event(ctx, logger, slog.LevelInfo, "application.started", "", slog.Int64("bot_id", c.BotID))
	var serveErr error
	select {
	case e = <-serverDone:
		if !errors.Is(e, http.ErrServerClosed) {
			serveErr = e
		}
	case <-ctx.Done():
	}
	shutdown, done := context.WithTimeout(context.Background(), c.ShutdownTimeout)
	defer done()
	if serveErr == nil {
		serveErr = server.Shutdown(shutdown)
	}
	wcancel()
	select {
	case <-workerDone:
	case <-shutdown.Done():
		return errors.Join(serveErr, shutdown.Err())
	}
	select {
	case <-policyDone:
	case <-shutdown.Done():
		return errors.Join(serveErr, shutdown.Err())
	}
	telemetry.Event(context.Background(), logger, slog.LevelInfo, "application.stopped", "")
	return serveErr
}

// Keep no credentials, unrestricted payloads, or raw dependency errors in logs.
