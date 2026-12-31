// Package web serve o site do leitor, o painel e a API do painel.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/davidkukert/mangytoons-v2/internal/auth"
	"github.com/davidkukert/mangytoons-v2/internal/config"
	"github.com/davidkukert/mangytoons-v2/internal/media"
	"github.com/davidkukert/mangytoons-v2/internal/push"
	"github.com/davidkukert/mangytoons-v2/internal/source"
	"github.com/davidkukert/mangytoons-v2/internal/store"
	"github.com/davidkukert/mangytoons-v2/internal/translate"
)

//go:embed templates static
var files embed.FS

const (
	sessionTTL = 30 * 24 * time.Hour
	accessTTL  = 10 * time.Minute // validade das permissões lidas no Tifaages
	siteTTL    = time.Hour        // de quanto em quanto tempo o site confere se a conta ainda vale

	// Permissões que o Tifaages entrega.
	permEdit     = "catalogo:editar"
	permModerate = "comentarios:moderar"
)

type Server struct {
	cfg    *config.Config
	store  *store.Store
	auth   *auth.Auth
	media  media.Storage
	push   *push.Sender
	pages  map[string]*template.Template
	assets map[string]string // nome → versão
	issuer string            // origem do Tifaages, para a CSP

	source    *source.Client
	translate *translate.Client // nil sem a chave

	limits   limiter
	checks   sync.WaitGroup
	checking chan struct{} // conferências de conta ao mesmo tempo
}

// tracked põe cada arquivo na fila de remoção antes de gravá-lo. Quem o usa o tira de lá na mesma transação,
// então um envio interrompido em qualquer ponto não deixa arquivo perdido.
type tracked struct {
	media.Storage
	store *store.Store
}

func (t tracked) Put(ctx context.Context, key, contentType string, body []byte) error {
	if err := t.store.Trash(ctx, key); err != nil {
		return err
	}
	return t.Storage.Put(ctx, key, contentType, body)
}

// Wait espera as conferências de conta em andamento, para não perder um refresh token já trocado.
func (s *Server) Wait() { s.checks.Wait() }

func New(c *config.Config, st *store.Store, a *auth.Auth, m media.Storage, p *push.Sender) (*Server, error) {
	s := &Server{cfg: c, store: st, auth: a, media: tracked{m, st}, push: p, checking: make(chan struct{}, 4), pages: map[string]*template.Template{}, assets: map[string]string{},
		source: source.New(), translate: translate.New(c.CloudflareAccount, c.CloudflareAIToken)}
	u, err := url.Parse(c.Issuer)
	if err != nil {
		return nil, err
	}
	s.issuer = u.Scheme + "://" + u.Host
	err = fs.WalkDir(files, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := files.ReadFile(path)
		sum := sha256.Sum256(body)
		s.assets[strings.TrimPrefix(path, "static/")] = hex.EncodeToString(sum[:5])
		return err
	})
	if err != nil {
		return nil, err
	}
	base, err := template.New("").Funcs(s.funcs()).ParseFS(files, "templates/layout.html")
	if err != nil {
		return nil, err
	}
	names, err := fs.Glob(files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if name == "templates/layout.html" {
			continue
		}
		t, err := template.Must(base.Clone()).ParseFS(files, name)
		if err != nil {
			return nil, err
		}
		s.pages[strings.TrimSuffix(strings.TrimPrefix(name, "templates/"), ".html")] = t
	}
	return s, nil
}

// visit é uma requisição, com a pessoa que entrou (nil para visitante).
type visit struct {
	http.ResponseWriter
	r    *http.Request
	user *store.Session
	hash []byte
}

type handler func(*visit) error

// problem é um erro que a pessoa pode ler.
type problem struct {
	code int
	text string
}

func (p problem) Error() string { return p.text }

