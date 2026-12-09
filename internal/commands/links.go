package commands

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"groupmanager/internal/store"
)

func validInviteLink(link string) bool {
	if len(link) > 512 || strings.ContainsAny(link, " \t\r\n") {
		return false
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || (u.Host != "t.me" && u.Host != "telegram.me") || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return false
	}
	return strings.HasPrefix(u.Path, "/+") && len(u.Path) > 2 || strings.HasPrefix(u.Path, "/joinchat/") && len(u.Path) > 10
}
func (e *Engine) linkCommand(ctx context.Context, k commandContext) (Result, error) {
	if _, err := e.read(ctx, k, "MANAGE_ENGAGEMENT"); err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	if !e.Store.EncryptionEnabled() {
		return e.reply(k, "Invite link storage is unavailable: the operator encryption key is not configured."), nil
	}
	event := fmt.Sprintf("link:%d:%d", e.BotID, k.u.ID)
	var err error
	switch k.c.Name {
	case "link":
		link, err := e.Store.GetGroupLink(ctx, k.scope, k.actor)
		if err == store.ErrNotFound {
			return e.reply(k, "No group invite link is saved."), nil
		}
		if err != nil {
			return Result{}, err
		}
		return e.reply(k, link), nil
	case "setlink":
		if !validInviteLink(strings.TrimSpace(k.c.RawArgs)) {
			return e.reply(k, "Use SetLink followed by a complete HTTPS Telegram invite link (t.me/+… or t.me/joinchat/…)."), nil
		}
		err = e.Store.SetGroupLink(ctx, k.scope, k.actor, event, strings.TrimSpace(k.c.RawArgs))
	case "dellink":
		if len(k.c.Args) != 0 {
			return e.reply(k, "DelLink takes no arguments."), nil
		}
		err = e.Store.DeleteGroupLink(ctx, k.scope, k.actor, event)
	}
	if err != nil {
		return Result{}, err
	}
	return e.reply(k, "Group invite link updated securely."), nil
}
