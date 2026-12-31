package web

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"

	"github.com/davidkukert/mangytoons-v2/internal/auth"
	"github.com/davidkukert/mangytoons-v2/internal/config"
	"github.com/davidkukert/mangytoons-v2/internal/store"
)

func (s *site) exec(sql string, args ...any) {
	s.Helper()
	if _, err := s.db.Exec(s.Context(), sql, args...); err != nil {
		s.Fatal(sql, err)
	}
}

// O pedido grande de quem não pode editar é recusado sem ser lido, e o de quem pode tem limite.
func TestBodyLimit(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("ana")
	w := s.work("Obra", nil)
	c := s.chapter(w, "1", 1, past())
	big := []byte(`["` + strings.Repeat("a", 2<<20) + `"]`)
	for _, to := range []string{"POST /capitulos/" + c + "/erros/resolver", "PUT /capitulos/" + c + "/paginas", "PATCH /obras/" + w + "/capitulos", "POST /obras/" + w + "/capitulos", "PUT /capitulos/" + c} {
		method, path, _ := strings.Cut(to, " ")
		body := bytes.NewReader(big)
		r := httptest.NewRequest(method, "http://site.test/api/painel"+path, body)
		r.AddCookie(&http.Cookie{Name: "sessao", Value: "ana"})
		res := httptest.NewRecorder()
		s.h.ServeHTTP(res, r)
		if res.Code != 403 && res.Code != 404 || body.Len() != len(big) {
			t.Errorf("%s: %d, %d bytes lidos", to, res.Code, len(big)-body.Len())
		}
		s.api("editor", method, path, big, 400)
	}
}

func TestSuspension(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.login("mod", permModerate)
	s.login("bia")
	c := s.chapter(s.work("Obra", nil), "1", 1, past())
	s.form("bia", "/conta", 303, "apelido", "Bia")
	public := s.form("bia", "/listas", 303, "titulo", "Nossa", "publica", "1").Header().Get("Location")
	s.get("", public, 200)
	id := func() string { return s.text(`SELECT id::text FROM users WHERE subject = 'bia'`) }
	s.api("mod", "POST", "/pessoas/"+id()+"/suspender", nil, 200)
	s.get("", public, 404)
	s.get("bia", public, 200)
	if strings.Contains(s.get("bia", "/conta", 200), `name="apelido"`) {
		t.Error("a conta suspensa ainda oferece trocar o apelido")
	}
	s.form("bia", "/conta/apagar", 303, "confirma", "1")
	if n := s.text(`SELECT count(*)::text FROM suspensions WHERE encode(subject_hash, 'escape') LIKE '%bia%'`); n != "0" {
		t.Error("o login ficou legível")
	}
	s.login("bia")
	s.form("bia", "/conta", 403, "apelido", "Nova")
	s.form("bia", "/comentarios/"+c, 403, "texto", "oi")
	s.api("mod", "DELETE", "/pessoas/"+id()+"/suspender", nil, 200)
	s.form("bia", "/conta/apagar", 303, "confirma", "1")
	s.login("bia")
	s.form("bia", "/conta", 303, "apelido", "Nova")
}

func TestNicks(t *testing.T) {
	s := open(t)
	s.login("ana")
	s.login("mod", permModerate)
	for _, nick := range []string{"Admin", "ADMIN 1", "Mangytoons Oficial", "Moderação", "Аna", "Ｍangytoons", "e\u200bquipe"} {
		s.form("ana", "/conta", 400, "apelido", nick)
	}
	for _, nick := range []string{"João Ávila", "さくらー", "漫画好き", "Adminson", "Modesto"} {
		s.form("ana", "/conta", 303, "apelido", nick)
	}
	s.form("mod", "/conta", 303, "apelido", "Moderação")
}

func TestLimits(t *testing.T) {
	var l limiter
	for i := range 4 {
		if got := l.allow("a", 3, time.Hour); got != (i < 3) {
			t.Error(i, got)
		}
	}
	if !l.allow("b", 1, time.Nanosecond) {
		t.Error("as chaves se misturam")
	}
	time.Sleep(time.Microsecond)
	if !l.allow("b", 1, time.Hour) {
		t.Error("a janela não acaba")
	}
}

