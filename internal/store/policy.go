package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"groupmanager/internal/model"
)

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (s *Store) LoadPolicy(ctx context.Context, sc model.Scope) (model.Policy, error) {
	var p model.Policy
	if s == nil {
		return p, errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return p, err
	}
	if s.Pool == nil {
		return p, errors.New("PostgreSQL pool not initialized")
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return p, err
	}
	defer tx.Rollback(context.Background())
	p, err = loadPolicy(ctx, tx, sc)
	if err != nil {
		return p, err
	}
	if err = tx.Commit(ctx); err != nil {
		return p, err
	}
	return p, nil
}
func loadPolicy(ctx context.Context, q queryer, sc model.Scope) (model.Policy, error) {
	p := model.Policy{Scope: sc, Members: map[int64]model.Member{}, Locks: map[string]model.Lock{}, Strict: map[string]bool{}, Filters: []model.Filter{}, Settings: map[string]json.RawMessage{}, Capabilities: map[string]bool{}}
	var useDefaultFilter bool
	err := q.QueryRow(ctx, `SELECT h.current_revision,h.schema_version,CASE WHEN g.lifecycle_status<>'ACTIVE' THEN g.lifecycle_status ELSE a.status END,o.owner_user_id,p.strict_enabled,p.strict_mode,p.strict_duration_seconds,p.flood_enabled,p.flood_count,p.flood_window_ms,p.flood_action,p.message_limit_enabled,p.message_limit_count,p.message_limit_window_seconds,p.min_chars,p.max_chars,p.use_default_filter FROM runtime.group_policy_heads h JOIN platform.group_bot_assignments a USING(bot_id,chat_id) JOIN platform.groups g USING(chat_id) JOIN platform.group_owner_links o USING(bot_id,chat_id) JOIN moderation.group_policies p USING(bot_id,chat_id) WHERE h.bot_id=$1 AND h.chat_id=$2 AND o.verification_status='VERIFIED'`, sc.BotID, sc.ChatID).Scan(&p.Revision, &p.SchemaVersion, &p.Lifecycle, &p.OwnerID, &p.StrictEnabled, &p.StrictAction, &p.StrictDurationSeconds, &p.Flood.Enabled, &p.Flood.Count, &p.Flood.WindowMS, &p.Flood.Action, &p.Limit.Enabled, &p.Limit.Count, &p.Limit.WindowMS, &p.MinChars, &p.MaxChars, &useDefaultFilter)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.UseDefaultFilter = &useDefaultFilter
	p.Limit.WindowMS *= 1000
	p.Limit.Action = "DELETE"
	rows, err := q.Query(ctx, "SELECT capability_code,enabled FROM platform.group_capabilities WHERE bot_id=$1 AND chat_id=$2 ORDER BY capability_code", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var k string
		var v bool
		if err = rows.Scan(&k, &v); err != nil {
			rows.Close()
			return p, err
		}
		p.Capabilities[k] = v
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, "SELECT user_id,role_code,expires_at FROM identity.group_role_assignments WHERE bot_id=$1 AND chat_id=$2 AND revoked_at IS NULL ORDER BY user_id", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var id int64
		var m model.Member
		if err = rows.Scan(&id, &m.Role, &m.ExpiresAt); err != nil {
			rows.Close()
			return p, err
		}
		p.Members[id] = m
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, "SELECT user_id,permission_code,effect,expires_at FROM identity.user_permission_overrides WHERE bot_id=$1 AND chat_id=$2 ORDER BY user_id,permission_code", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var id int64
		var code, effect string
		var expires *time.Time
		if err = rows.Scan(&id, &code, &effect, &expires); err != nil {
			rows.Close()
			return p, err
		}
		m := p.Members[id]
		if m.Role == "" {
			m.Role = "REGULAR"
		}
		if strings.HasPrefix(code, "CONTENT_") {
			if m.Restrictions == nil {
				m.Restrictions = map[string]bool{}
			}
			m.Restrictions[strings.TrimPrefix(code, "CONTENT_")] = effect == "DENY"
			if expires != nil {
				if m.RestrictionExpires == nil {
					m.RestrictionExpires = map[string]time.Time{}
				}
				m.RestrictionExpires[strings.TrimPrefix(code, "CONTENT_")] = *expires
			}
		} else {
			if m.Permissions == nil {
				m.Permissions = map[string]bool{}
			}
			m.Permissions[code] = effect == "ALLOW"
			if expires != nil {
				if m.PermissionExpires == nil {
					m.PermissionExpires = map[string]time.Time{}
				}
				m.PermissionExpires[code] = *expires
			}
		}
		p.Members[id] = m
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, "SELECT user_id,feature_code,expires_at FROM identity.user_exemptions WHERE bot_id=$1 AND chat_id=$2 AND revoked_at IS NULL ORDER BY user_id,feature_code", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var id int64
		var feature string
		var expires *time.Time
		if err = rows.Scan(&id, &feature, &expires); err != nil {
			rows.Close()
			return p, err
		}
		m := p.Members[id]
		if m.Role == "" {
			m.Role = "EXEMPT"
		}
		if m.Exemptions == nil {
			m.Exemptions = map[string]bool{}
		}
		m.Exemptions[feature] = true
		if expires != nil {
			if m.ExemptionExpires == nil {
				m.ExemptionExpires = map[string]time.Time{}
			}
			m.ExemptionExpires[feature] = *expires
		}
		p.Members[id] = m
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, "SELECT lock_code,enabled,mode,action,parameters,expires_at FROM moderation.lock_policies WHERE bot_id=$1 AND chat_id=$2 ORDER BY lock_code", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var code string
		var rule model.Lock
		if err = rows.Scan(&code, &rule.Enabled, &rule.Mode, &rule.Action, &rule.Parameters, &rule.ExpiresAt); err != nil {
			rows.Close()
			return p, err
		}
		p.Locks[code] = rule
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, "SELECT violation_type,enabled FROM moderation.strict_type_policies WHERE bot_id=$1 AND chat_id=$2 ORDER BY violation_type", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var k string
		var v bool
		if err = rows.Scan(&k, &v); err != nil {
			rows.Close()
			return p, err
		}
		p.Strict[k] = v
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, "SELECT filter_id::text,original_term,normalized_term,match_mode,action,enabled FROM moderation.filter_terms WHERE bot_id=$1 AND chat_id=$2 ORDER BY normalized_term,match_mode", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var f model.Filter
		var dbAction string
		if err = rows.Scan(&f.ID, &f.Term, &f.Normalized, &f.MatchMode, &dbAction, &f.Enabled); err != nil {
			rows.Close()
			return p, err
		}
		if dbAction == "DENY" {
			f.Action = "DELETE"
		} else {
			f.Action = dbAction
		}
		p.Filters = append(p.Filters, f)
		if f.Enabled {
			if dbAction == "ALLOW" {
				p.CustomAllow = append(p.CustomAllow, f.Normalized)
			} else {
				p.CustomDeny = append(p.CustomDeny, f.Normalized)
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, "SELECT option_code,value FROM engagement.group_options WHERE bot_id=$1 AND chat_id=$2 ORDER BY option_code", sc.BotID, sc.ChatID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var k string
		var v json.RawMessage
		if err = rows.Scan(&k, &v); err != nil {
			rows.Close()
			return p, err
		}
		p.Settings[k] = v
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return p, err
	}
	if err = loadEngagement(ctx, q, &p); err != nil {
		return p, err
	}
	return p, p.Seal()
}

// ChangePolicy serializes group mutations and records the command receipt,
// revision, outbox intent, and attributable audit in the same durable commit.
func (s *Store) ChangePolicy(ctx context.Context, sc model.Scope, actor int64, eventKey string, fn func(*model.Policy) error) (model.Policy, error) {
	var result model.Policy
	if err := s.validScope(sc); err != nil || actor <= 0 || eventKey == "" {
		return result, errors.New("invalid policy mutation scope")
	}
	err := s.InTx(ctx, func(t *Tx) error {
		var revision int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&revision); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var receipt int64
		err := t.conn.QueryRow(ctx, "SELECT revision FROM runtime.command_receipts WHERE bot_id=$1 AND chat_id=$2 AND event_key=$3", sc.BotID, sc.ChatID, eventKey).Scan(&receipt)
		if err == nil {
			result, err = loadPolicy(ctx, t.conn, sc)
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		old, err := loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		oldGroup := old.Locks["GROUP"]
		oldGroup.Parameters = append(json.RawMessage(nil), oldGroup.Parameters...)
		if oldGroup.ExpiresAt != nil {
			exp := *oldGroup.ExpiresAt
			oldGroup.ExpiresAt = &exp
		}
		p := old
		if err = fn(&p); err != nil {
			return err
		}
		if p.Scope != sc || p.OwnerID != old.OwnerID || p.Revision != old.Revision || p.SchemaVersion != 1 {
			return errors.New("policy mutation changed immutable identity")
		}
		if err = t.persistPolicy(ctx, p, actor); err != nil {
			return err
		}
		if err = t.enqueueGroupPermissionChange(ctx, sc, oldGroup, p.Locks["GROUP"], eventKey); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "UPDATE runtime.group_policy_heads SET current_revision=current_revision+1,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID); err != nil {
			return err
		}
		result, err = loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		if err = t.writeRevision(ctx, result, actor, "POLICY_CHANGED"); err != nil {
			return err
		}
		if _, err = t.conn.Exec(ctx, "INSERT INTO runtime.command_receipts(bot_id,chat_id,event_key,revision) VALUES($1,$2,$3,$4)", sc.BotID, sc.ChatID, eventKey, result.Revision); err != nil {
			return err
		}
		return t.Audit(ctx, sc, actor, "POLICY_CHANGED", "SUCCESS", map[string]any{"revision": result.Revision})
	})
	return result, err
}
func (t *Tx) writeRevision(ctx context.Context, p model.Policy, actor int64, code string) error {
	if _, err := t.conn.Exec(ctx, "UPDATE runtime.group_policy_heads SET content_hash=$3,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID, p.ContentHash); err != nil {
		return err
	}
	if _, err := t.conn.Exec(ctx, "INSERT INTO runtime.policy_revisions(bot_id,chat_id,revision,schema_version,content_hash,changed_by,change_summary) VALUES($1,$2,$3,$4,$5,$6,jsonb_build_object('code',$7::text))", p.BotID, p.ChatID, p.Revision, p.SchemaVersion, p.ContentHash, nullableID(actor), code); err != nil {
		return err
	}
	_, err := t.conn.Exec(ctx, "INSERT INTO runtime.policy_outbox(bot_id,chat_id,revision) VALUES($1,$2,$3)", p.BotID, p.ChatID, p.Revision)
	return err
}
func (t *Tx) persistPolicy(ctx context.Context, p model.Policy, actor int64) error {
	if _, err := t.conn.Exec(ctx, "UPDATE platform.group_bot_assignments SET status=$3 WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID, p.Lifecycle); err != nil {
		return err
	}
	for code, on := range p.Capabilities {
		if _, err := t.conn.Exec(ctx, "INSERT INTO platform.group_capabilities(bot_id,chat_id,capability_code,enabled) VALUES($1,$2,$3,$4) ON CONFLICT(bot_id,chat_id,capability_code) DO UPDATE SET enabled=EXCLUDED.enabled,observed_at=now()", p.BotID, p.ChatID, code, on); err != nil {
			return err
		}
	}

	if p.MinChars < 0 || p.MaxChars < 0 || p.MaxChars > 0 && p.MinChars > p.MaxChars || p.Flood.Count <= 0 || p.Flood.WindowMS <= 0 || p.Limit.Count <= 0 || p.Limit.WindowMS <= 0 {
		return errors.New("invalid policy boundaries")
	}
	_, err := t.conn.Exec(ctx, `UPDATE moderation.group_policies SET strict_enabled=$3,strict_mode=$4,strict_duration_seconds=$5,flood_enabled=$6,flood_count=$7,flood_window_ms=$8,flood_action=$9,message_limit_enabled=$10,message_limit_count=$11,message_limit_window_seconds=$12,min_chars=$13,max_chars=$14,use_default_filter=$15,updated_by=$16,updated_at=now() WHERE bot_id=$1 AND chat_id=$2`, p.BotID, p.ChatID, p.StrictEnabled, p.StrictAction, p.StrictDurationSeconds, p.Flood.Enabled, p.Flood.Count, p.Flood.WindowMS, p.Flood.Action, p.Limit.Enabled, p.Limit.Count, (p.Limit.WindowMS+999)/1000, p.MinChars, p.MaxChars, p.DefaultFilterEnabled(), actor)
	if err != nil {
		return err
	}
	for code, lock := range p.Locks {
		if lock.ExpiresAt != nil {
			at := lock.ExpiresAt.UTC().Truncate(time.Microsecond)
			lock.ExpiresAt = &at
		}
		if lock.Enabled && lock.ExpiresAt != nil {
			payload, _ := json.Marshal(map[string]any{"lock": code, "expires_at": lock.ExpiresAt})
			if err = t.PutJob(ctx, Job{Scope: p.Scope, Type: "UNLOCK_LOCK", Payload: payload, RunAt: *lock.ExpiresAt, IdempotencyKey: fmt.Sprintf("lock-expiry:%d:%d:%s:%s", p.BotID, p.ChatID, code, lock.ExpiresAt.UTC().Format(time.RFC3339Nano))}); err != nil {
				return err
			}
		}
		mode := lock.Mode
		if mode == "" {
			mode = "NORMAL"
		}
		params := lock.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{}`)
		}
		if _, err = t.conn.Exec(ctx, `INSERT INTO moderation.lock_policies(bot_id,chat_id,lock_code,enabled,mode,action,parameters,expires_at,changed_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(bot_id,chat_id,lock_code) DO UPDATE SET enabled=EXCLUDED.enabled,mode=EXCLUDED.mode,action=EXCLUDED.action,parameters=EXCLUDED.parameters,expires_at=EXCLUDED.expires_at,changed_by=EXCLUDED.changed_by,updated_at=now()`, p.BotID, p.ChatID, code, lock.Enabled, mode, lock.Action, params, lock.ExpiresAt, actor); err != nil {
			return err
		}
	}
	lockCodes := []string{}
	for k := range p.Locks {
		lockCodes = append(lockCodes, k)
	}
	if _, err = t.conn.Exec(ctx, "DELETE FROM moderation.lock_policies WHERE bot_id=$1 AND chat_id=$2 AND NOT(lock_code=ANY($3::text[]))", p.BotID, p.ChatID, lockCodes); err != nil {
		return err
	}
	if _, err = t.conn.Exec(ctx, "DELETE FROM moderation.strict_type_policies WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
		return err
	}
	for k, v := range p.Strict {
		if _, err = t.conn.Exec(ctx, "INSERT INTO moderation.strict_type_policies(bot_id,chat_id,violation_type,enabled) VALUES($1,$2,$3,$4)", p.BotID, p.ChatID, k, v); err != nil {
			return err
		}
	}
	// Disable removed filters while retaining their stable identities and history.
	if _, err = t.conn.Exec(ctx, "UPDATE moderation.filter_terms SET enabled=false,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
		return err
	}
	for _, f := range p.Filters {
		if f.Normalized == "" {
			return errors.New("filter must be normalized before persistence")
		}
		if f.MatchMode == "" {
			f.MatchMode = "SUBSTRING"
		}
		if _, err = t.conn.Exec(ctx, `INSERT INTO moderation.filter_terms(bot_id,chat_id,original_term,normalized_term,match_mode,action,enabled,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(bot_id,chat_id,normalized_term) DO UPDATE SET original_term=EXCLUDED.original_term,match_mode=EXCLUDED.match_mode,action=EXCLUDED.action,enabled=EXCLUDED.enabled,updated_at=now()`, p.BotID, p.ChatID, f.Term, f.Normalized, f.MatchMode, f.Action, f.Enabled, actor); err != nil {
			return err
		}
	}
	// Expiry is carried into snapshots and evaluated there even if scheduler lags.
	roleUsers := []int64{}
	for uid, m := range p.Members {
		if m.ExpiresAt != nil {
			at := m.ExpiresAt.UTC().Truncate(time.Microsecond)
			m.ExpiresAt = &at
		}
		if uid == p.OwnerID && m.Role != "" && m.Role != "REGULAR" {
			return errors.New("owner cannot receive promoted role")
		}
		if err = t.UpsertUser(ctx, model.User{ID: uid}); err != nil {
			return err
		}
		if m.Role == "MODERATOR" || m.Role == "VIP" || m.Role == "EXEMPT" {
			roleUsers = append(roleUsers, uid)
			if (m.Role == "MODERATOR" || m.Role == "VIP") && m.ExpiresAt != nil {
				payload, _ := json.Marshal(map[string]any{"user_id": uid, "role": m.Role, "expires_at": m.ExpiresAt})
				if err = t.PutJob(ctx, Job{Scope: p.Scope, Type: "EXPIRE_ROLE", Payload: payload, RunAt: *m.ExpiresAt, IdempotencyKey: fmt.Sprintf("role-expiry:%d:%d:%d:%s", p.BotID, p.ChatID, uid, m.ExpiresAt.UTC().Format(time.RFC3339Nano))}); err != nil {
					return err
				}
			}
			var oldRole string
			var oldExpiry *string
			e := t.conn.QueryRow(ctx, "SELECT role_code,expires_at::text FROM identity.group_role_assignments WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND revoked_at IS NULL", p.BotID, p.ChatID, uid).Scan(&oldRole, &oldExpiry)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
			if e == nil {
				if _, err = t.conn.Exec(ctx, "UPDATE identity.group_role_assignments SET role_code=$4,expires_at=$5 WHERE bot_id=$1 AND chat_id=$2 AND user_id=$3 AND revoked_at IS NULL", p.BotID, p.ChatID, uid, m.Role, m.ExpiresAt); err != nil {
					return err
				}
			} else {
				if _, err = t.conn.Exec(ctx, "INSERT INTO identity.group_role_assignments(bot_id,chat_id,user_id,role_code,granted_by,expires_at) VALUES($1,$2,$3,$4,$5,$6)", p.BotID, p.ChatID, uid, m.Role, actor, m.ExpiresAt); err != nil {
					return err
				}
			}
		} else if m.Role != "" && m.Role != "REGULAR" {
			return fmt.Errorf("invalid role %q", m.Role)
		}
	}
	if _, err = t.conn.Exec(ctx, "UPDATE identity.group_role_assignments SET revoked_at=now() WHERE bot_id=$1 AND chat_id=$2 AND revoked_at IS NULL AND NOT(user_id=ANY($3::bigint[]))", p.BotID, p.ChatID, roleUsers); err != nil {
		return err
	}
	if _, err = t.conn.Exec(ctx, "DELETE FROM identity.user_permission_overrides WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
		return err
	}
	if _, err = t.conn.Exec(ctx, "UPDATE identity.user_exemptions SET revoked_at=now() WHERE bot_id=$1 AND chat_id=$2 AND revoked_at IS NULL", p.BotID, p.ChatID); err != nil {
		return err
	}
	for uid, m := range p.Members {
		for code, on := range m.Permissions {
			effect := "DENY"
			if on {
				effect = "ALLOW"
			}
			if _, err = t.conn.Exec(ctx, "INSERT INTO identity.user_permission_overrides(bot_id,chat_id,user_id,permission_code,effect,changed_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)", p.BotID, p.ChatID, uid, code, effect, actor, expiryValue(m.PermissionExpires, code)); err != nil {
				return err
			}
		}
		for code, on := range m.Restrictions {
			effect := "ALLOW"
			if on {
				effect = "DENY"
			}
			if _, err = t.conn.Exec(ctx, "INSERT INTO identity.user_permission_overrides(bot_id,chat_id,user_id,permission_code,effect,changed_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)", p.BotID, p.ChatID, uid, "CONTENT_"+code, effect, actor, expiryValue(m.RestrictionExpires, code)); err != nil {
				return err
			}
		}
		for feature, on := range m.Exemptions {
			if !on {
				continue
			}
			if _, err = t.conn.Exec(ctx, "INSERT INTO identity.user_exemptions(bot_id,chat_id,user_id,feature_code,granted_by,expires_at) VALUES($1,$2,$3,$4,$5,$6)", p.BotID, p.ChatID, uid, feature, actor, expiryValue(m.ExemptionExpires, feature)); err != nil {
				return err
			}
		}
	}
	if _, err = t.conn.Exec(ctx, "DELETE FROM engagement.group_options WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
		return err
	}
	return t.persistEngagement(ctx, p, actor)
}

func expiryValue(values map[string]time.Time, key string) any {
	if at, ok := values[key]; ok && !at.IsZero() {
		return at.UTC().Truncate(time.Microsecond)
	}
	return nil
}
func (s *Store) MarkPolicyPublished(ctx context.Context, sc model.Scope, revision int64) error {
	if s == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil || revision < 1 {
		return errors.New("invalid policy publication scope")
	}
	if s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	_, err := s.Pool.Exec(ctx, "UPDATE runtime.policy_outbox SET status=CASE WHEN revision=$3 THEN 'PUBLISHED' ELSE 'SUPERSEDED' END,published_at=now(),last_error_code=NULL WHERE bot_id=$1 AND chat_id=$2 AND revision<=$3 AND status='PENDING'", sc.BotID, sc.ChatID, revision)
	return err
}
func (t *Tx) Audit(ctx context.Context, sc model.Scope, actor int64, code, outcome string, metadata map[string]any) error {
	b := []byte(`{}`)
	if metadata != nil {
		var err error
		b, err = json.Marshal(metadata)
		if err != nil {
			return err
		}
	}
	_, err := t.conn.Exec(ctx, "INSERT INTO audit.audit_events(bot_id,chat_id,actor_user_id,actor_type,action_code,target_type,outcome,metadata) VALUES($1,$2,$3,'USER',$4,'GROUP',$5,$6)", sc.BotID, sc.ChatID, nullableID(actor), sanitizedCode(code), sanitizedCode(outcome), b)
	return err
}

func validFilterOverrideAction(action string) (string, error) {
	a := strings.ToUpper(strings.TrimSpace(action))
	switch a {
	case "DENY", "ALLOW", "DELETE", "WARN", "BAN", "MUTE":
		return a, nil
	default:
		return "", errors.New("invalid filter override action")
	}
}

// UpsertGroupFilterWord inserts or updates a per-group filter override row in
// moderation.filter_terms (unique per (bot_id, chat_id, normalized_term)) and
// publishes a new policy revision to runtime.policy_outbox.
func (s *Store) UpsertGroupFilterWord(ctx context.Context, sc model.Scope, rawWord, normWord, action string) error {
	if s == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return err
	}
	raw := strings.TrimSpace(rawWord)
	norm := model.NormalizeText(strings.TrimSpace(normWord))
	if raw == "" || norm == "" || !utf8.ValidString(raw) || !utf8.ValidString(norm) || utf8.RuneCountInString(raw) > 256 || utf8.RuneCountInString(norm) > 256 {
		return errors.New("invalid filter word")
	}
	act, err := validFilterOverrideAction(action)
	if err != nil {
		return err
	}
	if s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	return s.InTx(ctx, func(t *Tx) error {
		var revision int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&revision); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if _, err := t.conn.Exec(ctx, `INSERT INTO moderation.filter_terms(bot_id,chat_id,original_term,normalized_term,match_mode,action,enabled) VALUES($1,$2,$3,$4,'SUBSTRING',$5,true) ON CONFLICT(bot_id,chat_id,normalized_term) DO UPDATE SET original_term=EXCLUDED.original_term,action=EXCLUDED.action,enabled=true,updated_at=now()`, sc.BotID, sc.ChatID, raw, norm, act); err != nil {
			return err
		}
		if _, err := t.conn.Exec(ctx, "UPDATE runtime.group_policy_heads SET current_revision=current_revision+1,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID); err != nil {
			return err
		}
		updated, err := loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		return t.writeRevision(ctx, updated, 0, "FILTER_WORD_UPSERTED")
	})
}

// DeleteGroupFilterWord removes a per-group filter override row from
// moderation.filter_terms and publishes a new policy revision if a row was deleted.
func (s *Store) DeleteGroupFilterWord(ctx context.Context, sc model.Scope, normWord string) error {
	if s == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return err
	}
	norm := model.NormalizeText(strings.TrimSpace(normWord))
	if norm == "" || !utf8.ValidString(norm) || utf8.RuneCountInString(norm) > 256 {
		return errors.New("invalid filter word")
	}
	if s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	return s.InTx(ctx, func(t *Tx) error {
		var revision int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&revision); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		tag, err := t.conn.Exec(ctx, "DELETE FROM moderation.filter_terms WHERE bot_id=$1 AND chat_id=$2 AND normalized_term=$3", sc.BotID, sc.ChatID, norm)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		if _, err := t.conn.Exec(ctx, "UPDATE runtime.group_policy_heads SET current_revision=current_revision+1,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID); err != nil {
			return err
		}
		updated, err := loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		return t.writeRevision(ctx, updated, 0, "FILTER_WORD_DELETED")
	})
}

// SetUseDefaultFilter toggles moderation.group_policies.use_default_filter for
// a group and publishes a new policy revision to runtime.policy_outbox.
func (s *Store) SetUseDefaultFilter(ctx context.Context, sc model.Scope, enabled bool) error {
	if s == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return err
	}
	if s.Pool == nil {
		return errors.New("PostgreSQL pool not initialized")
	}
	return s.InTx(ctx, func(t *Tx) error {
		var revision int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&revision); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if _, err := t.conn.Exec(ctx, "UPDATE moderation.group_policies SET use_default_filter=$3,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID, enabled); err != nil {
			return err
		}
		if _, err := t.conn.Exec(ctx, "UPDATE runtime.group_policy_heads SET current_revision=current_revision+1,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID); err != nil {
			return err
		}
		updated, err := loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		return t.writeRevision(ctx, updated, 0, "DEFAULT_FILTER_TOGGLED")
	})
}
