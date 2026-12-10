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
	if !sc.Valid() || sc.ChatID >= 0 || u.ID <= 0 {
		return errors.New("invalid membership event scope")
	}
	if t == nil {
		return errors.New("transaction not initialized")
	}
	if t.botID > 0 && sc.BotID != t.botID {
		return errors.New("membership event bot mismatch")
	}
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
	if t.conn == nil {
		return errors.New("transaction connection not initialized")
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
	if s == nil || s.Pool == nil {
		return 0, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil || user <= 0 {
		return 0, errors.New("invalid ForceAdd progress scope")
	}
	var count int64
	err := s.Pool.QueryRow(ctx, "SELECT coalesce((SELECT added_count FROM engagement.force_add_progress WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3),0)", sc.BotID, sc.ChatID, user).Scan(&count)
	return count, err
}
func (s *Store) JoinedAt(ctx context.Context, sc model.Scope, user int64) (*time.Time, error) {
	if s == nil || s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil || user <= 0 {
		return nil, errors.New("invalid membership scope")
	}
	var at *time.Time
	err := s.Pool.QueryRow(ctx, "SELECT joined_at FROM identity.group_memberships WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3", sc.BotID, sc.ChatID, user).Scan(&at)
	return at, err
}
func (s *Store) KnownMessageIDs(ctx context.Context, sc model.Scope, limit int) ([]int64, error) {
	if s == nil || s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return nil, err
	}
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
	if s == nil || s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	var super, owns bool
	if err := s.Pool.QueryRow(ctx, "SELECT r.rolsuper,d.datdba=r.oid FROM pg_roles r JOIN pg_database d ON d.datname=current_database() WHERE r.rolname=current_user").Scan(&super, &owns); err != nil {
		return err
	}
	if super || owns {
		return errors.New("runtime database credential must not be superuser or database owner")
	}
	var unsafe bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_namespace n WHERE n.nspname=ANY($1::text[]) AND pg_has_role(current_user,n.nspowner,'MEMBER')) OR has_table_privilege(current_user,'audit.audit_events','UPDATE,DELETE,TRUNCATE')`, []string{"platform", "identity", "moderation", "runtime", "telegram", "engagement", "automation", "analytics", "profile", "audit"}).Scan(&unsafe); err != nil {
		return err
	}
	if unsafe {
		return errors.New("runtime database credential must not own business schemas or mutate audit history")
	}
	// Inspect catalogs so the deliberately inaccessible profile schema is still
	// verified, while rejecting a missing required entity despite extra tables.
	expected := []string{
		"platform.bot_accounts", "platform.groups", "platform.group_bot_assignments", "platform.group_owner_links", "platform.group_capabilities", "platform.group_chat_id_aliases",
		"identity.users", "identity.group_memberships", "identity.group_membership_events", "identity.role_definitions", "identity.permission_catalog", "identity.role_permissions", "identity.group_role_assignments", "identity.user_permission_overrides", "identity.user_exemptions",
		"moderation.group_policies", "moderation.lock_policies", "moderation.strict_type_policies", "moderation.filter_terms", "moderation.warning_policies", "moderation.warning_records", "moderation.moderation_cases", "moderation.case_violations", "moderation.member_restrictions", "moderation.enforcement_actions",
		"runtime.group_policy_heads", "runtime.policy_revisions", "runtime.policy_outbox", "runtime.command_receipts",
		"telegram.webhook_states", "telegram.update_inbox", "telegram.action_jobs", "telegram.action_attempts",
		"engagement.welcome_configs", "engagement.force_add_configs", "engagement.force_add_progress", "engagement.force_join_configs", "engagement.force_join_targets", "engagement.auto_answer_triggers", "engagement.auto_answer_responses", "engagement.group_rules", "engagement.group_links", "engagement.group_nicknames", "engagement.sticker_packs", "engagement.sticker_pack_items", "engagement.group_options",
		"automation.scheduled_jobs", "automation.job_executions", "analytics.group_daily_stats", "analytics.user_daily_stats", "analytics.analytics_event_receipts", "profile.bot_user_profile_attributes", "profile.group_user_profile_attributes", "audit.audit_events",
	}
	var n int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','p') AND n.nspname||'.'||c.relname=ANY($1::text[])", expected).Scan(&n); err != nil {
		return err
	}
	if n != len(expected) {
		return fmt.Errorf("database migrations incomplete: %s visible business tables", strconv.Itoa(n))
	}
	return nil
}
