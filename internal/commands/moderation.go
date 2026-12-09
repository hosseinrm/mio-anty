package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"groupmanager/internal/model"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"strconv"
	"strings"
	"time"
)

func (e *Engine) moderationCommand(ctx context.Context, k commandContext) (Result, error) {
	name := k.c.Name
	permission := "MANAGE_BANS"
	if strings.Contains(name, "warn") {
		permission = "MANAGE_WARNINGS"
	}
	if strings.Contains(name, "mute") || strings.Contains(name, "silent") {
		permission = "MANAGE_MUTES"
	}
	p, err := e.read(ctx, k, permission)
	if err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	if name == "warnlist" {
		rows, err := e.Store.ListWarnings(ctx, k.scope)
		if err != nil {
			return Result{}, err
		}
		lines := []string{"Active warnings:"}
		for _, v := range rows {
			lines = append(lines, fmt.Sprintf("%d: %d", v.UserID, v.Count))
		}
		return e.reply(k, strings.Join(lines, "\n")), nil
	}
	if name == "banlist" || name == "silentlist" {
		kind := "BAN"
		if name == "silentlist" {
			kind = "SILENCE"
		}
		rows, err := e.Store.ListRestrictions(ctx, k.scope, kind)
		if err != nil {
			return Result{}, err
		}
		lines := []string{kind + " restrictions:"}
		for _, v := range rows {
			lines = append(lines, fmt.Sprintf("%d [%s]", v.UserID, v.Status))
		}
		return e.reply(k, strings.Join(lines, "\n")), nil
	}
	if name == "ban+" && (k.actor != p.OwnerID || k.m.Reply == nil || k.m.Reply.From == nil || k.m.Reply.Chat.ID != k.scope.ChatID || k.m.Reply.ID <= 0) {
		return e.reply(k, "Ban+ requires the verified Owner and a replied-to user message."), nil
	}
	target, args, err := e.target(ctx, k)
	if err != nil {
		return e.reply(k, err.Error()), nil
	}
	if target.ID == p.OwnerID {
		return e.reply(k, "The verified Owner is protected."), nil
	}
	if k.actor != p.OwnerID && effectiveRole(p.Members[target.ID], time.Now().UTC()) == "MODERATOR" {
		return e.reply(k, "A Moderator cannot moderate another Moderator."), nil
	}
	kind := map[string]string{"ban": "BAN", "ban+": "BAN", "unban": "UNBAN", "mute": "MUTE", "silent": "SILENCE", "unmute": "UNMUTE", "unsilent": "UNSILENT", "kick": "KICK", "unkick": "UNBAN", "warn": "WARN", "remwarn": "REMWARN", "remwarns": "REMWARNS"}[name]
	duration := 0
	if name == "mute" {
		d, err := Duration(args)
		if err != nil {
			return e.reply(k, err.Error()), nil
		}
		if d < 31*time.Second {
			return e.reply(k, "Telegram temporary restrictions must exceed 30 seconds."), nil
		}
		duration = int(d / time.Second)
	} else if len(args) > 0 {
		return e.reply(k, "Unexpected moderation arguments."), nil
	}
	event := strconv.FormatInt(k.u.ID, 10)
	if kind == "UNMUTE" || kind == "UNSILENT" {
		permissions, err := e.groupPermissions(ctx, k)
		if err != nil {
			return e.reply(k, err.Error()), nil
		}
		if err = e.Store.RestoreMember(ctx, k.scope, k.actor, target.ID, event, permissions); err != nil {
			return Result{}, err
		}
	} else {
		if _, err = e.Store.CommandModeration(ctx, k.scope, k.actor, target.ID, event, kind, duration); err != nil {
			return Result{}, err
		}
	}
	if name == "ban+" {
		return Result{Handled: true, Actions: []store.Action{e.action(k, "deleteMessage", map[string]any{"chat_id": k.scope.ChatID, "message_id": k.m.Reply.ID}, true, "banplus-reply"), e.action(k, "deleteMessage", map[string]any{"chat_id": k.scope.ChatID, "message_id": k.m.ID}, true, "banplus-command")}}, nil
	}
	return e.reply(k, "Moderation request durably queued. Telegram confirmation is pending."), nil
}
func (e *Engine) groupPermissions(ctx context.Context, k commandContext) (map[string]bool, error) {
	if e.Telegram == nil {
		return nil, fmt.Errorf("Telegram group permissions unavailable")
	}
	var chat telegram.Chat
	if err := e.Telegram.Get(ctx, "getChat", map[string]any{"chat_id": k.scope.ChatID}, &chat); err != nil {
		return nil, fmt.Errorf("Telegram group permissions unavailable")
	}
	if chat.ID != k.scope.ChatID || chat.Type != "supergroup" {
		return nil, fmt.Errorf("Telegram returned a different group permission context")
	}
	var permissions map[string]bool
	if json.Unmarshal(chat.Permissions, &permissions) != nil || len(permissions) == 0 {
		return nil, fmt.Errorf("Telegram group permission state unavailable")
	}
	return permissions, nil
}
func (e *Engine) clean(ctx context.Context, k commandContext) (Result, error) {
	if len(k.c.Args) != 1 {
		return e.reply(k, "Clean requires one documented list name."), nil
	}
	list := strings.ToLower(k.c.Args[0])
	if list == "ownerlist" {
		return e.reply(k, "OwnerList cannot be cleared: the verified original creator is immutable (SRS OQ-19)."), nil
	}
	if list == "fake" || list == "bots" || list == "deletelist" {
		return e.reply(k, "Member inventory cleanup is unavailable: Telegram does not provide complete member enumeration (SRS OQ-16)."), nil
	}
	if list == "blocklist" {
		return e.reply(k, "BlockList cleanup is unavailable: the source does not distinguish deleted historical removal records from revoking active bans."), nil
	}
	if list == "warnlist" {
		if _, err := e.read(ctx, k, "MANAGE_WARNINGS"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		if _, err := e.Store.CommandModeration(ctx, k.scope, k.actor, 0, strconv.FormatInt(k.u.ID, 10), "CLEAR_WARNINGS", 0); err != nil {
			return Result{}, err
		}
		return e.reply(k, "Warning records cleared."), nil
	}
	if list == "banlist" || list == "silentlist" || list == "restrictlist" {
		permission := "MANAGE_BANS"
		kind := "BAN"
		if list == "silentlist" || list == "restrictlist" {
			permission = "MANAGE_MUTES"
			kind = "SILENCE"
		}
		if _, err := e.read(ctx, k, permission); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		rows, err := e.Store.ListRestrictions(ctx, k.scope, kind)
		if list == "restrictlist" && err == nil {
			for _, typ := range []string{"MUTE", "RESTRICT"} {
				more, lookupErr := e.Store.ListRestrictions(ctx, k.scope, typ)
				if lookupErr != nil {
					return Result{}, lookupErr
				}
				rows = append(rows, more...)
			}
		}
		if err != nil {
			return Result{}, err
		}
		if len(rows) > 100 {
			return e.reply(k, "More than 100 restrictions require an operator-reviewed cleanup batch."), nil
		}
		var permissions map[string]bool
		if kind == "SILENCE" {
			permissions, err = e.groupPermissions(ctx, k)
			if err != nil {
				return e.reply(k, err.Error()), nil
			}
		}
		seen := map[int64]bool{}
		for _, v := range rows {
			if seen[v.UserID] {
				continue
			}
			seen[v.UserID] = true
			event := fmt.Sprintf("clean:%d:%d", k.u.ID, v.UserID)
			if kind == "BAN" {
				_, err = e.Store.CommandModeration(ctx, k.scope, k.actor, v.UserID, event, "UNBAN", 0)
			} else {
				err = e.Store.RestoreMember(ctx, k.scope, k.actor, v.UserID, event, permissions)
			}
			if err != nil {
				return Result{}, err
			}
		}
		return e.reply(k, "Known restrictions queued for Telegram release; completion awaits Telegram confirmation."), nil
	}
	permission := "MANAGE_ENGAGEMENT"
	if list == "filterlist" {
		permission = "MANAGE_FILTERS"
	}
	if list == "modlist" || list == "viplist" || list == "exemptlist" {
		permission = "MANAGE_ROLES"
	}
	return e.change(ctx, k, permission, func(p *model.Policy) error {
		switch list {
		case "filterlist":
			for i := range p.Filters {
				p.Filters[i].Enabled = false
			}
		case "answerlist":
			putOption(p, "AUTO_ANSWERS", []autoAnswer{})
		case "nicknames":
			putOption(p, "NICKNAMES", map[string]string{})
		case "modlist":
			for uid, m := range p.Members {
				if m.Role == "MODERATOR" {
					m.Role = "REGULAR"
					m.ExpiresAt = nil
					m.Permissions = nil
					m.PermissionExpires = nil
					p.Members[uid] = m
				}
			}
		case "viplist":
			for uid, m := range p.Members {
				if m.Role == "VIP" {
					m.Role = "REGULAR"
					m.ExpiresAt = nil
					p.Members[uid] = m
				}
			}
		case "exemptlist":
			for uid, m := range p.Members {
				if m.Role == "EXEMPT" || hasExemptions(m) || len(m.ExemptionExpires) > 0 {
					if m.Role == "EXEMPT" {
						m.Role = "REGULAR"
						m.ExpiresAt = nil
					}
					m.Exemptions = nil
					m.ExemptionExpires = nil
					p.Members[uid] = m
				}
			}
		default:
			return input("Unknown cleanable list.")
		}
		return nil
	})
}
func (e *Engine) stats(ctx context.Context, k commandContext) (Result, error) {
	if _, err := e.read(ctx, k, "VIEW_STATS"); err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	if k.c.Name == "rankstats" {
		return e.reply(k, "Ranking formula is not defined by the supplied source (SRS OQ-10); raw group and user counts are available."), nil
	}
	days := 1
	switch k.c.Name {
	case "weeklystats", "userstats":
		days = 7
	case "totalstats":
		days = 36500
	}
	if k.c.Name == "stats" && len(k.c.Args) > 0 {
		n, err := integer(k.c.Args, 1, 36500)
		if err != nil {
			return e.reply(k, err.Error()), nil
		}
		days = n
	}
	user := int64(0)
	if k.c.Name == "userstats" {
		if k.m.Reply == nil || k.m.Reply.From == nil || k.m.Reply.From.ID <= 0 {
			return e.reply(k, "Reply to a user message for seven-day UserStats."), nil
		}
		user = k.m.Reply.From.ID
	}
	now := time.Now().UTC()
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -days+1)
	v, err := e.Store.Stats(ctx, k.scope, user, from, now)
	if err != nil {
		return Result{}, err
	}
	if k.c.Name == "addstats" {
		return e.reply(k, fmt.Sprintf("Observed member additions today (UTC): %d. Counts reflect accepted service updates; historical attribution is unavailable.", v.MembersAdded)), nil
	}
	if user > 0 {
		return e.reply(k, fmt.Sprintf("Observed UTC activity for user %d (%s to %s)\nMessages: %d\nViolating messages: %d\nWarnings: %d\nObserved additions: %d\nCounts cover only updates accepted by this bot.", user, from.Format("2006-01-02"), now.Format("2006-01-02"), v.Messages, v.Violations, v.Warnings, v.MembersAdded)), nil
	}
	return e.reply(k, fmt.Sprintf("Observed UTC activity (%s to %s)\nMessages: %d\nViolating messages: %d\nWarnings: %d\nJoins: %d\nObserved additions: %d\nCounts cover only updates accepted by this bot; historical membership is unavailable.", from.Format("2006-01-02"), now.Format("2006-01-02"), v.Messages, v.Violations, v.Warnings, v.Joins, v.MembersAdded)), nil
}
func (e *Engine) telegramUtility(ctx context.Context, k commandContext) (Result, error) {
	permission := "MANAGE_GROUP"
	if k.c.Name == "createlink" {
		permission = "MANAGE_ENGAGEMENT"
	}
	if k.c.Name == "del" {
		permission = "MANAGE_CLEANUP"
	}
	p, err := e.read(ctx, k, permission)
	if err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	switch k.c.Name {
	case "setphoto":
		if !p.Capabilities["CHANGE_INFO"] {
			return e.reply(k, "Bot lacks change-info capability."), nil
		}
		if k.m.Reply == nil || len(k.m.Reply.Photo) == 0 {
			return e.reply(k, "Reply to the desired image and send SetPhoto."), nil
		}
		file := k.m.Reply.Photo[len(k.m.Reply.Photo)-1].ID
		if file == "" {
			return e.reply(k, "Telegram image file identifier is missing."), nil
		}
		res := e.reply(k, "Group photo update durably queued. Telegram confirmation is pending.")
		res.Actions = append(res.Actions, e.action(k, "setChatPhoto", map[string]any{"chat_id": k.scope.ChatID, "photo_file_id": file}, true, "group-photo"))
		return res, nil
	case "createlink":
		if !e.Store.EncryptionEnabled() {
			return e.reply(k, "Invite creation is unavailable: the operator encryption key is not configured."), nil
		}
		if !p.Capabilities["INVITE_USERS"] {
			return e.reply(k, "Bot lacks invite-users capability."), nil
		}
		return Result{Handled: true, Actions: []store.Action{e.action(k, "createChatInviteLink", map[string]any{"chat_id": k.scope.ChatID, "_reply_chat_id": k.m.Chat.ID, "_actor_user_id": k.actor}, false, "create-link")}}, nil
	case "pin", "unpin":
		if !p.Capabilities["PIN_MESSAGES"] {
			return e.reply(k, "Bot lacks pin-messages capability."), nil
		}
		if k.m.Reply == nil || k.m.Reply.Chat.ID != k.scope.ChatID || k.m.Reply.ID <= 0 {
			return e.reply(k, "Reply inside the selected group to the message to pin or unpin."), nil
		}
		method := "pinChatMessage"
		if k.c.Name == "unpin" {
			method = "unpinChatMessage"
		}
		res := Result{Handled: true, Actions: []store.Action{e.action(k, method, map[string]any{"chat_id": k.scope.ChatID, "message_id": k.m.Reply.ID}, true, "pin")}}
		if k.c.Name == "pin" && len(k.c.Args) > 0 {
			n, err := integer(k.c.Args, 1, 525600)
			if err != nil {
				return e.reply(k, err.Error()), nil
			}
			payload, _ := json.Marshal(map[string]any{"chat_id": k.scope.ChatID, "message_id": k.m.Reply.ID})
			res.Jobs = append(res.Jobs, store.Job{Scope: k.scope, Type: "UNPIN_MESSAGE", Payload: payload, RunAt: time.Now().UTC().Add(time.Duration(n) * time.Minute), IdempotencyKey: fmt.Sprintf("unpin:%d:%d", e.BotID, k.u.ID)})
		}
		return res, nil
	case "del":
		if !p.Capabilities["DELETE_MESSAGES"] {
			return e.reply(k, "Bot lacks delete-messages capability."), nil
		}
		n, err := integer(k.c.Args, 1, 100)
		if err != nil {
			return e.reply(k, err.Error()), nil
		}
		rows, err := e.Store.RecentMessages(ctx, k.scope, n)
		if err != nil {
			return Result{}, err
		}
		res := Result{Handled: true}
		for _, row := range rows {
			res.Actions = append(res.Actions, e.action(k, "deleteMessage", map[string]any{"chat_id": k.scope.ChatID, "message_id": row.MessageID}, true, fmt.Sprintf("del:%d", row.MessageID)))
		}
		return res, nil
	}
	return e.unsupported(k), nil
}