func (s *Server) Handler() http.Handler {
	pages := http.NewServeMux()
	for pattern, h := range map[string]handler{
		"GET /{$}":                         s.home,
		"GET /catalogo":                    s.catalog,
		"GET /obras/{slug}":                s.work,
		"GET /obras/{slug}/{number}":       s.chapter,
		"GET /grupos/{slug}":               s.group,
		"GET /listas":                      s.lists,
		"GET /listas/{id}":                 s.list,
		"GET /biblioteca":                  s.signedIn(s.library),
		"GET /historico":                   s.signedIn(s.history),
		"GET /avisos":                      s.signedIn(s.notices),
		"POST /aparelho":                   s.signedIn(s.saveDevice),
		"POST /aparelho/teste":             s.signedIn(s.testDevice),
		"POST /aparelho/parar":             s.signedIn(s.dropDevice),
		"POST /historico/apagar":           s.signedIn(s.forgetHistory),
		"POST /historico/{chapter}/apagar": s.signedIn(s.forgetHistory),
		"GET /conta":                       s.signedIn(s.account),
		"GET /instalar": func(v *visit) error {
			return s.render(v, "install", view{Title: "Instalar no celular", Desc: "Como pôr o Mangytoons na tela inicial do celular."})
		},
		"GET /entrar":                    s.login,
		"GET " + auth.CallbackPath:       s.callback,
		"POST /sair":                     s.logout,
		"POST /adulto":                   s.adult,
		"POST /conta":                    s.signedIn(s.saveAccount),
		"POST /conta/apagar":             s.signedIn(s.deleteAccount),
		"POST /progresso":                s.progress,
		"POST /leitura":                  s.countRead,
		"POST /biblioteca/{work}":        s.signedIn(s.setLibrary),
		"POST /biblioteca/{work}/avisos": s.signedIn(s.muteWork),
		"POST /erro/{chapter}":           s.signedIn(s.addIssue),
		"POST /comentarios/{chapter}":    s.signedIn(s.addComment),
		"POST /comentario/{id}/{do}":     s.signedIn(s.commentAction),
		"POST /listas":                   s.signedIn(s.saveList),
		"POST /listas/{id}":              s.signedIn(s.saveList),
		"POST /listas/{id}/{do}":         s.signedIn(s.listAction),
		"POST /obra/{work}/nota":         s.signedIn(s.rate),
		"POST /obra/{work}/listas":       s.signedIn(s.setLists),
		"GET /painel/{path...}":          s.panel,
		"GET /painel":                    func(v *visit) error { return v.redirect("/painel/") },
		"/":                              func(*visit) error { return store.ErrNotFound },
	} {
		pages.Handle(pattern, s.page(h))
	}
	for pattern, h := range s.panelAPI() {
		pages.Handle(pattern, s.api(h))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.store.Ping(r.Context()); err != nil {
			http.Error(w, "banco indisponível", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "User-agent: *\nDisallow: /painel\nDisallow: /entrar\nSitemap: %s/sitemap.xml\n", s.cfg.AppURL)
	})
	mux.HandleFunc("GET /sitemap.xml", s.sitemap)
	mux.HandleFunc("GET /app.webmanifest", s.manifest)
	static, _ := fs.Sub(files, "static")
	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) { // na raiz, para valer no site todo
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, static, "sw.js")
	})
	assets := http.StripPrefix("/static/", http.FileServerFS(static))
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		cache := "public, max-age=3600"
		if v := r.URL.Query().Get("v"); v != "" && v == s.assets[strings.TrimPrefix(r.URL.Path, "/static/")] {
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
		assets.ServeHTTP(w, r)
	})
	if s.cfg.MediaDir != "" {
		mux.Handle("GET /media/", http.StripPrefix("/media/", media.Handler(s.cfg.MediaDir)))
	}
	mux.Handle("/", http.NewCrossOriginProtection().Handler(pages))
	return s.headers(mux)
}

