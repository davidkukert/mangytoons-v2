package web

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/davidkukert/mangytoons-v2/internal/media"
	"github.com/davidkukert/mangytoons-v2/internal/store"
)

func (s *Server) panel(v *visit) error {
	if v.user == nil {
		return v.redirect("/entrar?volta=" + url.QueryEscape(v.r.URL.RequestURI()))
	}
	v.Header().Set("Content-Type", "text/html; charset=utf-8")
	return s.pages["panel"].ExecuteTemplate(v, "panel", nil)
}

// staff é quem usa o painel: editores mexem em tudo; a equipe de um grupo, só nos capítulos dele, nas
// obras liberadas; moderadores, nas denúncias.
type staff struct {
	*visit
	edit, moderate bool
}

type apiHandler func(*staff) (any, error)

func (s *Server) api(h apiHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, media.MaxBytes)
		v, err := s.visit(w, r)
		if err == nil {
			err = s.renew(r.Context(), v)
		}
		var out any
		if err == nil {
			if v.user == nil {
				err = problem{http.StatusUnauthorized, "Entre de novo para continuar."}
			} else {
				out, err = h(&staff{v, v.can(permEdit), v.can(permModerate)})
			}
		}
		code := http.StatusOK
		if err != nil {
			var p problem
			var image media.ErrImage
			var large *http.MaxBytesError
			switch {
			case errors.As(err, &p):
			case errors.As(err, &image):
				p = problem{http.StatusBadRequest, image.Error()}
			case errors.As(err, &large):
				p = problem{http.StatusRequestEntityTooLarge, "o arquivo passa de 20 MB"}
			case errors.Is(err, store.ErrNotFound):
				p = problem{http.StatusNotFound, "Não encontrado. Pode ter sido apagado em outra aba."}
			default:
				p = problem{http.StatusInternalServerError, "Algo deu errado. Tente de novo."}
				if r.Context().Err() == nil {
					slog.Error("falha no painel", "caminho", r.URL.Path, "erro", err)
				}
			}
			code, out = p.code, map[string]string{"error": p.text}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(out)
	})
}

var errForbidden = problem{http.StatusForbidden, "Você não tem permissão para isso."}

func editor(h apiHandler) apiHandler {
	return func(v *staff) (any, error) {
		if !v.edit {
			return nil, errForbidden
		}
		return h(v)
	}
}

func moderator(h apiHandler) apiHandler {
	return func(v *staff) (any, error) {
		if !v.moderate {
			return nil, errForbidden
		}
		return h(v)
	}
}

// maxJSON basta para o maior pedido do painel. Só as imagens usam o limite de api.
const maxJSON = 1 << 20

func (v *staff) read(into any) error {
	if err := json.NewDecoder(http.MaxBytesReader(v, v.r.Body, maxJSON)).Decode(into); err != nil {
		return problem{http.StatusBadRequest, "Pedido inválido."}
	}
	return nil
}

func bad(text string) error { return problem{http.StatusBadRequest, text} }

