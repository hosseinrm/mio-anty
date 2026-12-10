package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/telegram"
	"strconv"
	"strings"
	"time"
)

func (e *Engine) menu(ctx context.Context, k commandContext) (Result, error) {
	if e.Redis == nil {
		return e.reply(k, "Interactive menus are temporarily unavailable."), nil
	}
	s, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: model.Scope{BotID: e.BotID, ChatID: k.actor}, UserID: k.actor, ContextChatID: k.actor, Kind: "MENU", Step: "ROOT"})
	if err != nil {
		return Result{}, err
	}
	return e.rootMenu(k, s), nil
}
func (e *Engine) register(ctx context.Context, k commandContext, group int64) (Result, error) {
	if e.Telegram == nil {
		return e.reply(k, "Telegram creator verification failed. Confirm the bot belongs to this supergroup."), nil
	}
	if e.Store == nil {
		return Result{}, errors.New("command store unavailable")
	}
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
	if e.Redis == nil {
		return e.reply(k, fmt.Sprintf("Group %d registered and active; private session storage is temporarily unavailable.", group)), nil
	}
	_, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: scope, UserID: k.actor, ContextChatID: k.actor, Kind: "GROUP", Step: "SELECTED"})
	if err != nil {
		return Result{}, err
	}
	return e.reply(k, fmt.Sprintf("Group %d registered and active. This private chat now manages that group. Send Settings or Panel PV.", group)), nil
}

// callbackData includes the workflow version so a rendered button can be used
// at most once for mutation. Compact permission indexes keep Telegram's 64-byte
// callback limit even with a 128-bit random session identifier.
func callbackData(s redisstate.Session, op string, args ...string) string {
	data := fmt.Sprintf("s:%s:%d:%s", s.ID, s.Version, op)
	if len(args) > 0 {
		data += ":" + strings.Join(args, ":")
	}
	return data
}
func parseCallback(data string, s redisstate.Session) (string, []string, bool) {
	parts := strings.Split(data, ":")
	if len(parts) < 4 || parts[0] != "s" || parts[1] != s.ID {
		return "", nil, false
	}
	version, err := strconv.Atoi(parts[2])
	if err != nil || version != s.Version {
		return "", nil, false
	}
	return parts[3], parts[4:], true
}
func inputSession(kind string) bool {
	switch kind {
	case "FILTER", "WELCOME_TEXT", "FORCE_ADD_TEXT", "FORCE_JOIN_TEXT", "RULES", "LINK", "WELCOME_MEDIA", "ANSWER":
		return true
	}
	return false
}

type panelEvent struct {
	UpdateID int64  `json:"update_id"`
	Callback string `json:"callback"`
}
type panelState struct {
	Target    int64       `json:"target"`
	Pending   *panelEvent `json:"pending,omitempty"`
	Completed *panelEvent `json:"completed,omitempty"`
}

