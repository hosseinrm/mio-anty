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
	"groupmanager/internal/telemetry"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// GroupFilterStore is the narrow persistence contract for per-group filter
// overrides and the default-filter toggle. *store.Store satisfies it.
type GroupFilterStore interface {
	LoadPolicy(ctx context.Context, sc model.Scope) (model.Policy, error)
	UpsertGroupFilterWord(ctx context.Context, sc model.Scope, rawWord, normWord, action string) error
	DeleteGroupFilterWord(ctx context.Context, sc model.Scope, normWord string) error
	SetUseDefaultFilter(ctx context.Context, sc model.Scope, enabled bool) error
}

// GlobalFilterStore is the narrow persistence contract for SuperAdmin global
// filter mutations and reads. *redisstate.Client satisfies it.
type GlobalFilterStore interface {
	AddGlobalFilters(ctx context.Context, normWords ...string) (int64, error)
	RemoveGlobalFilters(ctx context.Context, normWords ...string) (int64, error)
	ListGlobalFilters(ctx context.Context) ([]string, error)
}

type Engine struct {
	Logger       *slog.Logger
	Metrics      *telemetry.Metrics
	Store        *store.Store
	FilterStore  GroupFilterStore
	Redis        *redisstate.Client
	GlobalFilter *checker.GlobalFilterManager
	GlobalStore  GlobalFilterStore
	Snapshots    *checker.Registry
	Telegram     *telegram.Client
	BotID        int64
	SuperAdmins  map[int64]bool
	Activate     func(context.Context, model.Scope) error
}

func (e *Engine) filterStore() GroupFilterStore {
	if e.FilterStore != nil {
		return e.FilterStore
	}
	if e.Store != nil {
		return e.Store
	}
	return nil
}

func (e *Engine) globalStore() GlobalFilterStore {
	if e.GlobalStore != nil {
		return e.GlobalStore
	}
	if e.Redis != nil {
		return e.Redis
	}
	return nil
}

