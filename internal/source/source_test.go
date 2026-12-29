package source

import (
	"encoding/json"
	"slices"
	"testing"
)

func read(t *testing.T, body string) (Work, bool) {
	t.Helper()
	var m manga
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	return m.work()
}

func TestWork(t *testing.T) {
	w, ok := read(t, `{"id": "a", "attributes": {"title": {"en": "Made-up Sea"}, "altTitles": [{"ko": "바다"}, {"pt-br": "Mar Inventado"}, {"fr": "Mer"}, {"ko-ro": "Bada, Bada"}],
		"description": {"en": "x", "pt-br": "Um **mar** &amp; [um barco](https://x.test).\r\n\r\n\r\nFim.\n\n---\n**Links:**\n- [Raw](https://y.test)"},
		"originalLanguage": "ko", "status": "hiatus", "year": 2018, "contentRating": "safe",
		"tags": [{"attributes": {"name": {"en": "Action"}}}, {"attributes": {"name": {"en": "Full Color"}}}, {"attributes": {"name": {"en": "Novidade"}}}]},
		"relationships": [{"type": "author", "attributes": {"name": "Ana"}}, {"type": "artist", "attributes": {"name": "Bia"}}, {"type": "artist", "attributes": {"name": "Caio"}},
		{"type": "manga"}, {"type": "cover_art", "attributes": {"fileName": "c.png"}}]}`)
	if !ok || w.Title != "Mar Inventado" || !slices.Equal(w.AltTitles, []string{"Made-up Sea", "Bada, Bada", "바다"}) {
		t.Errorf("títulos: %q %q", w.Title, w.AltTitles)
	}
	if w.Synopsis != "Um mar & um barco.\n\nFim." || !w.Portuguese {
		t.Errorf("sinopse: %q", w.Synopsis)
	}
	if w.Kind != "manhwa" || w.Status != "hiato" || w.Direction != "vertical" || w.Adult || w.Year != 2018 || !slices.Equal(w.Genres, []string{"Ação", "Novidade"}) {
		t.Errorf("%+v", w)
	}
	if w.Author != "Ana" || w.Artist != "Bia, Caio" || w.cover != "c.png" {
		t.Errorf("%+v", w)
	}

	// Mapas vazios chegam como [], e o ano como null.
	w, ok = read(t, `{"attributes": {"title": {"ja-ro": "Umi"}, "altTitles": [], "description": [], "originalLanguage": "ja", "status": "ongoing", "year": null, "contentRating": "erotica", "tags": []}, "relationships": []}`)
	if !ok || w.Title != "Umi" || w.Synopsis != "" || !w.Adult || w.Direction != "rtl" {
		t.Errorf("%+v", w)
	}
	if _, ok = read(t, `{"attributes": {"title": {"en": "x"}, "contentRating": "suggestive", "tags": [{"attributes": {"name": {"en": "Loli"}}}]}}`); ok {
		t.Error("aceitou conteúdo sexual com menores")
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{"---\nSó isto": "---\nSó isto", "a < b": "a < b", "<b>oi</b>": "oi", "[x](y": "[x](y", "": ""} {
		if got := plain(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
