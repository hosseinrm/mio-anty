package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"groupmanager/internal/model"
	"time"
)

// RecordDecision stores sanitized evidence and warning state. The application
// owns ordinary decision actions; only warning-threshold extras are queued here.
func (t *Tx) RecordDecision(ctx context.Context, d model.Decision) ([]Action, error) {
	if !d.Scope.Valid() || d.ChatID >= 0 || d.Revision <= 0 {
		return nil, errors.New("invalid decision scope")
	}
	if d.UserID > 0 {
		if err := t.UpsertUser(ctx, model.User{ID: d.UserID}); err != nil {
			return nil, err
		}
	}
	var caseID string
	err := t.conn.QueryRow(ctx, `INSERT INTO moderation.moderation_cases(bot_id,chat_id,user_id,message_id,update_id,policy_revision,decision_code) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(bot_id,update_id,policy_revision) DO NOTHING RETURNING case_id::text`, d.BotID, d.ChatID, nullableID(d.UserID), nullableID(d.MessageID), d.UpdateID, d.Revision, d.Action).Scan(&caseID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, v := range d.Violations {
		if _, err = t.conn.Exec(ctx, "INSERT INTO moderation.case_violations(case_id,bot_id,chat_id,checker_code,violation_type,violation_key) VALUES($1::uuid,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", caseID, d.BotID, d.ChatID, v.Checker, v.Reason, v.Checker+":"+v.Reason+":"+v.FilterID); err != nil {
			return nil, err
		}
	}
	if d.Action == "BAN" || d.Action == "MUTE" || d.Action == "RESTRICT" {
		if err = t.recordRestriction(ctx, d.Scope, d.UserID, d.Action, d.DurationSeconds, caseID, d.UpdateID); err != nil {
			return nil, err
		}
	}
	if d.Action != "WARN" || d.UserID <= 0 {
		return nil, nil
	}
	var threshold, duration int
	var punishment string
	var enabled bool
	err = t.conn.QueryRow(ctx, "SELECT warning_threshold,punishment_action,punishment_duration_seconds,enabled FROM moderation.warning_policies WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", d.BotID, d.ChatID).Scan(&threshold, &punishment, &duration, &enabled)
	if err != nil {
		return nil, err
	}
	if _, err = t.conn.Exec(ctx, "INSERT INTO moderation.warning_records(bot_id,chat_id,user_id,case_id,reason,source) VALUES($1,$2,$3,$4::uuid,$5,'CHECKER')", d.BotID, d.ChatID, d.UserID, caseID, sanitizedCode(d.Reason)); err != nil {
		return nil, err
	}
	var count int
	if err = t.conn.QueryRow(ctx, "SELECT count(*) FROM moderation.warning_records WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND status='ACTIVE'", d.BotID, d.ChatID, d.UserID).Scan(&count); err != nil {
		return nil, err
	}
	if !enabled || count <= threshold {
		return nil, nil
	}
	if err = t.recordRestriction(ctx, d.Scope, d.UserID, punishment, duration, caseID, d.UpdateID); err != nil {
		return nil, err
	}
	method := "banChatMember"
	payload := map[string]any{"chat_id": d.ChatID, "user_id": d.UserID}
	if punishment == "MUTE" {
		method = "restrictChatMember"
		payload["permissions"] = map[string]bool{"can_send_messages": false}
		payload["use_independent_chat_permissions"] = true
	}
	if duration > 0 {
		payload["until_date"] = time.Now().UTC().Add(time.Duration(duration) * time.Second).Unix()
	}
	b, _ := json.Marshal(payload)
	a := Action{Scope: d.Scope, UserID: d.UserID, IdempotencyKey: fmt.Sprintf("warning-threshold:%d:%d:%d:%d", d.BotID, d.ChatID, d.UserID, d.UpdateID), Method: method, Payload: b, SafeRetry: true}
	if err = t.EnqueueAction(ctx, a); err != nil {
		return nil, err
	}
	if _, err = t.conn.Exec(ctx, "UPDATE moderation.warning_records SET status='CLEARED',cleared_at=now() WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND status='ACTIVE'", d.BotID, d.ChatID, d.UserID); err != nil {
		return nil, err
	}
	return []Action{a}, nil
}
func (t *Tx) recordRestriction(ctx context.Context, sc model.Scope, user int64, kind string, duration int, caseID string, update int64) error {
	var expires *time.Time
	if duration > 0 {
		at := time.Now().UTC().Add(time.Duration(duration) * time.Second)
		expires = &at
	}
	var id string
	var version int64
	err := t.conn.QueryRow(ctx, `INSERT INTO moderation.member_restrictions(bot_id,chat_id,user_id,restriction_type,status,source_case_id,expires_at) VALUES($1,$2,$3,$4,'PENDING',$5::uuid,$6) ON CONFLICT(bot_id,chat_id,user_id,restriction_type) WHERE status IN ('PENDING','ACTIVE','REVOKING','UNKNOWN') DO UPDATE SET status='PENDING',expires_at=EXCLUDED.expires_at,source_case_id=EXCLUDED.source_case_id,state_version=moderation.member_restrictions.state_version+1 RETURNING restriction_id::text,state_version`, sc.BotID, sc.ChatID, user, kind, nullableText(caseID), expires).Scan(&id, &version)
	if err != nil {
		return err
	}
	if expires != nil {
		b, _ := json.Marshal(map[string]any{"restriction_id": id, "state_version": version, "user_id": user, "restriction_type": kind})
		if err = t.PutJob(ctx, Job{Scope: sc, Type: "EXPIRE_RESTRICTION", Payload: b, RunAt: *expires, IdempotencyKey: fmt.Sprintf("restriction-expiry:%s:%d", id, version)}); err != nil {
			return err
		}
	}
	return t.Audit(ctx, sc, 0, "RESTRICTION_CREATED", "PENDING", map[string]any{"type": kind, "update_id": update})
}

// Aggregate receipts and all increments commit with inbox completion.
func (t *Tx) Aggregate(ctx context.Context, m model.Message, d model.Decision) error {
	if m.UserID <= 0 || m.Edited {
		return nil
	}
	if err := t.UpsertUser(ctx, model.User{ID: m.UserID}); err != nil {
		return err
	}
	tag, err := t.conn.Exec(ctx, "INSERT INTO analytics.analytics_event_receipts(consumer_name,bot_id,update_id) VALUES('message',$1,$2) ON CONFLICT DO NOTHING", m.BotID, m.UpdateID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	date := m.Date.UTC()
	if date.IsZero() {
		date = time.Now().UTC()
	}
	if d.Revision > 0 {
		if _, err = t.conn.Exec(ctx, "INSERT INTO moderation.moderation_cases(bot_id,chat_id,user_id,message_id,update_id,policy_revision,decision_code,message_date) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(bot_id,update_id,policy_revision) DO UPDATE SET message_date=EXCLUDED.message_date", m.BotID, m.ChatID, m.UserID, m.MessageID, m.UpdateID, d.Revision, d.Action, date); err != nil {
			return err
		}
	}

	violations := 0
	if len(d.Violations) > 0 {
		violations = 1
	}
	warns := 0
	if d.Action == "WARN" {
		warns = 1
	}
	var first bool
	err = t.conn.QueryRow(ctx, "INSERT INTO analytics.user_daily_stats(bot_id,chat_id,user_id,stat_date,messages,violations,warnings) VALUES($1,$2,$3,$4::date,1,$5,$6) ON CONFLICT(bot_id,chat_id,user_id,stat_date) DO UPDATE SET messages=analytics.user_daily_stats.messages+1,violations=analytics.user_daily_stats.violations+$5,warnings=analytics.user_daily_stats.warnings+$6 RETURNING messages=1", m.BotID, m.ChatID, m.UserID, date, violations, warns).Scan(&first)
	if err != nil {
		return err
	}
	active := int64(0)
	if first {
		active = 1
	}
	_, err = t.conn.Exec(ctx, "INSERT INTO analytics.group_daily_stats(bot_id,chat_id,stat_date,messages,active_users,violations,warnings,joins) VALUES($1,$2,$3::date,1,$4,$5,$6,$7) ON CONFLICT(bot_id,chat_id,stat_date) DO UPDATE SET messages=analytics.group_daily_stats.messages+1,active_users=analytics.group_daily_stats.active_users+$4,violations=analytics.group_daily_stats.violations+$5,warnings=analytics.group_daily_stats.warnings+$6,joins=analytics.group_daily_stats.joins+$7", m.BotID, m.ChatID, date, active, violations, warns, 0)
	return err
}
