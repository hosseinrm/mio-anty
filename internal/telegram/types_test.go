package telegram

import (
	"bytes"
	"encoding/json"
	"errors"
	"groupmanager/internal/model"
	"strings"
	"testing"
	"time"
)

func TestParseUpdateAndMinimization(t *testing.T) {
	t.Run("strips unknown bloat and sensitive raw presence fields while preserving processing fields", func(t *testing.T) {
		raw := []byte(`{
			"update_id": 42,
			"extra_unneeded_top_level": {"large": "ignored"},
			"message": {
				"message_id": 101,
				"date": 1733780000,
				"chat": {"id": -10012345, "type": "supergroup", "title": "Ops", "permissions": null, "extra_chat": true},
				"from": {"id": 9001, "username": "alice", "first_name": "Alice", "language_code": "en"},
				"text": "hello world",
				"contact": {"phone_number": "+15551234567", "first_name": "Private", "vcard": "BEGIN:VCARD"},
				"location": {"latitude": 37.7749, "longitude": -122.4194},
				"forward_origin": {"type": "user", "date": 1733770000, "sender_user": {"id": 77}},
				"reply_markup": {"inline_keyboard": [[{"text": "Click", "url": "https://example.com"}]]},
				"game": null,
				"dice": null,
				"reply_to_message": {
					"message_id": 99,
					"chat": {"id": -10012345, "type": "supergroup"},
					"contact": {"phone_number": "+19998887777"}
				}
			}
		}`)

		u, minimized, err := ParseUpdate(raw)
		if err != nil {
			t.Fatalf("ParseUpdate unexpected error: %v", err)
		}
		if u.ID != 42 || u.Type() != "MESSAGE" || u.ChatID() != -10012345 {
			t.Fatalf("parsed identity mismatch: id=%d type=%s chat=%d", u.ID, u.Type(), u.ChatID())
		}
		if !json.Valid(minimized) {
			t.Fatalf("minimized payload is not valid JSON: %s", string(minimized))
		}
		s := string(minimized)
		for _, forbidden := range []string{"extra_unneeded_top_level", "extra_chat", "language_code", "+15551234567", "+19998887777", "BEGIN:VCARD", "37.7749", "inline_keyboard", `"game"`, `"dice"`, `"permissions"`} {
			if strings.Contains(s, forbidden) {
				t.Fatalf("minimized payload retained forbidden token %q: %s", forbidden, s)
			}
		}

		// Round-trip minimized payload and confirm Normalize produces identical flags.
		var roundTrip Update
		if err := json.Unmarshal(minimized, &roundTrip); err != nil {
			t.Fatalf("round-trip unmarshal failed: %v", err)
		}
		msg, ok := Normalize(100, roundTrip)
		if !ok {
			t.Fatal("Normalize returned ok=false for minimized message")
		}
		if !msg.Contact || !msg.Location || !msg.Forward || !msg.Inline || msg.Game || msg.Dice {
			t.Fatalf("unexpected normalized flags: %+v", msg)
		}
		if msg.UserID != 9001 || msg.ChatID != -10012345 || msg.MessageID != 101 || msg.Text != "hello world" {
			t.Fatalf("unexpected normalized message fields: %+v", msg)
		}
		if !msg.Date.Equal(time.Unix(1733780000, 0).UTC()) {
			t.Fatalf("unexpected normalized date: %v", msg.Date)
		}
	})

	t.Run("accepts update_id zero and unknown update shapes", func(t *testing.T) {
		u, minimized, err := ParseUpdate([]byte(`{"update_id": 0, "poll": {"id": "p1"}}`))
		if err != nil {
			t.Fatalf("ParseUpdate(update_id=0) unexpected error: %v", err)
		}
		if u.ID != 0 || u.Type() != "UPDATE" || u.ChatID() != 0 {
			t.Fatalf("unexpected zero update: %+v", u)
		}
		if string(minimized) != `{"update_id":0}` {
			t.Fatalf("minimized = %s, want {\"update_id\":0}", string(minimized))
		}
	})

	t.Run("rejects malformed, missing identity, negative, non-object, trailing, or conflicting updates", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
			want error
		}{
			{"empty", "", ErrInvalidUpdate},
			{"whitespace", "   \n\t ", ErrInvalidUpdate},
			{"null", "null", ErrInvalidUpdate},
			{"array", `[{"update_id":1}]`, ErrInvalidUpdate},
			{"number", "123", ErrInvalidUpdate},
			{"malformed", `{"update_id":`, ErrInvalidUpdate},
			{"missing_id", `{}`, ErrMissingUpdateIdentity},
			{"null_id", `{"update_id":null}`, ErrMissingUpdateIdentity},
			{"negative_id", `{"update_id":-1}`, ErrInvalidUpdate},
			{"float_id", `{"update_id":1.5}`, ErrInvalidUpdate},
			{"string_id", `{"update_id":"1"}`, ErrInvalidUpdate},
			{"trailing_object", `{"update_id":1}{"update_id":2}`, ErrInvalidUpdate},
			{"trailing_garbage", `{"update_id":1} trailing`, ErrInvalidUpdate},
			{"conflicting_kinds", `{"update_id":1,"message":{"chat":{"id":-100}},"edited_message":{"chat":{"id":-100}}}`, ErrInvalidUpdate},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := ParseUpdate([]byte(tc.raw))
				if !errors.Is(err, tc.want) {
					t.Fatalf("ParseUpdate(%s) err = %v, want %v", tc.raw, err, tc.want)
				}
			})
		}
	})
}

