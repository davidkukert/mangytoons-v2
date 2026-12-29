package source

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"testing"
)

// Pergunta ao MangaDex de verdade: MANGADEX=1 go test ./internal/source -run Real -v
func TestReal(t *testing.T) {
	if os.Getenv("MANGADEX") == "" {
		t.Skip("defina MANGADEX=1")
	}
	c := New()
	for _, q := range []string{"Berserk", "Solo Leveling", "https://mangadex.org/title/801513ba-a712-498c-8f57-cae55b38cc92/berserk"} {
		works, err := c.Search(t.Context(), q)
		if err != nil || len(works) == 0 {
			t.Fatal(q, len(works), err)
		}
		for _, w := range works {
			t.Logf("%s | %q | pt=%v | %s", w.ID, w.Title, w.Portuguese, w.Label(w.Kind))
		}
		w, err := c.Find(t.Context(), works[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%+v", *w)
		for _, small := range []bool{true, false} {
			body, err := c.Cover(t.Context(), *w, small)
			if err != nil {
				t.Fatal(err)
			}
			size, format, err := image.DecodeConfig(bytes.NewReader(body))
			t.Log(len(body), format, size.Width, size.Height, err)
		}
	}
}
