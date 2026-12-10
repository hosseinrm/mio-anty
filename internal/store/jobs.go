package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"groupmanager/internal/model"
	"time"
)

var (
	// ErrPermanentJob indicates a scheduled job payload or target is permanently
	// invalid and must transition to PERMANENT_FAILURE without further retries.
	ErrPermanentJob = errors.New("permanent scheduled job failure")
	// ErrNotDue indicates a claimed expiry job has not yet reached its logical
	// expiry timestamp on the worker clock and must be retried rather than skipped.
	ErrNotDue = errors.New("scheduled job not yet due")
)

type Job struct {
	ID string
	model.Scope
	Type           string
	Payload        json.RawMessage
	RunAt          time.Time
	IdempotencyKey string
	Token          string
	Attempts       int
}

type expireRestrictionPayload struct {
	ID          string          `json:"restriction_id"`
	Version     int64           `json:"state_version"`
	UserID      int64           `json:"user_id"`
	Kind        string          `json:"restriction_type"`
	Permissions json.RawMessage `json:"permissions"`
}

func (t *Tx) PutJob(ctx context.Context, j Job) error {
	if j.BotID <= 0 || j.ChatID > 0 || j.Type == "" || j.IdempotencyKey == "" || j.RunAt.IsZero() || !json.Valid(j.Payload) {
		return errors.New("invalid scheduled job")
	}
	if t == nil {
		return errors.New("transaction not initialized")
	}
	if t.botID > 0 && j.BotID != t.botID {
		return errors.New("scheduled job bot mismatch")
	}
	if t.conn == nil {
		return errors.New("transaction connection not initialized")
	}
	runAt := j.RunAt.UTC().Truncate(time.Microsecond)
	var stored []byte
	err := t.conn.QueryRow(ctx, "INSERT INTO automation.scheduled_jobs(bot_id,chat_id,job_type,payload,run_at,occurrence_at,idempotency_key) VALUES($1,$2,$3,$4,$5,$5,$6) ON CONFLICT(idempotency_key) DO UPDATE SET idempotency_key=EXCLUDED.idempotency_key WHERE scheduled_jobs.bot_id=EXCLUDED.bot_id AND scheduled_jobs.chat_id IS NOT DISTINCT FROM EXCLUDED.chat_id AND scheduled_jobs.job_type=EXCLUDED.job_type AND scheduled_jobs.payload=EXCLUDED.payload AND scheduled_jobs.occurrence_at=EXCLUDED.occurrence_at RETURNING payload", j.BotID, nullableID(j.ChatID), j.Type, j.Payload, runAt, j.IdempotencyKey).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	return err
}

func (s *Store) PutJob(ctx context.Context, j Job) error {
	if s == nil || s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	return s.InTx(ctx, func(t *Tx) error { return t.PutJob(ctx, j) })
}

