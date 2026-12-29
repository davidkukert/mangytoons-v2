// Package source lê dados de obras no MangaDex: só o que a equipe pede, uma obra por vez.
//
// As regras deles: dar crédito, não usar em site com anúncios ou serviço pago e não apontar para as
// imagens deles. https://api.mangadex.org/docs/
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	ErrBusy    = errors.New("o MangaDex pediu para esperar")
	ErrNothing = errors.New("obra não encontrada no MangaDex")
)

type Client struct {
	API, Images string
	http        *http.Client
}

func New() *Client {
	return &Client{API: "https://api.mangadex.org", Images: "https://uploads.mangadex.org", http: &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Work já vem com as palavras do Mangytoons. O texto está em português quando Portuguese é verdadeiro.
type Work struct {
	ID         string
	Title      string
	AltTitles  []string
	Synopsis   string
	Portuguese bool
	Author     string
	Artist     string
	Kind       string
	Status     string
	Direction  string
	Adult      bool
	Genres     []string
	Year       int
	cover      string // nome do arquivo
}

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

// Search procura por título, por link ou por id.
func (c *Client) Search(ctx context.Context, text string) ([]Work, error) {
	if id := uuidRe.FindString(strings.ToLower(text)); id != "" {
		return c.list(ctx, url.Values{"ids[]": {id}})
	}
	return c.list(ctx, url.Values{"title": {text}, "limit": {"10"}, "order[relevance]": {"desc"}})
}

func (c *Client) Find(ctx context.Context, id string) (*Work, error) {
	if uuidRe.FindString(id) != id || id == "" {
		return nil, ErrNothing
	}
	works, err := c.list(ctx, url.Values{"ids[]": {id}})
	if err == nil && len(works) == 0 {
		err = ErrNothing
	}
	if err != nil {
		return nil, err
	}
	return &works[0], nil
}

// Cover baixa a capa original; small, a miniatura. Devolve nil se a obra não tem capa.
func (c *Client) Cover(ctx context.Context, w Work, small bool) ([]byte, error) {
	if w.cover == "" {
		return nil, nil
	}
	name := url.PathEscape(w.cover)
	if small {
		name += ".256.jpg"
	}
	return c.get(ctx, c.Images+"/covers/"+w.ID+"/"+name, 20<<20)
}

func (c *Client) get(ctx context.Context, address string, limit int64) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "manga-catalog/2.0")
	res, err := c.http.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		return nil, ErrBusy
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("MangaDex: %s", res.Status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(body)) > limit {
		err = errors.New("MangaDex: resposta grande demais")
	}
	return body, err
}

// texts é um texto por idioma. Vazio, o MangaDex manda [] no lugar de {}.
type texts map[string]string

func (t *texts) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '[' {
		return nil
	}
	return json.Unmarshal(b, (*map[string]string)(t))
}

type manga struct {
	ID         string
	Attributes struct {
		Title            texts
		AltTitles        []texts
		Description      texts
		OriginalLanguage string
		Status           string
		Year             *int
		ContentRating    string
		Tags             []struct{ Attributes struct{ Name texts } }
	}
	Relationships []struct {
		Type       string
		Attributes struct{ Name, FileName string }
	}
}

// list não pede as obras pornográficas, que o MangaDex deixa de fora por padrão.
func (c *Client) list(ctx context.Context, q url.Values) ([]Work, error) {
	q["includes[]"] = []string{"cover_art", "author", "artist"}
	body, err := c.get(ctx, c.API+"/manga?"+q.Encode(), 8<<20)
	if err != nil {
		return nil, err
	}
	var out struct{ Data []manga }
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("MangaDex: %w", err)
	}
	works := []Work{}
	for _, m := range out.Data {
		if w, ok := m.work(); ok {
			works = append(works, w)
		}
	}
	return works, nil
}

