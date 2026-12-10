package store

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"groupmanager/internal/model"
	"strconv"
	"strings"
)

type WelcomeConfig struct {
	Enabled            bool   `json:"enabled"`
	Text               string `json:"text"`
	DeleteAfterSeconds int    `json:"delete_after_seconds"`
	MediaMethod        string `json:"media_method"`
	MediaField         string `json:"media_field"`
	MediaFileID        string `json:"media_file_id"`
}
type ForceAddConfig struct {
	Enabled            bool   `json:"enabled"`
	RequiredCount      int    `json:"required_count"`
	Scope              string `json:"scope"`
	NotificationText   string `json:"notification_text"`
	DeleteAfterSeconds int    `json:"delete_after_seconds"`
}
type ForceJoinConfig struct {
	Enabled          bool    `json:"enabled"`
	NotificationText string  `json:"notification_text"`
	Destinations     []int64 `json:"destinations"`
}
type WarningConfig struct {
	Threshold int    `json:"threshold"`
	Action    string `json:"action"`
}
type AutoResponse struct {
	Text   string `json:"text"`
	Method string `json:"method"`
	Field  string `json:"field"`
	FileID string `json:"file_id"`
}
type AutoAnswer struct {
	ID              string         `json:"id"`
	Trigger         string         `json:"trigger"`
	Audience        string         `json:"audience"`
	Responses       []AutoResponse `json:"responses"`
	CooldownSeconds int            `json:"cooldown_seconds"`
}

