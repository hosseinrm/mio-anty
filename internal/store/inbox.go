package store

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"groupmanager/internal/model"
	"time"
)

type Inbox struct {
	BotID, UpdateID, ChatID int64
	Payload                 []byte
	Token                   string
	Attempts                int
}

// Accept returns only after the insert's implicit transaction has committed.
// Private and unregistered chat updates intentionally do not require a tenant FK.
func (s *Store) Accept(ctx context.Context, bot, update, chat int64, payload []byte) (bool, error) {
	if bot <= 0 || bot != s.BotID || update < 0 || !json.Valid(payload) {
		return false, errors.New("invalid inbox update")
	}
	inserted := false
	err := s.InTx(ctx, func(t *Tx) error {
		var pending int64
		if err := t.conn.QueryRow(ctx, "SELECT pending_update_count FROM telegram.webhook_states WHERE bot_id=$1 FOR UPDATE", bot).Scan(&pending); err != nil {
			return err
		}
		var exists bool
		err := t.conn.QueryRow(ctx, "SELECT true FROM telegram.update_inbox WHERE bot_id=$1 AND update_id=$2", bot, update).Scan(&exists)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		max := s.MaxPending
		if max <= 0 {
			max = 100000
		}
		if pending >= max {
			return ErrBackpressure
		}
		tag, err := t.conn.Exec(ctx, "INSERT INTO telegram.update_inbox(bot_id,update_id,tenant_chat_id,payload) VALUES($1,$2,$3,$4) ON CONFLICT(bot_id,update_id) DO NOTHING", bot, update, nullableID(chat), payload)
		if err != nil {
			return err
		}
		inserted = tag.RowsAffected() == 1
		if inserted {
			_, err = t.conn.Exec(ctx, "UPDATE telegram.webhook_states SET pending_update_count=pending_update_count+1,updated_at=now() WHERE bot_id=$1", bot)
		}
		return err
	})
	return inserted, err
}
func (s *Store) ClaimInbox(ctx context.Context, worker string, lease time.Duration) (*Inbox, error) {
	if worker == "" || lease <= 0 || s.BotID <= 0 {
		return nil, errors.New("invalid inbox lease")
	}
	var item Inbox
	var chat *int64
	// Earlier uncompleted work blocks later work for the same bot/chat even when
	// the earlier item is backed off or leased. Different groups remain parallel.
	err := s.Pool.QueryRow(ctx, `WITH candidate AS (
 SELECT i.bot_id,i.update_id FROM telegram.update_inbox i
 WHERE i.bot_id=$3 AND ((i.processing_status IN ('PENDING','RETRYABLE_FAILURE') AND i.next_attempt_at<=now()) OR (i.processing_status='PROCESSING' AND i.lease_until<=now()))
 AND NOT EXISTS (SELECT 1 FROM telegram.update_inbox earlier WHERE earlier.bot_id=i.bot_id AND earlier.tenant_chat_id IS NOT DISTINCT FROM i.tenant_chat_id AND earlier.update_id<i.update_id AND earlier.processing_status IN ('PENDING','RETRYABLE_FAILURE','PROCESSING'))
 ORDER BY i.received_at,i.update_id FOR UPDATE OF i SKIP LOCKED LIMIT 1
 ) UPDATE telegram.update_inbox i SET processing_status='PROCESSING',attempt_count=attempt_count+1,lease_owner=$1,lease_token=gen_random_uuid(),lease_until=now()+($2::bigint*interval '1 millisecond') FROM candidate c WHERE i.bot_id=c.bot_id AND i.update_id=c.update_id RETURNING i.bot_id,i.update_id,i.tenant_chat_id,i.payload,i.lease_token::text,i.attempt_count`, worker, lease.Milliseconds(), s.BotID).Scan(&item.BotID, &item.UpdateID, &chat, &item.Payload, &item.Token, &item.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if chat != nil {
		item.ChatID = *chat
	}
	return &item, nil
}

// ProcessInbox fences an old worker, atomically commits all transaction callback
// effects and completion, and minimizes the sensitive payload immediately.
func (s *Store) ProcessInbox(ctx context.Context, item Inbox, fn func(*Tx) error) error {
	if item.BotID != s.BotID {
		return ErrLeaseLost
	}
	return s.InTx(ctx, func(t *Tx) error {
		var chat *int64
		err := t.conn.QueryRow(ctx, "SELECT tenant_chat_id FROM telegram.update_inbox WHERE bot_id=$1 AND update_id=$2 AND lease_token=$3::uuid AND processing_status='PROCESSING' AND lease_until>now() FOR UPDATE", item.BotID, item.UpdateID, item.Token).Scan(&chat)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLeaseLost
		}
		if err != nil {
			return err
		}
		t.inbox = &Inbox{BotID: item.BotID}
		if chat != nil {
			t.inbox.ChatID = *chat
		}
		if err = fn(t); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "UPDATE telegram.webhook_states SET pending_update_count=greatest(pending_update_count-1,0),updated_at=now() WHERE bot_id=$1", item.BotID); err != nil {
			return err
		}
		_, err = t.conn.Exec(ctx, "UPDATE telegram.update_inbox SET processing_status='PROCESSED',processed_at=now(),payload=NULL,payload_purged_at=now(),lease_owner=NULL,lease_token=NULL,lease_until=NULL,last_error_code=NULL WHERE bot_id=$1 AND update_id=$2", item.BotID, item.UpdateID)
		return err
	})
}
func (s *Store) RetryInbox(ctx context.Context, item Inbox, code string, next time.Time, terminal bool) error {
	if item.BotID != s.BotID {
		return ErrLeaseLost
	}
	status := "RETRYABLE_FAILURE"
	if terminal {
		status = "PERMANENT_FAILURE"
	}
	return s.InTx(ctx, func(t *Tx) error {
		tag, err := t.conn.Exec(ctx, "UPDATE telegram.update_inbox SET processing_status=$4,last_error_code=$5,next_attempt_at=$6,lease_owner=NULL,lease_token=NULL,lease_until=NULL,payload=CASE WHEN $4='PERMANENT_FAILURE' THEN NULL ELSE payload END,payload_purged_at=CASE WHEN $4='PERMANENT_FAILURE' THEN now() ELSE payload_purged_at END WHERE bot_id=$1 AND update_id=$2 AND lease_token=$3::uuid AND processing_status='PROCESSING' AND lease_until>now()", item.BotID, item.UpdateID, item.Token, status, sanitizedCode(code), next)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrLeaseLost
		}
		if terminal {
			_, err = t.conn.Exec(ctx, "UPDATE telegram.webhook_states SET pending_update_count=greatest(pending_update_count-1,0),updated_at=now() WHERE bot_id=$1", item.BotID)
		}
		return err
	})
}
func (s *Store) FinishInbox(ctx context.Context, item Inbox, status, code string) error {
	if status == "PROCESSED" {
		return s.ProcessInbox(ctx, item, func(*Tx) error { return nil })
	}
	return s.RetryInbox(ctx, item, code, time.Now().UTC(), status == "PERMANENT_FAILURE")
}
func (t *Tx) ObserveMember(ctx context.Context, sc model.Scope, u model.User, status, admin string, updateID int64) error {
	if err := t.UpsertUser(ctx, u); err != nil {
		return err
	}
	_, err := t.conn.Exec(ctx, `INSERT INTO identity.group_memberships(bot_id,chat_id,user_id,membership_status,telegram_admin_status,joined_at) VALUES($1,$2,$3,$4,$5,NULL) ON CONFLICT(bot_id,chat_id,user_id) DO UPDATE SET membership_status=CASE WHEN EXCLUDED.telegram_admin_status='UNKNOWN' AND identity.group_memberships.membership_status IN ('CREATOR','ADMINISTRATOR') AND EXCLUDED.membership_status='MEMBER' THEN identity.group_memberships.membership_status ELSE EXCLUDED.membership_status END,telegram_admin_status=CASE WHEN EXCLUDED.telegram_admin_status='UNKNOWN' THEN identity.group_memberships.telegram_admin_status ELSE EXCLUDED.telegram_admin_status END,last_observed_at=now(),updated_at=now()`, sc.BotID, sc.ChatID, u.ID, status, admin)
	return err
}
