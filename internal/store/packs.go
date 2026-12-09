package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
)

var (
	ErrPackInput   = errors.New("sticker pack request is invalid or the pack is not owned by this user")
	ErrPackPending = errors.New("sticker pack has an unfinished or unknown operation")
	packName       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
)

type StickerSpec struct {
	FileID, UniqueID, Format, Emoji string
	Photo                           bool
}
type Pack struct{ ID, Name, Title, Status string }

func (t *Tx) validatePackAction(ctx context.Context, a Action, p map[string]json.RawMessage) error {
	op := map[string]string{"createNewStickerSet": "CREATE", "addStickerToSet": "ADD", "deleteStickerFromSet": "DELETE_STICKER", "deleteStickerSet": "DELETE_PACK"}[a.Method]
	if op == "" {
		if _, ok := p["_pack_id"]; ok {
			return ErrPackInput
		}
		return nil
	}
	var id, operation, name string
	if json.Unmarshal(p["_pack_id"], &id) != nil || json.Unmarshal(p["_pack_operation"], &operation) != nil || id == "" || operation != op || a.UserID <= 0 {
		return ErrPackInput
	}
	if (op == "CREATE" || op == "ADD") && a.SafeRetry {
		return ErrPackInput
	}
	if err := t.conn.QueryRow(ctx, "SELECT telegram_set_name FROM engagement.sticker_packs WHERE pack_id=$1::uuid AND bot_id=$2 AND owner_user_id=$3", id, a.BotID, a.UserID).Scan(&name); err != nil {
		return ErrPackInput
	}
	if op != "DELETE_STICKER" {
		var target string
		if json.Unmarshal(p["name"], &target) != nil || target != name {
			return ErrPackInput
		}
	}
	return nil
}

