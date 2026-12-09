package telegram

import (
	"bytes"
	"context"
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

func TestSetPhotoDownloadsAndUploadsTelegramFile(t *testing.T) {
	var photo bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.White)
	if e := png.Encode(&photo, img); e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"photos/group.png","file_size":100}}`))
		case strings.HasSuffix(r.URL.Path, "/photos/group.png"):
			_, _ = w.Write(photo.Bytes())
		case strings.HasSuffix(r.URL.Path, "/setChatPhoto"):
			if e := r.ParseMultipartForm(1 << 20); e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if r.FormValue("chat_id") != "-123" || r.FormValue("photo_file_id") != "" {
				t.Error("wrong multipart target")
			}
			f, _, e := r.FormFile("photo")
			if e != nil {
				t.Error(e)
				return
			}
			defer f.Close()
			b, _ := io.ReadAll(f)
			if !bytes.Equal(b, photo.Bytes()) {
				t.Error("wrong uploaded photo")
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	c := New("1:CANARY", s.URL)
	defer c.Close()
	v := c.Call(context.Background(), "setChatPhoto", map[string]any{"chat_id": -123, "photo_file_id": "telegram-file"})
	if v.Status != "SUCCEEDED" || calls.Load() != 3 {
		t.Fatal(v.Status, v.ErrorCode, calls.Load())
	}
}
func TestSetPhotoRejectsUntrustedFilePath(t *testing.T) {
	for _, p := range []string{"../secret", "/absolute", "https://outside.invalid/file", "photos/../file", "photos/file?token=x"} {
		t.Run(p, func(t *testing.T) {
			var calls atomic.Int64
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"` + p + `"}}`))
			}))
			defer s.Close()
			c := New("1:CANARY", s.URL)
			defer c.Close()
			v := c.Call(context.Background(), "setChatPhoto", map[string]any{"chat_id": -123, "photo_file_id": "telegram-file"})
			if v.Status != "PERMANENT" || calls.Load() != 1 {
				t.Fatal("unsafe photo path fetched", v)
			}
		})
	}
	if validFilePath("photos/bad\x00.png") {
		t.Fatal("null-byte file path accepted")
	}
}

func TestSetPhotoRejectsNonImageAndRespectsDownloadRateLimit(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"photos/notimage.txt","file_size":16}}`))
		case strings.HasSuffix(r.URL.Path, "/photos/notimage.txt"):
			_, _ = w.Write([]byte("plain text not an image"))
		}
	}))
	defer s.Close()
	c := New("1:CANARY", s.URL)
	defer c.Close()
	if v := c.Call(context.Background(), "setChatPhoto", map[string]any{"chat_id": -123, "photo_file_id": "file1"}); v.Status != "PERMANENT" || v.ErrorCode != "photo_format_invalid" {
		t.Fatalf("expected permanent photo_format_invalid, got %+v", v)
	}

	s429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"photos/rate.png","file_size":16}}`))
		case strings.HasSuffix(r.URL.Path, "/photos/rate.png"):
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(429)
		}
	}))
	defer s429.Close()
	c2 := New("1:CANARY", s429.URL)
	defer c2.Close()
	if v := c2.Call(context.Background(), "setChatPhoto", map[string]any{"chat_id": -123, "photo_file_id": "file2"}); v.Status != "RETRY" || v.TelegramCode != 429 || int(v.RetryAfter.Seconds()) != 5 {
		t.Fatalf("expected 429 retry with 5s RetryAfter, got %+v", v)
	}
}

