package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"strings"
	"unicode/utf8"
)

func option(p *model.Policy, key string) map[string]any {
	v := map[string]any{}
	_ = json.Unmarshal(p.Settings[key], &v)
	return v
}
func putOption(p *model.Policy, key string, v any) {
	if p.Settings == nil {
		p.Settings = map[string]json.RawMessage{}
	}
	p.Settings[key], _ = json.Marshal(v)
}
func (e *Engine) engagementCommand(ctx context.Context, k commandContext) (Result, error) {
	c := k.c
	if c.Name == "link" || c.Name == "setlink" || c.Name == "dellink" {
		return e.linkCommand(ctx, k)
	}
	if c.Name == "setanswer" {
		if _, err := e.read(ctx, k, "MANAGE_ENGAGEMENT"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		if e.Redis == nil {
			return e.reply(k, "Auto-Answer sessions are temporarily unavailable."), nil
		}
		s, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: k.scope, UserID: k.actor, ContextChatID: k.actor, Kind: "ANSWER", Step: "AUDIENCE"})
		if err != nil {
			return Result{}, err
		}
		k.m = &telegram.Message{Chat: telegram.Chat{ID: k.actor}}
		return e.replyMarkup(k, "Choose the Auto-Answer audience.", keyboard([]button{{"All Users", callbackData(s, "audience", "all")}, {"Promoted Only", callbackData(s, "audience", "promoted")}, {"Owners Only", callbackData(s, "audience", "owners")}})), nil
	}
	if c.Name == "getwelcome" || c.Name == "rules" || c.Name == "answerlist" || c.Name == "forcejoinstatus" {
		permission := "MANAGE_ENGAGEMENT"
		if c.Name == "rules" {
			permission = "USE_ENTERTAINMENT"
		}
		p, err := e.read(ctx, k, permission)
		if err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		key := map[string]string{"getwelcome": "WELCOME", "rules": "RULES", "answerlist": "AUTO_ANSWERS", "forcejoinstatus": "FORCE_JOIN"}[c.Name]
		raw := p.Settings[key]
		if len(raw) == 0 {
			return e.reply(k, "No configuration saved."), nil
		}
		if len(raw) > 3500 {
			return e.reply(k, "Configuration exceeds Telegram text size. Use the feature workflow to edit it."), nil
		}
		if c.Name == "rules" {
			var rules struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(raw, &rules); err != nil {
				return Result{}, err
			}
			if rules.Text == "" {
				return e.reply(k, "No group rules saved."), nil
			}
			return e.reply(k, rules.Text), nil
		}
		if c.Name == "getwelcome" {
			var welcome store.WelcomeConfig
			if err := json.Unmarshal(raw, &welcome); err != nil {
				return Result{}, err
			}
			return e.reply(k, welcome.Text), nil
		}
		if c.Name == "answerlist" {
			var answers []autoAnswer
			if err := json.Unmarshal(raw, &answers); err != nil {
				return Result{}, err
			}
			lines := []string{"Auto-Answer triggers:"}
			for _, answer := range answers {
				lines = append(lines, fmt.Sprintf("%s [%s]: %d responses", answer.Trigger, answer.Audience, len(answer.Responses)))
			}
			return e.reply(k, strings.Join(lines, "\n")), nil
		}
		return e.reply(k, string(raw)), nil
	}
	sessionKind := map[string]string{"setwelcome": "WELCOME_TEXT", "setwelcomemedia": "WELCOME_MEDIA", "setforceaddtext": "FORCE_ADD_TEXT", "setforcejointext": "FORCE_JOIN_TEXT", "setrules": "RULES"}[c.Name]
	if sessionKind != "" && c.RawArgs == "" {
		if _, err := e.read(ctx, k, "MANAGE_ENGAGEMENT"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		if e.Redis == nil {
			return e.reply(k, "Interactive configuration sessions are temporarily unavailable."), nil
		}
		_, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: k.scope, UserID: k.actor, ContextChatID: k.m.Chat.ID, Kind: sessionKind, Step: "INPUT"})
		if err != nil {
			return Result{}, err
		}
		return e.reply(k, "Send the content in your next message. Session expires after 15 minutes."), nil
	}
	permission := "MANAGE_ENGAGEMENT"
	if c.Name == "setwarn" || c.Name == "setwarnban" || c.Name == "setwarnmute" {
		permission = "MANAGE_WARNINGS"
	}
	return e.change(ctx, k, permission, func(p *model.Policy) error {
		welcome := option(p, "WELCOME")
		fa := option(p, "FORCE_ADD")
		fj := option(p, "FORCE_JOIN")
		warning := option(p, "WARNING")
		switch c.Name {
		case "welcome":
			on, err := onoff(c.Args)
			if err != nil {
				return err
			}
			welcome["enabled"] = on
		case "setwelcome":
			if utf8.RuneCountInString(c.RawArgs) > 3500 {
				return input("Welcome text exceeds 3500 characters.")
			}
			welcome["text"] = c.RawArgs
		case "resetwelcome":
			welcome = map[string]any{"enabled": false, "text": "Welcome !firstname!"}
		case "setwelcometime":
			n, err := integer(c.Args, 0, 86400)
			if err != nil {
				return err
			}
			welcome["delete_after_seconds"] = n
		case "forceadd":
			on, err := onoff(c.Args)
			if err != nil {
				return err
			}
			if on {
				return input("ForceAdd enforcement is disabled: attribution rules are unresolved (SRS OQ-06).")
			}
			fa["enabled"] = false
		case "setforceadd":
			n, err := integer(c.Args, 1, 10000)
			if err != nil {
				return err
			}
			fa["required_count"] = n
			fa["enabled"] = false
		case "forceaddtime":
			if strings.EqualFold(c.RawArgs, "off") {
				fa["delete_after_seconds"] = 0
			} else {
				n, err := integer(c.Args, 1, 86400)
				if err != nil {
					return err
				}
				fa["delete_after_seconds"] = n
			}
		case "setforceaddtext":
			if utf8.RuneCountInString(c.RawArgs) > 3500 {
				return input("ForceAdd text exceeds 3500 characters.")
			}
			fa["notification_text"] = c.RawArgs
		case "delforceaddtext":
			fa["notification_text"] = ""
		case "forceaddstatus":
			if len(c.Args) != 1 || !strings.EqualFold(c.Args[0], "all") && !strings.EqualFold(c.Args[0], "new") {
				return input("Specify All or New.")
			}
			fa["scope"] = strings.ToUpper(c.Args[0])
		case "forcejoin":
			on, err := onoff(c.Args)
			if err != nil {
				return err
			}
			if on {
				return input("ForceJoin enforcement is disabled: destination-configuration workflow is missing (SRS OQ-05).")
			}
			fj["enabled"] = false
		case "setforcejointext":
			if utf8.RuneCountInString(c.RawArgs) > 3500 {
				return input("ForceJoin text exceeds 3500 characters.")
			}
			fj["notification_text"] = c.RawArgs
		case "delforcejointext":
			fj["notification_text"] = ""
		case "setwarn":
			n, err := integer(c.Args, 1, 1000000)
			if err != nil {
				return err
			}
			warning["threshold"] = n
		case "setwarnban":
			warning["action"] = "BAN"
		case "setwarnmute":
			warning["action"] = "MUTE"
		case "setrules":
			if utf8.RuneCountInString(c.RawArgs) > 3500 {
				return input("Rules exceed 3500 characters.")
			}
			putOption(p, "RULES", map[string]string{"text": c.RawArgs})
		case "delrules":
			putOption(p, "RULES", map[string]string{"text": ""})
		default:
			return input("Unsupported configuration operation.")
		}
		if len(welcome) > 0 {
			putOption(p, "WELCOME", welcome)
		}
		if len(fa) > 0 {
			putOption(p, "FORCE_ADD", fa)
		}
		if len(fj) > 0 {
			putOption(p, "FORCE_JOIN", fj)
		}
		if len(warning) > 0 {
			putOption(p, "WARNING", warning)
		}
		return nil
	})
}