func (s *Store) ClaimJobs(ctx context.Context, worker string, lease time.Duration, limit int) ([]Job, error) {
	if s == nil || s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if worker == "" || lease < time.Millisecond || limit < 1 || s.BotID <= 0 {
		return nil, errors.New("invalid scheduled job lease")
	}
	rows, err := s.Pool.Query(ctx, `WITH c AS(SELECT job_id FROM automation.scheduled_jobs WHERE bot_id=$4 AND ((status IN ('PENDING','RETRYABLE_FAILURE') AND run_at<=now()) OR (status='PROCESSING' AND lease_until<=now())) ORDER BY run_at FOR UPDATE SKIP LOCKED LIMIT $3) UPDATE automation.scheduled_jobs j SET status='PROCESSING',attempts=attempts+1,lease_owner=$1,lease_token=gen_random_uuid(),lease_until=now()+($2::bigint*interval '1 millisecond'),updated_at=now() FROM c WHERE j.job_id=c.job_id RETURNING j.job_id::text,j.bot_id,j.chat_id,j.job_type,j.payload,j.occurrence_at,j.idempotency_key,j.lease_token::text,j.attempts`, worker, lease.Milliseconds(), limit, s.BotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var j Job
		var chat *int64
		if err = rows.Scan(&j.ID, &j.BotID, &chat, &j.Type, &j.Payload, &j.RunAt, &j.IdempotencyKey, &j.Token, &j.Attempts); err != nil {
			return nil, err
		}
		if chat != nil {
			j.ChatID = *chat
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) ProcessJob(ctx context.Context, j Job, fn func(*Tx) error) error {
	if s == nil || s.Pool == nil || s.BotID <= 0 {
		return errors.New("PostgreSQL pool not initialized")
	}
	if j.ID == "" || j.Token == "" || (j.BotID > 0 && j.BotID != s.BotID) {
		return ErrLeaseLost
	}
	if fn == nil {
		return errors.New("scheduled job handler required")
	}
	return s.InTx(ctx, func(t *Tx) error {
		var stored Job
		var chat *int64
		err := t.conn.QueryRow(ctx, "SELECT bot_id,chat_id,job_type,payload,occurrence_at FROM automation.scheduled_jobs WHERE job_id=$1::uuid AND lease_token=$2::uuid AND bot_id=$3 AND status='PROCESSING' AND lease_until>now() FOR UPDATE", j.ID, j.Token, s.BotID).Scan(&stored.BotID, &chat, &stored.Type, &stored.Payload, &stored.RunAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeaseLost
		}
		if err != nil {
			return err
		}
		if chat != nil {
			stored.ChatID = *chat
		}
		storedRunAt := stored.RunAt.UTC().Truncate(time.Microsecond)
		claimedRunAt := j.RunAt.UTC().Truncate(time.Microsecond)
		if stored.Scope != j.Scope || stored.Type != j.Type || !storedRunAt.Equal(claimedRunAt) || !bytes.Equal(actionIdentity(stored.Payload), actionIdentity(j.Payload)) {
			return ErrConflict
		}
		window := storedRunAt.Format(time.RFC3339Nano)
		tag, err := t.conn.Exec(ctx, "INSERT INTO automation.job_executions(job_id,execution_window) VALUES($1::uuid,$2) ON CONFLICT DO NOTHING", j.ID, window)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			if err = fn(t); err != nil {
				return err
			}
			if _, err = t.conn.Exec(ctx, "UPDATE automation.job_executions SET finished_at=now(),outcome='SUCCEEDED' WHERE job_id=$1::uuid AND execution_window=$2", j.ID, window); err != nil {
				return err
			}
		}
		_, err = t.conn.Exec(ctx, "UPDATE automation.scheduled_jobs SET status='SUCCEEDED',lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=now() WHERE job_id=$1::uuid", j.ID)
		return err
	})
}

func (s *Store) RetryJob(ctx context.Context, j Job, code string, next time.Time, terminal bool) error {
	if s == nil || s.Pool == nil || s.BotID <= 0 {
		return errors.New("PostgreSQL pool not initialized")
	}
	if j.ID == "" || j.Token == "" || (j.BotID > 0 && j.BotID != s.BotID) {
		return ErrLeaseLost
	}
	if !terminal && next.IsZero() {
		return errors.New("retry time required")
	}
	status := "RETRYABLE_FAILURE"
	if terminal {
		status = "PERMANENT_FAILURE"
		if next.IsZero() {
			next = time.Now().UTC()
		}
	}
	return s.InTx(ctx, func(t *Tx) error {
		var occurrenceAt time.Time
		err := t.conn.QueryRow(ctx, "UPDATE automation.scheduled_jobs SET status=$3,run_at=$4,lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=now() WHERE job_id=$1::uuid AND lease_token=$2::uuid AND bot_id=$5 AND status='PROCESSING' AND lease_until>now() RETURNING occurrence_at", j.ID, j.Token, status, next.UTC(), s.BotID).Scan(&occurrenceAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeaseLost
		}
		if err != nil {
			return err
		}
		if terminal {
			window := occurrenceAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
			if _, err = t.conn.Exec(ctx, "INSERT INTO automation.job_executions(job_id,execution_window,finished_at,outcome,error_code) VALUES($1::uuid,$2,now(),'PERMANENT_FAILURE',$3) ON CONFLICT DO NOTHING", j.ID, window, sanitizedCode(code)); err != nil {
				return err
			}
		}
		return nil
	})
}

func validateDeleteMessageJob(j Job) error {
	var payload struct {
		ChatID    int64 `json:"chat_id"`
		MessageID int64 `json:"message_id"`
	}
	if err := json.Unmarshal(j.Payload, &payload); err != nil {
		return ErrPermanentJob
	}
	if payload.ChatID == 0 || payload.MessageID <= 0 || j.ChatID > 0 {
		return ErrPermanentJob
	}
	if payload.ChatID < 0 {
		// Group deletion must stay inside the job's group scope. Positive
		// targets are private bot messages (welcome/force-add/panels) that
		// were authorized by the originating action under the same scope.
		if j.ChatID == 0 || payload.ChatID != j.ChatID {
			return ErrPermanentJob
		}
	}
	return nil
}

func validateUnpinMessageJob(j Job) error {
	var payload struct {
		ChatID    int64 `json:"chat_id"`
		MessageID int64 `json:"message_id"`
	}
	if err := json.Unmarshal(j.Payload, &payload); err != nil {
		return ErrPermanentJob
	}
	if j.ChatID >= 0 || payload.ChatID != j.ChatID || payload.MessageID < 0 {
		return ErrPermanentJob
	}
	return nil
}

func parseExpireRestrictionJob(j Job) (expireRestrictionPayload, map[string]bool, error) {
	var payload expireRestrictionPayload
	if j.ChatID >= 0 {
		return payload, nil, ErrPermanentJob
	}
	if err := json.Unmarshal(j.Payload, &payload); err != nil {
		return payload, nil, ErrPermanentJob
	}
	if payload.ID == "" || payload.UserID <= 0 || payload.Version < 1 {
		return payload, nil, ErrPermanentJob
	}
	trimmed := bytes.TrimSpace(payload.Permissions)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return payload, nil, nil
	}
	var perms map[string]bool
	if err := json.Unmarshal(trimmed, &perms); err != nil {
		return payload, nil, ErrPermanentJob
	}
	return payload, perms, nil
}