func (e *Engine) isSuperAdmin(actor int64) bool {
	return actor > 0 && len(e.SuperAdmins) > 0 && e.SuperAdmins[actor]
}
type Result struct {
	Handled bool
	Saved   bool // A policy mutation committed; activation may still be pending.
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
	if k.scope.ChatID >= 0 {
		k.scope.ChatID = 0
	}
	return store.Action{Scope: k.scope, Method: method, Payload: b, SafeRetry: safe, IdempotencyKey: fmt.Sprintf("command:%d:%d:%s", e.BotID, k.u.ID, tag)}
}
func (e *Engine) reply(k commandContext, text string) Result {
	result := Result{Handled: true}
	chunks := telegramTextChunks(text, 3500)
	for index, chunk := range chunks {
		tag := "reply"
		if index > 0 {
			tag = fmt.Sprintf("reply-%d", index)
		}
		result.Actions = append(result.Actions, e.action(k, "sendMessage", map[string]any{"chat_id": k.m.Chat.ID, "text": chunk}, false, tag))
	}
	return result
}
func telegramTextChunks(text string, limit int) []string {
	if text == "" {
		return []string{"No text is available."}
	}
	if limit < 2 {
		limit = 3500
	}
	chunks := []string{}
	start, units := 0, 0
	for index, r := range text {
		width := 1
		if r > 0xFFFF {
			width = 2
		}
		if units+width > limit {
			chunks = append(chunks, text[start:index])
			start = index
			units = 0
		}
		units += width
	}
	chunks = append(chunks, text[start:])
	return chunks
}
func (e *Engine) replySingle(k commandContext, text string) Result {
	return Result{Handled: true, Actions: []store.Action{e.action(k, "sendMessage", map[string]any{"chat_id": k.m.Chat.ID, "text": text}, false, "reply")}}
}
func (e *Engine) replyMarkup(k commandContext, text string, markup any) Result {
	return Result{Handled: true, Actions: []store.Action{e.action(k, "sendMessage", map[string]any{"chat_id": k.m.Chat.ID, "text": text, "reply_markup": markup}, false, "reply")}}
}
func (e *Engine) Handle(ctx context.Context, u telegram.Update) (Result, error) {
	if e == nil || e.BotID <= 0 {
		return Result{}, nil
	}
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
		result, err := e.callback(ctx, k)
		if err == nil {
			ack := k
			ack.scope.ChatID = 0
			result.Actions = append(result.Actions, e.action(ack, "answerCallbackQuery", map[string]any{"callback_query_id": u.Callback.ID}, true, "callback-ack"))
		}
		return result, err
	}
	c, known := Parse(m.Text)
	k.c = c
	if c.Name == "delasl" {
		if len(c.Args) != 0 || (m.Reply != nil && m.Reply.From != nil && m.Reply.From.ID != actor) {
			return e.reply(k, "DelASL deletes your own ASL only; omit arguments and replies to other users."), nil
		}
		if e.Store == nil {
			return Result{}, errors.New("command store unavailable")
		}
		user := model.User{ID: actor}
		if m.From != nil && m.From.ID == actor {
			user = *m.From
		}
		if err := e.Store.UpsertUser(ctx, user); err != nil {
			return Result{}, err
		}
		count, err := e.Store.DeleteOwnASL(ctx, e.BotID, actor)
		if err != nil {
			return Result{}, err
		}
		if m.Chat.ID < 0 {
			k.scope.ChatID = 0
		}
		return e.reply(k, fmt.Sprintf("Deleted %d of your saved ASL attributes across this bot's groups and global profile.", count)), nil
	}
	if m.Chat.Type == "private" && c.Name == "/start" {
		return e.menu(ctx, k)
	}
	if c.Name == "/gfilter" {
		return e.globalFilterCommand(ctx, k)
	}
	hasInputSession := false
	if e.Redis != nil {
		if session, err := e.Redis.GetSession(ctx, e.BotID, actor, m.Chat.ID); err == nil && inputSession(session.Kind) {
			hasInputSession = true
			if strings.EqualFold(strings.TrimSpace(m.Text), "finish") {
				if err := e.Redis.EndSession(ctx, session); err != nil {
					return Result{}, err
				}
				k.scope = session.Scope
				return e.reply(k, "Session finished."), nil
			}
			return e.sessionInput(ctx, k, session)
		}
	}
	if group, ok := shouldRegisterPrivateGroup(m.Chat.Type, m.Text, hasInputSession); ok {
		return e.register(ctx, k, group)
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
		k.scope.ChatID = 0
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
func shouldRegisterPrivateGroup(chatType, text string, hasInputSession bool) (int64, bool) {
	if chatType != "private" || hasInputSession {
		return 0, false
	}
	group, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil || group >= 0 {
		return 0, false
	}
	return group, true
}
func authorized(p model.Policy, actor int64, permission string) bool {
	return authorizedAt(p, actor, permission, time.Now().UTC())
}
func authorizedAt(p model.Policy, actor int64, permission string, now time.Time) bool {
	if p.Seal() != nil {
		return false
	}
	s, err := checker.Compile(p)
	if err != nil {
		return false
	}
	// SRS 5.4 explicitly grants VIP the documented entertainment utilities.
	if permission == "USE_ENTERTAINMENT" && s.Role(p.Scope, actor, now) == "VIP" {
		return true
	}
	return s.Authorize(p.Scope, actor, permission, now)
}
func (e *Engine) read(ctx context.Context, k commandContext, permission string) (model.Policy, error) {
	if e.Store == nil {
		return model.Policy{}, errors.New("command store unavailable")
	}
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
	if e.Store == nil {
		return Result{}, errors.New("command store unavailable")
	}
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
		return e.deniedOrError(ctx, k, err)
	}
	if err != nil {
		return Result{}, err
	}
	if e.Activate != nil {
		if err = e.Activate(ctx, k.scope); err != nil {
			r := e.reply(k, "Saved durably; runtime activation is pending.")
			r.Saved = true
			return r, nil
		}
	}
	r := e.reply(k, "Configuration saved and active.")
	r.Saved = true
	return r, nil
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
			} else if strings.HasPrefix(args[0], "@") && e.Store != nil {
				resolved, err := e.Store.ResolveUser(ctx, k.scope, args[0])
				if err == nil {
					target = resolved
					args = args[1:]
				}
			}
		}
	}
	if target.ID <= 0 {
		return target, args, errors.New("Reply to a user or supply a positive Telegram user ID. Unknown usernames cannot be resolved safely.")
	}
	if e.Telegram == nil {
		return target, args, errors.New("Telegram could not verify target identity.")
	}
	var member telegram.MemberStatus
	if err := e.Telegram.Get(ctx, "getChatMember", map[string]any{"chat_id": k.scope.ChatID, "user_id": target.ID}, &member); err != nil {
		return target, args, errors.New("Telegram could not verify target identity.")
	}
	if member.User.ID != target.ID || (target.Username != "" && !strings.EqualFold(member.User.Username, target.Username)) {
		return target, args, errors.New("Telegram returned an inconsistent target identity.")
	}
	return member.User, args, nil
}
func isFilterCommand(name string) bool {
	switch name {
	case "addfilter", "filterwarn", "filterban", "filtermute", "remfilter", "filterlist", "defaultfilter", "filter", "panel pv":
		return true
	}
	return false
}
func (e *Engine) dispatch(ctx context.Context, k commandContext) (Result, error) {
	if isFilterCommand(k.c.Name) {
		fs := e.filterStore()
		if fs == nil {
			return Result{}, errors.New("command store unavailable")
		}
		if _, err := fs.LoadPolicy(ctx, k.scope); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		return e.filterCommand(ctx, k)
	}
	if e.Store == nil {
		return Result{}, errors.New("command store unavailable")
	}
	if _, err := e.Store.LoadPolicy(ctx, k.scope); err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	c := k.c
	switch c.Name {
	case "lock", "unlock", "limit", "limitcount", "limittime", "strict", "strictmode", "strictmute", "setmaxchar", "setminchar", "flood", "floodmode", "floodcount":
		return e.policyCommand(ctx, k)
	case "promote", "demote", "settempmod", "setvip", "remvip", "settempvip", "exempt", "remexempt", "modlist", "viplist", "exemptlist", "ownerlist", "upanel":
		return e.roleCommand(ctx, k)
	case "settings":
		p, err := e.read(ctx, k, "MANAGE_GROUP")
		if err != nil {
			return e.deniedOrError(ctx, k, err)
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
	case "addsticker", "delsticker", "createpack", "delpack", "packlist":
		return e.stickerCommand(ctx, k)
	case "font", "date", "time", "echo", "getpro", "tophoto", "id", "info", "nickname", "setnickname", "delnickname", "nicknamelist":
		return e.utilityCommand(ctx, k)
	case "createlink", "pin", "unpin", "del", "setphoto":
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
func (e *Engine) deniedOrError(ctx context.Context, k commandContext, err error) (Result, error) {
	if errors.Is(err, errDenied) {
		if e.Metrics != nil {
			e.Metrics.Inc("command_authorization_denials_total")
		}
		if e.Logger != nil {
			telemetry.Event(ctx, e.Logger, slog.LevelWarn, "command.authorization.denied", "permission_denied", slog.Int64("bot_id", k.scope.BotID), slog.Int64("chat_id", k.scope.ChatID), slog.Int64("update_id", k.u.ID))
		}
		if e.Store != nil && k.scope.ChatID < 0 {
			if auditErr := e.Store.AuditDenied(ctx, k.scope, k.actor, "COMMAND_AUTHORIZATION"); auditErr != nil {
				return Result{}, auditErr
			}
		}
		return e.reply(k, "Permission denied."), nil
	}
	if errors.Is(err, store.ErrNotFound) {
		k.scope.ChatID = 0
		return e.reply(k, "This group is not registered. Register it privately with the verified creator account."), nil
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
	case "tosticker", "togif":
		reason = "Media conversion requires a bounded image/video conversion pipeline; no converter is configured or implemented."
	case "asl", "myasl", "setasl", "setglobalasl":
		reason = "Profile field collection and visibility rules are not sufficiently specified for this command."
	}
	return e.reply(k, "Unavailable: "+reason)
}
