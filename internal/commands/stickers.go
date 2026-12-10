package commands

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"groupmanager/internal/model"
	"groupmanager/internal/store"
)

func packName(bot, user, update int64, username string) (string, error) {
	if len(username) < 5 || len(username) > 32 {
		return "", fmt.Errorf("bot username is invalid")
	}
	for _, r := range username {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return "", fmt.Errorf("bot username is invalid")
		}
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%d", bot, user, update)))
	return fmt.Sprintf("tgm_%x_by_%s", hash[:12], username), nil
}
func (e *Engine) stickerCommand(ctx context.Context, k commandContext) (Result, error) {
	if _, err := e.read(ctx, k, "USE_ENTERTAINMENT"); err != nil {
		return e.deniedOrError(ctx, k, err)
	}
	if len(k.c.Args) > 0 {
		return e.reply(k, "This sticker command takes no arguments; use the documented replied-to photo or sticker."), nil
	}
	if k.c.Name == "packlist" {
		packs, err := e.Store.ListPacks(ctx, e.BotID, k.actor)
		if err != nil {
			return Result{}, err
		}
		lines := []string{"Your sticker packs:"}
		for _, pack := range packs {
			text := pack.Title + " [" + pack.Status + "]"
			if pack.Status == "ACTIVE" {
				text += "\nhttps://t.me/addstickers/" + pack.Name
			}
			lines = append(lines, text)
		}
		if len(packs) == 0 {
			lines = append(lines, "No sticker packs saved. Reply to a sticker and send CreatePack, or reply to a photo/sticker and send AddSticker.")
		}
		return e.reply(k, strings.Join(lines, "\n")), nil
	}
	reply := k.m.Reply
	if reply == nil {
		return e.reply(k, "Reply to a photo or sticker for AddSticker; CreatePack, DelSticker and DelPack require a replied-to sticker."), nil
	}
	spec := store.StickerSpec{Emoji: "🙂", Format: "static"}
	setName := ""
	if reply.Sticker != nil {
		spec.FileID = reply.Sticker.ID
		spec.UniqueID = reply.Sticker.UniqueID
		if reply.Sticker.Emoji != "" {
			spec.Emoji = reply.Sticker.Emoji
		}
		if reply.Sticker.Animated {
			spec.Format = "animated"
		} else if reply.Sticker.Video {
			spec.Format = "video"
		}
		setName = reply.Sticker.SetName
	} else if k.c.Name == "addsticker" && len(reply.Photo) > 0 {
		photo := reply.Photo[len(reply.Photo)-1]
		spec.FileID = photo.ID
		spec.UniqueID = photo.UniqueID
		spec.Photo = true
	} else {
		return e.reply(k, "This operation requires a replied-to sticker. AddSticker also accepts a photo."), nil
	}
	if spec.FileID == "" || spec.UniqueID == "" {
		return e.reply(k, "Telegram did not provide a complete sticker or photo identity."), nil
	}
	operation := map[string]string{"addsticker": "ADD", "createpack": "CREATE", "delsticker": "DELETE_STICKER", "delpack": "DELETE_PACK"}[k.c.Name]
	if operation == "ADD" || operation == "CREATE" {
		if e.Telegram == nil {
			return e.reply(k, "Telegram could not verify this bot's identity for sticker pack creation."), nil
		}
		var me model.User
		if err := e.Telegram.Get(ctx, "getMe", map[string]any{}, &me); err != nil || me.ID != e.BotID || !me.IsBot {
			return e.reply(k, "Telegram could not verify this bot's identity for sticker pack creation."), nil
		}
		var err error
		setName, err = packName(e.BotID, k.actor, k.u.ID, me.Username)
		if err != nil {
			return e.reply(k, "Telegram did not provide a usable bot username for sticker packs."), nil
		}
	} else if setName == "" {
		return e.reply(k, "Reply to a sticker from one of your bot-created packs."), nil
	}
	actor := model.User{ID: k.actor}
	if k.m.From != nil && k.m.From.ID == k.actor {
		actor = *k.m.From
	}
	if err := e.Store.UpsertUser(ctx, actor); err != nil {
		return Result{}, err
	}
	_, err := e.Store.RequestPackOperation(ctx, k.scope, k.actor, fmt.Sprintf("pack:%d:%d", e.BotID, k.u.ID), operation, setName, spec)
	if errors.Is(err, store.ErrPackPending) {
		return e.reply(k, "This pack has a pending or uncertain Telegram operation. Check PackList; an uncertain operation needs operator reconciliation before more changes."), nil
	}
	if errors.Is(err, store.ErrPackInput) {
		return e.reply(k, "This sticker pack request is invalid or the pack is not owned by your account. Reply to a sticker from a pack created through this bot."), nil
	}
	if err != nil {
		return Result{}, err
	}
	return e.reply(k, "Sticker pack request durably queued. PackList shows its status after Telegram confirms it."), nil
}
