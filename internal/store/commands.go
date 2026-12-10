package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"strconv"
	"strings"
	"time"
)

type WarningEntry struct {
	UserID int64
	Count  int64
}
type RestrictionEntry struct {
	UserID       int64
	Type, Status string
	ExpiresAt    *time.Time
}
type StatsResult struct{ Messages, ActiveUsers, DeletedMessages, Joins, Leaves, MembersAdded, Violations, Warnings int64 }

func (s *Store) ResolveUser(ctx context.Context, sc model.Scope, username string) (model.User, error) {
	var u model.User
	if s == nil {
		return u, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return u, err
	}
	if s.Pool == nil {
		return u, errors.New("PostgreSQL pool not initialized")
	}
	err := s.Pool.QueryRow(ctx, `SELECT u.user_id,coalesce(u.username,''),coalesce(u.first_name,''),coalesce(u.last_name,''),u.is_bot FROM identity.users u JOIN identity.group_memberships m ON m.user_id=u.user_id WHERE m.bot_id=$1 AND m.chat_id=$2 AND lower(u.username)=lower($3) AND m.membership_status NOT IN ('LEFT','BANNED') ORDER BY m.last_observed_at DESC LIMIT 1`, sc.BotID, sc.ChatID, strings.TrimPrefix(username, "@")).Scan(&u.ID, &u.Username, &u.FirstName, &u.LastName, &u.IsBot)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return u, err
}
func (s *Store) ListWarnings(ctx context.Context, sc model.Scope) ([]WarningEntry, error) {
	if s == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return nil, err
	}
	if s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	rows, err := s.Pool.Query(ctx, "SELECT user_id,count(*) FROM moderation.warning_records WHERE bot_id=$1 AND chat_id=$2 AND status='ACTIVE' GROUP BY user_id ORDER BY user_id", sc.BotID, sc.ChatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WarningEntry{}
	for rows.Next() {
		var v WarningEntry
		if err = rows.Scan(&v.UserID, &v.Count); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) ListRestrictions(ctx context.Context, sc model.Scope, kind string) ([]RestrictionEntry, error) {
	if s == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return nil, err
	}
	if s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	rows, err := s.Pool.Query(ctx, "SELECT user_id,restriction_type,status,expires_at FROM moderation.member_restrictions WHERE bot_id=$1 AND chat_id=$2 AND restriction_type=$3 AND status IN ('PENDING','ACTIVE','REVOKING','UNKNOWN') ORDER BY user_id", sc.BotID, sc.ChatID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RestrictionEntry{}
	for rows.Next() {
		var v RestrictionEntry
		if err = rows.Scan(&v.UserID, &v.Type, &v.Status, &v.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) Stats(ctx context.Context, sc model.Scope, userID int64, from, to time.Time) (StatsResult, error) {
	var v StatsResult
	if s == nil {
		return v, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return v, err
	}
	if s.Pool == nil {
		return v, errors.New("PostgreSQL pool not initialized")
	}
	var err error
	if userID == 0 {
		err = s.Pool.QueryRow(ctx, `SELECT coalesce(sum(messages),0),coalesce(sum(active_users),0),coalesce(sum(deleted_messages),0),coalesce(sum(joins),0),coalesce(sum(leaves),0),coalesce(sum(members_added),0),coalesce(sum(violations),0),coalesce(sum(warnings),0) FROM analytics.group_daily_stats WHERE bot_id=$1 AND chat_id=$2 AND stat_date>=$3::date AND stat_date<=$4::date`, sc.BotID, sc.ChatID, from, to).Scan(&v.Messages, &v.ActiveUsers, &v.DeletedMessages, &v.Joins, &v.Leaves, &v.MembersAdded, &v.Violations, &v.Warnings)
	} else {
		err = s.Pool.QueryRow(ctx, `SELECT coalesce(sum(messages),0),coalesce(sum(violations),0),coalesce(sum(warnings),0),coalesce(sum(members_added),0) FROM analytics.user_daily_stats WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND stat_date>=$4::date AND stat_date<=$5::date`, sc.BotID, sc.ChatID, userID, from, to).Scan(&v.Messages, &v.Violations, &v.Warnings, &v.MembersAdded)
	}
	return v, err
}
func eventNumber(key string) int64 {
	n, err := strconv.ParseInt(key, 10, 64)
	if err == nil {
		return n
	}
	sum := sha256.Sum256([]byte(key))
	return -int64(binary.BigEndian.Uint64(sum[:8])&0x7fffffffffffffff) - 1
}

// CommandModeration commits manual warning/restriction changes, action intent,
// audit and idempotent receipt together. Command authorization belongs to the
// shared command engine; scope, creator protection and state stay enforced here.
func (s *Store) CommandModeration(ctx context.Context, sc model.Scope, actor, target int64, eventKey, kind string, duration int) ([]Action, error) {
	var actions []Action
	if err := s.validScope(sc); err != nil || actor <= 0 || eventKey == "" || duration < 0 {
		return nil, errors.New("invalid moderation command")
	}
	err := s.InTx(ctx, func(t *Tx) error {
		var head int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&head); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var exists bool
		err := t.conn.QueryRow(ctx, "SELECT true FROM runtime.command_receipts WHERE bot_id=$1 AND chat_id=$2 AND event_key=$3", sc.BotID, sc.ChatID, eventKey).Scan(&exists)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		p, err := loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		permission := "MANAGE_BANS"
		if kind == "WARN" || kind == "REMWARN" || kind == "REMWARNS" || kind == "CLEAR_WARNINGS" {
			permission = "MANAGE_WARNINGS"
		}
		if kind == "MUTE" || kind == "SILENCE" || kind == "UNMUTE" || kind == "UNSILENT" {
			permission = "MANAGE_MUTES"
		}
		if err = authorizeModeration(p, actor, target, permission); err != nil {
			return err
		}

		if target == p.OwnerID && (kind == "BAN" || kind == "MUTE" || kind == "SILENCE" || kind == "KICK" || kind == "WARN") {
			return errors.New("verified creator is protected")
		}
		if target > 0 {
			if err = t.UpsertUser(ctx, model.User{ID: target}); err != nil {
				return err
			}
		}
		switch kind {
		case "WARN":
			d := model.Decision{Scope: sc, UserID: target, UpdateID: eventNumber(eventKey), Revision: head, Action: "WARN", Reason: "MANUAL_WARNING", Status: "VIOLATION"}
			actions, err = t.RecordDecision(ctx, d)
			if err != nil {
				return err
			}
		case "REMWARN":
			_, err = t.conn.Exec(ctx, "UPDATE moderation.warning_records SET status='REVOKED',revoked_at=now() WHERE warning_id=(SELECT warning_id FROM moderation.warning_records WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND status='ACTIVE' ORDER BY issued_at DESC LIMIT 1)", sc.BotID, sc.ChatID, target)
		case "REMWARNS", "CLEAR_WARNINGS":
			_, err = t.conn.Exec(ctx, "UPDATE moderation.warning_records SET status='CLEARED',cleared_at=now() WHERE bot_id=$1 AND chat_id=$2 AND ($3::bigint=0 OR user_id=$3) AND status='ACTIVE'", sc.BotID, sc.ChatID, target)
		case "BAN", "MUTE", "SILENCE", "KICK", "UNBAN", "UNMUTE", "UNSILENT":
			if target <= 0 {
				return errors.New("moderation target required")
			}
			method := "banChatMember"
			payload := map[string]any{"chat_id": sc.ChatID, "user_id": target}
			switch kind {
			case "MUTE", "SILENCE":
				method = "restrictChatMember"
				payload["permissions"] = map[string]bool{"can_send_messages": false}
				payload["use_independent_chat_permissions"] = true
			case "UNBAN":
				method = "unbanChatMember"
				payload["only_if_banned"] = true
			case "UNMUTE", "UNSILENT":
				// Restore Telegram group defaults explicitly obtained by caller through
				// capability workflows, rather than granting invented broad permissions.
				return errors.New("unmute requires verified previous/group default permissions")
			case "KICK":
				var banned bool
				if err = t.conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM moderation.member_restrictions WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND restriction_type='BAN' AND status IN ('PENDING','ACTIVE','REVOKING','UNKNOWN'))", sc.BotID, sc.ChatID, target).Scan(&banned); err != nil {
					return err
				}
				if banned {
					return errors.New("kick cannot revoke an existing authoritative ban")
				}
				ban, _ := json.Marshal(map[string]any{"chat_id": sc.ChatID, "user_id": target})
				unban, _ := json.Marshal(map[string]any{"chat_id": sc.ChatID, "user_id": target, "only_if_banned": true})
				actions = []Action{{Scope: sc, UserID: target, Method: "banChatMember", Payload: ban, SafeRetry: true, IdempotencyKey: fmt.Sprintf("command:%d:%s:kick-ban", sc.BotID, eventKey)}, {Scope: sc, UserID: target, Method: "unbanChatMember", Payload: unban, SafeRetry: true, IdempotencyKey: fmt.Sprintf("command:%d:%s:kick-unban", sc.BotID, eventKey)}}
				for _, a := range actions {
					if err = t.EnqueueAction(ctx, a); err != nil {
						return err
					}
				}
				if _, err = t.conn.Exec(ctx, "INSERT INTO runtime.command_receipts(bot_id,chat_id,event_key,revision) VALUES($1,$2,$3,$4)", sc.BotID, sc.ChatID, eventKey, head); err != nil {
					return err
				}
				return t.Audit(ctx, sc, actor, "COMMAND_KICK", "QUEUED", map[string]any{"target_user_id": target})
			}
			if duration > 0 {
				payload["until_date"] = time.Now().UTC().Add(time.Duration(duration) * time.Second).Unix()
			}
			if kind == "BAN" || kind == "MUTE" || kind == "SILENCE" {
				if err = t.recordRestriction(ctx, sc, target, kind, duration, "", eventNumber(eventKey)); err != nil {
					return err
				}
			}
			if kind == "UNBAN" {
				if _, err = t.conn.Exec(ctx, "UPDATE moderation.member_restrictions SET status='REVOKING',state_version=state_version+1 WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND restriction_type='BAN' AND status IN ('ACTIVE','PENDING','REVOKING','UNKNOWN')", sc.BotID, sc.ChatID, target); err != nil {
					return err
				}
			}
			b, _ := json.Marshal(payload)
			a := Action{Scope: sc, UserID: target, IdempotencyKey: fmt.Sprintf("command:%d:%s", sc.BotID, eventKey), Method: method, Payload: b, SafeRetry: true}
			if err = t.EnqueueAction(ctx, a); err != nil {
				return err
			}
			actions = append(actions, a)
		default:
			return errors.New("unsupported durable moderation operation")
		}
		if err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "INSERT INTO runtime.command_receipts(bot_id,chat_id,event_key,revision) VALUES($1,$2,$3,$4)", sc.BotID, sc.ChatID, eventKey, head); err != nil {
			return err
		}
		return t.Audit(ctx, sc, actor, "COMMAND_"+kind, "QUEUED", map[string]any{"target_user_id": target})
	})
	return actions, err
}