func (s *Store) ListPacks(ctx context.Context, botID, userID int64) ([]Pack, error) {
	if s == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if botID <= 0 || botID != s.BotID || userID <= 0 {
		return nil, ErrPackInput
	}
	if s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	rows, err := s.Pool.Query(ctx, "SELECT pack_id::text,telegram_set_name,title,status FROM engagement.sticker_packs WHERE bot_id=$1 AND owner_user_id=$2 ORDER BY created_at DESC", botID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Pack{}
	for rows.Next() {
		var p Pack
		if err = rows.Scan(&p.ID, &p.Name, &p.Title, &p.Status); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RequestPackOperation owns only the caller's bot-wide pack. Fresh scoped
// entertainment authority and durable Telegram intent commit in one transaction.
func (s *Store) RequestPackOperation(ctx context.Context, sc model.Scope, actor int64, eventKey, operation, setName string, spec StickerSpec) ([]Action, error) {
	if s == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	if !sc.Valid() || sc.ChatID >= 0 || sc.BotID != s.BotID || actor <= 0 || eventKey == "" {
		return nil, ErrPackInput
	}
	if s.Pool == nil {
		return nil, errors.New("PostgreSQL pool not initialized")
	}
	var actions []Action
	err := s.InTx(ctx, func(t *Tx) error {
		var revision int64
		if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&revision); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		p, err := loadPolicy(ctx, t.conn, sc)
		if err != nil {
			return err
		}
		snap, err := checker.Compile(p)
		if err != nil {
			return err
		}
		if snap.Role(sc, actor, time.Now().UTC()) != "VIP" && !snap.Authorize(sc, actor, "USE_ENTERTAINMENT", time.Now().UTC()) {
			return ErrPackInput
		}
		var exists bool
		err = t.conn.QueryRow(ctx, "SELECT true FROM runtime.command_receipts WHERE bot_id=$1 AND chat_id=$2 AND event_key=$3", sc.BotID, sc.ChatID, eventKey).Scan(&exists)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err = t.conn.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", fmt.Sprintf("pack:%d:%d", sc.BotID, actor)); err != nil {
			return err
		}
		if err = t.UpsertUser(ctx, model.User{ID: actor}); err != nil {
			return err
		}
		var pack Pack
		if operation != "CREATE" {
			query := "SELECT pack_id::text,telegram_set_name,title,status FROM engagement.sticker_packs WHERE bot_id=$1 AND owner_user_id=$2 AND status NOT IN ('DISABLED','FAILED')"
			args := []any{sc.BotID, actor}
			if operation == "ADD" {
				query += " ORDER BY created_at DESC LIMIT 1 FOR UPDATE"
			} else {
				query += " AND telegram_set_name=$3 ORDER BY created_at DESC LIMIT 1 FOR UPDATE"
				args = append(args, setName)
			}
			err = t.conn.QueryRow(ctx, query, args...).Scan(&pack.ID, &pack.Name, &pack.Title, &pack.Status)
			if errors.Is(err, pgx.ErrNoRows) && operation == "ADD" {
				operation = "CREATE"
			} else if errors.Is(err, pgx.ErrNoRows) {
				return ErrPackInput
			} else if err != nil {
				return err
			}
		}
		if operation == "CREATE" || operation == "ADD" {
			if spec.FileID == "" || (!spec.Photo && spec.UniqueID == "") || spec.Emoji == "" {
				return ErrPackInput
			}
			if spec.Format == "" {
				spec.Format = "static"
			}
			if spec.Format != "static" && spec.Format != "animated" && spec.Format != "video" {
				return ErrPackInput
			}
		}
		if operation == "CREATE" {
			if !packName.MatchString(setName) {
				return ErrPackInput
			}
			pack.Name = setName
			pack.Title = fmt.Sprintf("Stickers %d", actor)
			pack.Status = "CREATING"
			err = t.conn.QueryRow(ctx, "INSERT INTO engagement.sticker_packs(bot_id,owner_user_id,telegram_set_name,title,status) VALUES($1,$2,$3,$4,'CREATING') ON CONFLICT(telegram_set_name) DO NOTHING RETURNING pack_id::text", sc.BotID, actor, pack.Name, pack.Title).Scan(&pack.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrPackInput
			}
			if err != nil {
				return err
			}
		} else {
			if pack.Status != "ACTIVE" {
				return ErrPackPending
			}
			var pending bool
			if err = t.conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM telegram.action_jobs WHERE bot_id=$1 AND payload->>'_pack_id'=$2 AND status IN ('PENDING','PROCESSING','RETRYABLE_FAILURE','UNKNOWN'))", sc.BotID, pack.ID).Scan(&pending); err != nil {
				return err
			}
			if pending {
				return ErrPackPending
			}
		}
		method := ""
		body := map[string]any{"_pack_id": pack.ID, "_pack_operation": operation, "_source_file_id": spec.FileID, "_source_unique_id": spec.UniqueID, "_source_emoji": spec.Emoji, "_source_photo": spec.Photo}
		inputSticker := map[string]any{"sticker": spec.FileID, "format": spec.Format, "emoji_list": []string{spec.Emoji}, "_source_photo": spec.Photo}
		safe := false
		switch operation {
		case "CREATE":
			method = "createNewStickerSet"
			body["user_id"] = actor
			body["name"] = pack.Name
			body["title"] = pack.Title
			body["stickers"] = []any{inputSticker}
		case "ADD":
			method = "addStickerToSet"
			body["user_id"] = actor
			body["name"] = pack.Name
			body["sticker"] = inputSticker
		case "DELETE_STICKER":
			if spec.FileID == "" || spec.UniqueID == "" {
				return ErrPackInput
			}
			var ownedFile string
			if err = t.conn.QueryRow(ctx, "SELECT telegram_file_id FROM engagement.sticker_pack_items WHERE pack_id=$1::uuid AND file_unique_id=$2", pack.ID, spec.UniqueID).Scan(&ownedFile); errors.Is(err, pgx.ErrNoRows) {
				return ErrPackInput
			} else if err != nil {
				return err
			}
			method = "deleteStickerFromSet"
			body["sticker"] = ownedFile
			safe = true
		case "DELETE_PACK":
			method = "deleteStickerSet"
			body["name"] = pack.Name
			safe = true
			if _, err = t.conn.Exec(ctx, "UPDATE engagement.sticker_packs SET status='DELETING',updated_at=now() WHERE pack_id=$1::uuid", pack.ID); err != nil {
				return err
			}
		default:
			return ErrPackInput
		}
		payload, _ := json.Marshal(body)
		a := Action{Scope: sc, UserID: actor, Method: method, Payload: payload, SafeRetry: safe, IdempotencyKey: fmt.Sprintf("pack:%d:%d:%s", sc.BotID, actor, eventKey)}
		if err = t.EnqueueAction(ctx, a); err != nil {
			return err
		}
		actions = append(actions, a)
		if _, err = t.conn.Exec(ctx, "INSERT INTO runtime.command_receipts(bot_id,chat_id,event_key,revision) VALUES($1,$2,$3,$4)", sc.BotID, sc.ChatID, eventKey, revision); err != nil {
			return err
		}
		return t.Audit(ctx, sc, actor, "STICKER_PACK_"+operation, "QUEUED", nil)
	})
	return actions, err
}

