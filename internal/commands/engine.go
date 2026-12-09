package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"strconv"
	"strings"
	"time"
)

type Engine struct {
	Store     *store.Store
	Redis     *redisstate.Client
	Snapshots *checker.Registry
	Telegram  *telegram.Client
	BotID     int64
	Activate  func(context.Context, model.Scope) error
}
type Result struct {
	Handled bool
	Actions []store.Action
	Jobs    []store.Job
}

var errDenied = errors.New("command authority denied")

type commandContext struct {
	scope model.Scope
	actor int64
	u     telegram.Update
	m     *telegram.Message
	c     Command
}

func (e *Engine) action(k commandContext, method string, payload any, safe bool, tag string) store.Action {
	b, _ := json.Marshal(payload)
	return store.Action{Scope: k.scope, Method: method, Payload: b, SafeRetry: safe, IdempotencyKey: fmt.Sprintf("command:%d:%d:%s", e.BotID, k.u.ID, tag)}
}
func (e *Engine) reply(k commandContext, text string) Result {
	return Result{Handled: true, Actions: []store.Action{e.action(k, "sendMessage", map[string]any{"chat_id": k.m.Chat.ID, "text": text}, false, "reply")}}
}
func (e *Engine) replyMarkup(k commandContext, text string, markup any) Result {
	return Result{Handled: true, Actions: []store.Action{e.action(k, "sendMessage", map[string]any{"chat_id": k.m.Chat.ID, "text": text, "reply_markup": markup}, false, "reply")}}
}
func (e *Engine) Handle(ctx context.Context, u telegram.Update) (Result, error) {
	m := u.EffectiveMessage()
	if m == nil {
		return Result{}, nil
	}
	actor := int64(0)
	if m.From != nil {
		actor = m.From.ID
	}
	if u.Callback != nil {
		actor = u.Callback.From.ID
	}
	if actor <= 0 {
		return Result{}, nil
	}
	k := commandContext{scope: model.Scope{BotID: e.BotID, ChatID: m.Chat.ID}, actor: actor, u: u, m: m}
	if u.Callback != nil {
		return e.callback(ctx, k)
	}
	c, known := Parse(m.Text)
	k.c = c
	if m.Chat.Type == "private" {
		if c.Name == "/start" {
			return e.menu(ctx, k)
		}
		if group, err := strconv.ParseInt(strings.TrimSpace(m.Text), 10, 64); err == nil && group < 0 {
			return e.register(ctx, k, group)
		}
	}
	if !known {
		if e.Redis != nil {
			if s, err := e.Redis.GetSession(ctx, e.BotID, actor, m.Chat.ID); err == nil {
				return e.sessionInput(ctx, k, s)
			}
		}
		return Result{}, nil
	}
	if c.Name == "gpid" {
		if m.Chat.ID >= 0 {
			return e.reply(k, "Send gpid inside the supergroup first."), nil
		}
		k.scope.ChatID = 0
		return e.reply(k, strconv.FormatInt(m.Chat.ID, 10)), nil
	}
	if c.Name == "/start" {
		return e.reply(k, "Open the bot privately to register and manage groups."), nil
	}
	if m.Chat.ID >= 0 {
		if e.Redis != nil {
			if s, err := e.Redis.GetSession(ctx, e.BotID, actor, m.Chat.ID); err == nil {
				k.scope = s.Scope
				return e.dispatch(ctx, k)
			}
		}
		return e.reply(k, "Select a registered group from Group Settings first."), nil
	}
	return e.dispatch(ctx, k)
}
func authorized(p model.Policy, actor int64, permission string) bool {
	if p.Seal() != nil {
		return false
	}
	s, err := checker.Compile(p)
	return err == nil && s.Authorize(p.Scope, actor, permission, time.Now().UTC())
}
func (e *Engine) read(ctx context.Context, k commandContext, permission string) (model.Policy, error) {
	p, err := e.Store.LoadPolicy(ctx, k.scope)
	if err != nil {
		return p, err
	}
	if !authorized(p, k.actor, permission) {
		return p, errDenied
	}
	return p, nil
}
func (e *Engine) change(ctx context.Context, k commandContext, permission string, fn func(*model.Policy) error) (Result, error) {
	actor := model.User{ID: k.actor}
	if k.u.Callback != nil {
		actor = k.u.Callback.From
	} else if k.m.From != nil {
		actor = *k.m.From
	}
	if err := e.Store.UpsertUser(ctx, actor); err != nil {
		return Result{}, err
	}
	_, err := e.Store.ChangePolicy(ctx, k.scope, k.actor, fmt.Sprintf("command:%d:%d", e.BotID, k.u.ID), func(p *model.Policy) error {
		if !authorized(*p, k.actor, permission) {
			return errDenied
		}
		if err := fn(p); err != nil {
			return err
		}
		if err := p.Seal(); err != nil {
			return err
		}
		_, err := checker.Compile(*p)
		return err
	})
	if errors.Is(err, errInput) {
		return e.reply(k, strings.TrimPrefix(err.Error(), "invalid command input: ")), nil
	}
	if errors.Is(err, errDenied) {
		return e.reply(k, "Permission denied."), nil
	}
	if err != nil {
		return Result{}, err
	}
	if e.Activate != nil {
		if err = e.Activate(ctx, k.scope); err != nil {
			return e.reply(k, "Saved durably; runtime activation is pending."), nil
		}
	}
	return e.reply(k, "Configuration saved and active."), nil
}
func (e *Engine) target(ctx context.Context, k commandContext) (model.User, []string, error) {
	args := k.c.Args
	var target model.User
	if k.m.Reply != nil && k.m.Reply.From != nil {
		target = *k.m.Reply.From
	} else {
		for _, ent := range k.m.Entities {
			if ent.Type == "text_mention" && ent.User != nil {
				target = *ent.User
				break
			}
		}
		if target.ID == 0 && len(args) > 0 {
			n, err := strconv.ParseInt(args[0], 10, 64)
			if err == nil && n > 0 {
				target.ID = n
				args = args[1:]
			}
		}
	}
	if target.ID <= 0 {
		return target, args, errors.New("Reply to a user or supply a positive Telegram user ID. Unknown usernames cannot be resolved safely.")
	}
	var member telegram.MemberStatus
	if err := e.Telegram.Get(ctx, "getChatMember", map[string]any{"chat_id": k.scope.ChatID, "user_id": target.ID}, &member); err != nil {
		return target, args, errors.New("Telegram could not verify target identity.")
	}
	if member.User.ID != target.ID {
		return target, args, errors.New("Telegram returned an inconsistent target identity.")
	}
	return member.User, args, nil
}
func (e *Engine) dispatch(ctx context.Context, k commandContext) (Result, error) {
	c := k.c
	switch c.Name {
	case "lock", "unlock", "limit", "limitcount", "limittime", "strict", "strictmode", "strictmute", "setmaxchar", "setminchar", "flood", "floodmode", "floodcount":
		return e.policyCommand(ctx, k)
	case "addfilter", "filterwarn", "filterban", "filtermute", "remfilter", "filterlist", "filter", "panel pv":
		return e.filterCommand(ctx, k)
	case "promote", "demote", "settempmod", "setvip", "remvip", "settempvip", "exempt", "remexempt", "modlist", "viplist", "exemptlist", "ownerlist", "upanel":
		return e.roleCommand(ctx, k)
	case "settings":
		p, err := e.read(ctx, k, "MANAGE_GROUP")
		if err != nil {
			return e.deniedOrError(k, err)
		}
		b, _ := json.MarshalIndent(p, "", "  ")
		if len(b) > 3500 {
			b = []byte(fmt.Sprintf("Group %d revision %d: %d locks, %d filters, %d known roles. Use the feature list commands for details.", p.ChatID, p.Revision, len(p.Locks), len(p.Filters), len(p.Members)))
		}
		return e.reply(k, string(b)), nil
	case "welcome", "setwelcome", "getwelcome", "resetwelcome", "setwelcometime", "setwelcomemedia", "setforceadd", "forceaddtime", "setforceaddtext", "delforceaddtext", "forceaddstatus", "forceadd", "forcejoin", "setforcejointext", "delforcejointext", "forcejoinstatus", "setwarn", "setwarnban", "setwarnmute", "rules", "setrules", "delrules", "link", "setlink", "dellink", "answerlist", "setanswer":
		return e.engagementCommand(ctx, k)
	case "ban", "ban+", "unban", "mute", "unmute", "silent", "unsilent", "kick", "unkick", "warn", "remwarn", "remwarns", "warnlist", "banlist", "silentlist":
		return e.moderationCommand(ctx, k)
	case "clean":
		return e.clean(ctx, k)
	case "stats", "totalstats", "weeklystats", "userstats", "rankstats", "addstats":
		return e.stats(ctx, k)
	case "id", "info":
		target := k.m.From
		if k.m.Reply != nil && k.m.Reply.From != nil {
			target = k.m.Reply.From
		}
		return e.reply(k, fmt.Sprintf("Telegram user ID: %d\nName: %s %s\nUsername: @%s", target.ID, target.FirstName, target.LastName, target.Username)), nil
	case "time":
		return e.reply(k, time.Now().UTC().Format(time.RFC3339)), nil
	case "date":
		return e.reply(k, time.Now().UTC().Format("January 2006\nMonday 02")), nil
	case "echo":
		if k.m.Reply == nil {
			return e.reply(k, "Reply to a message to repeat its text."), nil
		}
		return e.reply(k, k.m.Reply.Text), nil
	case "createlink", "pin", "unpin", "del":
		return e.telegramUtility(ctx, k)
	case "setowner", "remowner":
		return e.reply(k, "Unavailable: Owner is the verified original Telegram creator. Transfer semantics are unresolved (SRS OQ-19)."), nil
	case "addadmin", "remadmin", "adminlist":
		return e.reply(k, "Unavailable: AddAdmin's Telegram versus internal privilege semantics are unresolved (SRS OQ-01). Use documented Moderator roles and UPanel."), nil
	case "setautolock", "remautolock", "autolockstatus":
		return e.reply(k, "Unavailable: five AutoLock modes and schedule syntax are not specified (SRS OQ-04). Timed Lock Group and Lock Media are supported."), nil
	case "setautoclean", "remautoclean", "autoclean stats":
		return e.reply(k, "Unavailable: automatic cleanup schedule syntax is not specified (SRS OQ-08)."), nil
	case "setautostats", "remautostats", "statsstatus":
		return e.reply(k, "Unavailable: automatic statistics schedule syntax is not specified (SRS OQ-09)."), nil
	case "cleanforceadd":
		return e.reply(k, "Unavailable: ForceAdd attribution and progress-reset behavior are not specified (SRS OQ-06)."), nil
	default:
		return e.unsupported(k), nil
	}
}
func (e *Engine) deniedOrError(k commandContext, err error) (Result, error) {
	if errors.Is(err, errDenied) {
		return e.reply(k, "Permission denied."), nil
	}
	return Result{}, err
}
func (e *Engine) unsupported(k commandContext) Result {
	reason := "No configured, verified external provider or Telegram media-conversion implementation is available (SRS OQ-14)."
	switch k.c.Name {
	case "joindate":
		reason = "Telegram does not expose historical join time for members not observed by the bot."
	case "tag":
		reason = "Telegram Bot API does not enumerate the full group member inventory (SRS OQ-16)."
	case "setphoto":
		reason = "The exact photo selection workflow is not specified; changing group media is disabled until validated."
	case "nickname", "setnickname", "delnickname", "nicknamelist", "asl", "myasl", "setasl", "delasl", "setglobalasl":
		reason = "Profile field collection and visibility rules are not sufficiently specified for this command."
	}
	return e.reply(k, "Unavailable: "+reason)
}
