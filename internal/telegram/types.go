// Package telegram owns Telegram wire types and the sole outbound Bot API adapter.
package telegram

import (
	"bytes"
	"encoding/json"
	"errors"
	"groupmanager/internal/model"
	"io"
	"time"
)

var (
	ErrInvalidUpdate         = errors.New("invalid telegram update")
	ErrMissingUpdateIdentity = errors.New("missing telegram update identity")
)

var minimalMarker = json.RawMessage("{}")

type Chat struct {
	ID          int64           `json:"id"`
	Type        string          `json:"type,omitempty"`
	Title       string          `json:"title,omitempty"`
	Username    string          `json:"username,omitempty"`
	Permissions json.RawMessage `json:"permissions,omitempty"`
}
type File struct {
	ID       string `json:"file_id"`
	UniqueID string `json:"file_unique_id,omitempty"`
}
type Sticker struct {
	ID       string `json:"file_id"`
	UniqueID string `json:"file_unique_id,omitempty"`
	SetName  string `json:"set_name,omitempty"`
	Emoji    string `json:"emoji,omitempty"`
	Animated bool   `json:"is_animated,omitempty"`
	Video    bool   `json:"is_video,omitempty"`
}
type Message struct {
	ID               int64           `json:"message_id,omitempty"`
	From             *model.User     `json:"from,omitempty"`
	SenderChat       *Chat           `json:"sender_chat,omitempty"`
	Chat             Chat            `json:"chat"`
	Date             int64           `json:"date,omitempty"`
	Text             string          `json:"text,omitempty"`
	Caption          string          `json:"caption,omitempty"`
	Entities         []model.Entity  `json:"entities,omitempty"`
	CaptionEntities  []model.Entity  `json:"caption_entities,omitempty"`
	Reply            *Message        `json:"reply_to_message,omitempty"`
	Photo            []File          `json:"photo,omitempty"`
	Video            *File           `json:"video,omitempty"`
	VideoNote        *File           `json:"video_note,omitempty"`
	Animation        *File           `json:"animation,omitempty"`
	Audio            *File           `json:"audio,omitempty"`
	Voice            *File           `json:"voice,omitempty"`
	Document         *File           `json:"document,omitempty"`
	Sticker          *Sticker        `json:"sticker,omitempty"`
	Contact          json.RawMessage `json:"contact,omitempty"`
	Location         json.RawMessage `json:"location,omitempty"`
	ForwardOrigin    json.RawMessage `json:"forward_origin,omitempty"`
	ViaBot           *model.User     `json:"via_bot,omitempty"`
	Markup           json.RawMessage `json:"reply_markup,omitempty"`
	Game             json.RawMessage `json:"game,omitempty"`
	Dice             json.RawMessage `json:"dice,omitempty"`
	NewMembers       []model.User    `json:"new_chat_members,omitempty"`
	LeftMember       *model.User     `json:"left_chat_member,omitempty"`
	Pinned           *Message        `json:"pinned_message,omitempty"`
	AutomaticForward bool            `json:"is_automatic_forward,omitempty"`
	MigrateTo        int64           `json:"migrate_to_chat_id,omitempty"`
	MigrateFrom      int64           `json:"migrate_from_chat_id,omitempty"`
}
type Callback struct {
	ID      string     `json:"id,omitempty"`
	From    model.User `json:"from"`
	Message *Message   `json:"message,omitempty"`
	Data    string     `json:"data,omitempty"`
}
type MemberStatus struct {
	User        model.User `json:"user"`
	Status      string     `json:"status,omitempty"`
	CanDelete   bool       `json:"can_delete_messages,omitempty"`
	CanRestrict bool       `json:"can_restrict_members,omitempty"`
	CanInvite   bool       `json:"can_invite_users,omitempty"`
	CanPin      bool       `json:"can_pin_messages,omitempty"`
	CanChange   bool       `json:"can_change_info,omitempty"`
	CanPromote  bool       `json:"can_promote_members,omitempty"`
}
type MemberUpdate struct {
	Chat Chat         `json:"chat"`
	From model.User   `json:"from"`
	Date int64        `json:"date,omitempty"`
	Old  MemberStatus `json:"old_chat_member"`
	New  MemberStatus `json:"new_chat_member"`
}
type Update struct {
	ID       int64         `json:"update_id"`
	Message  *Message      `json:"message,omitempty"`
	Edited   *Message      `json:"edited_message,omitempty"`
	Callback *Callback     `json:"callback_query,omitempty"`
	MyMember *MemberUpdate `json:"my_chat_member,omitempty"`
	Member   *MemberUpdate `json:"chat_member,omitempty"`
}