func (s *Server) panelAPI() map[string]apiHandler {
	const p = "/api/painel"
	return map[string]apiHandler{
		"GET " + p + "/eu":                        s.apiMe,
		"GET " + p + "/obras":                     s.apiWorks,
		"POST " + p + "/obras":                    editor(s.apiSaveWork),
		"GET " + p + "/importar":                  editor(s.apiSearchSource),
		"POST " + p + "/importar/{id}":            editor(s.apiImport),
		"POST " + p + "/traduzir":                 editor(s.apiTranslate),
		"GET " + p + "/obras/{id}":                s.apiWork,
		"PUT " + p + "/obras/{id}":                editor(s.apiSaveWork),
		"DELETE " + p + "/obras/{id}":             editor(func(v *staff) (any, error) { return nil, s.store.DeleteWork(v.r.Context(), v.r.PathValue("id")) }),
		"PUT " + p + "/obras/{id}/capa":           editor(s.apiCover),
		"POST " + p + "/obras/{id}/capa/mangadex": editor(s.apiImportCover),
		"POST " + p + "/obras/{id}/capitulos":     s.apiSaveChapter,
		"PATCH " + p + "/obras/{id}/capitulos":    s.apiPatchChapters,
		"GET " + p + "/capitulos/{id}":            s.apiChapter,
		"PUT " + p + "/capitulos/{id}":            s.apiSaveChapter,
		"DELETE " + p + "/capitulos/{id}":         s.apiDeleteChapter,
		"POST " + p + "/capitulos/{id}/paginas":   s.apiAddPage,
		"PUT " + p + "/capitulos/{id}/paginas":    s.apiOrderPages,
		"DELETE " + p + "/paginas/{id}":           s.apiDeletePage,

		"GET " + p + "/estatisticas":      s.apiStats,
		"GET " + p + "/estatisticas/{id}": s.apiWorkStats,

		"GET " + p + "/erros":                          s.apiIssues,
		"POST " + p + "/capitulos/{id}/erros/resolver": s.apiResolveIssues,

		"GET " + p + "/grupos":               editor(func(v *staff) (any, error) { return s.store.Groups(v.r.Context()) }),
		"POST " + p + "/grupos":              editor(s.apiSaveGroup),
		"GET " + p + "/grupos/{id}":          editor(s.apiGroup),
		"PUT " + p + "/grupos/{id}":          editor(s.apiSaveGroup),
		"DELETE " + p + "/grupos/{id}":       editor(func(v *staff) (any, error) { return nil, s.store.DeleteGroup(v.r.Context(), v.r.PathValue("id")) }),
		"POST " + p + "/grupos/{id}/pessoas": editor(s.apiAddMember),
		"DELETE " + p + "/grupos/{id}/pessoas/{user}": editor(func(v *staff) (any, error) {
			return nil, s.store.RemoveMember(v.r.Context(), v.r.PathValue("id"), v.r.PathValue("user"))
		}),

		"GET " + p + "/denuncias":                 moderator(s.apiQueue),
		"POST " + p + "/denuncias/{id}/manter":    moderator(func(v *staff) (any, error) { return nil, s.store.Dismiss(v.r.Context(), v.r.PathValue("id")) }),
		"DELETE " + p + "/comentarios/{id}":       moderator(func(v *staff) (any, error) { return nil, s.store.DeleteComment(v.r.Context(), v.r.PathValue("id"), "") }),
		"POST " + p + "/listas/{id}/ocultar":      moderator(func(v *staff) (any, error) { return nil, s.store.HideList(v.r.Context(), v.r.PathValue("id")) }),
		"POST " + p + "/pessoas/{id}/suspender":   moderator(func(v *staff) (any, error) { return nil, s.store.SetMuted(v.r.Context(), v.r.PathValue("id"), true) }),
		"DELETE " + p + "/pessoas/{id}/suspender": moderator(func(v *staff) (any, error) { return nil, s.store.SetMuted(v.r.Context(), v.r.PathValue("id"), false) }),
	}
}

func (s *Server) apiMe(v *staff) (any, error) {
	groups, err := s.store.GroupsOf(v.r.Context(), v.user.UserID, "")
	if err != nil {
		return nil, err
	}
	issues, err := s.store.IssueChapters(v.r.Context(), v.member())
	return map[string]any{"name": v.user.Name, "edit": v.edit, "moderate": v.moderate, "translate": s.translate != nil, "groups": groups, "issues": issues}, err
}

// member limita as consultas aos grupos da pessoa; vazio, para editores, é tudo.
func (v *staff) member() string {
	if v.edit {
		return ""
	}
	return v.user.UserID
}

func (s *Server) apiIssues(v *staff) (any, error) {
	return s.store.Issues(v.r.Context(), v.member())
}

