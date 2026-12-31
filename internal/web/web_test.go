package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/davidkukert/mangytoons-v2/internal/auth"
	"github.com/davidkukert/mangytoons-v2/internal/config"
	"github.com/davidkukert/mangytoons-v2/internal/media"
	"github.com/davidkukert/mangytoons-v2/internal/push"
	"github.com/davidkukert/mangytoons-v2/internal/store"
)

type site struct {
	*testing.T
	h   http.Handler
	srv *Server
	st  *store.Store
	db  *pgx.Conn
}

// open cria um schema só para o teste e o apaga no fim.
func open(t *testing.T) *site {
	base := os.Getenv("MANGYTOONS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("defina MANGYTOONS_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("t%d", time.Now().UnixNano())
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	c := &config.Config{AppURL: "http://site.test", Issuer: "http://127.0.0.1:1", ClientSecret: "x", MediaDir: t.TempDir()}
	st, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		st.Close()
		db.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		db.Close(ctx)
	})
	for range 2 { // a segunda vez não pode mudar nada
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	a, err := auth.New(c)
	if err != nil {
		t.Fatal(err)
	}
	files, err := media.Open(c)
	if err != nil {
		t.Fatal(err)
	}
	p, err := push.New(ctx, st, c.AppURL)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(c, st, a, files, p)
	if err != nil {
		t.Fatal(err)
	}
	return &site{t, s.Handler(), s, st, db}
}

func (s *site) login(name string, permissions ...string) string {
	if permissions == nil {
		permissions = []string{}
	}
	if err := s.st.Login(s.Context(), name, hashToken(name), store.Session{Name: name, Email: name + "@x.test", Permissions: permissions, IDToken: []byte{}, Refresh: []byte{}}, time.Hour); err != nil {
		s.Fatal(err)
	}
	return name
}

func (s *site) do(who, method, path string, body []byte, kind string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://site.test"+path, bytes.NewReader(body))
	r.Header.Set("Content-Type", kind)
	if who != "" {
		r.AddCookie(&http.Cookie{Name: "sessao", Value: who})
	}
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	return w
}

