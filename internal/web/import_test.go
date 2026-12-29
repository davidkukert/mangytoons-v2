package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/davidkukert/mangytoons-v2/internal/translate"
)

// dex finge ser o MangaDex: uma obra em inglês, com capa, e uma em português, sem capa.
func dex(t *testing.T) string {
	works := map[string]string{
		"00000000-0000-0000-0000-000000000001": `{"id": "00000000-0000-0000-0000-000000000001", "attributes": {"title": {"en": "Sea"}, "altTitles": [{"en": "Oh, Sea"}], "description": {"en": "A sea."},
			"originalLanguage": "ja", "status": "completed", "contentRating": "safe", "tags": [{"attributes": {"name": {"en": "Action"}}}]},
			"relationships": [{"type": "cover_art", "attributes": {"fileName": "a.jpg"}}]}`,
		"00000000-0000-0000-0000-000000000002": `{"id": "00000000-0000-0000-0000-000000000002", "attributes": {"title": {"ja": "海"}, "altTitles": [], "description": {"pt-br": "Um mar."},
			"originalLanguage": "ja", "status": "ongoing", "contentRating": "safe", "tags": []}, "relationships": []}`,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /manga", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" || len(r.URL.Query()["includes[]"]) != 3 {
			t.Error("pedido sem o que o MangaDex exige:", r.URL)
		}
		var found []string
		if r.FormValue("title") == "devagar" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		for id, body := range works {
			if ask := r.FormValue("ids[]"); ask == id || ask == "" {
				found = append(found, body)
			}
		}
		fmt.Fprintf(w, `{"data": [%s]}`, strings.Join(found, ","))
	})
	mux.HandleFunc("GET /covers/{id}/{file}", func(w http.ResponseWriter, r *http.Request) {
		jpeg.Encode(w, image.NewGray(image.Rect(0, 0, 8, 12)), nil)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestImport(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("leitor")
	s.srv.source.API = dex(t)
	s.srv.source.Images = s.srv.source.API
	const one, two = "/importar/00000000-0000-0000-0000-000000000001", "/importar/00000000-0000-0000-0000-000000000002"

	s.api("leitor", "GET", "/importar?q=sea", nil, 403)
	s.api("leitor", "POST", one, nil, 403)
	s.api("editor", "GET", "/importar?q=", nil, 400)
	s.api("editor", "GET", "/importar?q=devagar", nil, 503)
	s.api("editor", "POST", "/importar/x", nil, 404)
	s.api("editor", "POST", "/importar/00000000-0000-0000-0000-000000000009", nil, 404)
	s.api("editor", "POST", "/traduzir", map[string]string{"text": "Sea"}, 503)

	// Tradução fora do ar: a obra entra em inglês, com aviso.
	quota := true
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Messages []struct{ Role, Content string }
		}
		json.NewDecoder(r.Body).Decode(&in)
		if r.Header.Get("Authorization") != "Bearer chave" || !strings.HasPrefix(r.URL.Path, "/accounts/conta/ai/run/@cf/") || len(in.Messages) != 2 || in.Messages[1].Role != "user" {
			t.Error("pedido de tradução errado:", r.URL, r.Header, in)
			return
		}
		if quota {
			w.WriteHeader(429)
			w.Write([]byte(`{"success": false, "errors": [{"code": 3036, "message": "x"}], "result": null}`))
			return
		}
		finish := "stop"
		if in.Messages[1].Content == "longo" {
			finish = "length"
		}
		json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"choices": []any{map[string]any{"finish_reason": finish, "message": map[string]string{"content": "PT " + in.Messages[1].Content + "\n"}}}}})
	}))
	defer ai.Close()
	s.srv.translate = translate.New("conta", "chave")
	s.srv.translate.URL = ai.URL
	out := s.api("editor", "POST", one, nil, 200)
	if w := fmt.Sprint(out["warnings"]); !strings.Contains(w, "sinopse está em inglês. A cota") || !strings.Contains(w, "título ficou o original. A cota") || strings.Contains(w, "capa") {
		t.Error(w)
	}
	s.api("editor", "POST", one, nil, 409)
	s.api("editor", "DELETE", "/obras/"+out["id"].(string), nil, 200)

	quota = false
	out = s.api("editor", "POST", one, nil, 200)
	if w := out["warnings"].([]any); len(w) != 0 {
		t.Error(w)
	}
	id := out["id"].(string)
	work := s.api("editor", "GET", "/obras/"+id, nil, 200)["work"].(map[string]any)
	if work["title"] != "PT Sea" || work["slug"] != "sea" || fmt.Sprint(work["altTitles"]) != "[Sea Oh, Sea]" || work["synopsis"] != "PT A sea." || work["status"] != "completa" || work["coverUrl"] == "" || work["published"] != false || fmt.Sprint(work["genres"]) != "[Ação]" {
		t.Error(work)
	}
	s.get("", "/obras/sea", 404) // rascunho

	// Editar não perde a origem, e a página pública dá o crédito.
	work["published"] = true
	work["mangadex"] = ""
	s.api("editor", "PUT", "/obras/"+id, work, 200)
	if page := s.get("", "/obras/sea", 200); !strings.Contains(page, `href="https://mangadex.org/title/00000000-0000-0000-0000-000000000001"`) {
		t.Error("sem crédito ao MangaDex")
	}
	if out := s.api("editor", "POST", "/traduzir", map[string]string{"text": "Oi"}, 200); out["text"] != "PT Oi" {
		t.Error(out)
	}
	if out := s.api("editor", "POST", "/traduzir", map[string]any{"text": "Oi", "title": true}, 200); out["text"] != "PT Oi" {
		t.Error(out)
	}
	s.api("editor", "POST", "/traduzir", map[string]any{"text": "duas\nlinhas", "title": true}, 502)

	var hits []hit
	json.Unmarshal(s.do("editor", "GET", "/api/painel/importar?q=sea", nil, "").Body.Bytes(), &hits)
	if len(hits) != 2 {
		t.Fatal(hits)
	}
	for _, h := range hits {
		if first := strings.HasSuffix(h.ID, "1"); (h.WorkID == id) != first || strings.HasPrefix(h.Thumb, "data:image/jpeg;base64,") != first || h.Portuguese == first {
			t.Errorf("%+v", h)
		}
	}

	out = s.api("editor", "POST", two, nil, 200)
	if w := fmt.Sprint(out["warnings"]); !strings.Contains(w, "capa") {
		t.Error(w)
	}
	if slug := s.text(`SELECT slug FROM works WHERE id = $1`, out["id"]); slug != "obra-00000000" {
		t.Error(slug)
	}
	s.api("editor", "POST", "/obras/"+out["id"].(string)+"/capa/mangadex", nil, 404)
	s.api("editor", "POST", "/obras/"+s.work("À mão", nil)+"/capa/mangadex", nil, 400)
	s.api("leitor", "POST", "/obras/"+id+"/capa/mangadex", nil, 403)
	if out := s.api("editor", "POST", "/obras/"+id+"/capa/mangadex", nil, 200); out["coverUrl"] == "" || out["coverUrl"] == work["coverUrl"] {
		t.Error("a capa não foi trocada:", out)
	}
	s.srv.source.Images = "http://127.0.0.1:1"
	if out := s.api("editor", "POST", "/obras/"+id+"/capa/mangadex", nil, 502); !strings.Contains(fmt.Sprint(out["error"]), "não entregou") {
		t.Error(out)
	}
	s.api("editor", "POST", "/traduzir", map[string]string{"text": "longo"}, 502) // veio cortado
	s.api("editor", "POST", "/traduzir", map[string]string{"text": strings.Repeat("a", 10_001)}, 400)
	if !bytes.Contains(s.do("editor", "GET", "/api/painel/eu", nil, "").Body.Bytes(), []byte(`"translate":true`)) {
		t.Error("o painel não sabe da tradução")
	}
}