func authorizeModeration(p model.Policy, actor, target int64, permission string) error {
	snapshot, err := checker.Compile(p)
	if err != nil {
		return err
	}
	if !snapshot.Authorize(p.Scope, actor, permission, time.Now().UTC()) {
		return errors.New("moderation authority denied")
	}
	if actor != p.OwnerID && snapshot.Role(p.Scope, target, time.Now().UTC()) == "MODERATOR" {
		return errors.New("equal-rank moderation denied")
	}
	return nil
}

// RestoreMember requires Telegram's captured or freshly verified group-default
// permissions; the repository never invents an unrestricted permission set.
func (s *Store) RestoreMember(ctx context.Context, sc model.Scope, actor, target int64, eventKey string, permissions map[string]bool) error {
	if err := s.validScope(sc); err != nil || len(permissions) == 0 || target <= 0 || eventKey == "" {
		return errors.New("verified restore permissions required")
	}
	return s.InTx(ctx, func(t *Tx) error {
		var head int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&head); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var exists bool
		err := t.conn.QueryRow(ctx, "SELECT true FROM runtime.command_receipts WHERE bot_id=$1 AND chat_id=$2 AND event_key=$3", sc.BotID, sc.ChatID, eventKey).Scan(&exists)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		p, err := loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		if err = authorizeModeration(p, actor, target, "MANAGE_MUTES"); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "UPDATE moderation.member_restrictions SET status='REVOKING',state_version=state_version+1 WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND restriction_type IN ('MUTE','SILENCE','RESTRICT') AND status IN ('PENDING','ACTIVE','REVOKING','UNKNOWN')", sc.BotID, sc.ChatID, target); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"chat_id": sc.ChatID, "user_id": target, "permissions": permissions, "use_independent_chat_permissions": true})
		if err = t.EnqueueAction(ctx, Action{Scope: sc, UserID: target, Method: "restrictChatMember", Payload: payload, SafeRetry: true, IdempotencyKey: fmt.Sprintf("command:%d:%s:restore", sc.BotID, eventKey)}); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "INSERT INTO runtime.command_receipts(bot_id,chat_id,event_key,revision) VALUES($1,$2,$3,$4)", sc.BotID, sc.ChatID, eventKey, head); err != nil {
			return err
		}
		return t.Audit(ctx, sc, actor, "COMMAND_RESTORE", "QUEUED", map[string]any{"target_user_id": target})
	})
}

type RecentMessage struct {
	MessageID int64
	Date      time.Time
}

func (s *Store) RecentMessages(ctx context.Context, sc model.Scope, count int) ([]RecentMessage, error) {
	if s == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return nil, err
	}
	if count < 1 || count > 1000 {
		return nil, errors.New("invalid cleanup count")
	}
	if s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	rows, err := s.Pool.Query(ctx, "SELECT message_id,max(message_date) FROM moderation.moderation_cases WHERE bot_id=$1 AND chat_id=$2 AND message_id IS NOT NULL AND message_date>now()-interval '48 hours' AND message_date<=now() GROUP BY message_id ORDER BY message_id DESC LIMIT $3", sc.BotID, sc.ChatID, count)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecentMessage{}
	for rows.Next() {
		var v RecentMessage
		if err = rows.Scan(&v.MessageID, &v.Date); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