func (s *Server) headers(next http.Handler) http.Handler {
	images := "'self' data: blob:"
	if s.cfg.MediaURL != "" {
		images += " " + s.cfg.MediaURL
	}
	csp := "default-src 'self'; img-src " + images + "; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self' " + s.issuer
	scheme, host, _ := strings.Cut(s.cfg.AppURL, "://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// O login volta sempre para o endereço principal, onde o cookie criado no www não existe.
		if r.Host == "www."+host {
			http.Redirect(w, r, scheme+"://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
			return
		}
		h := w.Header()
		if r.URL.Path == "/static/unpack.js" { // o único que roda WebAssembly; um worker segue a política da própria resposta
			h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'")
		} else {
			h.Set("Content-Security-Policy", csp)
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if s.cfg.Secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) visit(w http.ResponseWriter, r *http.Request) (*visit, error) {
	w.Header().Set("Cache-Control", "private, no-store") // o Cloudflare não pode guardar páginas de uma pessoa
	v := &visit{ResponseWriter: w, r: r}
	c, err := r.Cookie(s.cookie("sessao"))
	if err != nil {
		return v, nil
	}
	v.hash = hashToken(c.Value)
	v.user, err = s.store.Session(r.Context(), v.hash)
	if errors.Is(err, store.ErrNotFound) {
		err = nil
	}
	return v, err
}

func (s *Server) page(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		v, err := s.visit(w, r)
		if err == nil {
			s.check(v)
			err = h(v)
		}
		if err == nil {
			return
		}
		p := problem{http.StatusInternalServerError, "Algo deu errado. Tente de novo em alguns instantes."}
		if !errors.As(err, &p) {
			if errors.Is(err, store.ErrNotFound) {
				p = problem{http.StatusNotFound, "Não encontramos esta página. Ela pode ter mudado de endereço ou saído do ar."}
			} else if r.Context().Err() == nil {
				slog.Error("falha na página", "caminho", r.URL.Path, "erro", err)
			}
		}
		w.WriteHeader(p.code)
		if err := s.render(v, "message", view{Title: "Aviso", Data: p.text}); err != nil {
			slog.Error("falha na página de erro", "erro", err)
		}
	})
}

func (s *Server) signedIn(h handler) handler {
	return func(v *visit) error {
		if v.user != nil {
			return h(v)
		}
		back := v.r.URL.RequestURI()
		if v.r.Method != http.MethodGet {
			back = v.r.FormValue("volta")
		}
		return v.redirect("/entrar?volta=" + url.QueryEscape(back))
	}
}

func (v *visit) redirect(to string) error {
	http.Redirect(v, v.r, to, http.StatusSeeOther)
	return nil
}

// back volta para o endereço informado no formulário, só dentro do site.
func (v *visit) back() error { return v.redirect(local(v.r.FormValue("volta"))) }

func local(path string) string {
	u, err := url.Parse(path)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\\r\n\t") {
		return "/"
	}
	return path
}

func (v *visit) userID() string {
	if v.user == nil {
		return ""
	}
	return v.user.UserID
}

// Sessão

