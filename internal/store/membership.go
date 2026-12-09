package store

import (
	"context"
	"errors"
	"fmt"
	"groupmanager/internal/model"
	"strconv"
	"time"
)

func (t *Tx) MembershipEvent(ctx context.Context, sc model.Scope, u model.User, event string, actor, updateID int64) error {
	status := "MEMBER"
	switch event {
	case "JOINED", "PROMOTED", "DEMOTED", "RESTRICTED", "UNRESTRICTED":
	case "LEFT":
		status = "LEFT"
	default:
		return errors.New("unsupported membership event")
	}
	if event == "PROMOTED" {
		status = "ADMINISTRATOR"
	}
	if event == "RESTRICTED" {
		status = "RESTRICTED"
	}
	if err := t.ObserveMember(ctx, sc, u, status, "UNKNOWN", updateID); err != nil {
		return err
	}
	tag, err := t.conn.Exec(ctx, "INSERT INTO identity.group_membership_events(bot_id,chat_id,user_id,event_type,source_update_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING", sc.BotID, sc.ChatID, u.ID, event, updateID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if event == "JOINED" {
		if _, err = t.conn.Exec(ctx, "UPDATE identity.group_memberships SET joined_at=now(),left_at=NULL WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3", sc.BotID, sc.ChatID, u.ID); err != nil {
			return err
		}
	}
	if event == "LEFT" {
		if _, err = t.conn.Exec(ctx, "UPDATE identity.group_memberships SET left_at=now() WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3", sc.BotID, sc.ChatID, u.ID); err != nil {
			return err
		}
	}
	joins, leaves, added := 0, 0, 0
	if event == "JOINED" {
		joins = 1
	}
	if event == "LEFT" {
		leaves = 1
	}
	if event == "JOINED" && actor > 0 && actor != u.ID {
		if err = t.UpsertUser(ctx, model.User{ID: actor}); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "INSERT INTO engagement.force_add_progress(bot_id,chat_id,user_id,added_count) VALUES($1,$2,$3,1) ON CONFLICT(bot_id,chat_id,user_id) DO UPDATE SET added_count=engagement.force_add_progress.added_count+1,updated_at=now()", sc.BotID, sc.ChatID, actor); err != nil {
			return err
		}
		added = 1
		if _, err = t.conn.Exec(ctx, "INSERT INTO analytics.user_daily_stats(bot_id,chat_id,user_id,stat_date,members_added) VALUES($1,$2,$3,current_date,1) ON CONFLICT(bot_id,chat_id,user_id,stat_date) DO UPDATE SET members_added=analytics.user_daily_stats.members_added+1", sc.BotID, sc.ChatID, actor); err != nil {
			return err
		}
	}
	if joins+leaves > 0 {
		_, err = t.conn.Exec(ctx, "INSERT INTO analytics.group_daily_stats(bot_id,chat_id,stat_date,joins,leaves,members_added) VALUES($1,$2,current_date,$3,$4,$5) ON CONFLICT(bot_id,chat_id,stat_date) DO UPDATE SET joins=analytics.group_daily_stats.joins+$3,leaves=analytics.group_daily_stats.leaves+$4,members_added=analytics.group_daily_stats.members_added+$5", sc.BotID, sc.ChatID, joins, leaves, added)
	}
	return err
}
func (s *Store) ForceAddProgress(ctx context.Context, sc model.Scope, user int64) (int64, error) {
	var count int64
	err := s.Pool.QueryRow(ctx, "SELECT coalesce((SELECT added_count FROM engagement.force_add_progress WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3),0)", sc.BotID, sc.ChatID, user).Scan(&count)
	return count, err
}
func (s *Store) JoinedAt(ctx context.Context, sc model.Scope, user int64) (*time.Time, error) {
	var at *time.Time
	err := s.Pool.QueryRow(ctx, "SELECT joined_at FROM identity.group_memberships WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3", sc.BotID, sc.ChatID, user).Scan(&at)
	return at, err
}
func (s *Store) KnownMessageIDs(ctx context.Context, sc model.Scope, limit int) ([]int64, error) {
	if limit < 1 || limit > 1000 {
		return nil, errors.New("invalid bounded message count")
	}
	rows, err := s.Pool.Query(ctx, "SELECT DISTINCT message_id FROM moderation.moderation_cases WHERE bot_id=$1 AND chat_id=$2 AND message_id IS NOT NULL ORDER BY message_id DESC LIMIT $3", sc.BotID, sc.ChatID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
func (s *Store) CheckRuntime(ctx context.Context) error {
	var super, owns bool
	if err := s.Pool.QueryRow(ctx, "SELECT r.rolsuper,d.datdba=r.oid FROM pg_roles r JOIN pg_database d ON d.datname=current_database() WHERE r.rolname=current_user").Scan(&super, &owns); err != nil {
		return err
	}
	if super || owns {
		return errors.New("runtime database credential must not be superuser or database owner")
	}
	var n int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=ANY($1::text[])", []string{"platform", "identity", "moderation", "runtime", "telegram", "engagement", "automation", "analytics", "profile", "audit"}).Scan(&n); err != nil {
		return err
	}
	if n < 50 {
		return fmt.Errorf("database migrations incomplete: %s visible business tables", strconv.Itoa(n))
	}
	return nil
}