func (s *site) api(who, method, path string, in any, want int) map[string]any {
	s.Helper()
	body, ok := in.([]byte)
	if !ok {
		body, _ = json.Marshal(in)
	}
	w := s.do(who, method, "/api/painel"+path, body, "application/json")
	if w.Code != want {
		s.Fatalf("%s %s como %q: %d %s", method, path, who, w.Code, w.Body)
	}
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (s *site) form(who, path string, want int, kv ...string) *httptest.ResponseRecorder {
	s.Helper()
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	w := s.do(who, "POST", path, []byte(v.Encode()), "application/x-www-form-urlencoded")
	if w.Code != want {
		s.Fatalf("POST %s como %q: %d %s", path, who, w.Code, w.Body)
	}
	return w
}

func (s *site) get(who, path string, want int) string {
	s.Helper()
	w := s.do(who, "GET", path, nil, "")
	if w.Code != want {
		s.Fatalf("GET %s como %q: %d", path, who, w.Code)
	}
	return w.Body.String()
}

func (s *site) text(sql string, args ...any) (out string) {
	s.Helper()
	if err := s.db.QueryRow(s.Context(), sql, args...).Scan(&out); err != nil {
		s.Fatal(sql, err)
	}
	return out
}

func (s *site) work(title string, more map[string]any) string {
	s.Helper()
	in := map[string]any{"title": title, "kind": "manhwa", "status": "andamento", "direction": "vertical", "published": true}
	for k, v := range more {
		in[k] = v
	}
	return s.api("editor", "POST", "/obras", in, 200)["id"].(string)
}

// chapter cria um capítulo com páginas; at nil deixa em rascunho.
func (s *site) chapter(work, number string, pages int, at *time.Time) string {
	s.Helper()
	in := map[string]any{"number": number}
	id := s.api("editor", "POST", "/obras/"+work+"/capitulos", in, 200)["id"].(string)
	var img bytes.Buffer
	png.Encode(&img, image.NewGray(image.Rect(0, 0, 8, 12)))
	for range pages {
		s.api("editor", "POST", "/capitulos/"+id+"/paginas", img.Bytes(), 200)
	}
	if at != nil {
		in["publishedAt"] = at
		s.api("editor", "PUT", "/capitulos/"+id, in, 200)
	}
	return id
}

func past() *time.Time { t := time.Now().Add(-time.Hour); return &t }

func TestVisibility(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	soon := time.Now().Add(time.Hour)
	w := s.work("Maré Alta", map[string]any{"genres": []string{"Ação"}})
	s.chapter(w, "1", 2, past())
	s.chapter(w, "2,5", 1, &soon)
	s.chapter(w, "3", 1, nil)
	s.work("Oculta", map[string]any{"published": false})
	s.api("editor", "PUT", "/capitulos/"+s.chapter(w, "4", 0, nil), map[string]any{"number": "4", "publishedAt": past()}, 400) // sem páginas

	s.login("ana")
	s.get("ana", "/obras/mare-alta/1", 200)
	s.get("", "/obras/mare-alta/2.5", 404)
	s.get("", "/obras/mare-alta/3", 404)
	s.get("editor", "/obras/oculta", 404)
	if home := s.get("", "/", 200); !strings.Contains(home, "Maré Alta") || strings.Contains(home, "Oculta") {
		t.Error("o início mostra a obra errada")
	}
	for q, want := range map[string]bool{"q=mare": true, "q=MARÉ": true, "q=100%25": false, "genero=acao": true, "genero=drama": false, "tipo=manga": false, "p=2": false, "p=-1": true} {
		if got := strings.Contains(s.get("", "/catalogo?"+q, 200), `href="/obras/mare-alta"`); got != want {
			t.Errorf("%s: %v", q, got)
		}
	}
	if _, err := s.db.Exec(t.Context(), `UPDATE chapters SET published_at = now() - interval '1 second' WHERE number = 2.5`); err != nil {
		t.Fatal(err)
	}
	s.get("", "/obras/mare-alta/2.5", 200) // o agendado entrou sozinho

	s.api("editor", "PUT", "/obras/"+w, map[string]any{"title": "Maré Alta", "slug": "mare-alta", "kind": "manhwa", "status": "andamento", "direction": "vertical", "adult": true, "published": true}, 200)
	if page := s.get("ana", "/obras/mare-alta/1", 200); strings.Contains(page, "/media/paginas/") {
		t.Error("obra adulta abriu sem confirmação")
	}
}

func TestReadingNeedsAccount(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("ana")
	w := s.work("Obra", nil)
	c := s.chapter(w, "1", 2, past())
	s.form("ana", "/conta", 303, "apelido", "Ana")
	s.form("ana", "/comentarios/"+c, 303, "texto", "que final")

	page := s.get("", "/obras/obra/1?p=2", 200)
	if strings.Contains(page, "/media/paginas/") || strings.Contains(page, "que final") {
		t.Error("o visitante recebeu o capítulo")
	}
	if !strings.Contains(page, `href="/entrar?volta=%2fobras%2fobra%2f1%3fp%3d2"`) {
		t.Error("o convite não volta para a página:", page)
	}
	if page = s.get("ana", "/obras/obra/1", 200); strings.Count(page, "/media/paginas/") != 2 || !strings.Contains(page, "que final") {
		t.Error("quem tem conta não recebeu o capítulo")
	}
	s.get("", "/obras/obra", 200) // a obra continua aberta
	s.get("", "/obras/obra/9", 404)
	s.form("", "/leitura", 204, "capitulo", c, "fim", "0")
	if n := s.text(`SELECT count(*)::text FROM chapter_reads`); n != "0" {
		t.Error("contou a leitura de um visitante")
	}
}

func TestPanelAccess(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("mod", permModerate)
	s.login("leitor")
	s.login("tradutor")
	group := s.api("editor", "POST", "/grupos", map[string]any{"name": "Lua", "active": true}, 200)["id"].(string)
	s.api("editor", "POST", "/grupos/"+group+"/pessoas", map[string]any{"email": "TRADUTOR@x.test"}, 200)
	s.api("editor", "POST", "/grupos/"+group+"/pessoas", map[string]any{"email": "ninguem@x.test"}, 404)
	open := s.work("Aberta", map[string]any{"allowed": []string{group}})
	closed := s.work("Fechada", nil)
	foreign := s.chapter(open, "1", 1, past()) // sem crédito ao grupo

	s.api("", "GET", "/eu", nil, 401)
	s.api("leitor", "POST", "/obras", map[string]any{"title": "x"}, 403)
	s.api("mod", "GET", "/grupos", nil, 403)
	s.api("editor", "GET", "/denuncias", nil, 403)
	s.api("leitor", "GET", "/obras/"+open, nil, 404)

	s.api("tradutor", "GET", "/obras/"+open, nil, 200)
	s.api("tradutor", "GET", "/obras/"+closed, nil, 404)
	s.api("tradutor", "PUT", "/obras/"+open, map[string]any{"title": "x"}, 403)
	s.api("tradutor", "DELETE", "/capitulos/"+foreign, nil, 403)
	s.api("tradutor", "POST", "/capitulos/"+foreign+"/paginas", []byte("x"), 403)
	s.api("tradutor", "DELETE", "/paginas/"+s.text(`SELECT id::text FROM pages LIMIT 1`), nil, 403)
	s.api("tradutor", "POST", "/obras/"+closed+"/capitulos", map[string]any{"number": "1", "groupId": group}, 404)
	s.api("tradutor", "POST", "/obras/"+open+"/capitulos", map[string]any{"number": "2"}, 400) // sem grupo
	s.api("tradutor", "POST", "/obras/"+open+"/capitulos", map[string]any{"number": "1", "groupId": group}, 409)
	mine := s.api("tradutor", "POST", "/obras/"+open+"/capitulos", map[string]any{"number": "2", "groupId": group}, 200)["id"].(string)
	s.api("tradutor", "GET", "/capitulos/"+mine, nil, 200)

	s.api("editor", "PUT", "/grupos/"+group, map[string]any{"name": "Lua", "active": false}, 200)
	s.api("tradutor", "GET", "/capitulos/"+mine, nil, 404)

	// Permissão velha e Tifaages fora do ar: o painel não confia no que tinha guardado.
	if _, err := s.db.Exec(t.Context(), `UPDATE sessions SET checked_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	s.api("editor", "GET", "/obras", nil, 500)
	s.get("editor", "/", 200) // o site segue no ar
}

func TestMarkers(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	group := s.api("editor", "POST", "/grupos", map[string]any{"name": "Lua", "active": true}, 200)["id"].(string)
	w := s.work("Obra", nil)
	c := s.chapter(w, "1", 1, past())
	for _, path := range []string{"/obras/obra", "/obras/obra/1"} {
		if page := s.get("editor", path, 200); strings.Contains(page, `class="tag`) {
			t.Error(path, "marcou um capítulo sem grupo nem IA")
		}
	}
	s.api("editor", "PUT", "/capitulos/"+c, map[string]any{"number": "1", "publishedAt": past(), "groupId": group, "ai": true}, 200)
	if ai := s.api("editor", "GET", "/capitulos/"+c, nil, 200)["chapter"].(map[string]any)["ai"]; ai != true {
		t.Error("o painel não guardou a marca de IA:", ai)
	}
	for _, path := range []string{"/obras/obra", "/obras/obra/1"} {
		if page := s.get("editor", path, 200); !strings.Contains(page, `class="tag" href="/grupos/lua"`) || !strings.Contains(page, `class="tag ai"`) {
			t.Error(path, "não mostra os marcadores")
		}
	}
	draft := s.api("editor", "POST", "/obras/"+w+"/capitulos", map[string]any{"number": "2", "ai": true}, 200)["id"].(string)
	if ai := s.text(`SELECT ai::text FROM chapters WHERE id = $1`, draft); ai != "true" {
		t.Error("o capítulo novo perdeu a marca de IA")
	}
}

