// Package store owns PostgreSQL access and durable transaction boundaries.
package store

import (
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"groupmanager/internal/model"
)

var (
	ErrNotFound     = errors.New("record not found")
	ErrLeaseLost    = errors.New("work lease lost")
	ErrConflict     = errors.New("conflicting operation")
	ErrBackpressure = errors.New("durable inbox capacity reached")
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct {
	Pool       *pgxpool.Pool
	BotID      int64
	MaxPending int64
	cryptoMu   sync.RWMutex
	encryption cipher.AEAD
}
type Tx struct {
	conn       pgx.Tx
	botID      int64
	encryption cipher.AEAD
	inbox      *Inbox
}

func Open(ctx context.Context, url string, max int32) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL configuration")
	}
	if max < 1 {
		return nil, errors.New("PostgreSQL pool size must be positive")
	}
	cfg.MaxConns = max
	cfg.MinConns = 0
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.ConnConfig.ConnectTimeout = 2 * time.Second
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("PostgreSQL pool initialization failed")
	}
	s := &Store{Pool: p, MaxPending: 100000}
	if err = s.Ping(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() {
	if s != nil && s.Pool != nil {
		s.Pool.Close()
	}
}
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	return s.Pool.Ping(ctx)
}
func (s *Store) validScope(sc model.Scope) error {
	if !sc.Valid() || sc.ChatID >= 0 || (s != nil && s.BotID > 0 && sc.BotID != s.BotID) {
		return errors.New("invalid group tenant scope")
	}
	return nil
}

