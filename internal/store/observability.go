package store

import (
	"context"
	"errors"
	"groupmanager/internal/model"
	"strings"
)

type QueueStats struct {
	InboxPending, ActionPending, ActionUnknown, JobsPending, PolicyOutboxPending int64
	OldestPolicyOutboxSeconds                                                    int64
}

func (s *Store) QueueStats(ctx context.Context) (QueueStats, error) {
	var v QueueStats
	if s == nil {
		return v, errors.New("store is not initialized")
	}
	if s.BotID <= 0 {
		return v, errors.New("bot identity is not configured")
	}
	if s.Pool == nil {
		return v, errors.New("store pool is not initialized")
	}
	err := s.Pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM telegram.update_inbox WHERE bot_id=$1 AND processing_status IN ('PENDING','PROCESSING','RETRYABLE_FAILURE')),
 (SELECT count(*) FROM telegram.action_jobs WHERE bot_id=$1 AND status IN ('PENDING','PROCESSING','RETRYABLE_FAILURE')),
 (SELECT count(*) FROM telegram.action_jobs WHERE bot_id=$1 AND status='UNKNOWN'),
 (SELECT count(*) FROM automation.scheduled_jobs WHERE bot_id=$1 AND status IN ('PENDING','PROCESSING','RETRYABLE_FAILURE')),
 (SELECT count(*) FROM runtime.policy_outbox WHERE bot_id=$1 AND status='PENDING'),
 (SELECT coalesce(greatest(extract(epoch FROM (now()-min(created_at))),0),0)::bigint FROM runtime.policy_outbox WHERE bot_id=$1 AND status='PENDING')`, s.BotID).Scan(&v.InboxPending, &v.ActionPending, &v.ActionUnknown, &v.JobsPending, &v.PolicyOutboxPending, &v.OldestPolicyOutboxSeconds)
	return v, err
}

func (s *Store) AuditDenied(ctx context.Context, sc model.Scope, actor int64, operation string) error {
	if s == nil {
		return errors.New("store is not initialized")
	}
	if !sc.Valid() || sc.ChatID >= 0 || sc.BotID != s.BotID || actor <= 0 {
		return errors.New("invalid audit scope")
	}
	op := strings.TrimSpace(operation)
	if op == "" {
		return errors.New("audit operation is required")
	}
	if s.Pool == nil {
		return errors.New("store pool is not initialized")
	}
	return s.InTx(ctx, func(t *Tx) error { return t.Audit(ctx, sc, actor, op, "DENIED", nil) })
}

func (s *Store) DeleteOwnASL(ctx context.Context, botID, userID int64) (int64, error) {
	if s == nil {
		return 0, errors.New("store is not initialized")
	}
	if botID <= 0 || botID != s.BotID || userID <= 0 {
		return 0, errors.New("invalid profile subject")
	}
	if s.Pool == nil {
		return 0, errors.New("store pool is not initialized")
	}
	var count int64
	err := s.InTx(ctx, func(t *Tx) error {
		if err := t.conn.QueryRow(ctx, "SELECT identity.delete_own_asl($1,$2)", botID, userID).Scan(&count); err != nil {
			return err
		}
		_, err := t.conn.Exec(ctx, `INSERT INTO audit.audit_events(bot_id,actor_user_id,actor_type,action_code,target_type,outcome,metadata) VALUES($1,$2,'USER','ASL_DELETED','SELF_PROFILE','SUCCESS',jsonb_build_object('deleted_attributes',$3::bigint))`, botID, userID, count)
		return err
	})
	return count, err
}

