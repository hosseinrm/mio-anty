package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"groupmanager/internal/model"
	"strings"
	"time"
)

type Action struct {
	ID string
	model.Scope
	UserID         int64
	IdempotencyKey string
	Method         string
	Payload        json.RawMessage
	SafeRetry      bool
	Status         string
	Attempts       int
	Token          string
}
type ActionOutcome struct {
	Status       string
	ErrorCode    string
	TelegramCode int
	MessageID    int64
	RetryAt      time.Time
}

func (t *Tx) EnqueueAction(ctx context.Context, a Action) error {
	if a.ChatID > 0 {
		a.ChatID = 0
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(a.Payload, &payload); err != nil {
		return errors.New("invalid outbound action payload")
	}
	if payload == nil {
		return errors.New("outbound action payload must be an object")
	}
	var targetChat, targetUser int64
	if raw, ok := payload["chat_id"]; ok {
		if err := json.Unmarshal(raw, &targetChat); err != nil || targetChat == 0 {
			return errors.New("invalid action chat target")
		}
		if targetChat < 0 && a.ChatID != 0 && targetChat != a.ChatID {
			return errors.New("action target crosses group scope")
		}
	}
	if raw, ok := payload["user_id"]; ok {
		if err := json.Unmarshal(raw, &targetUser); err != nil || targetUser <= 0 {
			return errors.New("invalid action user target")
		}
		if a.UserID != 0 && a.UserID != targetUser {
			return errors.New("action target user mismatch")
		}
	}
	if a.UserID == 0 {
		a.UserID = targetUser
	}
	switch a.Method {
	case "deleteMessage", "deleteMessages", "banChatMember", "unbanChatMember", "restrictChatMember", "promoteChatMember", "setChatPermissions", "pinChatMessage", "unpinChatMessage":
		if a.ChatID >= 0 || targetChat != a.ChatID {
			return errors.New("moderation action requires matching registered group target")
		}
	}

	if a.UserID > 0 {
		if err := t.UpsertUser(ctx, model.User{ID: a.UserID}); err != nil {
			return err
		}
	}
	if a.Method == "banChatMember" || a.Method == "restrictChatMember" {
		kind := "BAN"
		if a.Method == "restrictChatMember" {
			kind = "MUTE"
		}
		var id string
		var version int64
		err := t.conn.QueryRow(ctx, "SELECT restriction_id::text,state_version FROM moderation.member_restrictions WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND restriction_type=$4 AND status='PENDING' ORDER BY starts_at DESC LIMIT 1", a.BotID, a.ChatID, a.UserID, kind).Scan(&id, &version)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			payload["_restriction_id"], _ = json.Marshal(id)
			payload["_restriction_version"], _ = json.Marshal(version)
			a.Payload, _ = json.Marshal(payload)
		}
	}

	if a.BotID <= 0 || a.IdempotencyKey == "" || a.Method == "" || !json.Valid(a.Payload) {
		return errors.New("invalid outbound action")
	}
	var enforcement any
	if a.ChatID < 0 {
		typ := map[string]string{"deleteMessage": "DELETE_MESSAGE", "deleteMessages": "DELETE_MESSAGES", "banChatMember": "BAN_USER", "unbanChatMember": "UNBAN_USER", "restrictChatMember": "RESTRICT_USER", "setChatPermissions": "SET_GROUP_PERMISSIONS", "pinChatMessage": "PIN_MESSAGE", "unpinChatMessage": "UNPIN_MESSAGE"}[a.Method]
		if typ != "" {
			var id string
			err := t.conn.QueryRow(ctx, "INSERT INTO moderation.enforcement_actions(bot_id,chat_id,user_id,action_type,idempotency_key) VALUES($1,$2,$3,$4,$5) ON CONFLICT(idempotency_key) DO UPDATE SET idempotency_key=EXCLUDED.idempotency_key RETURNING action_id::text", a.BotID, a.ChatID, nullableID(a.UserID), typ, a.IdempotencyKey).Scan(&id)
			if err != nil {
				return err
			}
			enforcement = id
		}
	}
	tag, err := t.conn.Exec(ctx, `INSERT INTO telegram.action_jobs(bot_id,chat_id,user_id,enforcement_action_id,action_type,payload,idempotency_key,safe_retry) VALUES($1,$2,$3,$4::uuid,$5,$6,$7,$8) ON CONFLICT(idempotency_key) DO NOTHING`, a.BotID, nullableID(a.ChatID), nullableID(a.UserID), enforcement, a.Method, a.Payload, a.IdempotencyKey, a.SafeRetry)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var bot int64
		var chat, user *int64
		var method string
		var body []byte
		var safe bool
		if err = t.conn.QueryRow(ctx, "SELECT bot_id,chat_id,user_id,action_type,payload,safe_retry FROM telegram.action_jobs WHERE idempotency_key=$1", a.IdempotencyKey).Scan(&bot, &chat, &user, &method, &body, &safe); err != nil {
			return err
		}
		oldChat, oldUser := int64(0), int64(0)
		if chat != nil {
			oldChat = *chat
		}
		if user != nil {
			oldUser = *user
		}
		if bot != a.BotID || oldChat != a.ChatID || oldUser != a.UserID || method != a.Method || safe != a.SafeRetry || !bytes.Equal(actionIdentity(body), actionIdentity(a.Payload)) {
			return ErrConflict
		}
	}
	return nil
}
func actionIdentity(b []byte) []byte {
	var p map[string]json.RawMessage
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	for k := range p {
		if strings.HasPrefix(k, "_") {
			delete(p, k)
		}
	}
	out, _ := json.Marshal(p)
	return out
}
func (s *Store) EnqueueAction(ctx context.Context, a Action) error {
	return s.InTx(ctx, func(t *Tx) error { return t.EnqueueAction(ctx, a) })
}
func (s *Store) ClaimActions(ctx context.Context, worker string, lease time.Duration, limit int) ([]Action, error) {
	if worker == "" || lease <= 0 || limit < 1 || s.BotID <= 0 {
		return nil, errors.New("invalid action lease")
	}
	var out []Action
	err := s.InTx(ctx, func(t *Tx) error {
		// A process may have died after sending an unsafe request. Its abandoned
		// attempt is UNKNOWN and is never silently requeued.
		if _, err := t.conn.Exec(ctx, `WITH lost AS (UPDATE telegram.action_jobs SET status='UNKNOWN',last_error_code='LEASE_EXPIRED',lease_owner=NULL,lease_token=NULL,lease_until=NULL WHERE bot_id=$1 AND status='PROCESSING' AND lease_until<=now() AND NOT safe_retry RETURNING action_id,attempts) UPDATE telegram.action_attempts a SET outcome='UNKNOWN',completed_at=now(),error_code='LEASE_EXPIRED' FROM lost WHERE a.action_id=lost.action_id AND a.attempt_no=lost.attempts AND a.outcome='STARTED'`, s.BotID); err != nil {
			return err
		}
		if _, err := t.conn.Exec(ctx, "UPDATE moderation.enforcement_actions e SET status='UNKNOWN' FROM telegram.action_jobs j WHERE e.action_id=j.enforcement_action_id AND j.bot_id=$1 AND j.status='UNKNOWN' AND e.status<>'UNKNOWN'", s.BotID); err != nil {
			return err
		}
		// Safe reapplication must not erase the history of the preceding attempt.
		if _, err := t.conn.Exec(ctx, `UPDATE telegram.action_attempts a SET outcome='UNKNOWN',completed_at=now(),error_code='LEASE_EXPIRED' FROM telegram.action_jobs j WHERE j.bot_id=$1 AND a.action_id=j.action_id AND a.attempt_no=j.attempts AND a.outcome='STARTED' AND j.status='PROCESSING' AND j.lease_until<=now()`, s.BotID); err != nil {
			return err
		}
		rows, err := t.conn.Query(ctx, `WITH candidate AS (SELECT q.action_id FROM telegram.action_jobs q WHERE q.bot_id=$4 AND ((q.status IN ('PENDING','RETRYABLE_FAILURE') AND q.next_attempt_at<=now()) OR (q.status='PROCESSING' AND q.lease_until<=now() AND q.safe_retry)) AND NOT EXISTS(SELECT 1 FROM telegram.action_jobs e WHERE e.bot_id=q.bot_id AND e.chat_id IS NOT DISTINCT FROM q.chat_id AND e.user_id IS NOT DISTINCT FROM q.user_id AND e.queue_sequence<q.queue_sequence AND e.status IN ('PENDING','PROCESSING','RETRYABLE_FAILURE')) ORDER BY q.queue_sequence FOR UPDATE OF q SKIP LOCKED LIMIT $3) UPDATE telegram.action_jobs a SET status='PROCESSING',lease_owner=$1,lease_token=gen_random_uuid(),lease_until=now()+($2::bigint*interval '1 millisecond') FROM candidate c WHERE a.action_id=c.action_id RETURNING a.action_id::text,a.bot_id,a.chat_id,a.user_id,a.action_type,a.payload,a.idempotency_key,a.safe_retry,a.status,a.attempts,a.lease_token::text`, worker, lease.Milliseconds(), limit, s.BotID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a Action
			var chat, user *int64
			if err = rows.Scan(&a.ID, &a.BotID, &chat, &user, &a.Method, &a.Payload, &a.IdempotencyKey, &a.SafeRetry, &a.Status, &a.Attempts, &a.Token); err != nil {
				return err
			}
			if chat != nil {
				a.ChatID = *chat
			}
			if user != nil {
				a.UserID = *user
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// StartAttempt commits the attempt marker before any Telegram network request.
func (s *Store) StartAttempt(ctx context.Context, a Action) (int, error) {
	var n int
	err := s.InTx(ctx, func(t *Tx) error {
		err := t.conn.QueryRow(ctx, "UPDATE telegram.action_jobs SET attempts=attempts+1 WHERE action_id=$1::uuid AND lease_token=$2::uuid AND status='PROCESSING' AND lease_until>now() RETURNING attempts", a.ID, a.Token).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeaseLost
		}
		if err != nil {
			return err
		}
		_, err = t.conn.Exec(ctx, "INSERT INTO telegram.action_attempts(action_id,attempt_no) VALUES($1::uuid,$2)", a.ID, n)
		return err
	})
	return n, err
}
func (s *Store) FinishAction(ctx context.Context, a Action, attempt int, result ActionOutcome) error {
	switch result.Status {
	case "SUCCEEDED", "RETRYABLE_FAILURE", "PERMANENT_FAILURE", "UNKNOWN":
	default:
		return errors.New("invalid action outcome")
	}
	if result.Status == "RETRYABLE_FAILURE" && result.RetryAt.IsZero() {
		return errors.New("retry requires next attempt time")
	}
	return s.InTx(ctx, func(t *Tx) error {
		var id string
		err := t.conn.QueryRow(ctx, "SELECT action_id::text FROM telegram.action_jobs WHERE action_id=$1::uuid AND lease_token=$2::uuid AND attempts=$3 AND status='PROCESSING' FOR UPDATE", a.ID, a.Token, attempt).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeaseLost
		}
		if err != nil {
			return err
		}
		tag, err := t.conn.Exec(ctx, "UPDATE telegram.action_attempts SET completed_at=now(),outcome=$3,telegram_error_code=$4,error_code=$5 WHERE action_id=$1::uuid AND attempt_no=$2 AND outcome='STARTED'", a.ID, attempt, result.Status, nullableID(int64(result.TelegramCode)), sanitizedCode(result.ErrorCode))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		var metadata struct {
			DeleteAfter        int    `json:"_delete_after_seconds"`
			RestrictionID      string `json:"_restriction_id"`
			RestrictionVersion int64  `json:"_restriction_version"`
		}
		if err = json.Unmarshal(a.Payload, &metadata); err != nil {
			return err
		}
		if result.Status == "SUCCEEDED" && result.MessageID > 0 && metadata.DeleteAfter > 0 {
			var targetChat int64
			var payload map[string]json.RawMessage
			_ = json.Unmarshal(a.Payload, &payload)
			_ = json.Unmarshal(payload["chat_id"], &targetChat)
			if targetChat == 0 {
				targetChat = a.ChatID
			}
			b, _ := json.Marshal(map[string]any{"chat_id": targetChat, "message_id": result.MessageID})
			if err = t.PutJob(ctx, Job{Scope: a.Scope, Type: "DELETE_MESSAGE", Payload: b, RunAt: time.Now().UTC().Add(time.Duration(metadata.DeleteAfter) * time.Second), IdempotencyKey: fmt.Sprintf("action-delete:%s", a.ID)}); err != nil {
				return err
			}
		}
		if metadata.RestrictionID != "" {
			state := "PENDING"
			switch result.Status {
			case "SUCCEEDED":
				state = "ACTIVE"
			case "PERMANENT_FAILURE":
				state = "FAILED"
			case "UNKNOWN":
				state = "UNKNOWN"
			}
			if _, err = t.conn.Exec(ctx, "UPDATE moderation.member_restrictions SET status=$4 WHERE restriction_id=$1::uuid AND state_version=$2 AND bot_id=$3 AND chat_id=$5 AND status IN ('PENDING','UNKNOWN')", metadata.RestrictionID, metadata.RestrictionVersion, a.BotID, state, a.ChatID); err != nil {
				return err
			}
		}
		if _, err = t.conn.Exec(ctx, "UPDATE moderation.enforcement_actions SET status=$2,completed_at=CASE WHEN $2 IN ('SUCCEEDED','PERMANENT_FAILURE') THEN now() ELSE completed_at END WHERE action_id=(SELECT enforcement_action_id FROM telegram.action_jobs WHERE action_id=$1::uuid)", a.ID, result.Status); err != nil {
			return err
		}
		if result.Status == "SUCCEEDED" && a.Method == "deleteMessage" && a.ChatID < 0 {
			if _, err = t.conn.Exec(ctx, "INSERT INTO analytics.group_daily_stats(bot_id,chat_id,stat_date,deleted_messages) VALUES($1,$2,current_date,1) ON CONFLICT(bot_id,chat_id,stat_date) DO UPDATE SET deleted_messages=analytics.group_daily_stats.deleted_messages+1", a.BotID, a.ChatID); err != nil {
				return err
			}
		}
		_, err = t.conn.Exec(ctx, "UPDATE telegram.action_jobs SET status=$3,next_attempt_at=CASE WHEN $3='RETRYABLE_FAILURE' THEN $4 ELSE next_attempt_at END,completed_at=CASE WHEN $3 IN ('SUCCEEDED','PERMANENT_FAILURE') THEN now() END,last_error_code=$5,lease_owner=NULL,lease_token=NULL,lease_until=NULL WHERE action_id=$1::uuid AND lease_token=$2::uuid", a.ID, a.Token, result.Status, result.RetryAt, sanitizedCode(result.ErrorCode))
		return err
	})
}