// Migrate serializes runners with a session advisory lock and checks immutable
// migration hashes before applying each migration in its own transaction.
func Migrate(ctx context.Context, url string) error {
	if strings.TrimSpace(url) == "" {
		return errors.New("migration connection URL required")
	}
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		return errors.New("migration connection failed")
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.Close(closeCtx)
	}()
	if _, err = c.Exec(ctx, "SELECT pg_advisory_lock(746176030)"); err != nil {
		return err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = c.Exec(unlockCtx, "SELECT pg_advisory_unlock(746176030)")
	}()
	if _, err = c.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS tgm_migrations; CREATE TABLE IF NOT EXISTS tgm_migrations.schema_migrations(version text PRIMARY KEY,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return errors.New("no embedded migrations found")
	}
	sort.Strings(names)
	for _, name := range names {
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		hash := hex.EncodeToString(sum[:])
		var old string
		err = c.QueryRow(ctx, "SELECT checksum FROM tgm_migrations.schema_migrations WHERE version=$1", name).Scan(&old)
		if err == nil {
			if old != hash {
				return fmt.Errorf("migration checksum drift: %s", name)
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		tx, err := c.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, string(body)); err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO tgm_migrations.schema_migrations(version,checksum) VALUES($1,$2)", name, hash)
		}
		if err != nil {
			rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = tx.Rollback(rbCtx)
			cancel()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if err = tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) InTx(ctx context.Context, fn func(*Tx) error) error {
	if s == nil || s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err = fn(&Tx{conn: tx, botID: s.BotID, encryption: s.getEncryption()}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) EnsureBot(ctx context.Context, id int64, username string) error {
	if id <= 0 {
		return errors.New("invalid bot identity")
	}
	err := s.InTx(ctx, func(t *Tx) error {
		if _, err := t.conn.Exec(ctx, "INSERT INTO platform.bot_accounts(bot_id,username) VALUES($1,$2) ON CONFLICT(bot_id) DO UPDATE SET username=EXCLUDED.username,updated_at=now()", id, username); err != nil {
			return err
		}
		if _, err := t.conn.Exec(ctx, "INSERT INTO telegram.webhook_states(bot_id) VALUES($1) ON CONFLICT DO NOTHING", id); err != nil {
			return err
		}
		// Intake and terminal processing serialize their quota changes on this
		// row. Acquire it before rebuilding the count during a restart.
		var locked int64
		if err := t.conn.QueryRow(ctx, "SELECT bot_id FROM telegram.webhook_states WHERE bot_id=$1 FOR UPDATE", id).Scan(&locked); err != nil {
			return err
		}
		_, err := t.conn.Exec(ctx, "UPDATE telegram.webhook_states SET pending_update_count=(SELECT count(*) FROM telegram.update_inbox WHERE bot_id=$1 AND processing_status IN ('PENDING','PROCESSING','RETRYABLE_FAILURE')),updated_at=now() WHERE bot_id=$1", id)
		return err
	})
	if err == nil {
		s.BotID = id
	}
	return err
}
func (t *Tx) UpsertUser(ctx context.Context, u model.User) error {
	if u.ID <= 0 {
		return errors.New("invalid user identity")
	}
	_, err := t.conn.Exec(ctx, `INSERT INTO identity.users(user_id,username,first_name,last_name,is_bot) VALUES($1,$2,$3,$4,$5) ON CONFLICT(user_id) DO UPDATE SET username=CASE WHEN EXCLUDED.username='' THEN identity.users.username ELSE EXCLUDED.username END,first_name=CASE WHEN EXCLUDED.first_name='' THEN identity.users.first_name ELSE EXCLUDED.first_name END,last_name=CASE WHEN EXCLUDED.last_name='' THEN identity.users.last_name ELSE EXCLUDED.last_name END,is_bot=identity.users.is_bot OR EXCLUDED.is_bot,updated_at=now()`, u.ID, u.Username, u.FirstName, u.LastName, u.IsBot)
	return err
}
func (s *Store) UpsertUser(ctx context.Context, u model.User) error {
	return s.InTx(ctx, func(t *Tx) error { return t.UpsertUser(ctx, u) })
}
func (s *Store) Register(ctx context.Context, sc model.Scope, owner model.User, title string, caps map[string]bool) error {
	if err := s.validScope(sc); err != nil || owner.ID <= 0 {
		return errors.New("invalid group registration")
	}
	return s.InTx(ctx, func(t *Tx) error {
		if err := t.UpsertUser(ctx, owner); err != nil {
			return err
		}
		if _, err := t.conn.Exec(ctx, "INSERT INTO platform.groups(chat_id,title) VALUES($1,$2) ON CONFLICT(chat_id) DO UPDATE SET title=EXCLUDED.title,updated_at=now()", sc.ChatID, title); err != nil {
			return err
		}
		if _, err := t.conn.Exec(ctx, "INSERT INTO platform.group_bot_assignments(bot_id,chat_id) VALUES($1,$2) ON CONFLICT(bot_id,chat_id) DO UPDATE SET status='ACTIVE',ended_at=NULL", sc.BotID, sc.ChatID); err != nil {
			return err
		}
		var existing int64
		err := t.conn.QueryRow(ctx, "SELECT owner_user_id FROM platform.group_owner_links WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&existing)
		if err == nil && existing != owner.ID {
			return ErrConflict
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err = t.conn.Exec(ctx, "INSERT INTO platform.group_owner_links(bot_id,chat_id,owner_user_id,verification_status,verified_at) VALUES($1,$2,$3,'VERIFIED',now()) ON CONFLICT(bot_id,chat_id) DO UPDATE SET verification_status='VERIFIED',verified_at=now(),updated_at=now()", sc.BotID, sc.ChatID, owner.ID); err != nil {
			return err
		}
		for code, on := range caps {
			if _, err = t.conn.Exec(ctx, "INSERT INTO platform.group_capabilities(bot_id,chat_id,capability_code,enabled) VALUES($1,$2,$3,$4) ON CONFLICT(bot_id,chat_id,capability_code) DO UPDATE SET enabled=EXCLUDED.enabled,observed_at=now()", sc.BotID, sc.ChatID, code, on); err != nil {
				return err
			}
		}
		if _, err = t.conn.Exec(ctx, "INSERT INTO moderation.group_policies(bot_id,chat_id,updated_by) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", sc.BotID, sc.ChatID, owner.ID); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "INSERT INTO moderation.warning_policies(bot_id,chat_id,updated_by) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", sc.BotID, sc.ChatID, owner.ID); err != nil {
			return err
		}
		tag, err := t.conn.Exec(ctx, "INSERT INTO runtime.group_policy_heads(bot_id,chat_id) VALUES($1,$2) ON CONFLICT DO NOTHING", sc.BotID, sc.ChatID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			p, err := loadPolicy(ctx, t.conn, sc)
			if err != nil {
				return err
			}
			if err = p.Seal(); err != nil {
				return err
			}
			if err = t.writeRevision(ctx, p, owner.ID, "GROUP_REGISTERED"); err != nil {
				return err
			}
		}
		return t.Audit(ctx, sc, owner.ID, "GROUP_REGISTERED", "SUCCESS", nil)
	})
}
func (s *Store) ListScopes(ctx context.Context, botID int64) ([]model.Scope, error) {
	if s == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if botID <= 0 || (s.BotID > 0 && botID != s.BotID) {
		return nil, errors.New("invalid scope bot identity")
	}
	if s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	rows, err := s.Pool.Query(ctx, "SELECT bot_id,chat_id FROM platform.group_bot_assignments WHERE bot_id=$1 AND status='ACTIVE' ORDER BY chat_id", botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Scope
	for rows.Next() {
		var sc model.Scope
		if err = rows.Scan(&sc.BotID, &sc.ChatID); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}
func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
func sanitizedCode(code string) string {
	if len(code) > 80 {
		code = code[:80]
	}
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, strings.ToUpper(code))
}

func nullableText(v string) any {
	if v == "" {
		return nil
	}
	return v
}