type rawUpdate struct {
	ID       *int64        `json:"update_id"`
	Message  *Message      `json:"message,omitempty"`
	Edited   *Message      `json:"edited_message,omitempty"`
	Callback *Callback     `json:"callback_query,omitempty"`
	MyMember *MemberUpdate `json:"my_chat_member,omitempty"`
	Member   *MemberUpdate `json:"chat_member,omitempty"`
}

// ParseUpdate strictly parses a single Telegram JSON update object, validates
// update_id presence and bounds, rejects conflicting top-level update kinds or
// trailing tokens, and returns a minimized JSON payload containing only fields
// needed to recover and process the update.
func ParseUpdate(raw []byte) (Update, []byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Update{}, nil, ErrInvalidUpdate
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var wire rawUpdate
	if err := dec.Decode(&wire); err != nil {
		return Update{}, nil, ErrInvalidUpdate
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return Update{}, nil, ErrInvalidUpdate
	}
	if wire.ID == nil {
		return Update{}, nil, ErrMissingUpdateIdentity
	}
	if *wire.ID < 0 {
		return Update{}, nil, ErrInvalidUpdate
	}
	u := Update{
		ID:       *wire.ID,
		Message:  wire.Message,
		Edited:   wire.Edited,
		Callback: wire.Callback,
		MyMember: wire.MyMember,
		Member:   wire.Member,
	}
	kinds := 0
	if u.Message != nil {
		kinds++
	}
	if u.Edited != nil {
		kinds++
	}
	if u.Callback != nil {
		kinds++
	}
	if u.MyMember != nil {
		kinds++
	}
	if u.Member != nil {
		kinds++
	}
	if kinds > 1 {
		return Update{}, nil, ErrInvalidUpdate
	}
	u.minimize()
	minimized, err := json.Marshal(u)
	if err != nil {
		return Update{}, nil, ErrInvalidUpdate
	}
	return u, minimized, nil
}

func (u *Update) minimize() {
	if u == nil {
		return
	}
	minimizeMessage(u.Message)
	minimizeMessage(u.Edited)
	if u.Callback != nil {
		minimizeMessage(u.Callback.Message)
	}
	if u.MyMember != nil && !presentJSON(u.MyMember.Chat.Permissions) {
		u.MyMember.Chat.Permissions = nil
	}
	if u.Member != nil && !presentJSON(u.Member.Chat.Permissions) {
		u.Member.Chat.Permissions = nil
	}
}

func minimizeMessage(m *Message) {
	if m == nil {
		return
	}
	if !presentJSON(m.Chat.Permissions) {
		m.Chat.Permissions = nil
	}
	if m.SenderChat != nil && !presentJSON(m.SenderChat.Permissions) {
		m.SenderChat.Permissions = nil
	}
	m.Contact = minimizePresence(m.Contact)
	m.Location = minimizePresence(m.Location)
	m.ForwardOrigin = minimizePresence(m.ForwardOrigin)
	m.Markup = minimizePresence(m.Markup)
	m.Game = minimizePresence(m.Game)
	m.Dice = minimizePresence(m.Dice)
	minimizeMessage(m.Reply)
	minimizeMessage(m.Pinned)
}