func (m manga) work() (Work, bool) {
	a := m.Attributes
	w := Work{ID: m.ID, Kind: "outro", Status: "andamento", Direction: "ltr", Adult: a.ContentRating == "erotica" || a.ContentRating == "pornographic"}
	if a.Year != nil {
		w.Year = *a.Year
	}
	switch a.OriginalLanguage {
	case "ja":
		w.Kind, w.Direction = "manga", "rtl"
	case "ko":
		w.Kind, w.Direction = "manhwa", "vertical"
	case "zh", "zh-hk":
		w.Kind = "manhua"
	}
	switch a.Status {
	case "completed":
		w.Status = "completa"
	case "hiatus":
		w.Status = "hiato"
	case "cancelled":
		w.Status = "cancelada"
	}
	for _, t := range a.Tags {
		name := t.Attributes.Name["en"]
		switch name {
		case "":
			continue
		case "Loli", "Shota":
			if a.ContentRating != "safe" { // conteúdo sexual com menores não entra
				return w, false
			}
			continue
		case "Long Strip":
			w.Direction = "vertical"
		case "Gore", "Sexual Violence":
			w.Adult = true
		}
		if pt, known := genres[name]; !known {
			w.Genres = append(w.Genres, name)
		} else if pt != "" {
			w.Genres = append(w.Genres, pt)
		}
	}

	// O título principal é o inglês, o mais conhecido aqui: os em português de lá são variações sem ordem
	// ("Jogador solo" para Solo Leveling). Eles vêm logo depois, para a busca.
	all := append([]texts{a.Title}, a.AltTitles...)
	var names []string
	for _, lang := range []string{"pt-br", "en", a.OriginalLanguage + "-ro", a.OriginalLanguage} {
		for _, t := range all {
			if name := line(t[lang], 250); name != "" && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	for _, t := range a.Title { // idioma fora da lista
		if name := line(t, 250); len(names) == 0 && name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return w, false
	}
	main := 0
	for _, t := range all {
		if i := slices.Index(names, line(t["en"], 250)); i >= 0 {
			main = i
			break
		}
	}
	w.Title = names[main]
	w.AltTitles = slices.Delete(names, main, main+1)
	w.AltTitles = w.AltTitles[:min(len(w.AltTitles), 12)]

	w.Synopsis = plain(a.Description["pt-br"])
	if w.Portuguese = w.Synopsis != ""; !w.Portuguese {
		w.Synopsis = plain(a.Description["en"])
	}

	var authors, artists []string
	for _, r := range m.Relationships {
		name := line(r.Attributes.Name, 100)
		switch {
		case r.Type == "cover_art":
			w.cover = r.Attributes.FileName
		case r.Type == "author" && name != "" && len(authors) < 3:
			authors = append(authors, name)
		case r.Type == "artist" && name != "" && len(artists) < 3:
			artists = append(artists, name)
		}
	}
	w.Author, w.Artist = strings.Join(authors, ", "), strings.Join(artists, ", ")
	return w, true
}

// line junta o texto em uma linha com até max bytes, sem cortar uma letra ao meio.
func line(s string, max int) string {
	return cut(strings.Join(strings.Fields(html.UnescapeString(s)), " "), max)
}

func cut(s string, max int) string {
	if len(s) > max {
		s = strings.ToValidUTF8(s[:max], "")
	}
	return strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
}

var (
	ruleRe  = regexp.MustCompile(`(?m)^\s*(-{3,}|_{3,}|\*{3,})\s*$`) // abaixo dela vêm links e notas
	linkRe  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	markRe  = regexp.MustCompile(`\*+|__+|</?[a-zA-Z][^>]*>`)
	blankRe = regexp.MustCompile(`\n\s*\n\s*`)
)

// plain tira o Markdown e os links do fim da sinopse.
func plain(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if at := ruleRe.FindStringIndex(s); at != nil && strings.TrimSpace(s[:at[0]]) != "" {
		s = s[:at[0]]
	}
	s = markRe.ReplaceAllString(linkRe.ReplaceAllString(s, "$1"), "")
	return cut(blankRe.ReplaceAllString(html.UnescapeString(s), "\n\n"), 8000)
}

// Link é a página da obra no MangaDex, para o crédito.
func Link(id string) string { return "https://mangadex.org/title/" + id }

// Etiquetas do MangaDex em português; vazio para as que não são gênero.
var genres = map[string]string{
	"Action": "Ação", "Adventure": "Aventura", "Boys' Love": "Boys' Love", "Comedy": "Comédia", "Crime": "Crime", "Drama": "Drama",
	"Fantasy": "Fantasia", "Girls' Love": "Girls' Love", "Historical": "Histórico", "Horror": "Terror", "Isekai": "Isekai",
	"Magical Girls": "Garota mágica", "Mecha": "Mecha", "Medical": "Medicina", "Mystery": "Mistério", "Philosophical": "Filosofia",
	"Psychological": "Psicológico", "Romance": "Romance", "Sci-Fi": "Ficção científica", "Slice of Life": "Cotidiano", "Sports": "Esportes",
	"Superhero": "Super-heróis", "Thriller": "Suspense", "Tragedy": "Tragédia", "Wuxia": "Wuxia",

	"Aliens": "Alienígenas", "Animals": "Animais", "Cooking": "Culinária", "Crossdressing": "Crossdressing", "Delinquents": "Delinquentes",
	"Demons": "Demônios", "Genderswap": "Troca de gênero", "Ghosts": "Fantasmas", "Gyaru": "Gyaru", "Harem": "Harém", "Incest": "Incesto",
	"Mafia": "Máfia", "Magic": "Magia", "Mahjong": "Mahjong", "Martial Arts": "Artes marciais", "Military": "Militar", "Monster Girls": "Garotas monstro",
	"Monsters": "Monstros", "Music": "Música", "Ninja": "Ninja", "Office Workers": "Trabalho", "Police": "Polícia",
	"Post-Apocalyptic": "Pós-apocalíptico", "Reincarnation": "Reencarnação", "Reverse Harem": "Harém reverso", "Samurai": "Samurai",
	"School Life": "Escola", "Supernatural": "Sobrenatural", "Survival": "Sobrevivência", "Time Travel": "Viagem no tempo",
	"Traditional Games": "Jogos tradicionais", "Vampires": "Vampiros", "Video Games": "Jogos", "Villainess": "Vilã",
	"Virtual Reality": "Realidade virtual", "Zombies": "Zumbis", "Gore": "Violência extrema", "Sexual Violence": "",

	"4-Koma": "", "Adaptation": "", "Anthology": "", "Award Winning": "", "Doujinshi": "", "Fan Colored": "", "Full Color": "",
	"Long Strip": "", "Official Colored": "", "Oneshot": "", "Self-Published": "", "User Created": "", "Web Comic": "",
}

// Label resume a obra em uma linha, como "Mangá, 1989".
func (w Work) Label(kind string) string {
	if w.Year > 0 {
		return kind + ", " + strconv.Itoa(w.Year)
	}
	return kind
}
