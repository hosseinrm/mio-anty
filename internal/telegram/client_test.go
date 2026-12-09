package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOutcomeClassification(t *testing.T) {
	for _, v := range []struct {
		body, status string
		httpCode     int
	}{{`{"ok":true,"result":true}`, "SUCCEEDED", 200}, {`{"ok":false,"error_code":429,"parameters":{"retry_after":2}}`, "RETRY", 429}, {`{"ok":false,"error_code":403}`, "PERMANENT", 403}, {`{"ok":false,"error_code":500}`, "UNKNOWN", 500}, {`bad response`, "UNKNOWN", 200}} {
		t.Run(v.status+v.body, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(v.httpCode)
				_, _ = w.Write([]byte(v.body))
			}))
			defer s.Close()
			c := New("123:canary", s.URL)
			defer c.Close()
			r := c.Call(context.Background(), "deleteMessage", map[string]any{"chat_id": 1, "text": "synthetic"})
			if r.Status != v.status {
				t.Fatal(r)
			}
			if strings.Contains(r.ErrorCode, "canary") || strings.Contains(r.ErrorCode, s.URL) {
				t.Fatal("secret in error")
			}
		})
	}
}
func TestNormalizeIdentityAndMedia(t *testing.T) {
	var u Update
	if e := json.Unmarshal([]byte(`{"update_id":9007199254740993,"edited_message":{"message_id":42,"date":123,"chat":{"id":-1000000000001,"type":"supergroup"},"sender_chat":{"id":-3},"caption":"caption","voice":{"file_id":"f"}}}`), &u); e != nil {
		t.Fatal(e)
	}
	m, ok := Normalize(1, u)
	if !ok || m.UpdateID != 9007199254740993 || m.UserID != 0 || !m.Voice || !m.Edited || m.SenderChatID != -3 {
		t.Fatal(m)
	}
}
func BenchmarkNormalize(b *testing.B) {
	u := Update{ID: 1, Message: &Message{ID: 2, Chat: Chat{ID: -3}, Text: "text"}}
	for b.Loop() {
		Normalize(1, u)
	}
}