func TestWorksList(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	s.exec(`INSERT INTO works (slug, title, alt_titles, search_text, kind, status, direction) SELECT 'o' || n, 'Obra ' || n, ARRAY['Título ' || n], 'obra ' || n || ' | titulo ' || n, 'manga', 'andamento', 'rtl' FROM generate_series(1, 150) n`)
	size := func(query string) (int, bool) {
		out := s.api("editor", "GET", "/obras?"+query, nil, 200)
		return len(out["works"].([]any)), out["more"].(bool)
	}
	for query, want := range map[string]int{"": 100, "n=200": 150, "q=T%C3%ADtulo+77": 1, "q=OBRA+15": 2, "q=%00%ff": 100, "q=nada": 0} {
		if n, more := size(query); n != want || more != (want == 100) {
			t.Errorf("%q: %d, %v", query, n, more)
		}
	}
	// Um grupo inexistente desfaz a obra inteira.
	s.api("editor", "POST", "/obras", map[string]any{"title": "Metade", "kind": "manga", "status": "andamento", "direction": "rtl", "allowed": []string{"00000000-0000-0000-0000-000000000000"}}, 404)
	if n := s.text(`SELECT count(*)::text FROM works WHERE title = 'Metade'`); n != "0" {
		t.Error("sobrou a obra sem os grupos")
	}
}

func TestPageCount(t *testing.T) {
	s := open(t)
	s.login("editor", permEdit)
	c := s.chapter(s.work("Obra", nil), "1", 3, past())
	if n := s.text(`SELECT count(*)::text FROM trash`); n != "0" {
		t.Error("páginas em uso na fila de remoção:", n)
	}
	s.api("editor", "DELETE", "/paginas/"+s.text(`SELECT id::text FROM pages LIMIT 1`), nil, 200)
	if n := s.text(`SELECT page_count::text FROM chapters WHERE id = $1`, c); n != "2" {
		t.Error("páginas:", n)
	}
}

// Um arquivo que não sai não segura os outros, e o envio interrompido fica na fila.
func TestCleanup(t *testing.T) {
	s := open(t)
	if err := s.srv.media.Put(t.Context(), "paginas/a.webp", "image/webp", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Trash(t.Context(), "paginas/b.webp", "paginas/c.webp"); err != nil {
		t.Fatal(err)
	}
	s.exec(`UPDATE trash SET created_at = now() - interval '2 hours'`)
	err := s.st.Cleanup(t.Context(), func(_ context.Context, key string) error {
		if key == "paginas/a.webp" {
			return errors.New("não sai")
		}
		return nil
	})
	if left := s.text(`SELECT string_agg(key, ' ') FROM trash`); err == nil || left != "paginas/a.webp" {
		t.Error("na fila:", left, err)
	}
}

func TestRenewSession(t *testing.T) {
	s := open(t)
	s.login("ana")
	s.exec(`UPDATE sessions SET checked_at = now() - interval '2 hours'`)
	hash, calls, started, answer := hashToken("ana"), atomic.Int32{}, make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	var all sync.WaitGroup
	renew := func(ctx context.Context) {
		out, err := s.st.RenewSession(ctx, hash, time.Hour, func(ctx context.Context, u *store.Session) error {
			calls.Add(1)
			close(started)
			<-answer
			u.Refresh, u.Permissions = []byte("novo"), []string{"p"}
			return ctx.Err()
		})
		if err != nil || string(out.Permissions[0]) != "p" {
			t.Error("renovação:", err)
		}
	}
	all.Go(func() { renew(ctx) })
	<-started
	cancel() // o navegador desistiu no meio
	for range 30 {
		all.Go(func() { renew(t.Context()) })
	}
	time.Sleep(50 * time.Millisecond)
	quick, done := context.WithTimeout(t.Context(), 2*time.Second)
	defer done()
	if err := s.st.Ping(quick); err != nil {
		t.Error("o banco ficou sem conexões:", err)
	}
	close(answer)
	all.Wait()
	if n := calls.Load(); n != 1 {
		t.Error("trocas do mesmo token:", n)
	}
	if got := s.text(`SELECT convert_from(refresh, 'UTF8') FROM sessions`); got != "novo" {
		t.Error("token guardado:", got)
	}

	// A troca deu certo e a leitura seguinte falhou: o token novo fica, as permissões não mudam.
	s.exec(`UPDATE sessions SET checked_at = now() - interval '2 hours'`)
	_, err := s.st.RenewSession(t.Context(), hash, time.Hour, func(_ context.Context, u *store.Session) error {
		u.Refresh, u.Permissions = []byte("terceiro"), nil
		return errors.New("fora do ar")
	})
	if got := s.text(`SELECT convert_from(refresh, 'UTF8') || permissions[1] || (checked_at < now() - interval '1 hour') || (renewing_until IS NULL) FROM sessions`); err == nil || got != "terceiroptruetrue" {
		t.Error(got, err)
	}
}

// tifaages imita o servidor de login; cada refresh token vale uma vez.
type tifaages struct {
	url     string
	mu      sync.Mutex
	key     *rsa.PrivateKey
	subject string
	nonce   string
	blocked bool
	refresh int
}

func (f *tifaages) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/userinfo" {
		json.NewEncoder(w).Encode(map[string]any{"sub": f.subject, "name": f.subject, "email": f.subject + "@x.test", "permissions": []string{}})
		return
	}
	if r.FormValue("grant_type") == "refresh_token" && (f.blocked || r.FormValue("refresh_token") != fmt.Sprint("r", f.refresh)) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error": "invalid_grant"}`)
		return
	}
	f.refresh++
	claims := fmt.Sprintf(`{"iss": %q, "aud": "app", "sub": %q, "nonce": %q, "exp": %d}`, f.url, f.subject, f.nonce, time.Now().Add(time.Hour).Unix())
	json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "token_type": "Bearer", "expires_in": 600, "refresh_token": fmt.Sprint("r", f.refresh),
		"id_token": oidctest.SignIDToken(f.key, "k", "RS256", claims)})
}

