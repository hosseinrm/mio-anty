package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	_ "golang.org/x/image/webp"
	"image"
	"image/png"
	"strconv"
)

// stickerToPhoto handles static WebP/PNG stickers using a bounded pure-Go
// decoder. Animated TGS/video conversion needs a separately validated renderer
// and is rejected by the command engine rather than silently losing animation.
func (c *Client) stickerToPhoto(ctx context.Context, payload any) Result {
	b, e := json.Marshal(payload)
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_conversion_payload"}
	}
	var p struct {
		ChatID int64  `json:"chat_id"`
		FileID string `json:"sticker_file_id"`
	}
	if e = json.Unmarshal(b, &p); e != nil || p.ChatID == 0 {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_conversion_target"}
	}
	raw, r := c.downloadFile(ctx, p.FileID, 10<<20)
	if r.Status != "" {
		return r
	}
	cfg, _, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return Result{Status: "PERMANENT", ErrorCode: "unsupported_static_sticker"}
	}
	img, _, e := image.Decode(bytes.NewReader(raw))
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "sticker_decode_failed"}
	}
	var photo bytes.Buffer
	if e = png.Encode(&photo, img); e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "sticker_encode_failed"}
	}
	if photo.Len() > 10<<20 {
		return Result{Status: "PERMANENT", ErrorCode: "converted_photo_too_large"}
	}
	return c.upload(ctx, "sendPhoto", map[string]string{"chat_id": strconv.FormatInt(p.ChatID, 10)}, "photo", "sticker.png", photo.Bytes())
}
