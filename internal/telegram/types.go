// Package telegram owns Telegram wire types and the sole outbound Bot API adapter.
package telegram

import (
	"encoding/json"
	"groupmanager/internal/model"
	"time"
)

type Chat struct {
	ID          int64           `json:"id"`
	Type        string          `json:"type"`
	Title       string          `json:"title"`
	Username    string          `json:"username"`
	Permissions json.RawMessage `json:"permissions,omitempty"`
}
type File struct {
	ID       string `json:"file_id"`
	UniqueID string `json:"file_unique_id"`
}
type Sticker struct {
	ID       string `json:"file_id"`
	UniqueID string `json:"file_unique_id"`
	SetName  string `json:"set_name"`
	Emoji    string `json:"emoji"`
	Animated bool   `json:"is_animated"`
	Video    bool   `json:"is_video"`
}
type Message struct {
	ID               int64           `json:"message_id"`
	From             *model.User     `json:"from"`
	SenderChat       *Chat           `json:"sender_chat"`
	Chat             Chat            `json:"chat"`
	Date             int64           `json:"date"`
	Text             string          `json:"text"`
	Caption          string          `json:"caption"`
	Entities         []model.Entity  `json:"entities"`
	CaptionEntities  []model.Entity  `json:"caption_entities"`
	Reply            *Message        `json:"reply_to_message"`
	Photo            []File          `json:"photo"`
	Video            *File           `json:"video"`
	VideoNote        *File           `json:"video_note"`
	Animation        *File           `json:"animation"`
	Audio            *File           `json:"audio"`
	Voice            *File           `json:"voice"`
	Document         *File           `json:"document"`
	Sticker          *Sticker        `json:"sticker"`
	Contact          json.RawMessage `json:"contact"`
	Location         json.RawMessage `json:"location"`
	ForwardOrigin    json.RawMessage `json:"forward_origin"`
	ViaBot           *model.User     `json:"via_bot"`
	Markup           json.RawMessage `json:"reply_markup"`
	Game             json.RawMessage `json:"game"`
	Dice             json.RawMessage `json:"dice"`
	NewMembers       []model.User    `json:"new_chat_members"`
	LeftMember       *model.User     `json:"left_chat_member"`
	Pinned           *Message        `json:"pinned_message"`
	AutomaticForward bool            `json:"is_automatic_forward"`
	MigrateTo        int64           `json:"migrate_to_chat_id"`
	MigrateFrom      int64           `json:"migrate_from_chat_id"`
}
type Callback struct {
	ID      string     `json:"id"`
	From    model.User `json:"from"`
	Message *Message   `json:"message"`
	Data    string     `json:"data"`
}
type MemberStatus struct {
	User        model.User `json:"user"`
	Status      string     `json:"status"`
	CanDelete   bool       `json:"can_delete_messages"`
	CanRestrict bool       `json:"can_restrict_members"`
	CanInvite   bool       `json:"can_invite_users"`
	CanPin      bool       `json:"can_pin_messages"`
	CanChange   bool       `json:"can_change_info"`
	CanPromote  bool       `json:"can_promote_members"`
}
type MemberUpdate struct {
	Chat Chat         `json:"chat"`
	From model.User   `json:"from"`
	Date int64        `json:"date"`
	Old  MemberStatus `json:"old_chat_member"`
	New  MemberStatus `json:"new_chat_member"`
}
type Update struct {
	ID       int64         `json:"update_id"`
	Message  *Message      `json:"message"`
	Edited   *Message      `json:"edited_message"`
	Callback *Callback     `json:"callback_query"`
	MyMember *MemberUpdate `json:"my_chat_member"`
	Member   *MemberUpdate `json:"chat_member"`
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
	v := model.Message{Scope: model.Scope{BotID: bot, ChatID: m.Chat.ID}, UpdateID: u.ID, MessageID: m.ID, User: m.From, Date: time.Unix(m.Date, 0).UTC(), Text: m.Text, Caption: m.Caption, Entities: m.Entities, CaptionEntities: m.CaptionEntities, Edited: u.Edited != nil, Photo: len(m.Photo) > 0, Video: m.Video != nil, VideoNote: m.VideoNote != nil, Audio: m.Audio != nil, Voice: m.Voice != nil, Document: m.Document != nil, Animation: m.Animation != nil, Contact: len(m.Contact) > 0, Location: len(m.Location) > 0, Forward: len(m.ForwardOrigin) > 0, Inline: m.ViaBot != nil || len(m.Markup) > 0, Game: len(m.Game) > 0, Dice: len(m.Dice) > 0, NewMembers: m.NewMembers, IsAutomaticForward: m.AutomaticForward}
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