func TestPages(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	w := s.work("Obra", nil)
	c := s.chapter(w, "1", 3, nil)
	order := func() (ids []string) {
		for _, p := range s.api("editor", "GET", "/capitulos/"+c, nil, 200)["pages"].([]any) {
			ids = append(ids, p.(map[string]any)["id"].(string))
		}
		return ids
	}
	a := order()
	s.api("editor", "PUT", "/capitulos/"+c+"/paginas", []string{a[2], a[0], a[1]}, 200)
	if b := order(); b[0] != a[2] || b[1] != a[0] || b[2] != a[1] {
		t.Fatal(a, b)
	}
	s.api("editor", "PUT", "/capitulos/"+c+"/paginas", []string{a[0], a[1]}, 409)
	s.api("editor", "PUT", "/capitulos/"+c+"/paginas", []string{a[0], a[0], a[1]}, 409)
	s.api("editor", "POST", "/capitulos/"+c+"/paginas", []byte("não é imagem"), 400)
	s.api("editor", "DELETE", "/paginas/"+a[0], nil, 200)
	s.api("editor", "DELETE", "/obras/"+w, nil, 200)
	if n := s.text(`SELECT count(*)::text FROM trash`); n != "3" {
		t.Errorf("arquivos na fila: %s", n)
	}
	if _, err := s.db.Exec(t.Context(), `UPDATE trash SET created_at = now() - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	removed := 0
	if err := s.st.Cleanup(t.Context(), func(context.Context, string) error { removed++; return nil }); err != nil || removed != 3 {
		t.Error(removed, err)
	}
}

func TestProgress(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("ana")
	w := s.work("Obra", nil)
	one := s.chapter(w, "1", 3, past())
	resume := func() string {
		id := s.text(`SELECT id::text FROM users WHERE subject = 'ana'`)
		r, err := s.st.Resume(t.Context(), id, w)
		if err != nil {
			t.Fatal(err)
		}
		if r == nil {
			return "nada"
		}
		return fmt.Sprint(r.Number, "/", r.Page)
	}
	step := func(page, want string) {
		t.Helper()
		s.form("ana", "/progresso", 204, "capitulo", one, "pagina", page)
		if got := resume(); got != want {
			t.Errorf("página %s: %s, esperado %s", page, got, want)
		}
	}
	step("2", "1/2")
	step("99", "nada") // terminou e não há outro capítulo
	s.chapter(w, "2", 1, past())
	if got := resume(); got != "2/1" {
		t.Error(got)
	}
	s.form("", "/progresso", 204, "capitulo", one, "pagina", "1")
	s.form("ana", "/biblioteca/"+w, 303, "salvar", "1", "volta", "//mal.test")
	if !strings.Contains(s.get("ana", "/biblioteca", 200), `href="/obras/obra"`) {
		t.Error("a obra não entrou na biblioteca")
	}
}

func TestReads(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	var chapters []string
	for i := range 5 {
		chapters = append(chapters, s.chapter(s.work(fmt.Sprint("Obra ", i), nil), "1", 1, past()))
	}
	draft := s.chapter(s.work("Rascunho", nil), "1", 1, nil)
	count := func(who, chapter, finish string, code int) {
		t.Helper()
		s.form(who, "/leitura", code, "capitulo", chapter, "fim", finish)
	}
	for n := range 4 {
		s.login(fmt.Sprint("r", n))
	}
	for i, c := range chapters[:4] {
		for n := range i + 1 {
			who := fmt.Sprint("r", n)
			count(who, c, "0", 204)
			count(who, c, "0", 204) // a mesma pessoa conta uma vez por dia
		}
	}
	count("r0", chapters[0], "1", 204)
	count("r0", chapters[0], "1", 204)
	count("r0", draft, "0", 404)
	count("r0", "nao-e-uuid", "0", 404)
	if got := s.text(`SELECT reads || '/' || finishes FROM chapter_reads WHERE chapter_id = $1`, chapters[0]); got != "1/1" {
		t.Error("leituras e completas:", got)
	}
	if strings.Contains(s.get("", "/", 200), `class="ranking"`) {
		t.Error("o ranking apareceu com 4 obras")
	}
	count("r0", chapters[4], "0", 204)
	// No dia seguinte a marca some e a pessoa conta de novo.
	if _, err := s.db.Exec(t.Context(), `UPDATE read_marks SET day = day - 1`); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Cleanup(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if n := s.text(`SELECT count(*)::text FROM read_marks`); n != "0" {
		t.Error("marcas de ontem:", n)
	}
	// Fora da semana, a leitura não conta.
	if _, err := s.db.Exec(t.Context(), `INSERT INTO chapter_reads (chapter_id, day, reads) VALUES ($1, current_date - 9, 100)`, chapters[4]); err != nil {
		t.Fatal(err)
	}
	order := func(page string) (out string) {
		for _, part := range strings.Split(page, `href="/obras/obra-`)[1:] {
			if !strings.HasPrefix(part[1:], "/") {
				out += part[:1]
			}
		}
		return out
	}
	home := s.get("", "/", 200)
	_, ranking, _ := strings.Cut(home, `class="ranking"`)
	ranking, _, _ = strings.Cut(ranking, "</ol>")
	if got := order(ranking); got != "32140" && got != "32104" {
		t.Error("ranking:", got)
	}
	if got := order(s.get("", "/catalogo?ordem=lidas", 200)); got[:3] != "321" || len(got) != 5 {
		t.Error("catálogo:", got)
	}
}

