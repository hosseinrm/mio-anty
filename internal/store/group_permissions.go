package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"groupmanager/internal/model"
)

func (t *Tx) enqueueGroupPermissionChange(ctx context.Context, sc model.Scope, before, after model.Lock, eventKey string) error {
	oldJSON, _ := json.Marshal(before)
	newJSON, _ := json.Marshal(after)
	if bytes.Equal(oldJSON, newJSON) || !before.Enabled && !after.Enabled {
		return nil
	}
	var saved struct {
		Permissions map[string]bool `json:"previous_permissions"`
	}
	parameters := after.Parameters
	if !after.Enabled {
		parameters = before.Parameters
	}
	if json.Unmarshal(parameters, &saved) != nil || len(saved.Permissions) == 0 {
		return errors.New("group permission change requires captured previous permissions")
	}
	permissions := saved.Permissions
	if after.Enabled {
		permissions = map[string]bool{"can_send_messages": false, "can_send_audios": false, "can_send_documents": false, "can_send_photos": false, "can_send_videos": false, "can_send_video_notes": false, "can_send_voice_notes": false, "can_send_polls": false, "can_send_other_messages": false, "can_add_web_page_previews": false}
	}
	body, _ := json.Marshal(map[string]any{"chat_id": sc.ChatID, "permissions": permissions, "use_independent_chat_permissions": true})
	return t.EnqueueAction(ctx, Action{Scope: sc, Method: "setChatPermissions", Payload: body, SafeRetry: true, IdempotencyKey: fmt.Sprintf("policy-group-permissions:%d:%d:%s", sc.BotID, sc.ChatID, eventKey)})
}

func (s *Store) ListPolicyHeads(ctx context.Context, botID int64) ([]model.PolicyHead, error) {
	if s == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if botID <= 0 || (s.BotID > 0 && botID != s.BotID) {
		return nil, errors.New("invalid policy head bot scope")
	}
	if s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	rows, err := s.Pool.Query(ctx, `SELECT h.bot_id,h.chat_id,h.current_revision FROM runtime.group_policy_heads h JOIN platform.group_bot_assignments a USING(bot_id,chat_id) JOIN platform.groups g USING(chat_id) WHERE h.bot_id=$1 AND a.status='ACTIVE' AND g.lifecycle_status='ACTIVE' ORDER BY h.chat_id`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.PolicyHead{}
	for rows.Next() {
		var h model.PolicyHead
		if err = rows.Scan(&h.BotID, &h.ChatID, &h.Revision); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
