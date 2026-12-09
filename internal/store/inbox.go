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

const maxInboxPayloadBytes = 1 << 20

type Inbox struct {
	BotID, UpdateID, ChatID int64
	Payload                 []byte
	Token                   string
	Attempts                int
}

func detectUpdateType(payload []byte) string {
	var shape struct {
		Message  json.RawMessage `json:"message"`
		Edited   json.RawMessage `json:"edited_message"`
		Callback json.RawMessage `json:"callback_query"`
		MyMember json.RawMessage `json:"my_chat_member"`
		Member   json.RawMessage `json:"chat_member"`
	}
	if json.Unmarshal(payload, &shape) != nil {
		return "UPDATE"
	}
	switch {
	case presentInboxJSON(shape.Message):
		return "MESSAGE"
	case presentInboxJSON(shape.Edited):
		return "EDITED_MESSAGE"
	case presentInboxJSON(shape.Callback):
		return "CALLBACK_QUERY"
	case presentInboxJSON(shape.MyMember):
		return "MY_CHAT_MEMBER"
	case presentInboxJSON(shape.Member):
		return "CHAT_MEMBER"
	default:
		return "UPDATE"
	}
}

func presentInboxJSON(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && !bytes.Equal(b, []byte("null"))
}

// Accept returns only after the insert's transaction has committed.
// Private and unregistered chat updates intentionally do not require a tenant FK.
func (s *Store) Accept(ctx context.Context, bot, update, chat int64, payload []byte) (bool, error) {
	if s == nil {
		return false, errors.New("store unconfigured")
	}
	if bot <= 0 || bot != s.BotID || update < 0 || len(payload) == 0 || len(payload) > maxInboxPayloadBytes || !json.Valid(payload) {
		return false, errors.New("invalid inbox update")
	}
	updateType := detectUpdateType(payload)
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
		tag, err := t.conn.Exec(ctx, "INSERT INTO telegram.update_inbox(bot_id,update_id,tenant_chat_id,update_type,payload) VALUES($1,$2,$3,$4,$5) ON CONFLICT(bot_id,update_id) DO NOTHING", bot, update, nullableID(chat), updateType, payload)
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
	if s == nil || s.Pool == nil {
		return nil, errors.New("store unconfigured")
	}
	if worker == "" || lease < time.Millisecond || s.BotID <= 0 {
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
	if s == nil {
		return errors.New("store unconfigured")
	}
	if item.BotID != s.BotID || item.Token == "" {
		return ErrLeaseLost
	}
	if fn == nil {
		return errors.New("invalid inbox processor")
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
	if s == nil {
		return errors.New("store unconfigured")
	}
	if item.BotID != s.BotID || item.Token == "" {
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
	switch status {
	case "PROCESSED":
		return s.ProcessInbox(ctx, item, func(*Tx) error { return nil })
	case "RETRYABLE_FAILURE":
		return s.RetryInbox(ctx, item, code, time.Now().UTC(), false)
	case "PERMANENT_FAILURE":
		return s.RetryInbox(ctx, item, code, time.Now().UTC(), true)
	default:
		return errors.New("invalid inbox completion status")
	}
}
func (t *Tx) ObserveMember(ctx context.Context, sc model.Scope, u model.User, status, admin string, updateID int64) error {
	if err := t.UpsertUser(ctx, u); err != nil {
		return err
	}
	_, err := t.conn.Exec(ctx, `INSERT INTO identity.group_memberships(bot_id,chat_id,user_id,membership_status,telegram_admin_status,joined_at) VALUES($1,$2,$3,$4,$5,NULL) ON CONFLICT(bot_id,chat_id,user_id) DO UPDATE SET membership_status=CASE WHEN EXCLUDED.telegram_admin_status='UNKNOWN' AND identity.group_memberships.membership_status IN ('CREATOR','ADMINISTRATOR') AND EXCLUDED.membership_status='MEMBER' THEN identity.group_memberships.membership_status ELSE EXCLUDED.membership_status END,telegram_admin_status=CASE WHEN EXCLUDED.telegram_admin_status='UNKNOWN' THEN identity.group_memberships.telegram_admin_status ELSE EXCLUDED.telegram_admin_status END,last_observed_at=now(),updated_at=now()`, sc.BotID, sc.ChatID, u.ID, status, admin)
	return err
}