func TestNotices(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	for _, who := range []string{"ana", "bia", "caio"} {
		s.login(who)
		s.form(who, "/conta", 303, "apelido", who+" x")
	}
	w := s.work("Obra", nil)
	old := s.chapter(w, "1", 1, past())
	fresh := func() string { // o texto do sino
		_, after, _ := strings.Cut(s.get("ana", "/catalogo", 200), `href="/avisos" aria-label="`)
		label, _, _ := strings.Cut(after, `"`)
		return label
	}
	check := func(want string) {
		t.Helper()
		if got := fresh(); got != want {
			t.Errorf("sino: %q, esperado %q", got, want)
		}
	}
	s.form("ana", "/biblioteca/"+w, 303, "salvar", "1")
	check("Avisos") // o que saiu antes de seguir não é novidade
	now := time.Now()
	two := s.chapter(w, "2", 1, &now)
	s.chapter(w, "3", 1, &now)
	s.chapter(w, "4", 1, &now)
	soon := now.Add(time.Hour)
	s.chapter(w, "5", 1, &soon)
	check("Avisos, 1 novo") // um envio em massa é um aviso só
	s.form("ana", "/progresso", 204, "capitulo", two, "pagina", "1")
	page := s.get("ana", "/avisos", 200)
	if !strings.Contains(page, "3 capítulos novos, do 2 ao 4") || !strings.Contains(page, `href="/obras/obra/3"`) {
		t.Error("aviso de capítulos:", page)
	}
	check("Avisos")
	if s.get("bia", "/avisos", 200); strings.Contains(s.get("bia", "/avisos", 200), "/obras/obra") {
		t.Error("quem não segue recebeu aviso")
	}

	s.form("ana", "/biblioteca/"+w+"/avisos", 303, "ligar", "0")
	s.chapter(w, "6", 1, past())
	if _, err := s.db.Exec(t.Context(), `UPDATE chapters SET published_at = now() WHERE number = 6`); err != nil {
		t.Fatal(err)
	}
	check("Avisos")
	s.form("ana", "/biblioteca/"+w+"/avisos", 303, "ligar", "1")
	check("Avisos, 1 novo")
	s.get("ana", "/avisos", 200)
	s.form("bia", "/biblioteca/"+w+"/avisos", 404, "ligar", "0") // não segue

	// Caio abre a conversa, Ana responde, Bia responde à Ana: Ana e Caio sabem.
	s.form("caio", "/comentarios/"+old, 303, "texto", "primeiro")
	first := s.text(`SELECT id::text FROM comments`)
	s.form("ana", "/comentarios/"+old, 303, "texto", "segundo", "resposta", first)
	check("Avisos") // a própria resposta não avisa
	s.form("bia", "/comentarios/"+old, 303, "texto", "terceiro", "resposta", s.text(`SELECT id::text FROM comments WHERE body = 'segundo'`))
	check("Avisos, 1 novo")
	if page := s.get("ana", "/avisos", 200); !strings.Contains(page, "bia x respondeu você") || !strings.Contains(page, "terceiro") {
		t.Error("aviso de resposta:", page)
	}
	if n := strings.Count(s.get("caio", "/avisos", 200), "respondeu você"); n != 2 {
		t.Error("respostas na conversa do Caio:", n)
	}
	s.form("bia", "/comentario/"+s.text(`SELECT id::text FROM comments WHERE body = 'terceiro'`)+"/apagar", 303)
	if strings.Contains(s.get("ana", "/avisos", 200), "respondeu você") {
		t.Error("a resposta apagada continuou nos avisos")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPush(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	for _, who := range []string{"ana", "bia"} {
		s.login(who)
		s.form(who, "/conta", 303, "apelido", who+" x")
	}
	w := s.work("Obra", nil)
	first := s.chapter(w, "1", 1, past())
	status, sent := 201, map[string]int{}
	var mu sync.Mutex
	s.srv.push.Client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		sent[r.URL.Path]++
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("Content-Encoding") != "aes128gcm" {
			t.Error("cabeçalhos:", r.Header)
		}
		return &http.Response{StatusCode: status, Status: fmt.Sprint(status), Body: http.NoBody}, nil
	})
	run := func(want map[string]int) {
		t.Helper()
		clear(sent)
		if err := s.srv.push.Once(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(sent, want) {
			t.Errorf("enviados: %v, esperado %v", sent, want)
		}
	}
	sql := func(q string) {
		t.Helper()
		if _, err := s.db.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	const key, secret = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg"
	on := func(who, path string, more ...string) string {
		t.Helper()
		res := s.form(who, "/aparelho", 204, append([]string{"endereco", "https://fcm.googleapis.com/" + path, "chave", key, "segredo", secret}, more...)...)
		return res.Result().Cookies()[0].Value
	}
	s.form("ana", "/aparelho", 400, "endereco", "https://127.0.0.1/x", "chave", key, "segredo", secret)
	s.form("ana", "/aparelho", 400, "endereco", "https://fcm.googleapis.com/x", "chave", "x", "segredo", secret)
	s.form("", "/aparelho", 303)
	on("ana", "ana", "capitulos", "1", "respostas", "1")
	on("ana", "ana-so-respostas", "respostas", "1")
	on("bia", "bia", "capitulos", "1", "respostas", "1") // não segue a obra
	s.form("ana", "/biblioteca/"+w, 303, "salvar", "1")
	run(map[string]int{}) // o capítulo saiu antes de seguir

	// Um envio em massa espera terminar e vira um aviso só.
	now := time.Now()
	s.chapter(w, "2", 1, &now)
	three := s.chapter(w, "3", 1, &now)
	run(map[string]int{})
	sql(`UPDATE library SET added_at = now() - interval '1 hour'; UPDATE chapters SET published_at = now() - interval '11 minutes' WHERE number > 1`)
	run(map[string]int{"/ana": 1})
	run(map[string]int{})
	s.api("editor", "PATCH", "/obras/"+w+"/capitulos", map[string]any{"ids": []string{three}, "publish": false}, 200)
	s.api("editor", "PATCH", "/obras/"+w+"/capitulos", map[string]any{"ids": []string{three}, "publish": true}, 200)
	sql(`UPDATE chapters SET published_at = now() - interval '11 minutes' WHERE number = 3`)
	run(map[string]int{}) // publicar de novo não avisa de novo

	// Resposta: vai a todos os aparelhos da Ana e não a quem escreveu.
	s.form("ana", "/comentarios/"+first, 303, "texto", "oi")
	s.form("bia", "/comentarios/"+first, 303, "texto", "olá", "resposta", s.text(`SELECT id::text FROM comments`))
	status = 503 // falha passageira: tenta mais tarde
	run(map[string]int{"/ana": 1, "/ana-so-respostas": 1})
	run(map[string]int{})
	sql(`UPDATE pushes SET due = now()`)
	status = 410 // desligado no navegador: o aparelho sai
	run(map[string]int{"/ana": 1, "/ana-so-respostas": 1})
	if n := s.text(`SELECT count(*)::text FROM devices`); n != "1" {
		t.Error("aparelhos:", n)
	}

	// O teste sai na hora, e só para o aparelho do cookie.
	probe := func(id string, want int) {
		t.Helper()
		clear(sent)
		r := httptest.NewRequest("POST", "http://site.test/aparelho/teste", nil)
		r.AddCookie(&http.Cookie{Name: "sessao", Value: "bia"})
		r.AddCookie(&http.Cookie{Name: "aparelho", Value: id})
		w := httptest.NewRecorder()
		s.h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("teste do aparelho: %d, esperado %d", w.Code, want)
		}
	}
	mine := on("bia", "bia", "capitulos", "1")
	status = 201
	if probe(mine, 204); sent["/bia"] != 1 {
		t.Error("teste:", sent)
	}
	probe(on("ana", "ana", "capitulos", "1"), 410) // de outra pessoa
	status = 403
	probe(mine, 502)
	status = 410
	probe(mine, 410)
	probe(mine, 410)
	sql(`DELETE FROM devices`)
	on("bia", "bia", "capitulos", "1")

	// O aparelho troca de dono, e sair da conta o desliga.
	id := on("ana", "bia", "capitulos", "1")
	if s.text(`SELECT count(*)::text FROM devices d JOIN users u ON u.id = d.user_id AND u.subject = 'ana'`) != "1" {
		t.Error("o aparelho não trocou de dono")
	}
	r := httptest.NewRequest("GET", "http://site.test/avisos", nil)
	r.AddCookie(&http.Cookie{Name: "sessao", Value: "ana"})
	r.AddCookie(&http.Cookie{Name: "aparelho", Value: id})
	res := httptest.NewRecorder()
	s.h.ServeHTTP(res, r)
	if !strings.Contains(res.Body.String(), " data-on") || strings.Contains(s.get("ana", "/avisos", 200), " data-on") {
		t.Error("estado do aparelho na página")
	}
	r = httptest.NewRequest("POST", "http://site.test/sair", nil)
	r.AddCookie(&http.Cookie{Name: "sessao", Value: "ana"})
	r.AddCookie(&http.Cookie{Name: "aparelho", Value: id})
	s.h.ServeHTTP(httptest.NewRecorder(), r)
	if n := s.text(`SELECT count(*)::text FROM devices`); n != "0" {
		t.Error("aparelhos depois de sair:", n)
	}
}

func TestRatings(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	w, few := s.work("Obra", nil), s.work("Poucas", nil)
	chapter := s.chapter(w, "1", 1, past())
	s.chapter(few, "1", 1, past())
	many := s.work("Muitas", nil)
	s.chapter(many, "1", 1, past())
	path := "/obra/" + w + "/nota"
	s.form("", path, 303, "nota", "5") // leva ao login
	s.login("p0")
	s.form("p0", path, 403, "nota", "5") // ainda não leu
	if !strings.Contains(s.get("p0", "/obras/obra", 200), "Leia um capítulo para dar a sua nota") {
		t.Error("convite para ler")
	}
	for i := range 5 {
		who := fmt.Sprint("p", i)
		if i > 0 {
			s.login(who)
		}
		s.form(who, "/progresso", 204, "capitulo", chapter, "pagina", "1")
		if strings.Contains(s.get("", "/obras/obra", 200), "Nota média") {
			t.Error("média com", i, "notas")
		}
		s.form(who, path, 303, "nota", fmt.Sprint(1+i%2))
		s.form(who, path, 303, "nota", "4") // trocar não soma outra
	}
	s.form("p0", path, 303, "nota", "5")
	for _, bad := range []string{"6", "-1", "x", ""} {
		s.form("p0", path, 400, "nota", bad)
	}
	if page := s.get("p0", "/obras/obra", 200); !strings.Contains(page, `</span>4,2 <small>5 notas`) || strings.Count(page, `class="on"`) != 5 {
		t.Error("página da obra:", page)
	}
	// Uma obra com muitas notas, e outra com uma nota só.
	for i := range 40 {
		s.login(fmt.Sprint("q", i))
	}
	if _, err := s.db.Exec(t.Context(), `INSERT INTO ratings (user_id, work_id, stars) SELECT id, $1::uuid, CASE WHEN subject IN ('q0', 'q1', 'q2', 'q3') THEN 5 ELSE 4 END FROM users WHERE subject LIKE 'q%'
		UNION ALL SELECT id, $2::uuid, 5 FROM users WHERE subject = 'q0'`, many, few); err != nil {
		t.Fatal(err)
	}
	order := func() string {
		page, out := s.get("", "/catalogo?ordem=notas", 200), []string{}
		for _, part := range strings.Split(page, `class="card" href="/obras/`)[1:] {
			slug, _, _ := strings.Cut(part, `"`)
			out = append(out, slug)
		}
		return strings.Join(out, " ")
	}
	// Com a mesma média, mais notas pesam mais.
	if _, err := s.db.Exec(t.Context(), `UPDATE ratings SET stars = CASE WHEN work_id = $1 THEN 1 ELSE 5 END`, few); err != nil {
		t.Fatal(err)
	}
	if got := order(); got != "muitas obra poucas" {
		t.Error("ordem com a mesma média:", got)
	}
	s.form("p0", path, 303, "nota", "0")
	if strings.Contains(s.get("", "/obras/obra", 200), "Nota média") {
		t.Error("a nota tirada continua na média")
	}
}

func TestSimilar(t *testing.T) {
	s := open(t)
	s.st.SimilarTTL = 0
	s.login("editor", permEdit)
	add := func(title string, adult bool, author string, genres ...string) string {
		w := s.work(title, map[string]any{"adult": adult, "author": author, "genres": genres})
		return s.chapter(w, "1", 1, past())
	}
	add("Base", false, "Lia", "Ação", "Xadrez")
	add("Comum", false, "", "Ação")
	rare := add("Rara", false, "", "Xadrez")
	add("Mesma autora", false, "lia")
	add("Adulta", true, "Lia", "Ação", "Xadrez")
	add("Adulta também", true, "Lia")
	add("Nada em comum", false, "Rui", "Drama")
	for _, title := range []string{"Outra", "Mais uma"} { // Ação fica comum; os rascunhos não aparecem
		s.work(title, map[string]any{"genres": []string{"Ação"}})
	}
	similar := func(who, path string) string {
		t.Helper()
		_, page, _ := strings.Cut(s.get(who, path, 200), `class="similar"`)
		page, _, _ = strings.Cut(page, "</section>")
		out := []string{}
		for _, part := range strings.Split(page, `href="/obras/`)[1:] {
			slug, _, _ := strings.Cut(part, `"`)
			out = append(out, slug)
		}
		return strings.Join(out, " ")
	}
	check := func(who, path, want string) {
		t.Helper()
		if got := similar(who, path); got != want {
			t.Errorf("%s como %q: %q, esperado %q", path, who, got, want)
		}
	}
	s.login("bia")
	check("", "/obras/base", "mesma-autora rara comum")
	check("bia", "/obras/base/1", "mesma-autora rara comum")
	check("", "/obras/adulta-tambem", "adulta mesma-autora base") // no empate, a mais recente
	check("", "/obras/nada-em-comum", "")
	s.login("ana")
	s.form("ana", "/progresso", 204, "capitulo", rare, "pagina", "1")
	check("ana", "/obras/base", "mesma-autora comum") // já abriu
	drama := s.text(`SELECT c.id::text FROM chapters c JOIN works w ON w.id = c.work_id WHERE w.slug = 'nada-em-comum'`)
	for i := range 3 { // quem lê uma lê a outra
		who := fmt.Sprint("r", i)
		s.login(who)
		s.form(who, "/progresso", 204, "capitulo", drama, "pagina", "1")
		check("", "/obras/nada-em-comum", "")
		s.form(who, "/progresso", 204, "capitulo", rare, "pagina", "1")
	}
	check("", "/obras/nada-em-comum", "rara")
	s.chapter(s.text(`SELECT id::text FROM works WHERE slug = 'base'`), "2", 1, past())
	check("bia", "/obras/base/1", "") // ainda há o próximo capítulo
}

func TestStats(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("mod", permModerate)
	s.login("tradutor")
	group := s.api("editor", "POST", "/grupos", map[string]any{"name": "Lua", "active": true}, 200)["id"].(string)
	s.api("editor", "POST", "/grupos/"+group+"/pessoas", map[string]any{"email": "tradutor@x.test"}, 200)
	w := s.work("Obra", map[string]any{"allowed": []string{group}})
	other := s.work("Outra", nil)
	one, two, three, foreign := s.chapter(w, "1", 3, past()), s.chapter(w, "2", 3, past()), s.chapter(w, "3", 3, past()), s.chapter(other, "1", 1, past())
	s.api("editor", "PATCH", "/obras/"+w+"/capitulos", map[string]any{"ids": []string{two, three}, "groupId": group}, 200)
	add := func(chapter string, ago, reads, finishes int) {
		t.Helper()
		if _, err := s.db.Exec(t.Context(), `INSERT INTO chapter_reads VALUES ($1, (now() AT TIME ZONE 'America/Sao_Paulo')::date - $2::int, $3, $4)`, chapter, ago, reads, finishes); err != nil {
			t.Fatal(err)
		}
	}
	add(one, 0, 10, 8)
	add(one, 6, 5, 4)
	add(one, 7, 9, 9) // fora dos 7 dias, dentro dos 7 anteriores
	add(two, 1, 6, 3)
	add(foreign, 2, 40, 20)
	stats := func(who, path string) string {
		t.Helper()
		out, _ := json.Marshal(s.api(who, "GET", path, nil, 200))
		return string(out)
	}
	has := func(got string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(got, part) {
				t.Errorf("falta %s em %s", part, got)
			}
		}
	}
	all := stats("editor", "/estatisticas?dias=7")
	has(all, `"before":9`, `"finishes":15,"id":"`+w+`","reads":21,`, `"finishes":20,"id":"`+other+`","reads":40,`)
	if strings.Index(all, other) > strings.Index(all, w) || strings.Count(all, `"day":`) != 7 {
		t.Error("ordem ou dias:", all)
	}
	has(stats("editor", "/estatisticas?dias=30"), `"before":0`, `"reads":30,`)
	// O grupo vê só os capítulos dele, sem o total do capítulo de outro.
	mine := stats("tradutor", "/estatisticas?dias=7")
	has(mine, `"before":0`, `"reads":6,`)
	if strings.Contains(mine, other) {
		t.Error("obra de fora do grupo:", mine)
	}

	for i, page := range []int{2, 2, 2, 1, 3} { // a página 3 é a última: terminou
		who := fmt.Sprint("p", i)
		s.login(who)
		s.form(who, "/progresso", 204, "capitulo", two, "pagina", fmt.Sprint(page))
	}
	path := "/estatisticas/" + w + "?dias=7"
	has(stats("editor", path), `"stopped":0`) // ainda podem voltar
	if _, err := s.db.Exec(t.Context(), `UPDATE reads SET read_at = now() - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	has(stats("editor", path), `"number":"2","page":2,"previous":15,"reads":6,"stopped":4,"there":3`, `"number":"3","page":null,"previous":6,"reads":0`)
	mine = stats("tradutor", path)
	has(mine, `"number":"2","page":2,"previous":null,"reads":6`, `"number":"3","page":null,"previous":6`)
	if strings.Contains(mine, `"number":"1"`) {
		t.Error("capítulo de fora do grupo:", mine)
	}
	s.api("tradutor", "GET", "/estatisticas/"+other+"?dias=7", nil, 404)
	s.api("editor", "GET", "/estatisticas?dias=8", nil, 400)
	has(stats("mod", "/estatisticas?dias=7"), `"works":[]`)
}

func TestIssues(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("mod", permModerate)
	s.login("ana")
	s.login("tradutor")
	group := s.api("editor", "POST", "/grupos", map[string]any{"name": "Lua", "active": true}, 200)["id"].(string)
	s.api("editor", "POST", "/grupos/"+group+"/pessoas", map[string]any{"email": "tradutor@x.test"}, 200)
	w := s.work("Obra", map[string]any{"allowed": []string{group}})
	mine, other, draft := s.chapter(w, "1", 2, past()), s.chapter(w, "2", 1, past()), s.chapter(w, "3", 1, nil)
	s.api("editor", "PATCH", "/obras/"+w+"/capitulos", map[string]any{"ids": []string{mine}, "groupId": group}, 200)
	list := func(who string) (out []map[string]any) {
		t.Helper()
		body := s.do(who, "GET", "/api/painel/erros", nil, "").Body.Bytes()
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(who, string(body))
		}
		return out
	}

	s.form("", "/erro/"+mine, 303, "tipo", "ordem")
	s.form("ana", "/erro/"+mine, 400, "tipo", "invento")
	s.form("ana", "/erro/"+mine, 400, "tipo", "outro")
	s.form("ana", "/erro/"+draft, 404, "tipo", "ordem")
	s.form("ana", "/erro/"+other, 204, "tipo", "outro", "detalhe", "balão <b>cortado</b>")
	s.form("ana", "/erro/"+mine, 204, "tipo", "faltando", "pagina", "2")
	s.form("ana", "/erro/"+mine, 204, "tipo", "ordem", "pagina", "-1")
	if got := list("editor"); len(got) != 3 || got[0]["number"] != "2" || got[1]["page"] != 2.0 || got[2]["page"] != nil {
		t.Error("editor:", got)
	}
	if n := s.api("editor", "GET", "/eu", nil, 200)["issues"]; n != 2.0 {
		t.Error("capítulos com erro:", n)
	}
	seen := list("tradutor")
	if len(seen) != 2 || seen[0]["chapterId"] != mine {
		t.Error("grupo:", seen)
	}
	if got := list("mod"); len(got) != 0 {
		t.Error("moderação:", got)
	}

	s.api("tradutor", "POST", "/capitulos/"+other+"/erros/resolver", []any{list("editor")[0]["id"]}, 403)
	s.api("ana", "POST", "/capitulos/"+mine+"/erros/resolver", []any{seen[0]["id"]}, 404)
	s.form("ana", "/erro/"+mine, 204, "tipo", "imagem") // chega depois de a equipe abrir a lista
	s.api("tradutor", "POST", "/capitulos/"+mine+"/erros/resolver", []any{seen[0]["id"], seen[1]["id"]}, 200)
	if got := list("tradutor"); len(got) != 1 || got[0]["kind"] != "imagem" {
		t.Error("depois de resolver:", got)
	}
	for range 6 {
		s.form("ana", "/erro/"+mine, 204, "tipo", "ordem")
	}
	if n := s.text(`SELECT count(*)::text FROM chapter_issues`); n != "8" {
		t.Error(n)
	}
	for range 2 {
		s.form("ana", "/erro/"+mine, 204, "tipo", "ordem")
	}
	s.form("ana", "/erro/"+mine, 429, "tipo", "ordem")
}

func TestHistory(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("ana")
	s.login("bia")
	w := s.work("Obra", nil)
	one, two, three := s.chapter(w, "1", 3, past()), s.chapter(w, "2", 3, past()), s.chapter(w, "3", 3, past())
	read := func(chapter, page string) {
		t.Helper()
		s.form("ana", "/progresso", 204, "capitulo", chapter, "pagina", page)
	}
	// O destaque é o primeiro link para a obra na página inicial.
	panel := func(who, want string) {
		t.Helper()
		_, after, _ := strings.Cut(s.get(who, "/", 200), `class="panels`)
		_, after, _ = strings.Cut(after, `<a href="`)
		if got, _, _ := strings.Cut(after, `"`); got != want {
			t.Errorf("destaque de %q: %s, esperado %s", who, got, want)
		}
	}
	panel("", "/obras/obra")
	panel("ana", "/obras/obra") // nunca leu
	read(one, "3")
	panel("ana", "/obras/obra/2")
	read(two, "2")
	panel("ana", "/obras/obra/2?p=2")
	panel("bia", "/obras/obra")
	read(three, "3")
	panel("ana", "/obras/obra") // em dia
	if !strings.Contains(s.get("ana", "/obras/obra", 200), "Ler de novo") {
		t.Error("quem leu tudo não vê como recomeçar")
	}

	page := s.get("ana", "/historico", 200)
	at := func(text string) int { return strings.Index(page, text) }
	if a, b, c := at("Cap. 3<"), at("Cap. 2<"), at("Cap. 1<"); a < 0 || b < a || c < b || !strings.Contains(page, "Parou na página 2 de 3") {
		t.Error("histórico fora de ordem ou incompleto:", a, b, c)
	}
	if got := s.do("", "GET", "/historico", nil, "").Code; got != 303 {
		t.Error("visitante no histórico:", got)
	}

	s.form("bia", "/historico/"+three+"/apagar", 303, "volta", "/historico")
	panel("ana", "/obras/obra") // o histórico dos outros não muda
	s.form("ana", "/historico/"+three+"/apagar", 303, "volta", "/historico")
	panel("ana", "/obras/obra/2?p=2") // vale o capítulo lido antes
	s.form("ana", "/historico/apagar", 303, "volta", "/historico")
	if page = s.get("ana", "/historico", 200); at("Cap. ") >= 0 {
		t.Error("o histórico não foi apagado")
	}
	if strings.Contains(s.get("ana", "/obras/obra", 200), `class="read"`) {
		t.Error("sobrou marca de lido")
	}
}