func TestBlockedAccount(t *testing.T) {
	s := open(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fake := &tifaages{key: key}
	keys := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: crypto.PublicKey(key.Public()), KeyID: "k", Algorithm: "RS256"}}}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	fake.url = server.URL
	keys.SetIssuer(server.URL)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"issuer": server.URL, "authorization_endpoint": server.URL + "/auth", "token_endpoint": server.URL + "/token",
			"userinfo_endpoint": server.URL + "/userinfo", "jwks_uri": server.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.Handle("/keys", keys)
	mux.Handle("/", fake)
	if s.srv.auth, err = auth.New(&config.Config{AppURL: "http://site.test", Issuer: server.URL, ClientID: "app", ClientSecret: "x"}); err != nil {
		t.Fatal(err)
	}

	cookies := map[string]string{}
	visit := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://site.test"+path, nil)
		for k, v := range cookies {
			r.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		w := httptest.NewRecorder()
		s.h.ServeHTTP(w, r)
		for _, c := range w.Result().Cookies() {
			cookies[c.Name] = c.Value
		}
		return w
	}
	enter := func(subject string) {
		t.Helper()
		to, err := url.Parse(visit("/entrar").Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		fake.subject, fake.nonce = subject, to.Query().Get("nonce")
		if w := visit("/entrar/retorno?code=c&state=" + to.Query().Get("state")); w.Code != 303 {
			t.Fatal("entrar:", w.Code, w.Body)
		}
	}
	const old = `UPDATE sessions SET checked_at = now() - interval '2 hours'`
	inside := func() bool { return visit("/historico").Code == 200 }

	enter("ana")
	s.exec(`INSERT INTO devices (user_id, endpoint, p256dh, auth, chapters, replies) SELECT id, 'https://fcm.googleapis.com/x', '', '', true, true FROM users`)
	cookies["aparelho"] = s.text(`SELECT id::text FROM devices`)
	enter("ana")
	if n := s.text(`SELECT count(*)::text FROM devices`); n != "1" {
		t.Error("o aparelho da própria pessoa saiu")
	}
	enter("bia") // outra pessoa no mesmo navegador
	if n := s.text(`SELECT count(*)::text FROM devices`); n != "0" {
		t.Error("o aparelho continua com quem saiu")
	}

	s.exec(old)
	if !inside() {
		t.Fatal("a visita não pode esperar a conferência")
	}
	s.srv.Wait()
	if n := s.text(`SELECT count(*)::text FROM sessions s JOIN users u ON u.id = s.user_id WHERE u.subject = 'bia' AND checked_at > now() - interval '1 minute'`); n != "1" || !inside() {
		t.Error("a conferência não renovou a sessão:", n)
	}
	fake.blocked = true
	s.exec(old)
	s.srv.limits = limiter{}
	inside()
	s.srv.Wait()
	if inside() {
		t.Error("a conta bloqueada continua no site")
	}
}
