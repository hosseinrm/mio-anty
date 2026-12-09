package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// downloadFile accepts only a Telegram file_id and a relative path returned by
// getFile. Redirects are disabled. It never follows user-supplied URLs or writes
// downloaded bytes to disk. Read-only preparation failures can be retried safely.
func (c *Client) downloadFile(ctx context.Context, id string, maxBytes int64) ([]byte, Result) {
	if c == nil || c.http == nil {
		return nil, Result{Status: "RETRY", ErrorCode: "telegram_unconfigured", RetryAfter: time.Second}
	}
	if id == "" || len(id) > 1024 || strings.Contains(id, "://") {
		return nil, Result{Status: "PERMANENT", ErrorCode: "invalid_file_id"}
	}
	r := c.callJSON(ctx, "getFile", map[string]string{"file_id": id})
	if r.Status != "SUCCEEDED" {
		if r.Status == "UNKNOWN" {
			r.Status = "RETRY"
			r.RetryAfter = time.Second
		}
		return nil, r
	}
	var f struct {
		Path string `json:"file_path"`
		Size int64  `json:"file_size"`
	}
	if e := json.Unmarshal(r.Data, &f); e != nil || f.Size > maxBytes || !validFilePath(f.Path) {
		return nil, Result{Status: "PERMANENT", ErrorCode: "invalid_or_oversized_file"}
	}
	parts := strings.Split(f.Path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, c.fileEndpoint+strings.Join(parts, "/"), nil)
	if e != nil {
		return nil, Result{Status: "PERMANENT", ErrorCode: "invalid_file_path"}
	}
	resp, e := c.http.Do(req)
	if e != nil {
		return nil, Result{Status: "RETRY", ErrorCode: "file_download_unavailable", RetryAfter: time.Second}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, Result{Status: "RETRY", ErrorCode: "file_download_rate_limited", TelegramCode: http.StatusTooManyRequests, RetryAfter: parseRetryAfterHeader(resp.Header.Get("Retry-After"))}
	}
	if resp.StatusCode != 200 {
		return nil, Result{Status: "RETRY", ErrorCode: "file_download_rejected", TelegramCode: resp.StatusCode, RetryAfter: time.Second}
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if e != nil {
		return nil, Result{Status: "RETRY", ErrorCode: "file_download_incomplete", RetryAfter: time.Second}
	}
	if int64(len(b)) > maxBytes || len(b) == 0 {
		return nil, Result{Status: "PERMANENT", ErrorCode: "file_size_invalid"}
	}
	return b, Result{}
}
func (c *Client) upload(ctx context.Context, method string, fields map[string]string, field, filename string, data []byte) Result {
	if c == nil || c.http == nil {
		return Result{Status: "RETRY", ErrorCode: "telegram_unconfigured", RetryAfter: time.Second}
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for k, v := range fields {
		if e := writer.WriteField(k, v); e != nil {
			return Result{Status: "PERMANENT", ErrorCode: "upload_payload_failed"}
		}
	}
	part, e := writer.CreateFormFile(field, path.Base(filename))
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "upload_payload_failed"}
	}
	if _, e = part.Write(data); e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "upload_payload_failed"}
	}
	if e = writer.Close(); e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "upload_payload_failed"}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+method, &body)
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "upload_payload_failed"}
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return c.execute(req)
}

// Telegram setChatPhoto requires an uploaded InputFile rather than a reusable
// file_id. Only the final multipart request has a visible mutation outcome.
func (c *Client) setPhoto(ctx context.Context, payload any) Result {
	raw, e := json.Marshal(payload)
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_photo_payload"}
	}
	var p struct {
		ChatID int64  `json:"chat_id"`
		FileID string `json:"photo_file_id"`
	}
	if e = json.Unmarshal(raw, &p); e != nil || p.ChatID >= 0 {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_photo_target"}
	}
	b, r := c.downloadFile(ctx, p.FileID, 10<<20)
	if r.Status != "" {
		return r
	}
	typ := http.DetectContentType(b)
	filename := "photo.png"
	if typ == "image/jpeg" {
		filename = "photo.jpg"
	} else if typ != "image/png" {
		return Result{Status: "PERMANENT", ErrorCode: "photo_format_invalid"}
	}
	return c.upload(ctx, "setChatPhoto", map[string]string{"chat_id": strconv.FormatInt(p.ChatID, 10)}, "photo", filename, b)
}
func validFilePath(p string) bool {
	if p == "" || len(p) > 1024 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\?#\r\n") || strings.ContainsRune(p, 0) {
		return false
	}
	for _, s := range strings.Split(p, "/") {
		if s == ".." || s == "." || s == "" {
			return false
		}
	}
	return true
}
