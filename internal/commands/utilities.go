package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"groupmanager/internal/model"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
)

func monthCalendar(now time.Time) string {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	var b strings.Builder
	b.WriteString(first.Format("January 2006 (UTC)\n"))
	b.WriteString("Mo Tu We Th Fr Sa Su\n")
	offset := (int(first.Weekday()) + 6) % 7
	b.WriteString(strings.Repeat("   ", offset))
	for day := 1; day <= last; day++ {
		fmt.Fprintf(&b, "%2d", day)
		if (offset+day)%7 == 0 {
			b.WriteByte('\n')
		} else if day < last {
			b.WriteByte(' ')
		}
	}
	b.WriteString("\nMonth events are unavailable: no events source is configured.")
	return b.String()
}
func fontVariants(text string) string {
	transform := func(upper, lower, digit rune) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r >= 'A' && r <= 'Z':
				return upper + r - 'A'
			case r >= 'a' && r <= 'z':
				return lower + r - 'a'
			case digit != 0 && r >= '0' && r <= '9':
				return digit + r - '0'
			}
			return r
		}, text)
	}
	return "Bold: " + transform(0x1D400, 0x1D41A, 0x1D7CE) + "\nMonospace: " + transform(0x1D670, 0x1D68A, 0x1D7F6) + "\nFullwidth: " + transform(0xFF21, 0xFF41, 0xFF10)
}
func (e *Engine) utilityCommand(ctx context.Context, k commandContext) (Result, error) {
	if k.c.Name == "nickname" || k.c.Name == "setnickname" || k.c.Name == "delnickname" || k.c.Name == "nicknamelist" {
		return e.nickname(ctx, k)
	}
	p, err := e.read(ctx, k, "USE_ENTERTAINMENT")
	if err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	switch k.c.Name {
	case "font":
		if strings.TrimSpace(k.c.RawArgs) == "" || utf8.RuneCountInString(k.c.RawArgs) > 300 {
			return e.reply(k, "Use Font followed by 1–300 characters. Latin letters and digits support the available Unicode styles."), nil
		}
		return e.reply(k, fontVariants(k.c.RawArgs)), nil
	case "date":
		return e.reply(k, monthCalendar(time.Now().UTC())), nil
	case "time":
		return e.reply(k, time.Now().UTC().Format(time.RFC3339)), nil
	case "id", "info":
		target := k.m.From
		if k.m.Reply != nil && k.m.Reply.From != nil {
			target = k.m.Reply.From
		}
		if target == nil || target.ID <= 0 {
			return e.reply(k, "Reply to a user message."), nil
		}
		return e.reply(k, fmt.Sprintf("Telegram user ID: %d\nName: %s %s\nUsername: @%s", target.ID, target.FirstName, target.LastName, target.Username)), nil
	case "echo":
		if k.m.Reply == nil || k.m.Reply.ID <= 0 || k.m.Reply.Chat.ID != k.m.Chat.ID || strings.TrimSpace(k.c.RawArgs) == "" {
			return e.reply(k, "Reply to a message and send Echo followed by the text the bot should send."), nil
		}
		if !p.Capabilities["DELETE_MESSAGES"] {
			return e.reply(k, "Echo requires the bot's delete-messages capability."), nil
		}
		if !authorized(p, k.actor, "MANAGE_CLEANUP") {
			return e.reply(k, "Echo requires cleanup permission to delete the command message."), nil
		}
		if !messageDeletable(k.m) {
			return e.reply(k, "The command message is outside Telegram's 48-hour deletion window."), nil
		}
		r := e.reply(k, k.c.RawArgs)
		var payload map[string]any
		_ = json.Unmarshal(r.Actions[0].Payload, &payload)
		payload["reply_parameters"] = map[string]any{"message_id": k.m.Reply.ID, "allow_sending_without_reply": true}
		r.Actions[0] = e.action(k, "sendMessage", payload, false, "reply")
		r.Actions = append(r.Actions, e.action(k, "deleteMessage", map[string]any{"chat_id": k.m.Chat.ID, "message_id": k.m.ID}, true, "echo-delete"))
		return r, nil
	case "tophoto":
		if k.m.Reply == nil || k.m.Reply.Sticker == nil || k.m.Reply.Sticker.ID == "" {
			return e.reply(k, "Reply to a static sticker and send ToPhoto."), nil
		}
		if k.m.Reply.Sticker.Animated || k.m.Reply.Sticker.Video {
			return e.reply(k, "Animated/video Sticker to Photo is unavailable: no Lottie/video frame renderer is configured. Static WebP stickers are supported."), nil
		}
		return Result{Handled: true, Actions: []store.Action{e.action(k, "sendPhoto", map[string]any{"chat_id": k.m.Chat.ID, "sticker_file_id": k.m.Reply.Sticker.ID}, false, "sticker-photo")}}, nil
	case "getpro":
		target := k.actor
		if k.m.Reply != nil && k.m.Reply.From != nil {
			verified, _, err := e.target(ctx, k)
			if err != nil {
				return e.reply(k, err.Error()), nil
			}
			target = verified.ID
		}
		index := 1
		if len(k.c.Args) > 0 {
			index, err = integer(k.c.Args, 1, 10000)
			if err != nil {
				return e.reply(k, err.Error()), nil
			}
		}
		if e.Telegram == nil {
			return e.reply(k, "Telegram could not retrieve this profile picture."), nil
		}
		var photos struct {
			Total  int               `json:"total_count"`
			Photos [][]telegram.File `json:"photos"`
		}
		if err = e.Telegram.Get(ctx, "getUserProfilePhotos", map[string]any{"user_id": target, "offset": index - 1, "limit": 1}, &photos); err != nil {
			return e.reply(k, "Telegram could not retrieve this profile picture."), nil
		}
		if len(photos.Photos) == 0 || len(photos.Photos[0]) == 0 {
			return e.reply(k, "This profile picture is unavailable or hidden by Telegram privacy settings."), nil
		}
		photo := photos.Photos[0][len(photos.Photos[0])-1].ID
		if photo == "" {
			return e.reply(k, "Telegram returned an invalid profile picture."), nil
		}
		return Result{Handled: true, Actions: []store.Action{e.action(k, "sendPhoto", map[string]any{"chat_id": k.m.Chat.ID, "photo": photo}, false, "profile-photo")}}, nil
	}
	return e.unsupported(k), nil
}
func messageDeletable(m *telegram.Message) bool {
	if m == nil || m.ID <= 0 || m.Date <= 0 {
		return false
	}
	at := time.Unix(m.Date, 0)
	now := time.Now()
	return !at.After(now.Add(time.Minute)) && at.After(now.Add(-48*time.Hour))
}
func (e *Engine) nickname(ctx context.Context, k commandContext) (Result, error) {
	p, err := e.read(ctx, k, "USE_ENTERTAINMENT")
	if err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	names := map[string]string{}
	if raw := p.Settings["NICKNAMES"]; len(raw) > 0 {
		if json.Unmarshal(raw, &names) != nil {
			return Result{}, fmt.Errorf("invalid nickname configuration")
		}
	}
	if k.c.Name == "nicknamelist" {
		keys := make([]string, 0, len(names))
		for key := range names {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		lines := []string{"Group nicknames:"}
		for _, key := range keys {
			lines = append(lines, key+": "+names[key])
		}
		return e.reply(k, strings.Join(lines, "\n")), nil
	}
	target := k.actor
	if k.m.Reply != nil && k.m.Reply.From != nil {
		u, _, err := e.target(ctx, k)
		if err != nil {
			return e.reply(k, err.Error()), nil
		}
		target = u.ID
	}
	key := strconv.FormatInt(target, 10)
	if k.c.Name == "nickname" {
		if names[key] == "" {
			return e.reply(k, "No nickname saved for this user in this group."), nil
		}
		return e.reply(k, names[key]), nil
	}
	name := strings.TrimSpace(k.c.RawArgs)
	if k.c.Name == "setnickname" && (name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsAny(name, "\r\n")) {
		return e.reply(k, "Nickname must contain 1–64 characters on one line."), nil
	}
	if k.c.Name == "delnickname" && len(k.c.Args) > 0 {
		return e.reply(k, "DelNickname takes no arguments; reply to a user or omit the reply for yourself."), nil
	}
	permission := "USE_ENTERTAINMENT"
	if target != k.actor {
		permission = "MANAGE_ENGAGEMENT"
	}
	return e.change(ctx, k, permission, func(p *model.Policy) error {
		names := map[string]string{}
		if raw := p.Settings["NICKNAMES"]; len(raw) > 0 {
			if json.Unmarshal(raw, &names) != nil {
				return input("Existing nicknames are invalid.")
			}
		}
		if k.c.Name == "delnickname" {
			delete(names, key)
		} else {
			names[key] = name
		}
		putOption(p, "NICKNAMES", names)
		return nil
	})
}