func TestSocial(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("mod", permModerate)
	s.login("ana")
	s.login("bia")
	w := s.work("Obra", nil)
	c := s.chapter(w, "1", 1, past())
	draft := s.chapter(w, "2", 1, nil)

	s.form("", "/comentarios/"+c, 303, "texto", "oi") // vai para o login
	s.form("ana", "/comentarios/"+c, 400, "texto", "sem apelido")
	s.form("ana", "/conta", 303, "apelido", "Ana")
	s.form("bia", "/conta", 409, "apelido", "ANA")
	s.form("bia", "/conta", 303, "apelido", "Bia")
	s.form("ana", "/comentarios/"+draft, 404, "texto", "oi")
	s.form("ana", "/comentarios/"+c, 400, "texto", strings.Repeat("é", 1001))
	s.form("ana", "/comentarios/"+c, 303, "texto", "<img src=x>")
	first := s.text(`SELECT id::text FROM comments`)
	s.form("bia", "/comentarios/"+c, 303, "texto", "resposta", "resposta", first)
	reply := s.text(`SELECT id::text FROM comments WHERE parent_id IS NOT NULL`)
	s.form("ana", "/comentarios/"+c, 303, "texto", "resposta da resposta", "resposta", reply)
	if n := s.text(`SELECT count(*)::text FROM comments WHERE parent_id = $1`, first); n != "2" {
		t.Error("respostas na conversa:", n)
	}
	page := s.get("ana", "/obras/obra/1", 200)
	if strings.Contains(page, "<img src=x>") || !strings.Contains(page, "&lt;img src=x&gt;") {
		t.Error("o comentário não foi escapado")
	}
	s.form("bia", "/comentario/"+first+"/apagar", 404)
	for range 3 {
		s.form("ana", "/comentarios/"+c, 303, "texto", "de novo")
	}
	s.form("ana", "/comentarios/"+c, 429, "texto", "demais")

	s.form("bia", "/comentario/"+first+"/denunciar", 200)
	s.form("bia", "/comentario/"+first+"/denunciar", 200) // conta uma vez
	if q := s.api("mod", "GET", "/denuncias", nil, 200)["queue"].([]any); len(q) != 1 || q[0].(map[string]any)["reports"] != 1.0 {
		t.Fatal(q)
	}
	s.api("mod", "DELETE", "/comentarios/"+first, nil, 200)
	if q := s.api("mod", "GET", "/denuncias", nil, 200)["queue"].([]any); len(q) != 0 {
		t.Error(q)
	}
	s.get("ana", "/obras/obra/1", 200)

	private := s.form("ana", "/listas", 303, "titulo", "Minha").Header().Get("Location")
	s.get("bia", private, 404)
	public := s.form("ana", "/listas", 303, "titulo", "Nossa", "publica", "1").Header().Get("Location")
	id := strings.TrimPrefix(public, "/listas/")
	s.form("bia", "/obra/"+w+"/listas", 303, "lista", id) // não é dela
	if n := s.text(`SELECT count(*)::text FROM list_works`); n != "0" {
		t.Error("a obra entrou na lista de outra pessoa")
	}
	s.form("ana", "/obra/"+w+"/listas", 303, "lista", id)
	if !strings.Contains(s.get("", public, 200), "Obra") {
		t.Error("a lista não mostra a obra")
	}
	s.form("bia", public, 404, "titulo", "Tomada")
	s.form("bia", public+"/apagar", 404)
	s.api("mod", "POST", "/listas/"+id+"/ocultar", nil, 200)
	s.get("", public, 404)
	s.get("ana", public, 200)

	s.api("mod", "POST", "/pessoas/"+s.text(`SELECT id::text FROM users WHERE subject = 'bia'`)+"/suspender", nil, 200)
	s.form("bia", "/comentarios/"+c, 403, "texto", "oi")
	s.form("bia", "/conta", 403, "apelido", "Outra Bia")

	s.form("ana", "/conta/apagar", 400)
	s.form("ana", "/conta/apagar", 303, "confirma", "1")
	if n := s.text(`SELECT count(*)::text FROM comments`); n != "2" { // o apagado, que tem resposta da Bia, e a resposta
		t.Error("comentários depois de apagar a conta:", n)
	}
	if n := s.text(`SELECT count(*)::text FROM users WHERE nick = 'Ana'`); n != "0" {
		t.Error("a conta ficou")
	}
}

