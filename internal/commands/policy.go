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
func (e *Engine) filterCommand(ctx context.Context, k commandContext) (Result, error) {
	if k.c.Name == "filterlist" {
		p, err := e.read(ctx, k, "MANAGE_FILTERS")
		if err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		rows := []string{"Filter List:"}
		for _, f := range p.Filters {
			if f.Enabled {
				rows = append(rows, f.Term+" ["+f.Action+"]")
			}
		}
		return e.reply(k, strings.Join(rows, "\n")), nil
	}
	if k.c.Name == "filter" || k.c.Name == "panel pv" {
		if _, err := e.read(ctx, k, "MANAGE_FILTERS"); err != nil {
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
	return e.change(ctx, k, "MANAGE_FILTERS", func(p *model.Policy) error { return mutateFilter(p, k.c.Name, k.c.RawArgs) })
}
func mutateFilter(p *model.Policy, command, term string) error {
	term = strings.TrimSpace(term)
	if term == "" || utf8.RuneCountInString(term) > 256 {
		return input("Filter term must contain 1–256 characters.")
	}
	normalized := checker.NormalizeText(term)
	if command == "remfilter" {
		for i := range p.Filters {
			if p.Filters[i].Normalized == normalized || checker.NormalizeText(p.Filters[i].Term) == normalized {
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
		if checker.NormalizeText(p.Filters[i].Term) == normalized {
			p.Filters[i].Enabled = true
			p.Filters[i].Action = action
			return nil
		}
	}
	p.Filters = append(p.Filters, model.Filter{Term: term, Normalized: normalized, MatchMode: "SUBSTRING", Action: action, Enabled: true})
	return nil
}