func (e *Engine) callback(ctx context.Context, k commandContext) (Result, error) {
	if e.Redis == nil {
		k.scope.ChatID = 0
		return e.reply(k, "Interactions are temporarily unavailable."), nil
	}
	s, err := e.Redis.GetSession(ctx, e.BotID, k.actor, k.m.Chat.ID)
	if err != nil {
		k.scope.ChatID = 0
		return e.reply(k, "This interaction expired or belongs to another user/context."), nil
	}
	k.scope = s.Scope
	var panel panelState
	resume := false
	if s.Kind == "UPANEL" && json.Unmarshal(s.Data, &panel) == nil {
		if panel.Completed != nil && panel.Completed.UpdateID == k.u.ID && panel.Completed.Callback == k.u.Callback.Data {
			p, err := e.read(ctx, k, "MANAGE_PERMISSIONS")
			if err != nil {
				return e.deniedOrError(ctx, k, err)
			}
			return e.upanel(k, s, p, panel.Target), nil
		}
		resume = panel.Pending != nil && panel.Pending.UpdateID == k.u.ID && panel.Pending.Callback == k.u.Callback.Data
	}
	rendered := s
	if resume {
		rendered.Version--
	}
	op, args, valid := parseCallback(k.u.Callback.Data, rendered)
	if !valid {
		return e.reply(k, "This interaction expired or has already been used. Open a fresh panel."), nil
	}
	k.scope = s.Scope
	if op == "finish" {
		if len(args) != 0 {
			return e.reply(k, "Invalid interaction."), nil
		}
		next, err := e.Redis.Advance(ctx, s, s.Step, s.Data)
		if err != nil {
			return e.reply(k, "This interaction has already been used."), nil
		}
		if err = e.Redis.EndSession(ctx, next); err != nil {
			return Result{}, err
		}
		return e.reply(k, "Session finished."), nil
	}
	if s.Kind == "MENU" {
		return e.menuCallback(ctx, k, s, op, args)
	}
	if s.Kind == "UPANEL" && s.Step == "EDIT" && (op == "p" || op == "r") && len(args) == 1 {
		d := panel
		if d.Target <= 0 {
			return e.reply(k, "Invalid panel state."), nil
		}
		permission := args[0]
		if op == "p" {
			index, err := strconv.Atoi(permission)
			if err != nil || index < 0 || index >= len(managementPermissions) {
				return e.reply(k, "Unknown permission."), nil
			}
			permission = managementPermissions[index]
		} else {
			known := false
			for _, code := range checkerCodes() {
				if code == permission {
					known = true
				}
			}
			if !known {
				return e.reply(k, "Unknown content restriction."), nil
			}
		}
		// Reserve the rendered version before touching the durable policy. A
		// concurrent click cannot invert the same permission a second time.
		next := s
		if !resume {
			d.Pending = &panelEvent{UpdateID: k.u.ID, Callback: k.u.Callback.Data}
			reserved, _ := json.Marshal(d)
			next, err = e.Redis.Advance(ctx, s, s.Step, reserved)
			if err != nil {
				return e.reply(k, "This panel has already changed. Open a fresh UPanel."), nil
			}
		}
		result, err := e.change(ctx, k, "MANAGE_PERMISSIONS", func(p *model.Policy) error {
			if d.Target == p.OwnerID {
				return input("Owner permissions cannot be changed.")
			}
			now := time.Now().UTC()
			m := p.Members[d.Target]
			if op == "p" {
				if effectiveRole(m, now) != "MODERATOR" {
					return input("Target is not a Moderator.")
				}
				if m.Permissions == nil {
					m.Permissions = map[string]bool{}
				}
				m.Permissions[permission] = !activeOverlay(m.Permissions, m.PermissionExpires, permission, now)
				delete(m.PermissionExpires, permission)
			} else {
				if m.Restrictions == nil {
					m.Restrictions = map[string]bool{}
				}
				m.Restrictions[permission] = !activeOverlay(m.Restrictions, m.RestrictionExpires, permission, now)
				delete(m.RestrictionExpires, permission)
			}
			if p.Members == nil {
				p.Members = map[int64]model.Member{}
			}
			if m.Role == "" {
				m.Role = "REGULAR"
			}
			p.Members[d.Target] = m
			return nil
		})
		if err != nil {
			return result, err
		}
		d.Pending = nil
		d.Completed = &panelEvent{UpdateID: k.u.ID, Callback: k.u.Callback.Data}
		cleared, _ := json.Marshal(d)
		next, err = e.Redis.Advance(ctx, next, next.Step, cleared)
		if err != nil {
			return Result{}, err
		}
		if !result.Saved {
			return result, nil
		}
		p, err := e.read(ctx, k, "MANAGE_PERMISSIONS")
		if err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		return e.upanel(k, next, p, d.Target), nil
	}
	if s.Kind == "ANSWER" && s.Step == "AUDIENCE" && op == "audience" && len(args) == 1 {
		if _, err = e.read(ctx, k, "MANAGE_ENGAGEMENT"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		audience := map[string]string{"all": "ALL_USERS", "promoted": "PROMOTED_ONLY", "owners": "OWNERS_ONLY"}[args[0]]
		if audience == "" {
			return e.reply(k, "Invalid audience."), nil
		}
		data, _ := json.Marshal(map[string]string{"audience": audience})
		if _, err = e.Redis.Advance(ctx, s, "TRIGGER", data); err != nil {
			return e.reply(k, "This audience was already selected."), nil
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
		if err == nil && res.Saved && e.Redis != nil {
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
			if err == nil && res.Saved && e.Redis != nil {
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