func putSetting(p *model.Policy, k string, v any) error {
	b, err := json.Marshal(v)
	if err == nil {
		p.Settings[k] = b
	}
	return err
}
func loadEngagement(ctx context.Context, q queryer, p *model.Policy) error {
	sc := p.Scope
	var w WelcomeConfig
	var media, file *string
	var del *int
	err := q.QueryRow(ctx, "SELECT enabled,template,media_type,telegram_file_id,delete_after_seconds FROM engagement.welcome_configs WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID).Scan(&w.Enabled, &w.Text, &media, &file, &del)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if media != nil {
			w.MediaMethod, w.MediaField = mediaAPI(*media)
		}
		if file != nil {
			w.MediaFileID = *file
		}
		if del != nil {
			w.DeleteAfterSeconds = *del
		}
		if err = putSetting(p, "WELCOME", w); err != nil {
			return err
		}
	}
	var fa ForceAddConfig
	var faDel *int
	err = q.QueryRow(ctx, "SELECT enabled,required_count,audience_mode,custom_text,delete_after_seconds FROM engagement.force_add_configs WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID).Scan(&fa.Enabled, &fa.RequiredCount, &fa.Scope, &fa.NotificationText, &faDel)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if faDel != nil {
			fa.DeleteAfterSeconds = *faDel
		}
		if err = putSetting(p, "FORCE_ADD", fa); err != nil {
			return err
		}
	}
	var fj ForceJoinConfig
	err = q.QueryRow(ctx, "SELECT enabled,custom_text FROM engagement.force_join_configs WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID).Scan(&fj.Enabled, &fj.NotificationText)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		rows, e := q.Query(ctx, "SELECT target_chat_id FROM engagement.force_join_targets WHERE bot_id=$1 AND chat_id=$2 AND enabled ORDER BY target_chat_id", sc.BotID, sc.ChatID)
		if e != nil {
			return e
		}
		fj.Destinations = []int64{}
		for rows.Next() {
			var id int64
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return e
			}
			fj.Destinations = append(fj.Destinations, id)
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		if err = putSetting(p, "FORCE_JOIN", fj); err != nil {
			return err
		}
	}
	var warning WarningConfig
	err = q.QueryRow(ctx, "SELECT warning_threshold,punishment_action FROM moderation.warning_policies WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID).Scan(&warning.Threshold, &warning.Action)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if err = putSetting(p, "WARNING", warning); err != nil {
			return err
		}
	}
	var text string
	err = q.QueryRow(ctx, "SELECT rules_text FROM engagement.group_rules WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID).Scan(&text)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if err = putSetting(p, "RULES", map[string]string{"text": text}); err != nil {
			return err
		}
	}
	rows, err := q.Query(ctx, "SELECT trigger_id::text,normalized_trigger,audience,cooldown_seconds FROM engagement.auto_answer_triggers WHERE bot_id=$1 AND chat_id=$2 AND enabled ORDER BY normalized_trigger,trigger_id", sc.BotID, sc.ChatID)
	if err != nil {
		return err
	}
	answers := []AutoAnswer{}
	for rows.Next() {
		var a AutoAnswer
		if err = rows.Scan(&a.ID, &a.Trigger, &a.Audience, &a.CooldownSeconds); err != nil {
			rows.Close()
			return err
		}
		answers = append(answers, a)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range answers {
		rows, err = q.Query(ctx, "SELECT response_type,text_content,telegram_file_id FROM engagement.auto_answer_responses WHERE trigger_id=$1::uuid AND bot_id=$2 AND chat_id=$3 AND enabled ORDER BY created_at,response_id", answers[i].ID, sc.BotID, sc.ChatID)
		if err != nil {
			return err
		}
		answers[i].Responses = []AutoResponse{}
		for rows.Next() {
			var typ string
			var text, file *string
			if err = rows.Scan(&typ, &text, &file); err != nil {
				rows.Close()
				return err
			}
			r := AutoResponse{}
			if text != nil {
				r.Text = *text
			}
			if file != nil {
				r.FileID = *file
			}
			r.Method, r.Field = mediaAPI(typ)
			if typ == "TEXT" {
				r.Method = "sendMessage"
				r.Field = "text"
			}
			answers[i].Responses = append(answers[i].Responses, r)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	if len(answers) > 0 {
		if err = putSetting(p, "AUTO_ANSWERS", answers); err != nil {
			return err
		}
	}
	rows, err = q.Query(ctx, "SELECT user_id,nickname FROM engagement.group_nicknames WHERE bot_id=$1 AND chat_id=$2 ORDER BY user_id", sc.BotID, sc.ChatID)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for rows.Next() {
		var id int64
		var name string
		if err = rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		names[strconv.FormatInt(id, 10)] = name
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if len(names) > 0 {
		if err = putSetting(p, "NICKNAMES", names); err != nil {
			return err
		}
	}
	return nil
}
func validateWelcomeConfig(v WelcomeConfig) (string, error) {
	if v.DeleteAfterSeconds < 0 {
		return "", errors.New("invalid welcome deletion interval")
	}
	typ := mediaType(v.MediaMethod)
	if v.MediaMethod != "" && typ == "" {
		return "", errors.New("unsupported welcome media")
	}
	return typ, nil
}

func normalizeForceAddConfig(v ForceAddConfig) (ForceAddConfig, error) {
	if v.Scope == "" {
		v.Scope = "ALL"
	}
	v.Scope = strings.ToUpper(strings.TrimSpace(v.Scope))
	if v.Scope != "ALL" && v.Scope != "NEW" {
		return v, errors.New("invalid ForceAdd audience mode")
	}
	if v.RequiredCount <= 0 {
		return v, errors.New("ForceAdd count must be positive")
	}
	if v.DeleteAfterSeconds < 0 {
		return v, errors.New("invalid ForceAdd deletion interval")
	}
	return v, nil
}

func validateWarningConfig(v WarningConfig) (WarningConfig, error) {
	if v.Threshold <= 0 {
		return v, errors.New("warning threshold must be positive")
	}
	v.Action = strings.ToUpper(strings.TrimSpace(v.Action))
	if v.Action != "BAN" && v.Action != "MUTE" {
		return v, errors.New("invalid warning punishment action")
	}
	return v, nil
}

func normalizeAutoAnswerAudience(audience string) (string, error) {
	audience = strings.ToUpper(strings.TrimSpace(audience))
	if audience == "" {
		return "ALL_USERS", nil
	}
	switch audience {
	case "ALL_USERS", "PROMOTED_ONLY", "OWNERS_ONLY":
		return audience, nil
	default:
		return "", errors.New("invalid AutoAnswer audience")
	}
}

func (t *Tx) persistEngagement(ctx context.Context, p model.Policy, actor int64) error {
	for key, table := range map[string]string{"WELCOME": "welcome_configs", "FORCE_ADD": "force_add_configs", "FORCE_JOIN": "force_join_configs", "RULES": "group_rules", "NICKNAMES": "group_nicknames"} {
		if _, ok := p.Settings[key]; !ok {
			if _, err := t.conn.Exec(ctx, "DELETE FROM engagement."+table+" WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
				return err
			}
		}
	}
	if _, ok := p.Settings["FORCE_JOIN"]; !ok {
		if _, err := t.conn.Exec(ctx, "UPDATE engagement.force_join_targets SET enabled=false WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
			return err
		}
	}
	if _, ok := p.Settings["AUTO_ANSWERS"]; !ok {
		if _, err := t.conn.Exec(ctx, "UPDATE engagement.auto_answer_triggers SET enabled=false WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
			return err
		}
	}

	for k, b := range p.Settings {
		switch k {
		case "WELCOME":
			var v WelcomeConfig
			if err := json.Unmarshal(b, &v); err != nil {
				return err
			}
			typ, err := validateWelcomeConfig(v)
			if err != nil {
				return err
			}
			if _, err := t.conn.Exec(ctx, `INSERT INTO engagement.welcome_configs(bot_id,chat_id,enabled,template,telegram_file_id,media_type,delete_after_seconds,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(bot_id,chat_id) DO UPDATE SET enabled=EXCLUDED.enabled,template=EXCLUDED.template,telegram_file_id=EXCLUDED.telegram_file_id,media_type=EXCLUDED.media_type,delete_after_seconds=EXCLUDED.delete_after_seconds,updated_by=EXCLUDED.updated_by,updated_at=now()`, p.BotID, p.ChatID, v.Enabled, v.Text, nullableText(v.MediaFileID), nullableText(typ), v.DeleteAfterSeconds, actor); err != nil {
				return err
			}
		case "FORCE_ADD":
			var raw ForceAddConfig
			if err := json.Unmarshal(b, &raw); err != nil {
				return err
			}
			v, err := normalizeForceAddConfig(raw)
			if err != nil {
				return err
			}
			if _, err := t.conn.Exec(ctx, `INSERT INTO engagement.force_add_configs(bot_id,chat_id,enabled,required_count,audience_mode,custom_text,delete_after_seconds) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(bot_id,chat_id) DO UPDATE SET enabled=EXCLUDED.enabled,required_count=EXCLUDED.required_count,audience_mode=EXCLUDED.audience_mode,custom_text=EXCLUDED.custom_text,delete_after_seconds=EXCLUDED.delete_after_seconds,updated_at=now()`, p.BotID, p.ChatID, v.Enabled, v.RequiredCount, v.Scope, v.NotificationText, v.DeleteAfterSeconds); err != nil {
				return err
			}
		case "FORCE_JOIN":
			var v ForceJoinConfig
			if err := json.Unmarshal(b, &v); err != nil {
				return err
			}
			if _, err := t.conn.Exec(ctx, `INSERT INTO engagement.force_join_configs(bot_id,chat_id,enabled,custom_text) VALUES($1,$2,$3,$4) ON CONFLICT(bot_id,chat_id) DO UPDATE SET enabled=EXCLUDED.enabled,custom_text=EXCLUDED.custom_text,updated_at=now()`, p.BotID, p.ChatID, v.Enabled, v.NotificationText); err != nil {
				return err
			}
			if _, err := t.conn.Exec(ctx, "UPDATE engagement.force_join_targets SET enabled=false WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
				return err
			}
			for _, id := range v.Destinations {
				if id >= 0 {
					return errors.New("ForceJoin target must be group or channel")
				}
				if _, err := t.conn.Exec(ctx, "INSERT INTO engagement.force_join_targets(bot_id,chat_id,target_chat_id,target_type) VALUES($1,$2,$3,'channel') ON CONFLICT(bot_id,chat_id,target_chat_id) DO UPDATE SET enabled=true", p.BotID, p.ChatID, id); err != nil {
					return err
				}
			}
		case "WARNING":
			var raw WarningConfig
			if err := json.Unmarshal(b, &raw); err != nil {
				return err
			}
			v, err := validateWarningConfig(raw)
			if err != nil {
				return err
			}
			if _, err := t.conn.Exec(ctx, "UPDATE moderation.warning_policies SET warning_threshold=$3,punishment_action=$4,updated_by=$5,updated_at=now() WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID, v.Threshold, v.Action, actor); err != nil {
				return err
			}
		case "RULES":
			var v struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(b, &v); err != nil {
				return err
			}
			if _, err := t.conn.Exec(ctx, `INSERT INTO engagement.group_rules(bot_id,chat_id,rules_text,updated_by) VALUES($1,$2,$3,$4) ON CONFLICT(bot_id,chat_id) DO UPDATE SET rules_text=EXCLUDED.rules_text,version=engagement.group_rules.version+1,updated_by=EXCLUDED.updated_by,updated_at=now()`, p.BotID, p.ChatID, v.Text, actor); err != nil {
				return err
			}
		case "AUTO_ANSWERS":
			var answers []AutoAnswer
			if err := json.Unmarshal(b, &answers); err != nil {
				return err
			}
			if err := t.persistAnswers(ctx, p.Scope, answers); err != nil {
				return err
			}
		case "NICKNAMES":
			var names map[string]string
			if err := json.Unmarshal(b, &names); err != nil {
				return err
			}
			if _, err := t.conn.Exec(ctx, "DELETE FROM engagement.group_nicknames WHERE bot_id=$1 AND chat_id=$2", p.BotID, p.ChatID); err != nil {
				return err
			}
			for key, name := range names {
				id, err := strconv.ParseInt(key, 10, 64)
				if err != nil || id <= 0 {
					return errors.New("invalid nickname user")
				}
				if err = t.UpsertUser(ctx, model.User{ID: id}); err != nil {
					return err
				}
				if _, err = t.conn.Exec(ctx, "INSERT INTO engagement.group_nicknames(bot_id,chat_id,user_id,nickname,created_by) VALUES($1,$2,$3,$4,$5)", p.BotID, p.ChatID, id, name, actor); err != nil {
					return err
				}
			}
		case "GROUP_LINK":
			return errors.New("stored invite links require configured encryption key")
		case "ASL":
			return errors.New("ASL disabled pending subject consent and privacy contract")
		default:
			if k == "" || len(k) > 100 || !json.Valid(b) {
				return errors.New("invalid group option")
			}
			if _, err := t.conn.Exec(ctx, "INSERT INTO engagement.group_options(bot_id,chat_id,option_code,value) VALUES($1,$2,$3,$4)", p.BotID, p.ChatID, k, b); err != nil {
				return err
			}
		}
	}
	return nil
}
func (t *Tx) persistAnswers(ctx context.Context, sc model.Scope, answers []AutoAnswer) error {
	if _, err := t.conn.Exec(ctx, "UPDATE engagement.auto_answer_triggers SET enabled=false WHERE bot_id=$1 AND chat_id=$2", sc.BotID, sc.ChatID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, a := range answers {
		term := model.NormalizeText(strings.TrimSpace(a.Trigger))
		if term == "" || len(a.Responses) == 0 || len(a.Responses) > 20 || seen[term] {
			return errors.New("invalid or duplicate AutoAnswer trigger/responses")
		}
		seen[term] = true
		audience, err := normalizeAutoAnswerAudience(a.Audience)
		if err != nil {
			return err
		}
		if a.CooldownSeconds < 0 {
			return errors.New("invalid AutoAnswer cooldown")
		}
		var id string
		if err := t.conn.QueryRow(ctx, `INSERT INTO engagement.auto_answer_triggers(bot_id,chat_id,normalized_trigger,audience,match_mode,cooldown_seconds) VALUES($1,$2,$3,$4,'EXACT',$5) ON CONFLICT(bot_id,chat_id,normalized_trigger,match_mode) DO UPDATE SET audience=EXCLUDED.audience,cooldown_seconds=EXCLUDED.cooldown_seconds,enabled=true,updated_at=now() RETURNING trigger_id::text`, sc.BotID, sc.ChatID, term, audience, a.CooldownSeconds).Scan(&id); err != nil {
			return err
		}
		// The upsert holds a row lock through commit, serializing the bounded list.
		if _, err := t.conn.Exec(ctx, "DELETE FROM engagement.auto_answer_responses WHERE trigger_id=$1::uuid AND bot_id=$2 AND chat_id=$3", id, sc.BotID, sc.ChatID); err != nil {
			return err
		}
		for _, r := range a.Responses {
			typ := mediaType(r.Method)
			if r.Method == "sendMessage" || r.Method == "" && r.Text != "" {
				typ = "TEXT"
			}
			if typ == "" {
				return errors.New("unsupported AutoAnswer response")
			}
			if typ == "TEXT" && r.Text == "" || typ != "TEXT" && r.FileID == "" {
				return errors.New("empty AutoAnswer response")
			}
			if _, err := t.conn.Exec(ctx, "INSERT INTO engagement.auto_answer_responses(trigger_id,bot_id,chat_id,response_type,text_content,telegram_file_id) VALUES($1::uuid,$2,$3,$4,$5,$6)", id, sc.BotID, sc.ChatID, typ, nullableText(r.Text), nullableText(r.FileID)); err != nil {
				return err
			}
		}
	}
	return nil
}
func mediaType(method string) string {
	switch method {
	case "sendPhoto":
		return "PHOTO"
	case "sendVideo":
		return "VIDEO"
	case "sendAudio":
		return "AUDIO"
	case "sendVoice":
		return "VOICE"
	case "sendAnimation":
		return "GIF"
	case "sendSticker":
		return "STICKER"
	case "sendDocument":
		return "FILE"
	case "sendVideoNote":
		return "VIDEO_NOTE"
	}
	return ""
}
func mediaAPI(typ string) (string, string) {
	switch typ {
	case "PHOTO":
		return "sendPhoto", "photo"
	case "VIDEO":
		return "sendVideo", "video"
	case "AUDIO":
		return "sendAudio", "audio"
	case "VOICE":
		return "sendVoice", "voice"
	case "GIF":
		return "sendAnimation", "animation"
	case "STICKER":
		return "sendSticker", "sticker"
	case "FILE":
		return "sendDocument", "document"
	case "VIDEO_NOTE":
		return "sendVideoNote", "video_note"
	}
	return "", ""
}