func (s *Server) cookie(name string) string {
	if s.cfg.Secure() {
		return "__Host-" + name
	}
	return name
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, age time.Duration) {
	c := &http.Cookie{Name: s.cookie(name), Value: value, Path: "/", MaxAge: int(age / time.Second), HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func hashToken(t string) []byte { sum := sha256.Sum256([]byte(t)); return sum[:] }

func (s *Server) login(v *visit) error {
	to, state, nonce, pkce, err := s.auth.Start()
	if err != nil {
		slog.Error("login indisponível", "erro", err)
		return problem{http.StatusServiceUnavailable, "O login está fora do ar agora. Tente de novo em alguns instantes."}
	}
	saved := url.Values{"state": {state}, "nonce": {nonce}, "pkce": {pkce}, "volta": {local(v.r.FormValue("volta"))}}
	s.setCookie(v, "login", saved.Encode(), time.Hour)
	return v.redirect(to)
}

func (s *Server) callback(v *visit) error {
	again := problem{http.StatusBadRequest, "Não foi possível entrar. Clique em Entrar para tentar de novo."}
	c, err := v.r.Cookie(s.cookie("login"))
	if err != nil {
		return again
	}
	s.setCookie(v, "login", "", 0)
	saved, _ := url.ParseQuery(c.Value)
	state := saved.Get("state")
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(v.r.FormValue("state"))) != 1 {
		return again
	}
	id, err := s.auth.Finish(v.r.Context(), v.r.FormValue("code"), saved.Get("nonce"), saved.Get("pkce"))
	if err != nil {
		slog.Warn("login recusado", "erro", err, "motivo", v.r.FormValue("error"))
		return again
	}
	if v.user != nil {
		if err := s.store.Logout(v.r.Context(), v.hash); err != nil {
			return err
		}
	}
	token := rand.Text()
	if err := s.store.Login(v.r.Context(), id.Subject, hashToken(token), store.Session{Name: id.Name, Email: id.Email,
		IDToken: id.IDToken, Refresh: id.Refresh, Permissions: id.Permissions}, sessionTTL); err != nil {
		return err
	}
	if device := s.deviceID(v); device != "" { // a sessão anterior pode ter vencido sem a pessoa sair
		if err := s.store.DropForeignDevice(v.r.Context(), device, id.Subject); err != nil {
			return err
		}
	}
	s.setCookie(v, "sessao", token, sessionTTL)
	return v.redirect(local(saved.Get("volta")))
}

func (s *Server) logout(v *visit) error {
	s.setCookie(v, "sessao", "", 0)
	if v.user == nil {
		return v.redirect("/")
	}
	if err := s.forgetDevice(v); err != nil { // os avisos são de quem saiu
		return err
	}
	if err := s.store.Logout(v.r.Context(), v.hash); err != nil {
		return err
	}
	return v.redirect(s.auth.LogoutURL(v.user.IDToken))
}

// renew relê as permissões no Tifaages quando estão velhas. Um acesso encerrado lá também acaba aqui.
func (s *Server) renew(ctx context.Context, v *visit) error {
	if v.user == nil || time.Since(v.user.CheckedAt) < accessTTL {
		return nil
	}
	user, err := s.store.RenewSession(ctx, v.hash, accessTTL, func(ctx context.Context, u *store.Session) error {
		id, err := s.auth.Renew(ctx, u.Refresh)
		if id != nil {
			u.Refresh = id.Refresh
		}
		if err == nil {
			u.Permissions = id.Permissions
		}
		return err
	})
	if errors.Is(err, auth.ErrEnded) {
		v.user = nil
		return s.store.Logout(context.WithoutCancel(ctx), v.hash)
	}
	if err == nil {
		v.user = user
	}
	return err
}

// check confere no Tifaages, sem atrasar a página, se a conta ainda vale. Bloqueada lá, a pessoa sai daqui na
// visita seguinte. Com o Tifaages fora do ar, o site continua como está e tenta de novo depois.
func (s *Server) check(v *visit) {
	if v.user == nil || v.r.Method != http.MethodGet || time.Since(v.user.CheckedAt) < siteTTL {
		return
	}
	select {
	case s.checking <- struct{}{}:
	default:
		return // já há muitas em andamento; fica para a próxima visita
	}
	if !s.limits.allow("conta "+string(v.hash), 1, 5*time.Minute) {
		<-s.checking
		return
	}
	copied := visit{user: v.user, hash: v.hash}
	s.checks.Go(func() {
		defer func() { <-s.checking }()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := s.renew(ctx, &copied); err != nil {
			slog.Warn("não foi possível conferir a conta", "erro", err)
		}
	})
}

func (v *visit) can(permission string) bool {
	return v.user != nil && slices.Contains(v.user.Permissions, permission)
}

// manifest permite instalar o site na tela inicial do celular.
func (s *Server) manifest(w http.ResponseWriter, _ *http.Request) {
	icon := func(name, size, purpose string) map[string]string {
		return map[string]string{"src": s.asset(name), "sizes": size, "type": "image/png", "purpose": purpose}
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	json.NewEncoder(w).Encode(map[string]any{
		"id": "/", "start_url": "/", "scope": "/", "display": "standalone", "lang": "pt-BR",
		"name": "Mangytoons", "short_name": "Mangytoons", "description": "Leia mangás, manhwas, manhuas e webtoons em português.",
		"theme_color": "#111111", "background_color": "#111111",
		"icons": []map[string]string{icon("icon-192.png", "192x192", "any"), icon("icon-512.png", "512x512", "any"), icon("icon-maskable.png", "512x512", "maskable")},
	})
}

func (s *Server) asset(name string) string { return "/static/" + name + "?v=" + s.assets[name] }

// Páginas

type view struct {
	Title string
	Desc  string
	Image string // capa, para o compartilhamento
	Data  any

	User    *store.Session
	Staff   bool // mostra o link do painel
	Notices int  // avisos novos
	Path    string
	URL     string
	Section string
}

func (s *Server) render(v *visit, name string, data view) error {
	data.User, data.Path, data.Section = v.user, v.r.URL.RequestURI(), name
	data.URL = s.cfg.AppURL + v.r.URL.EscapedPath()
	if v.user != nil {
		data.Staff = v.can(permEdit) || v.can(permModerate)
		if !data.Staff {
			groups, err := s.store.GroupsOf(v.r.Context(), v.user.UserID, "")
			if err != nil {
				return err
			}
			data.Staff = len(groups) > 0
		}
		if name != "chapter" { // o leitor não mostra o sino
			var err error
			if data.Notices, err = s.store.NewNotices(v.r.Context(), v.user.UserID); err != nil {
				return err
			}
		}
	}
	var out bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&out, "layout", data); err != nil {
		return err
	}
	v.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err := out.WriteTo(v)
	return err
}

func (s *Server) mediaURL(key string) string {
	if s.cfg.MediaURL != "" {
		return s.cfg.MediaURL + "/" + key
	}
	return "/media/" + key
}

func (s *Server) coverURL(base string, width int) string {
	if base == "" {
		return ""
	}
	return s.mediaURL(media.CoverKey(base, width))
}

func (s *Server) funcs() template.FuncMap {
	return template.FuncMap{
		"asset": s.asset,
		"media": s.mediaURL,
		"cover": s.coverURL,
		"absolute": func(u string) string {
			if strings.HasPrefix(u, "/") {
				return s.cfg.AppURL + u
			}
			return u
		},
		"label":  func(v string) string { return labels[v] },
		"ago":    ago,
		"cut":    cut,
		"add":    func(a, b int) int { return a + b },
		"slug":   store.Slug,
		"source": source.Link,
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"plural": func(n int, one, many string) string {
			if n == 1 {
				return "1 " + one
			}
			return fmt.Sprint(n, " ", many)
		},
	}
}

var labels = map[string]string{
	"manga": "Mangá", "manhwa": "Manhwa", "manhua": "Manhua", "webtoon": "Webtoon", "outro": "Outro",
	"andamento": "Em andamento", "completa": "Completa", "hiato": "Em hiato", "cancelada": "Cancelada",
}

func ago(t *time.Time) string {
	if t == nil {
		return ""
	}
	d := time.Since(*t)
	unit := func(n int, one, many string) string {
		if n == 1 {
			return "há 1 " + one
		}
		return fmt.Sprintf("há %d %s", n, many)
	}
	switch days := int(d.Hours() / 24); {
	case d < time.Minute:
		return "agora"
	case d < time.Hour:
		return unit(int(d.Minutes()), "minuto", "minutos")
	case days < 1:
		return unit(int(d.Hours()), "hora", "horas")
	case days < 30:
		return unit(days, "dia", "dias")
	case days < 365:
		return unit(days/30, "mês", "meses")
	default:
		return unit(days/365, "ano", "anos")
	}
}