type answerResponse struct {
	Text   string `json:"text,omitempty"`
	Method string `json:"method,omitempty"`
	Field  string `json:"field,omitempty"`
	FileID string `json:"file_id,omitempty"`
}
type autoAnswer struct {
	ID              string           `json:"id"`
	Trigger         string           `json:"trigger"`
	Audience        string           `json:"audience"`
	Responses       []answerResponse `json:"responses"`
	CooldownSeconds int              `json:"cooldown_seconds"`
}

func (e *Engine) answerInput(ctx context.Context, k commandContext, s redisstate.Session) (Result, error) {
	if _, err := e.read(ctx, k, "MANAGE_ENGAGEMENT"); err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	if e.Redis == nil {
		return e.reply(k, "Auto-Answer sessions are temporarily unavailable."), nil
	}
	var data map[string]string
	if json.Unmarshal(s.Data, &data) != nil {
		return e.reply(k, "Invalid answer session."), nil
	}
	if s.Step == "TRIGGER" {
		trigger := strings.TrimSpace(k.m.Text)
		if trigger == "" || utf8.RuneCountInString(trigger) > 256 {
			return e.reply(k, "Trigger must contain 1–256 characters."), nil
		}
		data["trigger"] = trigger
		b, _ := json.Marshal(data)
		if _, err := e.Redis.Advance(ctx, s, "RESPONSE", b); err != nil {
			return Result{}, err
		}
		return e.reply(k, "Send the response text or supported Telegram media. You can add up to 20 responses for this trigger; Finish ends the session."), nil
	}
	if s.Step != "RESPONSE" {
		return e.reply(k, "Choose the audience using the private buttons first."), nil
	}
	response := answerResponse{Text: k.m.Text}
	if utf8.RuneCountInString(response.Text) > 3500 {
		return e.reply(k, "Response text exceeds 3500 characters."), nil
	}
	if method, field, file := k.m.Media(); file != "" {
		response.Method = method
		response.Field = field
		response.FileID = file
		response.Text = k.m.Caption
		if utf8.RuneCountInString(response.Text) > 1000 {
			return e.reply(k, "Media caption exceeds 1000 characters."), nil
		}
	}
	if response.Text == "" && response.FileID == "" {
		return e.reply(k, "Send response text or supported media."), nil
	}
	next, err := e.Redis.Advance(ctx, s, s.Step, s.Data)
	if err != nil {
		return e.reply(k, "This answer session changed. Send the response again."), nil
	}
	s = next
	res, err := e.change(ctx, k, "MANAGE_ENGAGEMENT", func(p *model.Policy) error {
		var answers []autoAnswer
		if len(p.Settings["AUTO_ANSWERS"]) > 0 {
			if err := json.Unmarshal(p.Settings["AUTO_ANSWERS"], &answers); err != nil {
				return input("Existing answer configuration is invalid.")
			}
		}
		for i := range answers {
			if model.NormalizeText(answers[i].Trigger) == model.NormalizeText(data["trigger"]) {
				answers[i].Audience = data["audience"]
				if len(answers[i].Responses) >= 20 {
					return input("A trigger supports at most 20 responses.")
				}
				answers[i].Responses = append(answers[i].Responses, response)
				putOption(p, "AUTO_ANSWERS", answers)
				return nil
			}
		}
		answers = append(answers, autoAnswer{ID: redisstate.Token(), Trigger: data["trigger"], Audience: data["audience"], Responses: []answerResponse{response}, CooldownSeconds: 30})
		putOption(p, "AUTO_ANSWERS", answers)
		return nil
	})
	if err != nil || !res.Saved {
		return res, err
	}
	res = e.replyMarkup(k, "Response saved and active. Send another response or Finish. Cooldown defaults to 30 seconds because the source provides no configuration syntax.", keyboard([]button{{"Finish", callbackData(s, "finish")}}))
	return res, nil
}
