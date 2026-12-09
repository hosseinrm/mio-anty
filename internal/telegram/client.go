package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type Result struct {
	Status          string
	ErrorCode       string
	TelegramCode    int
	RetryAfter      time.Duration
	StickerFileID   string
	StickerUniqueID string
	Data            json.RawMessage
}
type Client struct {
	http         *http.Client
	endpoint     string
	fileEndpoint string
}

func New(token, base string) *Client {
	return &Client{http: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConns: 64, MaxIdleConnsPerHost: 32, IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second}}, endpoint: strings.TrimRight(base, "/") + "/bot" + url.PathEscape(token) + "/", fileEndpoint: strings.TrimRight(base, "/") + "/file/bot" + url.PathEscape(token) + "/"}
}

var methods = map[string]bool{"createNewStickerSet": true, "addStickerToSet": true, "deleteStickerFromSet": true, "deleteStickerSet": true, "getStickerSet": true, "uploadStickerFile": true, "getFile": true, "getMe": true, "getChat": true, "getChatMember": true, "getChatAdministrators": true, "getUserProfilePhotos": true, "deleteMessage": true, "deleteMessages": true, "banChatMember": true, "unbanChatMember": true, "restrictChatMember": true, "setChatPermissions": true, "sendMessage": true, "sendPhoto": true, "sendVideo": true, "sendAnimation": true, "sendAudio": true, "sendVoice": true, "sendDocument": true, "sendSticker": true, "sendVideoNote": true, "pinChatMessage": true, "unpinChatMessage": true, "createChatInviteLink": true, "setWebhook": true, "getWebhookInfo": true, "answerCallbackQuery": true, "editMessageText": true, "setChatPhoto": true}

func (c *Client) Call(ctx context.Context, method string, payload any) Result {
	if c == nil || c.http == nil {
		return Result{Status: "RETRY", ErrorCode: "telegram_unconfigured", RetryAfter: time.Second}
	}
	if method == "sendPhoto" {
		b, e := json.Marshal(payload)
		if e == nil {
			var p map[string]json.RawMessage
			if json.Unmarshal(b, &p) == nil && p["sticker_file_id"] != nil {
				return c.stickerToPhoto(ctx, payload)
			}
		}
	}
	if method == "createNewStickerSet" || method == "addStickerToSet" {
		return c.stickerOperation(ctx, method, payload)
	}
	if method == "setChatPhoto" {
		return c.setPhoto(ctx, payload)
	}
	return c.callJSON(ctx, method, payload)
}
func (c *Client) callJSON(ctx context.Context, method string, payload any) Result {
	if c == nil || c.http == nil {
		return Result{Status: "RETRY", ErrorCode: "telegram_unconfigured", RetryAfter: time.Second}
	}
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
	return c.execute(req)
}
func clampRetryAfterSeconds(seconds int) time.Duration {
	if seconds < 1 {
		seconds = 1
	}
	if seconds > 86400 {
		seconds = 86400
	}
	return time.Duration(seconds) * time.Second
}
func parseRetryAfterHeader(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return time.Second
	}
	return clampRetryAfterSeconds(n)
}
func (c *Client) execute(req *http.Request) Result {
	if c == nil || c.http == nil {
		return Result{Status: "RETRY", ErrorCode: "telegram_unconfigured", RetryAfter: time.Second}
	}
	resp, e := c.http.Do(req)
	if e != nil {
		return Result{Status: "UNKNOWN", ErrorCode: "transport_ambiguous"}
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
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
		if resp.StatusCode == http.StatusTooManyRequests {
			return Result{Status: "RETRY", ErrorCode: "rate_limited", TelegramCode: http.StatusTooManyRequests, RetryAfter: parseRetryAfterHeader(resp.Header.Get("Retry-After"))}
		}
		if resp.StatusCode >= 500 {
			return Result{Status: "UNKNOWN", ErrorCode: "server_ambiguous", TelegramCode: resp.StatusCode}
		}
		return Result{Status: "UNKNOWN", ErrorCode: "response_invalid", TelegramCode: resp.StatusCode}
	}
	if envelope.OK && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if !confirmedResult(path.Base(req.URL.Path), envelope.Result) {
			return Result{Status: "UNKNOWN", ErrorCode: "success_result_invalid"}
		}
		return Result{Status: "SUCCEEDED", Data: envelope.Result}
	}
	code := envelope.Error
	if code == 0 && resp.StatusCode >= 400 {
		code = resp.StatusCode
	}
	if envelope.Error == 429 || resp.StatusCode == 429 {
		delay := clampRetryAfterSeconds(envelope.Parameters.RetryAfter)
		if envelope.Parameters.RetryAfter < 1 {
			if header := strings.TrimSpace(resp.Header.Get("Retry-After")); header != "" {
				delay = parseRetryAfterHeader(header)
			}
		}
		return Result{Status: "RETRY", ErrorCode: "rate_limited", TelegramCode: 429, RetryAfter: delay}
	}
	if resp.StatusCode >= 500 || envelope.Error >= 500 {
		return Result{Status: "UNKNOWN", ErrorCode: "server_ambiguous", TelegramCode: code}
	}
	return Result{Status: "PERMANENT", ErrorCode: "telegram_" + strconv.Itoa(code), TelegramCode: code}
}
func (c *Client) Get(ctx context.Context, method string, payload, out any) error {
	if c == nil || c.http == nil {
		return errors.New("telegram_unconfigured")
	}
	r := c.Call(ctx, method, payload)
	if r.Status != "SUCCEEDED" {
		return errors.New(r.ErrorCode)
	}
	if e := json.Unmarshal(r.Data, out); e != nil {
		return errors.New("invalid Telegram result")
	}
	return nil
}
func (c *Client) Close() {
	if c != nil && c.http != nil {
		c.http.CloseIdleConnections()
	}
}
func Capabilities(m MemberStatus) map[string]bool {
	return map[string]bool{"DELETE_MESSAGES": m.CanDelete, "RESTRICT_MEMBERS": m.CanRestrict, "INVITE_USERS": m.CanInvite, "PIN_MESSAGES": m.CanPin, "CHANGE_INFO": m.CanChange, "PROMOTE_MEMBERS": m.CanPromote, "MANAGE_CHAT": m.Status == "administrator" || m.Status == "creator"}
}

func confirmedResult(method string, b json.RawMessage) bool {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	switch method {
	case "sendMessage", "sendPhoto", "sendVideo", "sendAnimation", "sendAudio", "sendVoice", "sendDocument", "sendSticker", "sendVideoNote":
		var m struct {
			ID int64 `json:"message_id"`
		}
		return json.Unmarshal(trimmed, &m) == nil && m.ID > 0
	case "createChatInviteLink":
		var link struct {
			URL string `json:"invite_link"`
		}
		return json.Unmarshal(trimmed, &link) == nil && (strings.HasPrefix(link.URL, "https://t.me/") || strings.HasPrefix(link.URL, "https://telegram.me/"))
	case "getMe", "getChat", "getChatMember", "getUserProfilePhotos", "getFile", "getStickerSet", "uploadStickerFile", "getWebhookInfo":
		return len(trimmed) > 1 && trimmed[0] == '{'
	case "getChatAdministrators":
		return len(trimmed) > 1 && trimmed[0] == '['
	case "editMessageText":
		return bytes.Equal(trimmed, []byte("true")) || (len(trimmed) > 1 && trimmed[0] == '{')
	default:
		return bytes.Equal(trimmed, []byte("true"))
	}
}
