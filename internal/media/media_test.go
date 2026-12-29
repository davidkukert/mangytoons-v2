package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidkukert/mangytoons-v2/internal/config"
)

func picture(t *testing.T, w, h int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBucket(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+r.Header.Get("Cache-Control"))
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	s, err := Open(&config.Config{S3: config.S3{Endpoint: srv.URL, Region: "auto", Bucket: "obras", AccessKey: "a", SecretKey: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := SavePage(context.Background(), s, picture(t, 8, 12))
	if err != nil || p.Width != 8 || p.Height != 12 {
		t.Fatal(p, err)
	}
	if err := s.Delete(context.Background(), p.Key); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "PUT /obras/"+p.Key+" image/png "+forever || !strings.HasPrefix(got[1], "DELETE /obras/"+p.Key) {
		t.Fatal(got)
	}
}

func TestFolder(t *testing.T) {
	root := t.TempDir()
	s, err := Open(&config.Config{MediaDir: root})
	if err != nil {
		t.Fatal(err)
	}
	base, err := SaveCover(context.Background(), s, picture(t, 1000, 1400))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range CoverWidths {
		f, err := os.Open(filepath.Join(root, CoverKey(base, w)))
		if err != nil {
			t.Fatal(err)
		}
		c, _, err := image.DecodeConfig(f)
		f.Close()
		if err != nil || c.Width != min(w, 1000) { // uma capa menor não é ampliada
			t.Fatal(c.Width, err)
		}
	}
	h := Handler(root)
	for path, want := range map[string]int{CoverKey(base, 320): 200, "capas/": 404, "capas": 404, "../media.go": 404} {
		r := httptest.NewRequest("GET", "/x", nil)
		r.URL.Path = path
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if ok := w.Code == want || want == 404 && w.Code != 200; !ok {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if err := s.Delete(context.Background(), "nao/existe"); err != nil {
		t.Error(err)
	}
}

func TestRefused(t *testing.T) {
	for name, body := range map[string][]byte{"texto": []byte("<svg/>"), "enorme": picture(t, 30_001, 1), "vazio": nil} {
		var refused ErrImage
		if _, err := SavePage(context.Background(), dir(t.TempDir()), body); !errors.As(err, &refused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
