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

func TestTelegramCodePropagationAndHeaderRetryAfter(t *testing.T) {
	cases := []struct {
		name       string
		httpCode   int
		retryHdr   string
		body       string
		wantStatus string
		wantCode   int
		wantRetry  int
	}{
		{"json-429", 429, "", `{"ok":false,"error_code":429,"parameters":{"retry_after":7}}`, "RETRY", 429, 7},
		{"non-json-429-header", 429, "9", `Too Many Requests`, "RETRY", 429, 9},
		{"json-403", 403, "", `{"ok":false,"error_code":403}`, "PERMANENT", 403, 0},
		{"json-400-fallback", 400, "", `{"ok":false}`, "PERMANENT", 400, 0},
		{"non-json-502", 502, "", `Bad Gateway`, "UNKNOWN", 502, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.retryHdr != "" {
					w.Header().Set("Retry-After", tc.retryHdr)
				}
				w.WriteHeader(tc.httpCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer s.Close()
			c := New("123:canary", s.URL)
			defer c.Close()
			r := c.Call(context.Background(), "deleteMessage", map[string]any{"chat_id": -1, "message_id": 2})
			if r.Status != tc.wantStatus || r.TelegramCode != tc.wantCode {
				t.Fatalf("got status=%s code=%d, want status=%s code=%d", r.Status, r.TelegramCode, tc.wantStatus, tc.wantCode)
			}
			if tc.wantRetry > 0 && int(r.RetryAfter.Seconds()) != tc.wantRetry {
				t.Fatalf("got retry_after=%v, want %ds", r.RetryAfter, tc.wantRetry)
			}
		})
	}
}

func TestNilClientAndConfirmedResultChecks(t *testing.T) {
	var nilClient *Client
	nilClient.Close()
	if r := nilClient.Call(context.Background(), "deleteMessage", map[string]any{}); r.Status != "RETRY" || r.ErrorCode != "telegram_unconfigured" {
		t.Fatalf("nil client Call = %+v", r)
	}
	if err := nilClient.Get(context.Background(), "getMe", map[string]any{}, &map[string]any{}); err == nil {
		t.Fatal("nil client Get succeeded")
	}

	if !confirmedResult("sendMessage", json.RawMessage(`  {"message_id": 12}  `)) {
		t.Fatal("valid sendMessage result rejected")
	}
	if confirmedResult("sendMessage", json.RawMessage(`{"message_id": 0}`)) {
		t.Fatal("zero message_id accepted")
	}
	if !confirmedResult("createChatInviteLink", json.RawMessage(`{"invite_link":"https://t.me/+abc"}`)) {
		t.Fatal("valid t.me invite link rejected")
	}
	if !confirmedResult("createChatInviteLink", json.RawMessage(`{"invite_link":"https://telegram.me/joinchat/abc"}`)) {
		t.Fatal("valid telegram.me invite link rejected")
	}
	if confirmedResult("createChatInviteLink", json.RawMessage(`{"invite_link":"https://evil.example/+abc"}`)) {
		t.Fatal("non-Telegram invite link accepted")
	}
	if !confirmedResult("getChat", json.RawMessage(" \n{\"id\":-1}")) {
		t.Fatal("whitespace-padded JSON object rejected")
	}
	if !confirmedResult("getChatAdministrators", json.RawMessage(" []")) {
		t.Fatal("whitespace-padded JSON array rejected")
	}
}

