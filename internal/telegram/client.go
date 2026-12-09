package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Result struct {
	Status     string
	ErrorCode  string
	RetryAfter time.Duration
	Data       json.RawMessage
}
type Client struct {
	http     *http.Client
	endpoint string
}

func New(token, base string) *Client {
	return &Client{http: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConns: 64, MaxIdleConnsPerHost: 32, IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second}}, endpoint: strings.TrimRight(base, "/") + "/bot" + url.PathEscape(token) + "/"}
}

var methods = map[string]bool{"getMe": true, "getChat": true, "getChatMember": true, "getChatAdministrators": true, "getUserProfilePhotos": true, "deleteMessage": true, "deleteMessages": true, "banChatMember": true, "unbanChatMember": true, "restrictChatMember": true, "setChatPermissions": true, "sendMessage": true, "sendPhoto": true, "sendVideo": true, "sendAnimation": true, "sendAudio": true, "sendVoice": true, "sendDocument": true, "sendSticker": true, "sendVideoNote": true, "pinChatMessage": true, "unpinChatMessage": true, "createChatInviteLink": true, "setWebhook": true, "getWebhookInfo": true, "answerCallbackQuery": true, "editMessageText": true, "setChatPhoto": true}

func (c *Client) Call(ctx context.Context, method string, payload any) Result {
	if !methods[method] {
		return Result{Status: "PERMANENT", ErrorCode: "unsupported_method"}
	}
	b, e := json.Marshal(payload)
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_payload"}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+method, bytes.NewReader(b))
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_request"}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(req)
	if e != nil {
		return Result{Status: "UNKNOWN", ErrorCode: "transport_ambiguous"}
	}
	defer resp.Body.Close()
	b, e = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if e != nil {
		return Result{Status: "UNKNOWN", ErrorCode: "response_ambiguous"}
	}
	var envelope struct {
		OK         bool            `json:"ok"`
		Result     json.RawMessage `json:"result"`
		Error      int             `json:"error_code"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if e = json.Unmarshal(b, &envelope); e != nil {
		return Result{Status: "UNKNOWN", ErrorCode: "response_invalid"}
	}
	if envelope.OK && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return Result{Status: "SUCCEEDED", Data: envelope.Result}
	}
	if envelope.Error == 429 || resp.StatusCode == 429 {
		delay := envelope.Parameters.RetryAfter
		if delay < 1 {
			delay = 1
		}
		if delay > 86400 {
			delay = 86400
		}
		return Result{Status: "RETRY", ErrorCode: "rate_limited", RetryAfter: time.Duration(delay) * time.Second}
	}
	if resp.StatusCode >= 500 || envelope.Error >= 500 {
		return Result{Status: "UNKNOWN", ErrorCode: "server_ambiguous"}
	}
	return Result{Status: "PERMANENT", ErrorCode: "telegram_" + strconv.Itoa(envelope.Error)}
}
func (c *Client) Get(ctx context.Context, method string, payload, out any) error {
	r := c.Call(ctx, method, payload)
	if r.Status != "SUCCEEDED" {
		return errors.New(r.ErrorCode)
	}
	if e := json.Unmarshal(r.Data, out); e != nil {
		return errors.New("invalid Telegram result")
	}
	return nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }
func Capabilities(m MemberStatus) map[string]bool {
	return map[string]bool{"DELETE_MESSAGES": m.CanDelete, "RESTRICT_MEMBERS": m.CanRestrict, "INVITE_USERS": m.CanInvite, "PIN_MESSAGES": m.CanPin, "CHANGE_INFO": m.CanChange, "PROMOTE_MEMBERS": m.CanPromote, "MANAGE_CHAT": m.Status == "administrator" || m.Status == "creator"}
}