func (s *Server) apiResolveIssues(v *staff) (any, error) {
	c, _, err := s.ownChapter(v, v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var ids []string
	if err := v.read(&ids); err != nil {
		return nil, err
	}
	return nil, s.store.ResolveIssues(v.r.Context(), c.ID, ids)
}

// period lê os dias pedidos, só os que a tela oferece.
func (v *staff) period() (int, error) {
	switch days := v.r.FormValue("dias"); days {
	case "7", "30", "90":
		return strconv.Atoi(days)
	}
	return 0, bad("Escolha 7, 30 ou 90 dias.")
}

func (s *Server) apiStats(v *staff) (any, error) {
	days, err := v.period()
	if err != nil {
		return nil, err
	}
	return s.store.Stats(v.r.Context(), v.member(), days)
}

func (s *Server) apiWorkStats(v *staff) (any, error) {
	days, err := v.period()
	if err != nil {
		return nil, err
	}
	ctx, id := v.r.Context(), v.r.PathValue("id")
	if _, err := s.groups(v, id); err != nil {
		return nil, err
	}
	w, err := s.store.WorkByID(ctx, id)
	if err != nil {
		return nil, err
	}
	chapters, err := s.store.WorkStats(ctx, v.member(), id, days)
	return map[string]any{"title": w.Title, "chapters": chapters}, err
}

type workOut struct {
	store.Work
	CoverURL string `json:"coverUrl"`
}

// apiWorks devolve as primeiras n obras, em ordem de título, e diz se há mais.
func (s *Server) apiWorks(v *staff) (any, error) {
	n, _ := strconv.Atoi(v.r.FormValue("n"))
	n = min(max(n, 100), 10_000)
	query := strings.ToValidUTF8(strings.ReplaceAll(cut(v.r.FormValue("q"), 100), "\x00", ""), "")
	works, err := s.store.Works(v.r.Context(), store.Filter{Query: query, ByTitle: true, Drafts: true, Limit: n + 1, Member: v.member()})
	more := len(works) > n
	works = works[:min(n, len(works))]
	out := make([]workOut, len(works))
	for i, w := range works {
		out[i] = workOut{w, s.coverURL(w.Cover, 320)}
	}
	return map[string]any{"works": out, "more": more}, err
}

// groups devolve os grupos pelos quais a pessoa pode publicar na obra.
func (s *Server) groups(v *staff, workID string) ([]store.Group, error) {
	if !v.edit {
		mine, err := s.store.GroupsOf(v.r.Context(), v.user.UserID, workID)
		if err == nil && len(mine) == 0 {
			err = store.ErrNotFound
		}
		return mine, err
	}
	return s.store.Groups(v.r.Context())
}

func (s *Server) apiWork(v *staff) (any, error) {
	ctx, id := v.r.Context(), v.r.PathValue("id")
	groups, err := s.groups(v, id)
	if err != nil {
		return nil, err
	}
	w, err := s.store.WorkByID(ctx, id)
	if err != nil {
		return nil, err
	}
	chapters, err := s.store.Chapters(ctx, id)
	if err != nil {
		return nil, err
	}
	allowed, err := s.store.WorkGroups(ctx, id)
	return map[string]any{"work": workOut{*w, s.coverURL(w.Cover, 320)}, "chapters": chapters, "groups": groups, "allowed": allowed}, err
}

func (s *Server) apiSaveWork(v *staff) (any, error) {
	var in struct {
		store.Work
		Allowed []string `json:"allowed"`
	}
	if err := v.read(&in); err != nil {
		return nil, err
	}
	w := in.Work
	w.ID, w.Title, w.MangaDex = v.r.PathValue("id"), strings.TrimSpace(w.Title), ""
	if w.Slug = store.Slug(w.Slug); w.Slug == "" {
		w.Slug = store.Slug(w.Title)
	}
	switch {
	case w.Title == "" || len(w.Title) > 300:
		return nil, bad("Informe o título, com até 300 caracteres.")
	case w.Slug == "" || len(w.Slug) > 120:
		return nil, bad("Informe o endereço da obra, só com letras, números e hífen.")
	case len(w.Synopsis) > 10_000 || len(w.Author) > 300 || len(w.Artist) > 300 || len(w.AltTitles) > 30 || len(w.Genres) > 30:
		return nil, bad("Um dos campos é longo demais.")
	case labels[w.Kind] == "" || labels[w.Status] == "" || (w.Direction != "vertical" && w.Direction != "rtl" && w.Direction != "ltr"):
		return nil, bad("Escolha tipo, situação e sentido de leitura.")
	}
	w.AltTitles, w.Genres = tidy(w.AltTitles), tidy(w.Genres)
	id, err := s.store.SaveWork(v.r.Context(), w, tidy(in.Allowed))
	if errors.Is(err, store.ErrConflict) {
		return nil, problem{http.StatusConflict, "Já existe uma obra com este endereço."}
	}
	return map[string]string{"id": id}, err
}

func tidy(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (s *Server) apiCover(v *staff) (any, error) {
	ctx, id := v.r.Context(), v.r.PathValue("id")
	if _, err := s.store.WorkByID(ctx, id); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(v.r.Body)
	if err != nil {
		return nil, err
	}
	key, err := media.SaveCover(ctx, s.media, body)
	if err != nil {
		return nil, err
	}
	return map[string]string{"coverUrl": s.coverURL(key, 320)}, s.store.SetCover(ctx, id, key)
}

// ownChapter devolve o capítulo se a pessoa puder mexer nele.
func (s *Server) ownChapter(v *staff, id string) (*store.Chapter, []store.Group, error) {
	c, err := s.store.Chapter(v.r.Context(), id)
	if err != nil {
		return nil, nil, err
	}
	groups, err := s.groups(v, c.WorkID)
	if err != nil {
		return nil, nil, err
	}
	if !v.edit && !has(groups, c.GroupID) {
		return nil, nil, errForbidden
	}
	return c, groups, nil
}

func has(groups []store.Group, id *string) bool {
	for _, g := range groups {
		if id != nil && g.ID == *id {
			return true
		}
	}
	return false
}

var numberRe = regexp.MustCompile(`^\d{1,5}(\.\d{1,2})?$`)

func (s *Server) apiSaveChapter(v *staff) (any, error) {
	ctx := v.r.Context()
	c := store.Chapter{WorkID: v.r.PathValue("id")}
	var groups []store.Group
	var err error
	if v.r.Method == http.MethodPut {
		var old *store.Chapter
		if old, groups, err = s.ownChapter(v, v.r.PathValue("id")); err == nil {
			c = *old
		}
	} else {
		groups, err = s.groups(v, c.WorkID)
	}
	if err != nil {
		return nil, err
	}
	var in store.Chapter
	if err := v.read(&in); err != nil {
		return nil, err
	}
	c.Number = strings.ReplaceAll(strings.TrimSpace(in.Number), ",", ".")
	c.Title, c.PublishedAt, c.GroupID, c.AI = strings.TrimSpace(in.Title), in.PublishedAt, in.GroupID, in.AI
	switch {
	case !numberRe.MatchString(c.Number):
		return nil, bad("O número deve ser como 12 ou 12.5.")
	case len(c.Title) > 300:
		return nil, bad("O título é longo demais.")
	case c.GroupID == nil && !v.edit, c.GroupID != nil && !has(groups, c.GroupID):
		return nil, bad("Escolha um dos seus grupos.")
	case c.PublishedAt != nil && c.Pages == 0:
		return nil, bad("Envie as páginas antes de publicar.")
	case c.PublishedAt != nil && c.PublishedAt.Year() > time.Now().Year()+5:
		return nil, bad("A data está longe demais.")
	}
	id, err := s.store.SaveChapter(ctx, c)
	if errors.Is(err, store.ErrConflict) {
		return nil, problem{http.StatusConflict, "Esta obra já tem um capítulo com este número."}
	}
	return map[string]string{"id": id}, err
}

// apiPatchChapters muda vários capítulos da obra; se um deles não puder mudar, nenhum muda.
func (s *Server) apiPatchChapters(v *staff) (any, error) {
	var in struct {
		IDs []string `json:"ids"`
		store.ChapterPatch
	}
	ctx, work := v.r.Context(), v.r.PathValue("id")
	groups, err := s.groups(v, work)
	if err != nil {
		return nil, err
	}
	if err := v.read(&in); err != nil {
		return nil, err
	}
	if len(in.IDs) == 0 {
		return nil, bad("Escolha os capítulos.")
	}
	if g := in.GroupID; g != nil && !has(groups, g) && (*g != "" || !v.edit) {
		return nil, bad("Escolha um dos seus grupos.")
	}
	chapters, err := s.store.Chapters(ctx, work)
	if err != nil {
		return nil, err
	}
	byID := map[string]store.Chapter{}
	for _, c := range chapters {
		byID[c.ID] = c
	}
	var empty []string
	for _, id := range in.IDs {
		c, ok := byID[id]
		switch {
		case !ok:
			return nil, problem{http.StatusNotFound, "Um dos capítulos foi apagado em outra aba. Recarregue a página."}
		case !v.edit && !has(groups, c.GroupID):
			return nil, errForbidden
		case in.Publish != nil && *in.Publish && c.Pages == 0:
			empty = append(empty, c.Number)
		}
	}
	if len(empty) > 0 {
		return nil, bad("Nada mudou: envie as páginas antes de publicar. Sem páginas: " + strings.Join(empty, ", ") + ".")
	}
	return nil, s.store.PatchChapters(ctx, in.IDs, in.ChapterPatch)
}

type pageOut struct {
	store.Page
	URL string `json:"url"`
}

func (s *Server) pagesOut(pages []store.Page) []pageOut {
	out := make([]pageOut, len(pages))
	for i, p := range pages {
		out[i] = pageOut{p, s.mediaURL(p.Key)}
	}
	return out
}

func (s *Server) apiChapter(v *staff) (any, error) {
	c, groups, err := s.ownChapter(v, v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	w, err := s.store.WorkByID(v.r.Context(), c.WorkID)
	if err != nil {
		return nil, err
	}
	pages, err := s.store.Pages(v.r.Context(), c.ID)
	return map[string]any{"chapter": c, "groups": groups, "work": workOut{*w, ""}, "pages": s.pagesOut(pages)}, err
}

func (s *Server) apiDeleteChapter(v *staff) (any, error) {
	c, _, err := s.ownChapter(v, v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return nil, s.store.DeleteChapter(v.r.Context(), c.ID)
}

func (s *Server) apiAddPage(v *staff) (any, error) {
	ctx := v.r.Context()
	c, _, err := s.ownChapter(v, v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if c.Pages >= 500 {
		return nil, bad("Um capítulo pode ter até 500 páginas.")
	}
	body, err := io.ReadAll(v.r.Body)
	if err != nil {
		return nil, err
	}
	saved, err := media.SavePage(ctx, s.media, body)
	if err != nil {
		return nil, err
	}
	pages, err := s.store.AddPages(ctx, c.ID, saved)
	return s.pagesOut(pages), err
}

func (s *Server) apiOrderPages(v *staff) (any, error) {
	c, _, err := s.ownChapter(v, v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var ids []string
	if err := v.read(&ids); err != nil {
		return nil, err
	}
	err = s.store.OrderPages(v.r.Context(), c.ID, ids)
	if errors.Is(err, store.ErrConflict) {
		return nil, problem{http.StatusConflict, "As páginas mudaram em outra aba. Recarregue e tente de novo."}
	}
	return nil, err
}

func (s *Server) apiDeletePage(v *staff) (any, error) {
	chapter, err := s.store.PageChapter(v.r.Context(), v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if _, _, err := s.ownChapter(v, chapter); err != nil {
		return nil, err
	}
	return nil, s.store.DeletePage(v.r.Context(), v.r.PathValue("id"))
}

func (s *Server) apiGroup(v *staff) (any, error) {
	g, err := s.store.GroupByID(v.r.Context(), v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	members, err := s.store.Members(v.r.Context(), g.ID)
	return map[string]any{"group": g, "members": members}, err
}

func (s *Server) apiSaveGroup(v *staff) (any, error) {
	var g store.Group
	if err := v.read(&g); err != nil {
		return nil, err
	}
	g.ID, g.Name, g.Link = v.r.PathValue("id"), strings.TrimSpace(g.Name), strings.TrimSpace(g.Link)
	g.Slug = store.Slug(g.Name)
	u, err := url.Parse(g.Link)
	switch {
	case g.Slug == "" || len(g.Name) > 80:
		return nil, bad("Informe o nome, com até 80 caracteres.")
	case len(g.Description) > 2000:
		return nil, bad("A descrição é longa demais.")
	case g.Link != "" && (err != nil || u.Scheme != "https" || u.Host == "" || len(g.Link) > 300):
		return nil, bad("O link deve começar com https://.")
	}
	id, err := s.store.SaveGroup(v.r.Context(), g)
	if errors.Is(err, store.ErrConflict) {
		return nil, problem{http.StatusConflict, "Já existe um grupo com este nome."}
	}
	return map[string]string{"id": id}, err
}

func (s *Server) apiAddMember(v *staff) (any, error) {
	var in struct{ Email string }
	if err := v.read(&in); err != nil {
		return nil, err
	}
	err := s.store.AddMember(v.r.Context(), v.r.PathValue("id"), strings.TrimSpace(in.Email))
	if errors.Is(err, store.ErrNotFound) {
		return nil, problem{http.StatusNotFound, "Ninguém com este e-mail entrou no Mangytoons ainda. Peça para a pessoa entrar uma vez e tente de novo."}
	}
	return nil, err
}

func (s *Server) apiQueue(v *staff) (any, error) {
	queue, err := s.store.Queue(v.r.Context())
	if err != nil {
		return nil, err
	}
	muted, err := s.store.Muted(v.r.Context())
	for i := range muted {
		muted[i].Email = ""
	}
	return map[string]any{"queue": queue, "muted": muted}, err
}
