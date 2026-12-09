package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/telegram"
	"strconv"
	"strings"
)

func (e *Engine) menu(ctx context.Context, k commandContext) (Result, error) {
	s, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: model.Scope{BotID: e.BotID, ChatID: k.actor}, UserID: k.actor, ContextChatID: k.actor, Kind: "MENU", Step: "ROOT"})
	if err != nil {
		return Result{}, err
	}
	return e.replyMarkup(k, "Telegram Group Manager\nRegister a group: add this bot as administrator, send gpid inside the group, then send its numeric ID here. Only the original Telegram creator may register it.", keyboard([]button{{"Group Settings", "s:" + s.ID + ":groups"}, {"Bot Guide", "s:" + s.ID + ":guide"}, {"Language Selection", "s:" + s.ID + ":language"}, {"Support Group", "s:" + s.ID + ":support"}, {"Add Bot to Group", "s:" + s.ID + ":setup"}})), nil
}
func (e *Engine) register(ctx context.Context, k commandContext, group int64) (Result, error) {
	scope := model.Scope{BotID: e.BotID, ChatID: group}
	var creator telegram.MemberStatus
	if err := e.Telegram.Get(ctx, "getChatMember", map[string]any{"chat_id": group, "user_id": k.actor}, &creator); err != nil {
		return e.reply(k, "Telegram creator verification failed. Confirm the bot belongs to this supergroup."), nil
	}
	if creator.Status != "creator" || creator.User.ID != k.actor {
		return e.reply(k, "Only the verified original Telegram group creator may register this group."), nil
	}
	var bot telegram.MemberStatus
	if err := e.Telegram.Get(ctx, "getChatMember", map[string]any{"chat_id": group, "user_id": e.BotID}, &bot); err != nil {
		return Result{}, err
	}
	if bot.Status != "administrator" || bot.User.ID != e.BotID {
		return e.reply(k, "Promote this bot to Telegram administrator before registration."), nil
	}
	var chat telegram.Chat
	if err := e.Telegram.Get(ctx, "getChat", map[string]any{"chat_id": group}, &chat); err != nil {
		return Result{}, err
	}
	if chat.Type != "supergroup" || chat.ID != group {
		return e.reply(k, "Registration requires a verified Telegram supergroup."), nil
	}
	if err := e.Store.Register(ctx, scope, creator.User, chat.Title, telegram.Capabilities(bot)); err != nil {
		return Result{}, err
	}
	if e.Activate != nil {
		if err := e.Activate(ctx, scope); err != nil {
			return e.reply(k, "Group registered durably; runtime policy activation is pending."), nil
		}
	}
	_, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: scope, UserID: k.actor, ContextChatID: k.actor, Kind: "GROUP", Step: "SELECTED"})
	if err != nil {
		return Result{}, err
	}
	return e.reply(k, fmt.Sprintf("Group %d registered and active. This private chat now manages that group. Send Settings or Panel PV.", group)), nil
}
func (e *Engine) callback(ctx context.Context, k commandContext) (Result, error) {
	parts := strings.Split(k.u.Callback.Data, ":")
	if len(parts) < 3 || parts[0] != "s" {
		return e.reply(k, "Invalid interaction."), nil
	}
	s, err := e.Redis.GetSession(ctx, e.BotID, k.actor, k.m.Chat.ID)
	if err != nil || s.ID != parts[1] {
		return e.reply(k, "This interaction expired or belongs to another user/context."), nil
	}
	k.scope = s.Scope
	op := parts[2]
	if op == "finish" {
		if err = e.Redis.EndSession(ctx, s); err != nil {
			return Result{}, err
		}
		return e.reply(k, "Session finished."), nil
	}
	if s.Kind == "MENU" {
		switch op {
		case "groups":
			scopes, err := e.Store.ListScopes(ctx, e.BotID)
			if err != nil {
				return Result{}, err
			}
			buttons := []button{}
			for _, sc := range scopes {
				p, err := e.Store.LoadPolicy(ctx, sc)
				if err == nil && authorized(p, k.actor, "MANAGE_GROUP") {
					buttons = append(buttons, button{fmt.Sprint(sc.ChatID), "s:" + s.ID + ":group:" + strconv.FormatInt(sc.ChatID, 10)})
				}
			}
			if len(buttons) == 0 {
				return e.reply(k, "No authorized registered groups. Send the numeric supergroup ID to register it."), nil
			}
			return e.replyMarkup(k, "Choose a registered group.", keyboard(buttons)), nil
		case "group":
			if len(parts) != 4 {
				return e.reply(k, "Invalid group selection."), nil
			}
			chat, err := strconv.ParseInt(parts[3], 10, 64)
			if err != nil || chat >= 0 {
				return e.reply(k, "Invalid group."), nil
			}
			sc := model.Scope{BotID: e.BotID, ChatID: chat}
			p, err := e.Store.LoadPolicy(ctx, sc)
			if err != nil {
				return Result{}, err
			}
			if !authorized(p, k.actor, "MANAGE_GROUP") {
				return e.reply(k, "Permission denied."), nil
			}
			_, err = e.Redis.StartSession(ctx, redisstate.Session{Scope: sc, UserID: k.actor, ContextChatID: k.m.Chat.ID, Kind: "GROUP", Step: "SELECTED"})
			if err != nil {
				return Result{}, err
			}
			return e.reply(k, fmt.Sprintf("Selected group %d. Send Settings or a documented command.", chat)), nil
		case "language":
			return e.reply(k, "English is currently available. The other 11 documented languages require translated content (SRS OQ-17)."), nil
		case "support":
			return e.reply(k, "No operator support-group URL has been configured."), nil
		case "setup":
			return e.reply(k, "Add this bot to a supergroup as administrator, send gpid inside it, and send that numeric ID here."), nil
		case "guide":
			return e.reply(k, "Help categories: Locks, Tabchis, Settings, Punishing, User Panel, Promote & Demoting, Clearing, Filter Words, Greeting, ForceAdd, Statistics, ForceJoin, Auto-Answer, Fun & Utilize. Send a documented command; unavailable source behavior returns an explicit explanation."), nil
		}
	}
	if s.Kind == "UPANEL" && (op == "p" || op == "r") && len(parts) == 4 {
		var d struct {
			Target int64 `json:"target"`
		}
		if json.Unmarshal(s.Data, &d) != nil || d.Target <= 0 {
			return e.reply(k, "Invalid panel state."), nil
		}
		permission := parts[3]
		result, err := e.change(ctx, k, "MANAGE_PERMISSIONS", func(p *model.Policy) error {
			if d.Target == p.OwnerID {
				return input("Owner permissions cannot be changed.")
			}
			m := p.Members[d.Target]
			if op == "p" {
				known := false
				for _, v := range managementPermissions {
					if v == permission {
						known = true
					}
				}
				if !known || m.Role != "MODERATOR" {
					return input("Unknown permission or target is not a Moderator.")
				}
				if m.Permissions == nil {
					m.Permissions = map[string]bool{}
				}
				m.Permissions[permission] = !m.Permissions[permission]
			} else {
				known := false
				for _, v := range checkerCodes() {
					if v == permission {
						known = true
					}
				}
				if !known {
					return input("Unknown content restriction.")
				}
				if m.Restrictions == nil {
					m.Restrictions = map[string]bool{}
				}
				m.Restrictions[permission] = !m.Restrictions[permission]
			}
			p.Members[d.Target] = m
			return nil
		})
		if err != nil {
			return result, err
		}
		if _, err = e.Redis.Advance(ctx, s, s.Step, s.Data); err != nil {
			return Result{}, err
		}
		return result, nil
	}
	if s.Kind == "ANSWER" && op == "audience" && len(parts) == 4 {
		audience := parts[3]
		if audience != "ALL" && audience != "PROMOTED" && audience != "OWNERS" {
			return e.reply(k, "Invalid audience."), nil
		}
		data, _ := json.Marshal(map[string]string{"audience": audience})
		if _, err = e.Redis.Advance(ctx, s, "TRIGGER", data); err != nil {
			return Result{}, err
		}
		return e.reply(k, "Send the trigger word or phrase."), nil
	}
	return e.reply(k, "Unsupported or expired interaction."), nil
}
func checkerCodes() []string {
	out := []string{}
	for _, d := range checker.Definitions() {
		if d.Supported && !d.Workflow {
			out = append(out, d.Code)
		}
	}
	return out
}
func (e *Engine) sessionInput(ctx context.Context, k commandContext, s redisstate.Session) (Result, error) {
	k.scope = s.Scope
	switch s.Kind {
	case "FILTER":
		k.c = Command{Name: "addfilter", RawArgs: k.m.Text}
		return e.filterCommand(ctx, k)
	case "WELCOME_TEXT", "FORCE_ADD_TEXT", "FORCE_JOIN_TEXT", "RULES", "LINK":
		name := map[string]string{"WELCOME_TEXT": "setwelcome", "FORCE_ADD_TEXT": "setforceaddtext", "FORCE_JOIN_TEXT": "setforcejointext", "RULES": "setrules", "LINK": "setlink"}[s.Kind]
		k.c = Command{Name: name, RawArgs: k.m.Text, Args: strings.Fields(k.m.Text)}
		res, err := e.engagementCommand(ctx, k)
		if err == nil {
			_ = e.Redis.EndSession(ctx, s)
		}
		return res, err
	case "WELCOME_MEDIA":
		if method, field, file := k.m.Media(); file != "" {
			res, err := e.change(ctx, k, "MANAGE_ENGAGEMENT", func(p *model.Policy) error {
				v := option(p, "WELCOME")
				v["media_method"] = method
				v["media_field"] = field
				v["media_file_id"] = file
				putOption(p, "WELCOME", v)
				return nil
			})
			if err == nil {
				_ = e.Redis.EndSession(ctx, s)
			}
			return res, err
		}
		return e.reply(k, "Send supported Telegram media."), nil
	case "ANSWER":
		return e.answerInput(ctx, k, s)
	}
	return Result{}, nil
}
