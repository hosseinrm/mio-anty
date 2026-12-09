package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color/palette"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"strconv"
	"strings"
	"time"
)

type inputSticker struct {
	File        string   `json:"sticker"`
	Format      string   `json:"format"`
	Emoji       []string `json:"emoji_list"`
	SourcePhoto bool     `json:"_source_photo,omitempty"`
}

func (c *Client) stickerOperation(ctx context.Context, method string, payload any) Result {
	if c == nil || c.http == nil {
		return Result{Status: "RETRY", ErrorCode: "telegram_unconfigured", RetryAfter: time.Second}
	}
	raw, e := json.Marshal(payload)
	if e != nil {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_sticker_payload"}
	}
	var p struct {
		UserID   int64          `json:"user_id"`
		Name     string         `json:"name"`
		Title    string         `json:"title,omitempty"`
		Stickers []inputSticker `json:"stickers,omitempty"`
		Sticker  *inputSticker  `json:"sticker,omitempty"`
	}
	if e = json.Unmarshal(raw, &p); e != nil || p.UserID <= 0 || len(p.Name) > 64 || p.Name == "" {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_sticker_target"}
	}
	if method == "createNewStickerSet" && (p.Title == "" || len(p.Title) > 64) {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_sticker_title"}
	}
	list := p.Stickers
	if method == "addStickerToSet" {
		if p.Sticker == nil {
			return Result{Status: "PERMANENT", ErrorCode: "missing_sticker"}
		}
		list = []inputSticker{*p.Sticker}
	}
	if len(list) != 1 {
		return Result{Status: "PERMANENT", ErrorCode: "sticker_operation_requires_one_item"}
	}
	v := list[0]
	if v.File == "" || strings.Contains(v.File, "://") || len(v.Emoji) < 1 || len(v.Emoji) > 20 || (v.Format != "static" && v.Format != "animated" && v.Format != "video") {
		return Result{Status: "PERMANENT", ErrorCode: "invalid_input_sticker"}
	}
	unique := ""
	if v.SourcePhoto {
		if v.Format != "static" {
			return Result{Status: "PERMANENT", ErrorCode: "invalid_photo_sticker_format"}
		}
		b, r := c.downloadFile(ctx, v.File, 10<<20)
		if r.Status != "" {
			return r
		}
		converted, e := staticStickerPNG(b)
		if e != nil {
			return Result{Status: "PERMANENT", ErrorCode: "sticker_photo_invalid"}
		}
		r = c.upload(ctx, "uploadStickerFile", map[string]string{"user_id": strconv.FormatInt(p.UserID, 10), "sticker_format": "static"}, "sticker", "sticker.png", converted)
		if r.Status != "SUCCEEDED" {
			if r.Status == "UNKNOWN" {
				r.Status = "RETRY"
				r.RetryAfter = time.Second
			}
			return r
		}
		var file File
		if e = json.Unmarshal(r.Data, &file); e != nil || file.ID == "" || file.UniqueID == "" {
			return Result{Status: "RETRY", ErrorCode: "sticker_upload_result_invalid", RetryAfter: time.Second}
		}
		v.File = file.ID
		unique = file.UniqueID
	}
	v.SourcePhoto = false
	if method == "addStickerToSet" {
		p.Sticker = &v
		p.Stickers = nil
	} else {
		p.Stickers = []inputSticker{v}
		p.Sticker = nil
	}
	r := c.callJSON(ctx, method, p)
	r.StickerFileID = v.File
	r.StickerUniqueID = unique
	return r
}

// staticStickerPNG validates dimensions before decoding, bounds memory, scales
// with preserved aspect ratio to one 512px edge, and uses an indexed palette
// only if needed to meet Telegram's 512KiB static sticker limit.
func staticStickerPNG(b []byte) ([]byte, error) {
	cfg, _, e := image.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 12000 || cfg.Height > 12000 || int64(cfg.Width)*int64(cfg.Height) > 20_000_000 {
		return nil, errors.New("invalid photo dimensions")
	}
	src, _, e := image.Decode(bytes.NewReader(b))
	if e != nil {
		return nil, errors.New("invalid photo data")
	}
	w, h := 512, 512
	if cfg.Width >= cfg.Height {
		h = cfg.Height * 512 / cfg.Width
	} else {
		w = cfg.Width * 512 / cfg.Height
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	bounds := src.Bounds()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, src.At(bounds.Min.X+x*cfg.Width/w, bounds.Min.Y+y*cfg.Height/h))
		}
	}
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if e = enc.Encode(&out, dst); e != nil {
		return nil, e
	}
	if out.Len() > 512<<10 {
		indexed := image.NewPaletted(dst.Bounds(), palette.Plan9)
		draw.FloydSteinberg.Draw(indexed, indexed.Bounds(), dst, image.Point{})
		out.Reset()
		if e = enc.Encode(&out, indexed); e != nil {
			return nil, e
		}
	}
	if out.Len() > 512<<10 {
		return nil, errors.New("sticker size limit")
	}
	return out.Bytes(), nil
}