func TestNormalizeEdgeCasesAndNullSafety(t *testing.T) {
	// Callback queries and member updates are not normalized as messages.
	cb := Update{
		ID: 10,
		Callback: &Callback{
			ID:      "cb1",
			From:    model.User{ID: 7},
			Message: &Message{ID: 55, Chat: Chat{ID: -1001}},
			Data:    "menu",
		},
	}
	if _, ok := Normalize(1, cb); ok {
		t.Fatal("callback query must not normalize as a message")
	}
	if cb.Type() != "CALLBACK_QUERY" || cb.ChatID() != -1001 {
		t.Fatalf("callback metadata mismatch: type=%s chat=%d", cb.Type(), cb.ChatID())
	}

	// Null JSON raw fields must never trigger presence booleans, and Date==0 stays zero.
	rawNulls := Update{
		ID: 11,
		Edited: &Message{
			ID:            200,
			Chat:          Chat{ID: -1002, Type: "supergroup"},
			SenderChat:    &Chat{ID: -100999},
			Date:          0,
			Text:          "edited",
			Contact:       json.RawMessage(" null "),
			Location:      json.RawMessage("null"),
			ForwardOrigin: json.RawMessage("null"),
			Markup:        json.RawMessage("null"),
			Game:          json.RawMessage("null"),
			Dice:          json.RawMessage("null"),
			Sticker:       &Sticker{ID: "stk1", Video: true},
			Pinned:        &Message{ID: 88, Chat: Chat{ID: -1002}},
		},
	}
	msg, ok := Normalize(50, rawNulls)
	if !ok {
		t.Fatal("expected edited message to normalize")
	}
	if !msg.Edited || !msg.Sticker || !msg.AnimatedSticker || !msg.Service || msg.PinnedMessageID != 88 || msg.SenderChatID != -100999 {
		t.Fatalf("unexpected edited/sticker/service normalization: %+v", msg)
	}
	if msg.Contact || msg.Location || msg.Forward || msg.Inline || msg.Game || msg.Dice {
		t.Fatalf("null JSON fields falsely triggered flags: %+v", msg)
	}
	if !msg.Date.IsZero() {
		t.Fatalf("expected zero Date when wire Date == 0, got %v", msg.Date)
	}
	if rawNulls.Type() != "EDITED_MESSAGE" {
		t.Fatalf("Type() = %s, want EDITED_MESSAGE", rawNulls.Type())
	}

	// ViaBot marks Inline even without Markup.
	inlineMsg, ok := Normalize(50, Update{
		ID: 12,
		Message: &Message{
			ID:     201,
			Chat:   Chat{ID: -1002},
			From:   &model.User{ID: 9},
			ViaBot: &model.User{ID: 777, IsBot: true},
		},
	})
	if !ok || !inlineMsg.Inline || inlineMsg.UserID != 9 {
		t.Fatalf("ViaBot normalization mismatch: ok=%v msg=%+v", ok, inlineMsg)
	}
}