func (t *Tx) finishPackOperation(ctx context.Context, a Action, result ActionOutcome) error {
	var m struct {
		ID        string `json:"_pack_id"`
		Operation string `json:"_pack_operation"`
		FileID    string `json:"_source_file_id"`
		UniqueID  string `json:"_source_unique_id"`
		Emoji     string `json:"_source_emoji"`
		Photo     bool   `json:"_source_photo"`
	}
	if err := json.Unmarshal(a.Payload, &m); err != nil {
		return err
	}
	if m.ID == "" {
		return nil
	}
	var status string
	if err := t.conn.QueryRow(ctx, "SELECT status FROM engagement.sticker_packs WHERE pack_id=$1::uuid AND bot_id=$2 AND owner_user_id=$3 FOR UPDATE", m.ID, a.BotID, a.UserID).Scan(&status); err != nil {
		return err
	}
	if result.Status == "UNKNOWN" {
		status = "UNKNOWN"
	} else if result.Status == "PERMANENT_FAILURE" {
		if m.Operation == "CREATE" {
			status = "FAILED"
		} else {
			status = "ACTIVE"
		}
	} else if result.Status == "SUCCEEDED" {
		switch m.Operation {
		case "CREATE", "ADD":
			if result.StickerFileID != "" {
				m.FileID = result.StickerFileID
			}
			if result.StickerUniqueID != "" {
				m.UniqueID = result.StickerUniqueID
			}
			if m.FileID == "" || m.UniqueID == "" || (m.Photo && (result.StickerFileID == "" || result.StickerUniqueID == "")) {
				return errors.New("confirmed sticker operation lacks uploaded file identity")
			}
			if _, err := t.conn.Exec(ctx, "INSERT INTO engagement.sticker_pack_items(pack_id,telegram_file_id,file_unique_id,emoji,position) VALUES($1::uuid,$2,$3,$4,(SELECT coalesce(max(position),-1)+1 FROM engagement.sticker_pack_items WHERE pack_id=$1::uuid)) ON CONFLICT(pack_id,file_unique_id) DO NOTHING", m.ID, m.FileID, m.UniqueID, m.Emoji); err != nil {
				return err
			}
			status = "ACTIVE"
		case "DELETE_STICKER":
			if _, err := t.conn.Exec(ctx, "DELETE FROM engagement.sticker_pack_items WHERE pack_id=$1::uuid AND file_unique_id=$2", m.ID, m.UniqueID); err != nil {
				return err
			}
			status = "ACTIVE"
		case "DELETE_PACK":
			status = "DISABLED"
		default:
			return ErrPackInput
		}
	}
	_, err := t.conn.Exec(ctx, "UPDATE engagement.sticker_packs SET status=$2,updated_at=now() WHERE pack_id=$1::uuid", m.ID, status)
	if err != nil {
		return err
	}
	return t.Audit(ctx, a.Scope, a.UserID, "STICKER_PACK_"+m.Operation, result.Status, nil)
}
