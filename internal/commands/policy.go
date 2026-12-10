package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/telegram"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var errInput = errors.New("invalid command input")

func input(text string) error { return fmt.Errorf("%w: %s", errInput, text) }
func integer(args []string, min, max int) (int, error) {
	if len(args) != 1 {
		return 0, input("Provide exactly one integer.")
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n < min || n > max {
		return 0, input(fmt.Sprintf("Value must be between %d and %d.", min, max))
	}
	return n, nil
}
func onoff(args []string) (bool, error) {
	if len(args) != 1 {
		return false, input("Use On or Off.")
	}
	switch strings.ToLower(args[0]) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, input("Use On or Off.")
}
func (e *Engine) policyCommand(ctx context.Context, k commandContext) (Result, error) {
	var previous json.RawMessage
	isGroup := len(k.c.Args) > 0 && strings.EqualFold(k.c.Args[0], "Group")
	if isGroup {
		if _, err := e.read(ctx, k, "MANAGE_GROUP"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		if k.c.Name == "lock" {
			if e.Telegram == nil {
				return e.reply(k, "Telegram did not return prior group permissions; group lock rejected."), nil
			}
			var chat telegram.Chat
			if err := e.Telegram.Get(ctx, "getChat", map[string]any{"chat_id": k.scope.ChatID}, &chat); err != nil {
				return Result{}, err
			}
			if chat.ID != k.scope.ChatID || chat.Type != "supergroup" || len(chat.Permissions) == 0 {
				return e.reply(k, "Telegram did not return prior group permissions; group lock rejected."), nil
			}
			previous = chat.Permissions
		}
	}
	permission := "MANAGE_LOCKS"
	if isGroup {
		permission = "MANAGE_GROUP"
	}
	result, err := e.change(ctx, k, permission, func(p *model.Policy) error {
		if p.Locks == nil {
			p.Locks = map[string]model.Lock{}
		}
		if p.Strict == nil {
			p.Strict = map[string]bool{}
		}
		switch k.c.Name {
		case "limit", "flood", "strict":
			enabled, e := onoff(k.c.Args)
			if e != nil {
				return e
			}
			switch k.c.Name {
			case "limit":
				p.Limit.Enabled = enabled
			case "flood":
				p.Flood.Enabled = enabled
			case "strict":
				p.StrictEnabled = enabled
			}
		case "limitcount", "floodcount":
			n, e := integer(k.c.Args, 1, 1000000)
			if e != nil {
				return e
			}
			if k.c.Name == "limitcount" {
				p.Limit.Count = n
			} else {
				p.Flood.Count = n
			}
		case "limittime":
			n, e := integer(k.c.Args, 1, 604800)
			if e != nil {
				return e
			}
			p.Limit.WindowMS = int64(n) * 1000
		case "strictmute":
			n, e := integer(k.c.Args, 1, 525600)
			if e != nil {
				return e
			}
			p.StrictDurationSeconds = n * 60
		case "strictmode", "floodmode":
			if len(k.c.Args) != 1 {
				return input("Specify Mute, Ban or Warn; Flood also supports TMute.")
			}
			action := strings.ToUpper(k.c.Args[0])
			if action == "TMUTE" && k.c.Name == "floodmode" {
				return input("FloodMode TMute is unavailable: the source does not define a temporary mute duration. Use Mute for the documented permanent mode.")
			}
			if action != "MUTE" && action != "BAN" && action != "WARN" {
				return input("Unsupported punishment mode.")
			}
			if k.c.Name == "strictmode" {
				p.StrictAction = action
			} else {
				p.Flood.Action = action
			}
		case "setmaxchar", "setminchar":
			n, e := integer(k.c.Args, 1, 1000000)
			if e != nil {
				return e
			}
			if k.c.Name == "setmaxchar" {
				p.MaxChars = n
			} else {
				p.MinChars = n
			}
			if p.MaxChars > 0 && p.MinChars > p.MaxChars {
				return input("Minimum characters exceeds maximum.")
			}
		case "lock", "unlock":
			if len(k.c.Args) == 0 {
				return input("Specify a documented lock name.")
			}
			enabled := k.c.Name == "lock"
			args := k.c.Args
			if strings.EqualFold(args[0], "strict") {
				if len(args) < 2 {
					return input("Specify a Strict type, for example Lock Strict Link.")
				}
				d, ok := checker.Resolve(strings.Join(args[1:], " "))
				if !ok || !d.Supported || d.Workflow {
					return input("Unsupported Strict type.")
				}
				p.Strict[d.Code] = enabled
				return nil
			}
			d, ok := checker.Resolve(args[0])
			if !ok {
				return input("Unknown lock name.")
			}
			if enabled && !d.Supported {
				return input(d.Reason)
			}
			wasEnabled := p.Locks[d.Code].Enabled
			l := p.Locks[d.Code]
			l.Enabled = enabled
			l.Action = "DELETE"
			l.ExpiresAt = nil
			if d.Code == "CHAR" && !enabled {
				p.MinChars = 0
				p.MaxChars = 0
			}
			if d.Code == "TMEDIA" && enabled {
				n, e := integer(args[1:], 1, 10080)
				if e != nil {
					return e
				}
				l.Parameters, _ = json.Marshal(map[string]int{"delete_after_seconds": n * 60})
			} else if len(args) > 1 {
				if !enabled || d.Code != "MEDIA" && d.Code != "GROUP" {
					return input("This lock does not support a duration.")
				}
				dur, e := Duration(args[1:])
				if e != nil {
					return input(e.Error())
				}
				at := time.Now().UTC().Add(dur)
				l.ExpiresAt = &at
			}
			if d.Code == "GROUP" {
				if err := updateGroupLockParameters(&l, enabled, wasEnabled, previous); err != nil {
					return err
				}
			}
			if d.Code == "EMOJI" && !enabled {
				for _, code := range []string{"ONEEMOJI", "JUSTEMOJI"} {
					v := p.Locks[code]
					v.Enabled = false
					v.Action = "DELETE"
					p.Locks[code] = v
				}
			}
			if d.Code == "GROUP" && !p.Capabilities["RESTRICT_MEMBERS"] {
				return input("Bot lacks Telegram restrict-members capability.")
			}
			p.Locks[d.Code] = l
		}
		return nil
	})
	if err != nil {
		return result, err
	}

	return result, nil
}
func hasSavedGroupPermissions(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var saved struct {
		Previous json.RawMessage `json:"previous_permissions"`
	}
	if json.Unmarshal(raw, &saved) != nil {
		return false
	}
	trimmed := bytes.TrimSpace(saved.Previous)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}
func updateGroupLockParameters(l *model.Lock, enabled, wasEnabled bool, previous json.RawMessage) error {
	if enabled {
		if !wasEnabled || !hasSavedGroupPermissions(l.Parameters) {
			l.Parameters, _ = json.Marshal(map[string]json.RawMessage{"previous_permissions": previous})
		}
		return nil
	}
	if !hasSavedGroupPermissions(l.Parameters) {
		return input("No saved Telegram group permission state is available.")
	}
	return nil
}
const telegramMaxMessageUTF16 = 4096

func boolToggle(args []string) (bool, error) {
	if len(args) != 1 {
		return false, input("Use On or Off (or true/false).")
	}
	switch strings.ToLower(args[0]) {
	case "on", "true":
		return true, nil
	case "off", "false":
		return false, nil
	}
	return false, input("Use On or Off (or true/false).")
}

func (e *Engine) readFilterPolicy(ctx context.Context, k commandContext, permission string) (model.Policy, error) {
	fs := e.filterStore()
	if fs == nil {
		return model.Policy{}, errors.New("command store unavailable")
	}
	p, err := fs.LoadPolicy(ctx, k.scope)
	if err != nil {
		return p, err
	}
	if !authorized(p, k.actor, permission) {
		return p, errDenied
	}
	return p, nil
}

func (e *Engine) publishPolicyChange(ctx context.Context, k commandContext, activeReply string) Result {
	var actErr error
	if e.Activate != nil {
		actErr = e.Activate(ctx, k.scope)
	} else if e.Redis != nil {
		if fs := e.filterStore(); fs != nil {
			updated, err := fs.LoadPolicy(ctx, k.scope)
			if err != nil {
				actErr = err
			} else {
				actErr = e.Redis.Publish(ctx, updated)
			}
		}
	}
	if actErr != nil {
		r := e.reply(k, "Saved durably; runtime activation is pending.")
		r.Saved = true
		return r
	}
	r := e.reply(k, activeReply)
	r.Saved = true
	return r
}

func policyHasAllow(p model.Policy, normWord string) bool {
	for _, w := range p.CustomAllow {
		if model.NormalizeText(strings.TrimSpace(w)) == normWord {
			return true
		}
	}
	for _, f := range p.Filters {
		if !f.Enabled || !strings.EqualFold(f.Action, "ALLOW") {
			continue
		}
		if f.Normalized == normWord || model.NormalizeText(strings.TrimSpace(f.Term)) == normWord {
			return true
		}
	}
	return false
}

func policyHasDeny(p model.Policy, normWord string) bool {
	for _, w := range p.CustomDeny {
		if model.NormalizeText(strings.TrimSpace(w)) == normWord {
			return true
		}
	}
	for _, f := range p.Filters {
		if !f.Enabled || strings.EqualFold(f.Action, "ALLOW") {
			continue
		}
		if f.Normalized == normWord || model.NormalizeText(strings.TrimSpace(f.Term)) == normWord {
			return true
		}
	}
	return false
}

func validateFilterTerm(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > 256 {
		return "", "", input("Filter term must contain 1–256 characters.")
	}
	normWord := model.NormalizeText(trimmed)
	if normWord == "" {
		return "", "", input("Filter term must contain 1–256 characters.")
	}
	return trimmed, normWord, nil
}

func (e *Engine) filterCommand(ctx context.Context, k commandContext) (Result, error) {
	if k.c.Name == "filterlist" {
		p, err := e.readFilterPolicy(ctx, k, "MANAGE_FILTERS")
		if err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		defaultState := "OFF"
		if p.DefaultFilterEnabled() {
			defaultState = "ON"
		}
		rows := []string{"Filter List (Global Default: " + defaultState + "):"}
		for _, f := range p.Filters {
			if f.Enabled {
				rows = append(rows, f.Term+" ["+f.Action+"]")
			}
		}
		return e.reply(k, strings.Join(rows, "\n")), nil
	}
	if k.c.Name == "filter" || k.c.Name == "panel pv" {
		if _, err := e.readFilterPolicy(ctx, k, "MANAGE_FILTERS"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		if e.Redis == nil {
			return e.reply(k, "Filter sessions are temporarily unavailable."), nil
		}
		chat := k.m.Chat.ID
		if k.c.Name == "panel pv" {
			chat = k.actor
		}
		s, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: k.scope, UserID: k.actor, ContextChatID: chat, Kind: "FILTER", Step: "WORDS"})
		if err != nil {
			return Result{}, err
		}
		k.m = &telegram.Message{Chat: telegram.Chat{ID: chat}}
		return e.replyMarkup(k, "Send one filter term per message. Finish ends this session; it also expires after 15 minutes.", keyboard([]button{{"Finish", callbackData(s, "finish")}})), nil
	}
	if k.c.Name == "defaultfilter" {
		if _, err := e.readFilterPolicy(ctx, k, "MANAGE_FILTERS"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		enabled, err := boolToggle(k.c.Args)
		if err != nil {
			return e.reply(k, strings.TrimPrefix(err.Error(), "invalid command input: ")), nil
		}
		fs := e.filterStore()
		if err := fs.SetUseDefaultFilter(ctx, k.scope, enabled); err != nil {
			return Result{}, err
		}
		state := "OFF"
		if enabled {
			state = "ON"
		}
		return e.publishPolicyChange(ctx, k, "Global default filter set to "+state+"."), nil
	}

	p, err := e.readFilterPolicy(ctx, k, "MANAGE_FILTERS")
	if err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	rawTerm, normWord, err := validateFilterTerm(k.c.RawArgs)
	if err != nil {
		return e.reply(k, strings.TrimPrefix(err.Error(), "invalid command input: ")), nil
	}
	fs := e.filterStore()
	inGlobal := e.GlobalFilter != nil && e.GlobalFilter.Contains(normWord)

	switch k.c.Name {
	case "addfilter":
		if policyHasAllow(p, normWord) && inGlobal {
			if err := fs.DeleteGroupFilterWord(ctx, k.scope, normWord); err != nil {
				return Result{}, err
			}
			return e.publishPolicyChange(ctx, k, "Removed group exemption; global default filter restored for this word."), nil
		}
		if err := fs.UpsertGroupFilterWord(ctx, k.scope, rawTerm, normWord, "DENY"); err != nil {
			return Result{}, err
		}
		return e.publishPolicyChange(ctx, k, "Configuration saved and active."), nil
	case "filterwarn", "filterban", "filtermute":
		action := map[string]string{"filterwarn": "WARN", "filterban": "BAN", "filtermute": "MUTE"}[k.c.Name]
		if err := fs.UpsertGroupFilterWord(ctx, k.scope, rawTerm, normWord, action); err != nil {
			return Result{}, err
		}
		return e.publishPolicyChange(ctx, k, "Configuration saved and active."), nil
	case "remfilter":
		if policyHasDeny(p, normWord) {
			if err := fs.DeleteGroupFilterWord(ctx, k.scope, normWord); err != nil {
				return Result{}, err
			}
		}
		if inGlobal {
			if err := fs.UpsertGroupFilterWord(ctx, k.scope, rawTerm, normWord, "ALLOW"); err != nil {
				return Result{}, err
			}
			return e.publishPolicyChange(ctx, k, "Word exempted for this group."), nil
		}
		return e.publishPolicyChange(ctx, k, "Configuration saved and active."), nil
	default:
		return e.reply(k, "Invalid filter action."), nil
	}
}

func normalizeGlobalFilterArgs(args []string) []string {
	seen := make(map[string]struct{}, len(args))
	out := make([]string, 0, len(args))
	for _, raw := range args {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > 256 {
			continue
		}
		norm := model.NormalizeText(trimmed)
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

func (e *Engine) globalFilterCommand(ctx context.Context, k commandContext) (Result, error) {
	k.scope.ChatID = 0
	if k.m == nil || k.m.Chat.Type != "private" || k.m.Chat.ID <= 0 || !e.isSuperAdmin(k.actor) {
		return e.deniedOrError(ctx, k, errDenied)
	}
	gs := e.globalStore()
	if gs == nil {
		return e.replySingle(k, "Global filter store is temporarily unavailable."), nil
	}
	if len(k.c.Args) == 0 {
		return e.replySingle(k, "Usage: /gfilter <add|remove|count|list> [args...]"), nil
	}
	sub := strings.ToLower(k.c.Args[0])
	args := k.c.Args[1:]
	switch sub {
	case "add":
		if len(args) == 0 {
			return e.replySingle(k, "Usage: /gfilter add <word1> [word2 ...]"), nil
		}
		words := normalizeGlobalFilterArgs(args)
		if len(words) == 0 {
			return e.replySingle(k, "Provide at least one valid filter word (1–256 characters)."), nil
		}
		added, err := gs.AddGlobalFilters(ctx, words...)
		if err != nil {
			return Result{}, err
		}
		return e.replySingle(k, fmt.Sprintf("Added %d global filter word(s) (%d submitted).", added, len(words))), nil
	case "remove":
		if len(args) == 0 {
			return e.replySingle(k, "Usage: /gfilter remove <word1> [word2 ...]"), nil
		}
		words := normalizeGlobalFilterArgs(args)
		if len(words) == 0 {
			return e.replySingle(k, "Provide at least one valid filter word (1–256 characters)."), nil
		}
		removed, err := gs.RemoveGlobalFilters(ctx, words...)
		if err != nil {
			return Result{}, err
		}
		return e.replySingle(k, fmt.Sprintf("Removed %d global filter word(s) (%d submitted).", removed, len(words))), nil
	case "count":
		if len(args) != 0 {
			return e.replySingle(k, "Usage: /gfilter count"), nil
		}
		words, err := gs.ListGlobalFilters(ctx)
		if err != nil {
			return Result{}, err
		}
		return e.replySingle(k, fmt.Sprintf("Global default filter contains %d word(s).", len(words))), nil
	case "list":
		page := 1
		if len(args) > 1 {
			return e.replySingle(k, "Usage: /gfilter list [page]"), nil
		}
		if len(args) == 1 {
			n, err := strconv.Atoi(args[0])
			if err != nil || n < 1 {
				return e.replySingle(k, "Usage: /gfilter list [page]"), nil
			}
			page = n
		}
		words, err := gs.ListGlobalFilters(ctx)
		if err != nil {
			return Result{}, err
		}
		return e.replySingle(k, formatGlobalFilterList(words, page, telegramMaxMessageUTF16)), nil
	default:
		return e.replySingle(k, "Unknown /gfilter subcommand. Use: add, remove, count, or list."), nil
	}
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func truncateUTF16(s string, maxUnits int) string {
	if maxUnits <= 0 {
		return ""
	}
	units := 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if units+w > maxUnits {
			return s[:i]
		}
		units += w
	}
	return s
}

func formatGlobalFilterList(words []string, page, maxUTF16 int) string {
	if maxUTF16 <= 0 || maxUTF16 > telegramMaxMessageUTF16 {
		maxUTF16 = telegramMaxMessageUTF16
	}
	if page < 1 {
		page = 1
	}
	if len(words) == 0 {
		return "Global default filter list is empty (0 words)."
	}
	sorted := slices.Clone(words)
	slices.Sort(sorted)

	total := len(sorted)
	maxHeader := utf16Len(fmt.Sprintf("Global Filter Words (%d total, page %d/%d):", total, total, total))
	maxFooter := utf16Len(fmt.Sprintf("\n... and %d more (use /gfilter list %d)", total, total+1))
	bodyBudget := maxUTF16 - maxHeader - maxFooter
	if bodyBudget < 16 {
		bodyBudget = 16
	}

	pages := make([][]string, 0, 1)
	var cur []string
	curUnits := 0
	for _, w := range sorted {
		entry := w
		entryUnits := 1 + utf16Len(entry) // leading '\n' + word
		if entryUnits > bodyBudget {
			entry = truncateUTF16(entry, bodyBudget-1)
			entryUnits = 1 + utf16Len(entry)
		}
		if len(cur) > 0 && curUnits+entryUnits > bodyBudget {
			pages = append(pages, cur)
			cur = nil
			curUnits = 0
		}
		cur = append(cur, entry)
		curUnits += entryUnits
	}
	if len(cur) > 0 {
		pages = append(pages, cur)
	}

	totalPages := len(pages)
	if page > totalPages {
		return truncateUTF16(fmt.Sprintf("Page %d is out of range (total pages: %d, total words: %d).", page, totalPages, total), maxUTF16)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Global Filter Words (%d total, page %d/%d):", total, page, totalPages)
	for _, w := range pages[page-1] {
		b.WriteByte('\n')
		b.WriteString(w)
	}
	shown := 0
	for i := 0; i < page; i++ {
		shown += len(pages[i])
	}
	if remaining := total - shown; remaining > 0 {
		fmt.Fprintf(&b, "\n... and %d more (use /gfilter list %d)", remaining, page+1)
	}
	out := b.String()
	if utf16Len(out) > maxUTF16 {
		return truncateUTF16(out, maxUTF16)
	}
	return out
}

func mutateFilter(p *model.Policy, command, term string) error {
	term, normalized, err := validateFilterTerm(term)
	if err != nil {
		return err
	}
	if command == "remfilter" {
		for i := range p.Filters {
			if p.Filters[i].Normalized == normalized || model.NormalizeText(p.Filters[i].Term) == normalized {
				p.Filters[i].Enabled = false
			}
		}
		return nil
	}
	action := map[string]string{"addfilter": "DELETE", "filterwarn": "WARN", "filterban": "BAN", "filtermute": "MUTE"}[command]
	if action == "" {
		return input("Invalid filter action.")
	}
	for i := range p.Filters {
		if model.NormalizeText(p.Filters[i].Term) == normalized {
			p.Filters[i].Enabled = true
			p.Filters[i].Action = action
			return nil
		}
	}
	p.Filters = append(p.Filters, model.Filter{Term: term, Normalized: normalized, MatchMode: "SUBSTRING", Action: action, Enabled: true})
	return nil
}