func minimizePresence(raw json.RawMessage) json.RawMessage {
	if !presentJSON(raw) {
		return nil
	}
	return minimalMarker
}

func presentJSON(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && !bytes.Equal(b, []byte("null"))
}

func (u Update) Type() string {
	switch {
	case u.Message != nil:
		return "MESSAGE"
	case u.Edited != nil:
		return "EDITED_MESSAGE"
	case u.Callback != nil:
		return "CALLBACK_QUERY"
	case u.MyMember != nil:
		return "MY_CHAT_MEMBER"
	case u.Member != nil:
		return "CHAT_MEMBER"
	default:
		return "UPDATE"
	}
}

func (u Update) EffectiveMessage() *Message {
	if u.Message != nil {
		return u.Message
	}
	if u.Edited != nil {
		return u.Edited
	}
	if u.Callback != nil {
		return u.Callback.Message
	}
	return nil
}
func (u Update) ChatID() int64 {
	if m := u.EffectiveMessage(); m != nil {
		return m.Chat.ID
	}
	if u.MyMember != nil {
		return u.MyMember.Chat.ID
	}
	if u.Member != nil {
		return u.Member.Chat.ID
	}
	return 0
}
func Normalize(bot int64, u Update) (model.Message, bool) {
	m := u.EffectiveMessage()
	if m == nil || u.Callback != nil {
		return model.Message{}, false
	}
	v := model.Message{
		Scope:              model.Scope{BotID: bot, ChatID: m.Chat.ID},
		UpdateID:           u.ID,
		MessageID:          m.ID,
		User:               m.From,
		Text:               m.Text,
		Caption:            m.Caption,
		Entities:           m.Entities,
		CaptionEntities:    m.CaptionEntities,
		Edited:             u.Edited != nil,
		Photo:              len(m.Photo) > 0,
		Video:              m.Video != nil,
		VideoNote:          m.VideoNote != nil,
		Audio:              m.Audio != nil,
		Voice:              m.Voice != nil,
		Document:           m.Document != nil,
		Animation:          m.Animation != nil,
		Contact:            presentJSON(m.Contact),
		Location:           presentJSON(m.Location),
		Forward:            presentJSON(m.ForwardOrigin),
		Inline:             m.ViaBot != nil || presentJSON(m.Markup),
		Game:               presentJSON(m.Game),
		Dice:               presentJSON(m.Dice),
		NewMembers:         m.NewMembers,
		IsAutomaticForward: m.AutomaticForward,
	}
	if m.Date > 0 {
		v.Date = time.Unix(m.Date, 0).UTC()
	}
	if m.From != nil {
		v.UserID = m.From.ID
	}
	if m.SenderChat != nil {
		v.SenderChatID = m.SenderChat.ID
	}
	if m.Sticker != nil {
		v.Sticker = true
		v.AnimatedSticker = m.Sticker.Animated || m.Sticker.Video
	}
	if m.Pinned != nil {
		v.PinnedMessageID = m.Pinned.ID
	}
	v.Service = len(m.NewMembers) > 0 || m.LeftMember != nil || m.Pinned != nil || m.MigrateTo != 0 || m.MigrateFrom != 0
	return v, true
}
func (m Message) Media() (method, field, id string) {
	switch {
	case len(m.Photo) > 0:
		return "sendPhoto", "photo", m.Photo[len(m.Photo)-1].ID
	case m.Video != nil:
		return "sendVideo", "video", m.Video.ID
	case m.VideoNote != nil:
		return "sendVideoNote", "video_note", m.VideoNote.ID
	case m.Animation != nil:
		return "sendAnimation", "animation", m.Animation.ID
	case m.Audio != nil:
		return "sendAudio", "audio", m.Audio.ID
	case m.Voice != nil:
		return "sendVoice", "voice", m.Voice.ID
	case m.Document != nil:
		return "sendDocument", "document", m.Document.ID
	case m.Sticker != nil:
		return "sendSticker", "sticker", m.Sticker.ID
	}
	return "", "", ""
}