// applyPolicyExpiry evaluates version-guarded EXPIRE_ROLE and UNLOCK_LOCK
// transitions deterministically against the supplied clock.
func applyPolicyExpiry(p *model.Policy, j Job, now time.Time) (bool, []Action, error) {
	if p == nil || j.ChatID >= 0 {
		return false, nil, ErrPermanentJob
	}
	var payload struct {
		UserID    int64     `json:"user_id"`
		Role      string    `json:"role"`
		Lock      string    `json:"lock"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(j.Payload, &payload); err != nil || payload.ExpiresAt.IsZero() {
		return false, nil, ErrPermanentJob
	}
	now = now.UTC()
	if j.Type == "EXPIRE_ROLE" {
		if payload.UserID <= 0 || (payload.Role != "MODERATOR" && payload.Role != "VIP") {
			return false, nil, ErrPermanentJob
		}
		m, ok := p.Members[payload.UserID]
		if !ok || m.ExpiresAt == nil || !m.ExpiresAt.Equal(payload.ExpiresAt) || m.Role != payload.Role {
			return false, nil, nil
		}
		if m.ExpiresAt.After(now) {
			return false, nil, ErrNotDue
		}
		m.Role = "REGULAR"
		m.ExpiresAt = nil
		if payload.Role == "MODERATOR" {
			m.Permissions = nil
			m.PermissionExpires = nil
		}
		p.Members[payload.UserID] = m
		return true, nil, nil
	}

	if payload.Lock == "" {
		return false, nil, ErrPermanentJob
	}
	rule, ok := p.Locks[payload.Lock]
	if !ok || !rule.Enabled || rule.ExpiresAt == nil || !rule.ExpiresAt.Equal(payload.ExpiresAt) {
		return false, nil, nil
	}
	if rule.ExpiresAt.After(now) {
		return false, nil, ErrNotDue
	}
	var actions []Action
	if payload.Lock == "GROUP" {
		var prior struct {
			Permissions map[string]bool `json:"previous_permissions"`
		}
		if err := json.Unmarshal(rule.Parameters, &prior); err != nil || len(prior.Permissions) == 0 {
			return false, nil, ErrPermanentJob
		}
		body, _ := json.Marshal(map[string]any{"chat_id": j.ChatID, "permissions": prior.Permissions, "use_independent_chat_permissions": true})
		actions = append(actions, Action{Scope: j.Scope, Method: "setChatPermissions", Payload: body, SafeRetry: true, IdempotencyKey: "job:" + j.ID})
		rule.Parameters = json.RawMessage(`{}`)
	}
	rule.Enabled = false
	rule.ExpiresAt = nil
	p.Locks[payload.Lock] = rule
	return true, actions, nil
}

// RunBuiltinJob applies only version-guarded, documented one-shot operations.
// The caller uses ProcessJob so effects and the execution receipt commit once.
func (t *Tx) RunBuiltinJob(ctx context.Context, j Job) error {
	return t.RunBuiltinJobAt(ctx, j, time.Now().UTC())
}

// RunBuiltinJobAt evaluates scheduled one-shot operations using an explicit clock.
func (t *Tx) RunBuiltinJobAt(ctx context.Context, j Job, now time.Time) error {
	switch j.Type {
	case "DELETE_MESSAGE":
		if err := validateDeleteMessageJob(j); err != nil {
			return err
		}
		return t.EnqueueAction(ctx, Action{Scope: j.Scope, IdempotencyKey: "job:" + j.ID, Method: "deleteMessage", Payload: j.Payload, SafeRetry: true})
	case "EXPIRE_ROLE", "UNLOCK_LOCK":
		if j.ChatID >= 0 {
			return ErrPermanentJob
		}
		var payload struct {
			UserID    int64     `json:"user_id"`
			Role      string    `json:"role"`
			Lock      string    `json:"lock"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		if err := json.Unmarshal(j.Payload, &payload); err != nil || payload.ExpiresAt.IsZero() {
			return ErrPermanentJob
		}
		if j.Type == "EXPIRE_ROLE" && (payload.UserID <= 0 || (payload.Role != "MODERATOR" && payload.Role != "VIP")) {
			return ErrPermanentJob
		}
		if j.Type == "UNLOCK_LOCK" && payload.Lock == "" {
			return ErrPermanentJob
		}
		if t == nil || t.conn == nil {
			return errors.New("transaction connection not initialized")
		}
		var head int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", j.BotID, j.ChatID).Scan(&head); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		p, err := loadPolicy(ctx, t.conn, j.Scope)
		if err != nil {
			return err
		}
		changed, actions, err := applyPolicyExpiry(&p, j, now)
		if err != nil || !changed {
			return err
		}
		for _, a := range actions {
			if err = t.EnqueueAction(ctx, a); err != nil {
				return err
			}
		}
		if err = t.persistPolicy(ctx, p, p.OwnerID); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "UPDATE runtime.group_policy_heads SET current_revision=current_revision+1,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", j.BotID, j.ChatID); err != nil {
			return err
		}
		p, err = loadPolicy(ctx, t.conn, j.Scope)
		if err != nil {
			return err
		}
		if err = t.writeRevision(ctx, p, p.OwnerID, j.Type); err != nil {
			return err
		}
		return t.Audit(ctx, j.Scope, 0, j.Type, "SUCCESS", map[string]any{"revision": p.Revision})
	case "EXPIRE_RESTRICTION":
		payload, perms, err := parseExpireRestrictionJob(j)
		if err != nil {
			return err
		}
		if t == nil || t.conn == nil {
			return errors.New("transaction connection not initialized")
		}
		tag, err := t.conn.Exec(ctx, "UPDATE moderation.member_restrictions SET status='EXPIRED' WHERE restriction_id=$1::uuid AND bot_id=$2 AND chat_id=$3 AND user_id=$4 AND state_version=$5 AND status IN ('PENDING','ACTIVE','UNKNOWN') AND expires_at<=now()", payload.ID, j.BotID, j.ChatID, payload.UserID, payload.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		// Telegram until_date handles timed mute expiry. Explicit restoration is only
		// sent when the exact previous permissions were captured by its owner.
		if len(perms) > 0 {
			b, _ := json.Marshal(map[string]any{"chat_id": j.ChatID, "user_id": payload.UserID, "permissions": perms, "use_independent_chat_permissions": true})
			return t.EnqueueAction(ctx, Action{Scope: j.Scope, UserID: payload.UserID, Method: "restrictChatMember", Payload: b, SafeRetry: true, IdempotencyKey: "job:" + j.ID})
		}
		if payload.Kind == "BAN" {
			b, _ := json.Marshal(map[string]any{"chat_id": j.ChatID, "user_id": payload.UserID, "only_if_banned": true})
			return t.EnqueueAction(ctx, Action{Scope: j.Scope, UserID: payload.UserID, Method: "unbanChatMember", Payload: b, SafeRetry: true, IdempotencyKey: "job:" + j.ID})
		}
		return nil
	case "UNPIN_MESSAGE":
		if err := validateUnpinMessageJob(j); err != nil {
			return err
		}
		return t.EnqueueAction(ctx, Action{Scope: j.Scope, Method: "unpinChatMessage", Payload: j.Payload, SafeRetry: true, IdempotencyKey: "job:" + j.ID})
	default:
		return ErrPermanentJob
	}
}