func TestUpdateChatIDTypeAndMedia(t *testing.T) {
	myMember := Update{ID: 1, MyMember: &MemberUpdate{Chat: Chat{ID: -1005}}}
	if myMember.Type() != "MY_CHAT_MEMBER" || myMember.ChatID() != -1005 {
		t.Fatalf("my_chat_member mismatch: type=%s chat=%d", myMember.Type(), myMember.ChatID())
	}
	member := Update{ID: 2, Member: &MemberUpdate{Chat: Chat{ID: -1006}}}
	if member.Type() != "CHAT_MEMBER" || member.ChatID() != -1006 {
		t.Fatalf("chat_member mismatch: type=%s chat=%d", member.Type(), member.ChatID())
	}
	inlineCallback := Update{ID: 3, Callback: &Callback{ID: "inline"}}
	if inlineCallback.ChatID() != 0 {
		t.Fatalf("inline callback ChatID = %d, want 0", inlineCallback.ChatID())
	}

	mediaCases := []struct {
		name         string
		msg          Message
		method, fld  string
		wantFileID   string
	}{
		{"photo_largest", Message{Photo: []File{{ID: "small"}, {ID: "large"}}}, "sendPhoto", "photo", "large"},
		{"video", Message{Video: &File{ID: "v1"}}, "sendVideo", "video", "v1"},
		{"video_note", Message{VideoNote: &File{ID: "vn1"}}, "sendVideoNote", "video_note", "vn1"},
		{"animation", Message{Animation: &File{ID: "a1"}}, "sendAnimation", "animation", "a1"},
		{"audio", Message{Audio: &File{ID: "au1"}}, "sendAudio", "audio", "au1"},
		{"voice", Message{Voice: &File{ID: "vo1"}}, "sendVoice", "voice", "vo1"},
		{"document", Message{Document: &File{ID: "d1"}}, "sendDocument", "document", "d1"},
		{"sticker", Message{Sticker: &Sticker{ID: "s1"}}, "sendSticker", "sticker", "s1"},
		{"text_only", Message{Text: "plain"}, "", "", ""},
	}
	for _, tc := range mediaCases {
		t.Run(tc.name, func(t *testing.T) {
			method, field, id := tc.msg.Media()
			if method != tc.method || field != tc.fld || id != tc.wantFileID {
				t.Fatalf("Media() = (%q, %q, %q), want (%q, %q, %q)", method, field, id, tc.method, tc.fld, tc.wantFileID)
			}
		})
	}
}

func FuzzParseUpdate(f *testing.F) {
	f.Add([]byte(`{"update_id":1}`))
	f.Add([]byte(`{"update_id":2,"message":{"message_id":1,"chat":{"id":-1001},"text":"hi","contact":{"phone_number":"+1"}}}`))
	f.Add([]byte(`{"update_id":3,"callback_query":{"id":"c","from":{"id":1},"data":"x"}}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"update_id":1}{"update_id":2}`))
	f.Add([]byte(`null`))

	f.Fuzz(func(t *testing.T, data []byte) {
		u, minimized, err := ParseUpdate(data)
		if err != nil {
			return
		}
		if u.ID < 0 {
			t.Fatalf("accepted negative update_id: %d", u.ID)
		}
		if !json.Valid(minimized) {
			t.Fatalf("produced invalid JSON: %q", minimized)
		}
		u2, minimized2, err := ParseUpdate(minimized)
		if err != nil {
			t.Fatalf("minimized update failed re-parse: %v (%s)", err, string(minimized))
		}
		if u2.ID != u.ID || u2.Type() != u.Type() || u2.ChatID() != u.ChatID() {
			t.Fatalf("re-parsed identity drift: %+v vs %+v", u2, u)
		}
		if !bytes.Equal(minimized, minimized2) {
			t.Fatalf("minimization is not idempotent: %s vs %s", string(minimized), string(minimized2))
		}
	})
}
