package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"groupmanager/internal/model"
)

var ErrEncryptionUnavailable = errors.New("invite link encryption is not configured")

// SetEncryptionKey is startup-only and copies the key into an immutable cipher.
func (s *Store) SetEncryptionKey(key []byte) error {
	if s == nil {
		return errors.New("store not initialized")
	}
	if len(key) != 32 {
		return errors.New("encryption key must contain 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return errors.New("encryption initialization failed")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return errors.New("encryption initialization failed")
	}
	s.cryptoMu.Lock()
	defer s.cryptoMu.Unlock()
	if s.encryption != nil {
		return ErrConflict
	}
	s.encryption = aead
	return nil
}

func (s *Store) getEncryption() cipher.AEAD {
	if s == nil {
		return nil
	}
	s.cryptoMu.RLock()
	defer s.cryptoMu.RUnlock()
	return s.encryption
}

func (s *Store) EncryptionEnabled() bool { return s.getEncryption() != nil }

func linkAAD(sc model.Scope) []byte {
	return []byte(fmt.Sprintf("tgm-group-link:v1:%d:%d", sc.BotID, sc.ChatID))
}

func encryptLink(aead cipher.AEAD, sc model.Scope, text string) ([]byte, error) {
	if aead == nil {
		return nil, ErrEncryptionUnavailable
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.New("secure encryption randomness unavailable")
	}
	return aead.Seal(append([]byte("TGL1"), nonce...), nonce, []byte(text), linkAAD(sc)), nil
}

func decryptLink(aead cipher.AEAD, sc model.Scope, encrypted []byte) (string, error) {
	if aead == nil {
		return "", ErrEncryptionUnavailable
	}
	if len(encrypted) < 4+aead.NonceSize()+aead.Overhead() || string(encrypted[:4]) != "TGL1" {
		return "", errors.New("unsupported invite link encryption format")
	}
	plain, err := aead.Open(nil, encrypted[4:4+aead.NonceSize()], encrypted[4+aead.NonceSize():], linkAAD(sc))
	if err != nil {
		return "", errors.New("invite link authentication failed")
	}
	return string(plain), nil
}

func validGroupLink(link string) bool {
	if len(link) == 0 || len(link) > 2048 || strings.ContainsAny(link, " \t\r\n") {
		return false
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return (u.Host == "t.me" || u.Host == "telegram.me") && strings.Trim(u.Path, "/") != ""
}

func (t *Tx) authorizeLink(ctx context.Context, sc model.Scope, actor int64) (int64, error) {
	if !sc.Valid() || sc.ChatID >= 0 || actor <= 0 || (t.botID > 0 && sc.BotID != t.botID) {
		return 0, errors.New("invalid invite link scope")
	}
	var revision int64
	if err := t.conn.QueryRow(ctx, "SELECT current_revision FROM runtime.group_policy_heads WHERE bot_id=$1 AND chat_id=$2 FOR UPDATE", sc.BotID, sc.ChatID).Scan(&revision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	p, err := loadPolicy(ctx, t.conn, sc)
	if err != nil {
		return 0, err
	}
	return revision, authorizeModeration(p, actor, 0, "MANAGE_ENGAGEMENT")
}

func (t *Tx) setGroupLink(ctx context.Context, sc model.Scope, actor int64, link string) error {
	if !validGroupLink(link) {
		return errors.New("invalid Telegram group link")
	}
	encrypted, err := encryptLink(t.encryption, sc, link)
	if err != nil {
		return err
	}
	if _, err = t.conn.Exec(ctx, "UPDATE engagement.group_links SET revoked_at=now(),is_primary=false WHERE bot_id=$1 AND chat_id=$2 AND is_primary AND revoked_at IS NULL", sc.BotID, sc.ChatID); err != nil {
		return err
	}
	_, err = t.conn.Exec(ctx, "INSERT INTO engagement.group_links(bot_id,chat_id,link_type,encrypted_invite_link,is_primary,created_by) VALUES($1,$2,'INVITE',$3,true,$4)", sc.BotID, sc.ChatID, encrypted, actor)
	return err
}

func (s *Store) SetGroupLink(ctx context.Context, sc model.Scope, actor int64, eventKey, link string) error {
	if eventKey == "" {
		return errors.New("invite link event key required")
	}
	return s.InTx(ctx, func(t *Tx) error {
		revision, err := t.authorizeLink(ctx, sc, actor)
		if err != nil {
			return err
		}
		tag, err := t.conn.Exec(ctx, "INSERT INTO runtime.command_receipts(bot_id,chat_id,event_key,revision) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", sc.BotID, sc.ChatID, eventKey, revision)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if err = t.setGroupLink(ctx, sc, actor, link); err != nil {
			return err
		}
		return t.Audit(ctx, sc, actor, "GROUP_LINK_SET", "SUCCESS", nil)
	})
}

func (s *Store) GetGroupLink(ctx context.Context, sc model.Scope, actor int64) (string, error) {
	var link string
	err := s.InTx(ctx, func(t *Tx) error {
		if _, err := t.authorizeLink(ctx, sc, actor); err != nil {
			return err
		}
		var encrypted []byte
		err := t.conn.QueryRow(ctx, "SELECT encrypted_invite_link FROM engagement.group_links WHERE bot_id=$1 AND chat_id=$2 AND is_primary AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())", sc.BotID, sc.ChatID).Scan(&encrypted)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err == nil {
			link, err = decryptLink(t.encryption, sc, encrypted)
		}
		return err
	})
	return link, err
}

func (s *Store) DeleteGroupLink(ctx context.Context, sc model.Scope, actor int64, eventKey string) error {
	if eventKey == "" {
		return errors.New("invite link event key required")
	}
	return s.InTx(ctx, func(t *Tx) error {
		revision, err := t.authorizeLink(ctx, sc, actor)
		if err != nil {
			return err
		}
		tag, err := t.conn.Exec(ctx, "INSERT INTO runtime.command_receipts(bot_id,chat_id,event_key,revision) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", sc.BotID, sc.ChatID, eventKey, revision)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if _, err = t.conn.Exec(ctx, "UPDATE engagement.group_links SET revoked_at=now(),is_primary=false WHERE bot_id=$1 AND chat_id=$2 AND revoked_at IS NULL", sc.BotID, sc.ChatID); err != nil {
			return err
		}
		return t.Audit(ctx, sc, actor, "GROUP_LINK_DELETED", "SUCCESS", nil)
	})
}

func (s *Store) ActiveGroupLink(ctx context.Context, sc model.Scope) (string, error) {
	if s == nil {
		return "", errors.New("PostgreSQL pool not initialized")
	}
	if err := s.validScope(sc); err != nil {
		return "", err
	}
	if s.Pool == nil {
		return "", errors.New("PostgreSQL pool not initialized")
	}
	var encrypted []byte
	err := s.Pool.QueryRow(ctx, "SELECT encrypted_invite_link FROM engagement.group_links WHERE bot_id=$1 AND chat_id=$2 AND is_primary AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())", sc.BotID, sc.ChatID).Scan(&encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return decryptLink(s.getEncryption(), sc, encrypted)
}

func containsSensitiveInviteLink(text string) bool {
	return strings.Contains(text, "https://t.me/+") || strings.Contains(text, "https://t.me/joinchat/") || strings.Contains(text, "https://telegram.me/+") || strings.Contains(text, "https://telegram.me/joinchat/")
}

func (t *Tx) hydrateAction(a *Action) error {
	var p map[string]json.RawMessage
	if err := json.Unmarshal(a.Payload, &p); err != nil {
		return err
	}
	changed := false
	for _, pair := range [2][2]string{{"text", "_encrypted_text"}, {"caption", "_encrypted_caption"}} {
		raw, ok := p[pair[1]]
		if !ok {
			continue
		}
		var encrypted []byte
		if err := json.Unmarshal(raw, &encrypted); err != nil {
			return errors.New("invalid encrypted outbound text")
		}
		text, err := decryptLink(t.encryption, a.Scope, encrypted)
		if err != nil {
			return err
		}
		p[pair[0]], _ = json.Marshal(text)
		delete(p, pair[1])
		changed = true
	}
	if changed {
		a.Payload, _ = json.Marshal(p)
	}
	return nil
}

func (t *Tx) protectActionText(a *Action) error {
	var p map[string]json.RawMessage
	if err := json.Unmarshal(a.Payload, &p); err != nil {
		return err
	}
	changed := false
	for _, pair := range [2][2]string{{"text", "_encrypted_text"}, {"caption", "_encrypted_caption"}} {
		var text string
		if raw, ok := p[pair[0]]; ok && json.Unmarshal(raw, &text) == nil && containsSensitiveInviteLink(text) {
			encrypted, err := encryptLink(t.encryption, a.Scope, text)
			if err != nil {
				return err
			}
			p[pair[1]], _ = json.Marshal(encrypted)
			delete(p, pair[0])
			changed = true
		}
	}
	if changed {
		a.Payload, _ = json.Marshal(p)
	}
	return nil
}
