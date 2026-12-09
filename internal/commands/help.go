package commands

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
)

//go:embed catalog.json
var catalogJSON []byte

type catalogCommand struct {
	Syntax   string `json:"syntax"`
	Category string `json:"category"`
	Topic    string `json:"topic"`
}

var guideCatalog = func() []catalogCommand {
	var catalog struct {
		Commands []catalogCommand `json:"commands"`
	}
	if err := json.Unmarshal(catalogJSON, &catalog); err != nil {
		panic("invalid embedded command catalog")
	}
	return catalog.Commands
}()

func guideCategories() []string {
	seen := map[string]bool{}
	categories := []string{}
	for _, c := range guideCatalog {
		if c.Category != "Setup" && !seen[c.Category] {
			seen[c.Category] = true
			categories = append(categories, c.Category)
		}
	}
	return categories
}
func (e *Engine) rootMenu(k commandContext, s redisstate.Session) Result {
	return e.replyMarkup(k, "Telegram Group Manager\nRegister a group: add this bot as administrator, send gpid inside the group, then send its numeric ID here. Only the original Telegram creator may register it.", keyboard([]button{
		{"Group Settings", callbackData(s, "groups")}, {"Bot Guide", callbackData(s, "guide")}, {"Language Selection", callbackData(s, "language")}, {"Support Group", callbackData(s, "support")}, {"Add Bot to Group", callbackData(s, "setup")},
	}))
}
func (e *Engine) guide(k commandContext, s redisstate.Session) Result {
	buttons := []button{}
	for i, category := range guideCategories() {
		buttons = append(buttons, button{category, callbackData(s, "help", strconv.Itoa(i), "0")})
	}
	buttons = append(buttons, button{"Back", callbackData(s, "root")})
	return e.replyMarkup(k, "Choose a help category. Commands are case-insensitive. Some source features require unresolved product decisions; those commands explain their status.", keyboard(buttons))
}
func (e *Engine) guidePage(k commandContext, s redisstate.Session, category, page int) Result {
	categories := guideCategories()
	if category < 0 || category >= len(categories) {
		return e.reply(k, "Invalid help category.")
	}
	entries := []string{}
	for _, command := range guideCatalog {
		if command.Category == categories[category] {
			entries = append(entries, command.Syntax)
		}
	}
	const size = 16
	pages := (len(entries) + size - 1) / size
	if page < 0 || page >= pages {
		return e.reply(k, "Invalid help page.")
	}
	end := (page + 1) * size
	if end > len(entries) {
		end = len(entries)
	}
	buttons := []button{}
	if page > 0 {
		buttons = append(buttons, button{"Previous", callbackData(s, "help", strconv.Itoa(category), strconv.Itoa(page-1))})
	}
	if page+1 < pages {
		buttons = append(buttons, button{"Next", callbackData(s, "help", strconv.Itoa(category), strconv.Itoa(page+1))})
	}
	buttons = append(buttons, button{"Back", callbackData(s, "guide")})
	return e.replyMarkup(k, fmt.Sprintf("%s — commands (%d/%d)\n%s", categories[category], page+1, pages, strings.Join(entries[page*size:end], "\n")), keyboard(buttons))
}
func (e *Engine) menuCallback(ctx context.Context, k commandContext, s redisstate.Session, op string, args []string) (Result, error) {
	switch op {
	case "root", "groups", "guide", "language", "support", "setup":
		if len(args) != 0 {
			return e.reply(k, "Invalid menu selection."), nil
		}
	case "help":
		if len(args) != 2 {
			return e.reply(k, "Invalid help selection."), nil
		}
		category, err := strconv.Atoi(args[0])
		if err != nil || category < 0 || category >= len(guideCategories()) {
			return e.reply(k, "Invalid help category."), nil
		}
		page, err := strconv.Atoi(args[1])
		if err != nil || page < 0 || page > 100 {
			return e.reply(k, "Invalid help page."), nil
		}
	case "group":
		if len(args) != 1 {
			return e.reply(k, "Invalid group selection."), nil
		}
	default:
		return e.reply(k, "Invalid menu selection."), nil
	}
	next, err := e.Redis.Advance(ctx, s, "NAVIGATE", s.Data)
	if err != nil {
		return e.reply(k, "This menu has already changed. Send /start for a fresh menu."), nil
	}
	s = next
	switch op {
	case "root":
		return e.rootMenu(k, s), nil
	case "guide":
		return e.guide(k, s), nil
	case "help":
		category, _ := strconv.Atoi(args[0])
		page, _ := strconv.Atoi(args[1])
		return e.guidePage(k, s, category, page), nil
	case "groups":
		if e.Store == nil {
			return Result{}, errors.New("command store unavailable")
		}
		scopes, err := e.Store.ListScopes(ctx, e.BotID)
		if err != nil {
			return Result{}, err
		}
		sort.Slice(scopes, func(i, j int) bool { return scopes[i].ChatID < scopes[j].ChatID })
		buttons := []button{}
		for _, sc := range scopes {
			p, err := e.Store.LoadPolicy(ctx, sc)
			if err != nil {
				return Result{}, err
			}
			if authorized(p, k.actor, "MANAGE_GROUP") {
				buttons = append(buttons, button{fmt.Sprint(sc.ChatID), callbackData(s, "group", strconv.FormatInt(sc.ChatID, 10))})
			}
		}
		buttons = append(buttons, button{"Back", callbackData(s, "root")})
		return e.replyMarkup(k, "Choose a registered group. If none are listed, send the numeric supergroup ID to register it.", keyboard(buttons)), nil
	case "group":
		chat, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || chat >= 0 {
			return e.reply(k, "Invalid group."), nil
		}
		sc := model.Scope{BotID: e.BotID, ChatID: chat}
		k.scope = sc
		if _, err = e.read(ctx, k, "MANAGE_GROUP"); err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		if _, err = e.Redis.StartSession(ctx, redisstate.Session{Scope: sc, UserID: k.actor, ContextChatID: k.m.Chat.ID, Kind: "GROUP", Step: "SELECTED"}); err != nil {
			return Result{}, err
		}
		return e.reply(k, fmt.Sprintf("Selected group %d. Send Settings or a documented command.", chat)), nil
	}
	text := map[string]string{"language": "English is currently available. The other 11 documented languages require translated content (SRS OQ-17).", "support": "No operator support-group URL has been configured.", "setup": "Add this bot to a supergroup as administrator, send gpid inside it, and send that numeric ID here."}[op]
	return e.replyMarkup(k, text, keyboard([]button{{"Back", callbackData(s, "root")}})), nil
}
