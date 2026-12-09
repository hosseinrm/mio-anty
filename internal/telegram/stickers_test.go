package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStickerPhotoConversionAndConfirmedPackMutation(t *testing.T) {
	var input bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 6, 3))
	img.Set(2, 2, color.White)
	if e := png.Encode(&input, img); e != nil {
		t.Fatal(e)
	}
	var mutations atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_path":"photos/input.png"}}`)
		case strings.HasSuffix(r.URL.Path, "/photos/input.png"):
			_, _ = w.Write(input.Bytes())
		case strings.HasSuffix(r.URL.Path, "/uploadStickerFile"):
			if e := r.ParseMultipartForm(1 << 20); e != nil {
				t.Error(e)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if r.FormValue("user_id") != "42" || r.FormValue("sticker_format") != "static" {
				t.Error("wrong upload owner/format")
			}
			f, _, e := r.FormFile("sticker")
			if e != nil {
				t.Error(e)
				return
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			cfg, e := png.DecodeConfig(bytes.NewReader(b))
			if e != nil || cfg.Width != 512 || cfg.Height != 256 || len(b) > 512<<10 {
				t.Error("invalid static sticker dimensions/size")
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_id":"converted-sticker","file_unique_id":"converted-unique"}}`)
		case strings.HasSuffix(r.URL.Path, "/createNewStickerSet"):
			mutations.Add(1)
			var p struct {
				Stickers []map[string]json.RawMessage `json:"stickers"`
			}
			if e := json.NewDecoder(r.Body).Decode(&p); e != nil || len(p.Stickers) != 1 {
				t.Error("invalid pack mutation")
				return
			}
			if _, ok := p.Stickers[0]["_source_photo"]; ok {
				t.Error("internal preparation marker leaked")
			}
			var file string
			_ = json.Unmarshal(p.Stickers[0]["sticker"], &file)
			if file != "converted-sticker" {
				t.Error("photo was not converted before pack mutation")
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
		default:
			t.Error("unexpected Telegram method")
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	c := New("1:CANARY", s.URL)
	defer c.Close()
	r := c.Call(context.Background(), "createNewStickerSet", map[string]any{"user_id": int64(42), "name": "tgm_fixture_by_test_bot", "title": "Fixture", "stickers": []map[string]any{{"sticker": "source-photo", "format": "static", "emoji_list": []string{"🙂"}, "_source_photo": true}}})
	if r.Status != "SUCCEEDED" || r.StickerFileID != "converted-sticker" || r.StickerUniqueID != "converted-unique" || mutations.Load() != 1 {
		t.Fatal(r.Status, r.ErrorCode, mutations.Load())
	}
}
func TestStickerAmbiguityIsNeverRetriedByAdapter(t *testing.T) {
	var calls atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(500)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":500}`)
	}))
	defer s.Close()
	c := New("1:CANARY", s.URL)
	defer c.Close()
	r := c.Call(context.Background(), "addStickerToSet", map[string]any{"user_id": 42, "name": "tgm_fixture_by_test_bot", "sticker": map[string]any{"sticker": "existing-sticker", "format": "animated", "emoji_list": []string{"🙂"}}})
	if r.Status != "UNKNOWN" || calls.Load() != 1 {
		t.Fatal("ambiguous mutation repeated", r)
	}
}
func TestSuccessEnvelopeStillRequiresConfirmedOperationResult(t *testing.T) {
	for _, body := range []string{`{"ok":true,"result":false}`, `{"ok":true,"result":null}`, `{"ok":true}`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }))
		c := New("1:CANARY", s.URL)
		r := c.Call(context.Background(), "deleteMessage", map[string]int64{"chat_id": -1, "message_id": 3})
		c.Close()
		s.Close()
		if r.Status != "UNKNOWN" {
			t.Fatal("invalid result claimed success", r)
		}
	}
}

func TestStickerTitleValidationAndNilClient(t *testing.T) {
	var nilClient *Client
	if r := nilClient.Call(context.Background(), "createNewStickerSet", map[string]any{}); r.Status != "RETRY" || r.ErrorCode != "telegram_unconfigured" {
		t.Fatalf("nil client sticker call = %+v", r)
	}
	c := New("1:CANARY", "http://127.0.0.1:1")
	defer c.Close()
	for _, title := range []string{"", strings.Repeat("a", 65)} {
		r := c.Call(context.Background(), "createNewStickerSet", map[string]any{
			"user_id":  42,
			"name":     "tgm_fixture_by_test_bot",
			"title":    title,
			"stickers": []map[string]any{{"sticker": "s1", "format": "static", "emoji_list": []string{"🙂"}}},
		})
		if r.Status != "PERMANENT" || r.ErrorCode != "invalid_sticker_title" {
			t.Fatalf("title %q: expected invalid_sticker_title, got %+v", title, r)
		}
	}
}

