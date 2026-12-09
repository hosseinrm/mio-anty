// Package engagement builds welcome and auto-answer action intents from the
// same pinned immutable group snapshot used by the checker.
package engagement

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"html"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type Welcome struct {
	Enabled     bool   `json:"enabled"`
	Text        string `json:"text"`
	DeleteAfter int    `json:"delete_after_seconds"`
	Method      string `json:"media_method"`
	Field       string `json:"media_field"`
	FileID      string `json:"media_file_id"`
}
type Response struct {
	Text   string `json:"text"`
	Method string `json:"method"`
	Field  string `json:"field"`
	FileID string `json:"file_id"`
}
type Answer struct {
	ID        string     `json:"id"`
	Trigger   string     `json:"trigger"`
	Audience  string     `json:"audience"`
	Responses []Response `json:"responses"`
	Cooldown  int        `json:"cooldown_seconds"`
}
type LinkResolver interface {
	ActiveGroupLink(ctx context.Context, sc model.Scope) (string, error)
}
type Service struct {
	Redis *redisstate.Client
	Links LinkResolver
	Now   func() time.Time
}

func (s *Service) Build(ctx context.Context, u telegram.Update, m model.Message, snap *checker.Snapshot) ([]store.Action, error) {
	if s == nil || snap == nil {
		return nil, nil
	}
	var out []store.Action
	wire := u.EffectiveMessage()
	if wire == nil {
		return nil, nil
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now()
	}
	var welcome Welcome
	if raw := snap.Option("WELCOME"); len(raw) > 0 {
		if e := json.Unmarshal(raw, &welcome); e != nil {
			return nil, e
		}
	}
	if welcome.Enabled {
		groupLink := ""
		resolvedLink := false
		for _, member := range m.NewMembers {
			if member.IsBot {
				continue
			}
			if !resolvedLink && s.Links != nil && strings.Contains(welcome.Text, "!grouplink") {
				resolvedLink = true
				link, err := s.Links.ActiveGroupLink(ctx, m.Scope)
				if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrEncryptionUnavailable) {
					return nil, err
				}
				if err == nil {
					groupLink = link
				}
			}
			text := RenderWelcomeWithLink(welcome.Text, member, wire.Chat.Title, groupLink, snap, now)
			payload := map[string]any{"chat_id": m.ChatID, "_delete_after_seconds": welcome.DeleteAfter}
			method := "sendMessage"
			if welcome.FileID != "" && validMedia(welcome.Method, welcome.Field, welcome.FileID) {
				method = welcome.Method
				payload[welcome.Field] = welcome.FileID
				if method != "sendSticker" && method != "sendVideoNote" {
					payload["caption"] = text
					payload["parse_mode"] = "HTML"
				}
			} else {
				payload["text"] = text
				payload["parse_mode"] = "HTML"
			}
			out = append(out, action(m, method, payload, fmt.Sprintf("welcome:%d", member.ID)))
		}
	}
	if m.UserID <= 0 || m.Edited || m.Service || m.Text == "" {
		return out, nil
	}
	var answers []Answer
	if raw := snap.Option("AUTO_ANSWERS"); len(raw) > 0 {
		if e := json.Unmarshal(raw, &answers); e != nil {
			return nil, e
		}
	}
	role := snap.Role(m.Scope, m.UserID, now)
	text := checker.NormalizeText(m.Text)
	for _, a := range answers {
		if checker.NormalizeText(a.Trigger) != text || len(a.Responses) == 0 || len(a.Responses) > 20 {
			continue
		}
		switch a.Audience {
		case "OWNERS_ONLY", "OWNERS ONLY":
			if role != "OWNER" {
				continue
			}
		case "PROMOTED_ONLY", "PROMOTED ONLY":
			if role != "OWNER" && role != "MODERATOR" {
				continue
			}
		case "ALL_USERS", "ALL USERS", "ALL":
		default:
			continue
		}
		cooldown := a.Cooldown
		if cooldown < 1 {
			cooldown = 5
		}
		if s.Redis == nil {
			return nil, errors.New("engagement cooldown store unavailable")
		}
		eligible, e := s.Redis.CooldownFor(ctx, m.Scope, a.ID, m.UpdateID, time.Duration(cooldown)*time.Second)
		if e != nil {
			return nil, e
		}
		if !eligible {
			continue
		}
		n, e := rand.Int(rand.Reader, big.NewInt(int64(len(a.Responses))))
		if e != nil {
			return nil, e
		}
		r := a.Responses[n.Int64()]
		payload := map[string]any{"chat_id": m.ChatID}
		method := "sendMessage"
		if r.FileID != "" {
			if !validMedia(r.Method, r.Field, r.FileID) {
				continue
			}
			method = r.Method
			payload[r.Field] = r.FileID
			if r.Text != "" && method != "sendSticker" && method != "sendVideoNote" {
				payload["caption"] = r.Text
			}
		} else {
			payload["text"] = r.Text
		}
		out = append(out, action(m, method, payload, "answer:"+a.ID))
	}
	return out, nil
}
func action(m model.Message, method string, payload map[string]any, suffix string) store.Action {
	b, _ := json.Marshal(payload)
	return store.Action{Scope: m.Scope, IdempotencyKey: fmt.Sprintf("engagement:%d:%d:%s", m.BotID, m.UpdateID, suffix), Method: method, Payload: b}
}
func validMedia(method, field, id string) bool {
	if id == "" || strings.Contains(id, "://") {
		return false
	}
	return map[string]string{"sendPhoto": "photo", "sendVideo": "video", "sendAnimation": "animation", "sendAudio": "audio", "sendVoice": "voice", "sendDocument": "document", "sendSticker": "sticker", "sendVideoNote": "video_note"}[method] == field
}
func RenderWelcome(template string, u model.User, title string, snap *checker.Snapshot, now time.Time) string {
	return RenderWelcomeWithLink(template, u, title, "", snap, now)
}
func RenderWelcomeWithLink(template string, u model.User, title, groupLink string, snap *checker.Snapshot, now time.Time) string {
	if template == "" {
		template = "Welcome !mention"
	}
	var rules struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(snap.Option("RULES"), &rules)
	name := u.FirstName
	if name == "" {
		name = strconv.FormatInt(u.ID, 10)
	}
	mention := fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, u.ID, html.EscapeString(name))
	r := strings.NewReplacer("!mention", mention, "!firstname", html.EscapeString(u.FirstName), "!lastname", html.EscapeString(u.LastName), "!username", html.EscapeString(u.Username), "!userid", strconv.FormatInt(u.ID, 10), "!grouplink", html.EscapeString(groupLink), "!grouprules", html.EscapeString(rules.Text), "!groupname", html.EscapeString(title), "!date", now.Format("2006-01-02"), "!time", now.Format("15:04:05"), "!emoji", "👋")
	result := r.Replace(html.EscapeString(template))
	if strings.Contains(template, "!emoji") {
		emojis := []string{"👋", "🌟", "😊", "🎉"}
		if n, e := rand.Int(rand.Reader, big.NewInt(int64(len(emojis)))); e == nil {
			result = strings.ReplaceAll(result, "👋", emojis[n.Int64()])
		}
	}
	return result
}