func TestRequests(t *testing.T) {
	s := open(t)
	s.login("ana")
	r := httptest.NewRequest("POST", "http://site.test/sair", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	if s.h.ServeHTTP(w, r); w.Code != 403 {
		t.Error("POST de outro site:", w.Code)
	}
	if got := s.do("ana", "GET", "/", nil, "").Header().Get("Cache-Control"); got != "private, no-store" {
		t.Error(got)
	}
	s.get("", "/entrar", 503) // Tifaages fora do ar
	s.get("", "/entrar/retorno?code=x&state=", 400)
	for _, path := range []string{"/listas/nao-e-uuid", "/listas/%00", "/obras/%00", "/obras/%ff", "/grupos/%00", "/obras/%ff/1"} {
		s.get("", path, 404)
	}
	s.form("ana", "/obra/%00/nota", 403, "nota", "5")
	var app struct{ Icons []struct{ Src string } }
	if err := json.Unmarshal([]byte(s.get("", "/app.webmanifest", 200)), &app); err != nil || len(app.Icons) != 3 {
		t.Fatal("manifesto:", err, app)
	}
	for _, icon := range app.Icons {
		s.get("", icon.Src, 200)
	}
	s.get("", "/instalar", 200)
	s.get("", "/catalogo?q=%00%ff", 200)
	w = httptest.NewRecorder()
	s.h.ServeHTTP(w, httptest.NewRequest("GET", "http://www.site.test/catalogo?q=a%20b", nil))
	if to := w.Header().Get("Location"); w.Code != 308 || to != "http://site.test/catalogo?q=a%20b" {
		t.Error("www:", w.Code, to)
	}
}

func TestLocal(t *testing.T) {
	for in, want := range map[string]string{"/obras/a?p=2": "/obras/a?p=2", "": "/", "//mal.test": "/", "https://mal.test": "/", `/\mal.test`: "/", "/\tx": "/", "obras": "/", "javascript:x": "/"} {
		if got := local(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestPatchChapters(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("tradutor")
	group := s.api("editor", "POST", "/grupos", map[string]any{"name": "Lua", "active": true}, 200)["id"].(string)
	other := s.api("editor", "POST", "/grupos", map[string]any{"name": "Sol", "active": true}, 200)["id"].(string)
	s.api("editor", "POST", "/grupos/"+group+"/pessoas", map[string]any{"email": "tradutor@x.test"}, 200)
	w := s.work("Obra", map[string]any{"allowed": []string{group}})
	path := "/obras/" + w + "/capitulos"
	soon := time.Now().Add(time.Hour)
	live, planned, empty := s.chapter(w, "1", 1, past()), s.chapter(w, "2", 1, &soon), s.chapter(w, "3", 0, nil)
	foreign := s.chapter(s.work("Outra", nil), "1", 1, nil)
	state := func() string {
		return s.text(`SELECT string_agg(concat_ws(' ', coalesce(g.name, '-'), ai, CASE WHEN published_at IS NULL THEN 'rascunho' WHEN published_at < now() - interval '30 minutes' THEN 'antigo' WHEN published_at <= now() THEN 'novo' ELSE 'agendado' END), ', ' ORDER BY number)
			FROM chapters c LEFT JOIN groups g ON g.id = c.group_id WHERE work_id = $1`, w)
	}
	check := func(who string, in map[string]any, code int, want string) {
		t.Helper()
		s.api(who, "PATCH", path, in, code)
		if got := state(); got != want {
			t.Errorf("%v: %s", in, got)
		}
	}
	start := "- f antigo, - f agendado, - f rascunho"
	check("editor", map[string]any{"ids": []string{}, "ai": true}, 400, start)
	check("editor", map[string]any{"ids": []string{live, foreign}, "ai": true}, 404, start)
	check("editor", map[string]any{"ids": []string{live, planned, empty}, "ai": true, "publish": true}, 400, start) // um sem páginas: nada muda
	check("tradutor", map[string]any{"ids": []string{live}, "groupId": group}, 403, start)

	check("editor", map[string]any{"ids": []string{live, planned}, "groupId": group}, 200, "Lua f antigo, Lua f agendado, - f rascunho")
	check("tradutor", map[string]any{"ids": []string{live, planned}, "groupId": other}, 400, "Lua f antigo, Lua f agendado, - f rascunho")
	check("tradutor", map[string]any{"ids": []string{live, planned}, "groupId": ""}, 400, "Lua f antigo, Lua f agendado, - f rascunho")
	check("tradutor", map[string]any{"ids": []string{live, planned}, "ai": true, "publish": true}, 200, "Lua t antigo, Lua t novo, - f rascunho")
	check("editor", map[string]any{"ids": []string{live, empty}, "groupId": "", "ai": false, "publish": false}, 200, "- f rascunho, Lua t novo, - f rascunho")
}
