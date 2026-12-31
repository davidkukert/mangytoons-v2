package web

import (
	"encoding/xml"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/davidkukert/mangytoons-v2/internal/push"
	"github.com/davidkukert/mangytoons-v2/internal/store"
)

func (s *Server) home(v *visit) error {
	ctx := v.r.Context()
	latest, err := s.store.Works(ctx, store.Filter{Limit: 24})
	if err != nil {
		return err
	}
	genres, err := s.store.Genres(ctx, false)
	if err != nil {
		return err
	}
	panels := latest[:min(5, len(latest))]
	var resumes []store.Resume
	next := map[string]store.Resume{} // onde a pessoa continua cada obra em destaque
	if v.user != nil && len(panels) > 0 {
		var ids []string
		for _, w := range panels {
			ids = append(ids, w.ID)
		}
		started, err := s.store.Resumes(ctx, v.user.UserID, len(ids), ids...)
		if err != nil {
			return err
		}
		for _, r := range started {
			next[r.Slug] = r
		}
		if resumes, err = s.store.Resumes(ctx, v.user.UserID, 6); err != nil {
			return err
		}
	}
	top, err := s.store.Works(ctx, store.Filter{ByReads: true, Read: true, Limit: 10})
	if err != nil {
		return err
	}
	top = top[:len(top)/5*5] // filas inteiras de 5; com menos obras, não há o que comparar
	return s.render(v, "home", view{Desc: "Leia mangás, manhwas, manhuas e webtoons em português.",
		Data: map[string]any{"Latest": latest, "Panels": panels, "Next": next, "Sizes": panelSizes, "Genres": genres, "Resumes": resumes, "Top": top}})
}

// Largura de cada quadro do início, para o navegador escolher a cópia da capa.
var panelSizes = []string{"(max-width: 860px) 100vw, 640px", "(max-width: 860px) 50vw, 330px", "(max-width: 860px) 50vw, 330px", "(max-width: 860px) 50vw, 330px", "(max-width: 860px) 50vw, 330px"}

const perPage = 30

func (s *Server) catalog(v *visit) error {
	q := v.r.URL.Query()
	page, _ := strconv.Atoi(q.Get("p"))
	page = min(max(page, 1), 1000)
	f := store.Filter{Query: strings.ToValidUTF8(cut(q.Get("q"), 100), ""), Genre: q.Get("genero"), Kind: q.Get("tipo"), Status: q.Get("status"),
		ByTitle: q.Get("ordem") == "titulo", ByReads: q.Get("ordem") == "lidas", ByRating: q.Get("ordem") == "notas", Limit: perPage + 1, Offset: (page - 1) * perPage}
	f.Query = strings.ReplaceAll(f.Query, "\x00", "")
	for _, v := range []*string{&f.Genre, &f.Kind, &f.Status} {
		if *v != store.Slug(*v) {
			*v = "" // valor que não saiu dos filtros da página
		}
	}
	works, err := s.store.Works(v.r.Context(), f)
	if err != nil {
		return err
	}
	genres, err := s.store.Genres(v.r.Context(), false)
	if err != nil {
		return err
	}
	link := func(n int) string {
		q.Set("p", strconv.Itoa(n))
		return "/catalogo?" + q.Encode()
	}
	data := map[string]any{"Works": works, "Genres": genres, "F": f, "Page": page,
		"Kinds": []string{"manga", "manhwa", "manhua", "webtoon", "outro"}, "Statuses": []string{"andamento", "completa", "hiato", "cancelada"}}
	if len(works) > perPage {
		data["Works"], data["Next"] = works[:perPage], link(page+1)
	}
	if page > 1 {
		data["Prev"] = link(page - 1)
	}
	return s.render(v, "catalog", view{Title: "Catálogo", Desc: "Todas as obras do Mangytoons.", Data: data})
}

func (s *Server) work(v *visit) error {
	ctx := v.r.Context()
	w, err := s.store.WorkBySlug(ctx, v.r.PathValue("slug"))
	if err != nil {
		return err
	}
	chapters, err := s.store.PublicChapters(ctx, w.ID, v.userID())
	if err != nil {
		return err
	}
	similar, err := s.store.Similar(ctx, w, v.userID())
	if err != nil {
		return err
	}
	data := map[string]any{"Work": w, "Chapters": chapters, "Similar": similar}
	if len(chapters) > 0 {
		data["First"] = chapters[len(chapters)-1].Number
	}
	if v.user != nil {
		data["Started"] = slices.ContainsFunc(chapters, func(c store.Chapter) bool { return c.Read })
		if data["Resume"], err = s.store.Resume(ctx, v.user.UserID, w.ID); err != nil {
			return err
		}
		if data["Following"], data["Muted"], err = s.store.Following(ctx, v.user.UserID, w.ID); err != nil {
			return err
		}
		if data["Stars"], data["CanRate"], err = s.store.Rated(ctx, v.user.UserID, w.ID); err != nil {
			return err
		}
		if data["Lists"], err = s.store.ListsOf(ctx, v.user.UserID, w.ID); err != nil {
			return err
		}
	}
	return s.render(v, "work", view{Title: w.Title, Desc: cut(w.Synopsis, 200), Image: s.coverURL(w.Cover, 640), Data: data})
}

func (s *Server) chapter(v *visit) error {
	ctx := v.r.Context()
	w, err := s.store.WorkBySlug(ctx, v.r.PathValue("slug"))
	if err != nil {
		return err
	}
	chapters, err := s.store.PublicChapters(ctx, w.ID, v.userID())
	if err != nil {
		return err
	}
	at := slices.IndexFunc(chapters, func(c store.Chapter) bool { return c.Number == v.r.PathValue("number") })
	if at < 0 {
		return store.ErrNotFound
	}
	c := chapters[at]
	if v.user == nil { // só quem tem conta lê
		return s.render(v, "join", view{Title: w.Title + ", capítulo " + c.Number, Desc: "Entre na sua conta para ler " + w.Title + ", capítulo " + c.Number + ".",
			Image: s.coverURL(w.Cover, 640), Data: map[string]any{"Work": w, "Number": c.Number}})
	}
	if w.Adult {
		if _, err := v.r.Cookie(s.cookie("adulto")); err != nil {
			return s.render(v, "adult", view{Title: w.Title, Data: w})
		}
	}
	// Muito acima do que alguém lê; quem passa disto está copiando o acervo.
	if !v.can(permEdit) && !s.limits.allow("capítulo "+v.user.UserID, 300, time.Hour) {
		return problem{http.StatusTooManyRequests, "Você abriu capítulos demais na última hora. Espere um pouco e tente de novo."}
	}
	pages, err := s.store.Pages(ctx, c.ID)
	if err != nil {
		return err
	}
	comments, err := s.store.Comments(ctx, c.ID)
	if err != nil {
		return err
	}
	total := len(comments)
	for _, c := range comments {
		total += len(c.Replies)
	}
	start, _ := strconv.Atoi(v.r.FormValue("p"))
	data := map[string]any{"Work": w, "Chapter": c, "Chapters": chapters, "Pages": pages, "Start": min(max(start, 1), len(pages)),
		"Comments": comments, "Total": total, "Moderator": v.can(permModerate)}
	if at > 0 {
		data["Next"] = chapters[at-1].Number
	} else if data["Similar"], err = s.store.Similar(ctx, w, v.userID()); err != nil { // acabou: o que ler agora
		return err
	}
	if at+1 < len(chapters) {
		data["Prev"] = chapters[at+1].Number
	}
	return s.render(v, "chapter", view{Title: w.Title + ", capítulo " + c.Number, Desc: "Leia " + w.Title + ", capítulo " + c.Number + ".",
		Image: s.coverURL(w.Cover, 640), Data: data})
}

func (s *Server) adult(v *visit) error {
	s.setCookie(v, "adulto", "1", 180*24*time.Hour)
	return v.back()
}

func (s *Server) progress(v *visit) error {
	page, err := strconv.Atoi(v.r.FormValue("pagina"))
	if err != nil || v.user == nil {
		v.WriteHeader(http.StatusNoContent)
		return nil
	}
	if err := s.store.SaveProgress(v.r.Context(), v.user.UserID, v.r.FormValue("capitulo"), min(max(page, 1), 100_000)); err != nil {
		return err
	}
	v.WriteHeader(http.StatusNoContent)
	return nil
}

// countRead conta uma leitura. O navegador decide quando, e o banco aceita uma por dia de cada pessoa em cada capítulo.
func (s *Server) countRead(v *visit) error {
	if v.user == nil { // sem conta não há leitura
		v.WriteHeader(http.StatusNoContent)
		return nil
	}
	if err := s.store.CountRead(v.r.Context(), v.user.UserID, v.r.FormValue("capitulo"), v.r.FormValue("fim") == "1"); err != nil {
		return err
	}
	v.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) library(v *visit) error {
	works, err := s.store.Library(v.r.Context(), v.user.UserID)
	if err != nil {
		return err
	}
	resumes, err := s.store.Resumes(v.r.Context(), v.user.UserID, 12)
	if err != nil {
		return err
	}
	return s.render(v, "library", view{Title: "Biblioteca", Data: map[string]any{"Works": works, "Resumes": resumes}})
}

func (s *Server) history(v *visit) error {
	page, _ := strconv.Atoi(v.r.FormValue("p"))
	page = min(max(page, 1), 1000)
	visits, err := s.store.History(v.r.Context(), v.user.UserID, perPage+1, (page-1)*perPage)
	if err != nil {
		return err
	}
	if len(visits) == 0 && page > 1 {
		return v.redirect("/historico") // a página esvaziou
	}
	data := map[string]any{"Visits": visits, "Page": page}
	if len(visits) > perPage {
		data["Visits"], data["Next"] = visits[:perPage], page+1
	}
	if page > 1 {
		data["Prev"] = page - 1
	}
	return s.render(v, "history", view{Title: "Histórico", Data: data})
}

func (s *Server) forgetHistory(v *visit) error {
	if err := s.store.ForgetHistory(v.r.Context(), v.user.UserID, v.r.PathValue("chapter")); err != nil {
		return err
	}
	return v.back()
}

func (s *Server) setLibrary(v *visit) error {
	if err := s.store.SetLibrary(v.r.Context(), v.user.UserID, v.r.PathValue("work"), v.r.FormValue("salvar") == "1"); err != nil {
		return err
	}
	return v.back()
}

// muteWork liga ou desliga os avisos de uma obra que a pessoa segue.
func (s *Server) muteWork(v *visit) error {
	if err := s.store.MuteWork(v.r.Context(), v.user.UserID, v.r.PathValue("work"), v.r.FormValue("ligar") != "1"); err != nil {
		return err
	}
	return v.back()
}

// rate grava a nota da pessoa na obra; zero tira a nota.
func (s *Server) rate(v *visit) error {
	ctx, work := v.r.Context(), v.r.PathValue("work")
	stars, err := strconv.Atoi(v.r.FormValue("nota"))
	if err != nil || stars < 0 || stars > 5 {
		return problem{http.StatusBadRequest, "A nota vai de 1 a 5."}
	}
	if stars == 0 {
		err = s.store.Unrate(ctx, v.user.UserID, work)
	} else {
		err = s.store.Rate(ctx, v.user.UserID, work, stars)
	}
	if errors.Is(err, store.ErrNotFound) {
		return problem{http.StatusForbidden, "Leia um capítulo da obra antes de dar a nota."}
	}
	if err != nil {
		return err
	}
	return v.back()
}

func (s *Server) notices(v *visit) error {
	notices, err := s.store.Notices(v.r.Context(), v.user.UserID)
	if err != nil {
		return err
	}
	if err := s.store.SeeNotices(v.r.Context(), v.user.UserID); err != nil {
		return err
	}
	device := &store.Device{Chapters: true, Replies: true}
	if id := s.deviceID(v); id != "" {
		d, err := s.store.Device(v.r.Context(), v.user.UserID, id)
		if err == nil {
			device = d
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return s.render(v, "notices", view{Title: "Avisos", Data: map[string]any{"Notices": notices, "Device": device, "Key": s.push.Public}})
}

// O cookie diz qual aparelho é este, para a página mostrar o estado certo e a saída da conta desligar os avisos.
const deviceTTL = 400 * 24 * time.Hour

func (s *Server) deviceID(v *visit) string {
	c, err := v.r.Cookie(s.cookie("aparelho"))
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) saveDevice(v *visit) error {
	d := store.Device{ID: s.deviceID(v), Endpoint: v.r.FormValue("endereco"), Chapters: v.r.FormValue("capitulos") == "1", Replies: v.r.FormValue("respostas") == "1"}
	if !push.Allowed(d.Endpoint) {
		if u, err := url.Parse(d.Endpoint); err == nil {
			slog.Warn("serviço de avisos desconhecido", "serviço", cut(u.Hostname(), 100))
		}
		return problem{http.StatusBadRequest, "Este navegador usa um serviço de avisos que o site não conhece."}
	}
	var err error
	if d.P256dh, d.Auth, err = push.Keys(v.r.FormValue("chave"), v.r.FormValue("segredo")); err != nil {
		return problem{http.StatusBadRequest, "O navegador não informou as chaves dos avisos."}
	}
	id, err := s.store.SaveDevice(v.r.Context(), v.user.UserID, d)
	if err != nil {
		return err
	}
	s.setCookie(v, "aparelho", id, deviceTTL)
	v.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) testDevice(v *visit) error {
	if !s.limits.allow("teste "+v.user.UserID, 10, 10*time.Minute) {
		return problem{http.StatusTooManyRequests, "Você pediu testes demais. Espere alguns minutos."}
	}
	d, err := s.store.Device(v.r.Context(), v.user.UserID, s.deviceID(v))
	if err == nil {
		err = s.push.Test(v.r.Context(), d)
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, push.ErrGone) {
		return problem{http.StatusGone, "Os avisos deste aparelho foram desligados. Ligue de novo."}
	}
	if err != nil {
		slog.Warn("aviso de teste não entregue", "erro", err)
		return problem{http.StatusBadGateway, "O serviço de avisos do navegador recusou o envio."}
	}
	v.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) dropDevice(v *visit) error {
	if err := s.forgetDevice(v); err != nil {
		return err
	}
	v.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) forgetDevice(v *visit) error {
	id := s.deviceID(v)
	if id == "" {
		return nil
	}
	s.setCookie(v, "aparelho", "", 0)
	return s.store.DropDevice(v.r.Context(), id)
}

func (s *Server) group(v *visit) error {
	g, err := s.store.GroupBySlug(v.r.Context(), v.r.PathValue("slug"))
	if err != nil {
		return err
	}
	works, err := s.store.Works(v.r.Context(), store.Filter{Group: g.Slug, Limit: 200})
	if err != nil {
		return err
	}
	return s.render(v, "group", view{Title: g.Name, Desc: cut(g.Description, 200), Data: map[string]any{"Group": g, "Works": works}})
}

// Conta

func (s *Server) account(v *visit) error {
	return s.render(v, "account", view{Title: "Sua conta", Data: map[string]any{"Back": local(v.r.FormValue("volta")), "Tifaages": s.cfg.Issuer}})
}

var nickRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_. -]{1,28}[\p{L}\p{N}]$`)

// lookalike acha letras de outros alfabetos, como o cirílico, em que "а" parece "a".
func lookalike(r rune) bool {
	return unicode.IsLetter(r) && r != 'ー' && !unicode.In(r, unicode.Latin, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// official diz se o apelido se passa pelo site ou pela equipe.
func official(nick string) bool {
	plain := strings.Trim(strings.ReplaceAll(store.Slug(nick), "-", ""), "0123456789")
	return strings.Contains(plain, "mangytoon") || slices.Contains([]string{"admin", "administrador", "administradora", "administracao", "administrator",
		"moderador", "moderadora", "moderacao", "moderator", "mod", "equipe", "staff", "suporte", "support", "oficial", "sistema", "contaapagada"}, plain)
}

func (s *Server) saveAccount(v *visit) error {
	if v.user.Muted {
		return problem{http.StatusForbidden, "A moderação suspendeu a sua conta. O apelido não pode mudar enquanto isso."}
	}
	nick := strings.Join(strings.Fields(norm.NFKC.String(v.r.FormValue("apelido"))), " ")
	if !nickRe.MatchString(nick) {
		return problem{http.StatusBadRequest, "O apelido precisa ter de 3 a 30 letras ou números. Ponto, hífen, sublinhado e espaço podem ficar no meio."}
	}
	if strings.ContainsFunc(nick, lookalike) {
		return problem{http.StatusBadRequest, "Use letras do nosso alfabeto, japonesas, chinesas ou coreanas no apelido."}
	}
	if official(nick) && !v.can(permEdit) && !v.can(permModerate) {
		return problem{http.StatusBadRequest, "Este apelido é reservado para a equipe do site. Escolha outro."}
	}
	err := s.store.SetNick(v.r.Context(), v.user.UserID, nick)
	if errors.Is(err, store.ErrConflict) {
		return problem{http.StatusConflict, "Este apelido já é de outra pessoa. Volte e escolha outro."}
	}
	if err != nil {
		return err
	}
	return v.back()
}

func (s *Server) deleteAccount(v *visit) error {
	if v.r.FormValue("confirma") != "1" {
		return problem{http.StatusBadRequest, "Marque a caixa de confirmação para apagar seus dados."}
	}
	if err := s.store.DeleteUser(v.r.Context(), v.user.UserID); err != nil {
		return err
	}
	s.setCookie(v, "sessao", "", 0)
	return v.redirect(s.auth.LogoutURL(v.user.IDToken))
}

// public confere se a pessoa pode publicar algo que os outros veem.
func (v *visit) public() error {
	switch {
	case v.user.Muted:
		return problem{http.StatusForbidden, "A moderação suspendeu seus comentários e listas públicas."}
	case v.user.Nick == "":
		return problem{http.StatusBadRequest, "Escolha um apelido em Sua conta antes de publicar. É ele que os outros leitores veem."}
	}
	return nil
}

// text limpa um texto digitado e confere o tamanho.
func (v *visit) text(field, label string, limit int) (string, error) {
	t := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(strings.ToValidUTF8(v.r.FormValue(field), ""), "\r\n", "\n"), "\x00", ""))
	if utf8.RuneCountInString(t) > limit {
		return "", problem{http.StatusBadRequest, label + " passou do limite de " + strconv.Itoa(limit) + " caracteres."}
	}
	return t, nil
}

// Comentários

func (s *Server) addComment(v *visit) error {
	if err := v.public(); err != nil {
		return err
	}
	body, err := v.text("texto", "O comentário", 1000)
	if err != nil {
		return err
	}
	if body == "" {
		return problem{http.StatusBadRequest, "Escreva algo antes de enviar."}
	}
	id, err := s.store.AddComment(v.r.Context(), v.user.UserID, v.r.PathValue("chapter"), v.r.FormValue("resposta"), body, v.r.FormValue("spoiler") == "1")
	if errors.Is(err, store.ErrConflict) {
		return problem{http.StatusTooManyRequests, "Você comentou muitas vezes seguidas. Espere um minuto e tente de novo."}
	}
	if err != nil {
		return err
	}
	return v.redirect(local(v.r.FormValue("volta")) + "#c-" + id)
}

func (s *Server) commentAction(v *visit) error {
	id, err := v.r.PathValue("id"), error(nil)
	switch v.r.PathValue("do") {
	case "denunciar":
		if err = s.reports(v); err != nil {
			return err
		}
		if err = s.store.ReportComment(v.r.Context(), v.user.UserID, id); err == nil {
			return problem{http.StatusOK, "Obrigado. A moderação vai ver o comentário."}
		}
	case "apagar":
		err = s.store.DeleteComment(v.r.Context(), id, v.user.UserID)
	default:
		err = store.ErrNotFound
	}
	if err != nil {
		return err
	}
	return v.redirect(local(v.r.FormValue("volta")) + "#comentarios")
}

// reports impede que uma conta só encha a fila da moderação.
func (s *Server) reports(v *visit) error {
	if !s.limits.allow("denúncia "+v.user.UserID, 20, time.Hour) {
		return problem{http.StatusTooManyRequests, "Você fez muitas denúncias na última hora. Tente de novo mais tarde."}
	}
	return nil
}

// addIssue recebe o aviso de erro do leitor, enviado sem sair da página.
func (s *Server) addIssue(v *visit) error {
	note, err := v.text("detalhe", "O detalhe", 300)
	if err != nil {
		return err
	}
	kind := v.r.FormValue("tipo")
	if !slices.Contains([]string{"faltando", "ordem", "imagem", "trocado", "outro"}, kind) {
		return problem{http.StatusBadRequest, "Escolha o que está errado."}
	}
	if kind == "outro" && note == "" {
		return problem{http.StatusBadRequest, "Conte o que está errado."}
	}
	var page *int
	if n, err := strconv.Atoi(v.r.FormValue("pagina")); err == nil && n >= 1 && n <= 1000 {
		page = &n
	}
	err = s.store.AddIssue(v.r.Context(), v.user.UserID, v.r.PathValue("chapter"), kind, page, note)
	if errors.Is(err, store.ErrConflict) {
		return problem{http.StatusTooManyRequests, "Você enviou muitos avisos na última hora. Tente de novo mais tarde."}
	}
	if err != nil {
		return err
	}
	v.WriteHeader(http.StatusNoContent)
	return nil
}

// Listas

func (s *Server) lists(v *visit) error {
	data := map[string]any{}
	public, err := s.store.PublicLists(v.r.Context(), 60)
	if err != nil {
		return err
	}
	data["Public"] = public
	if v.user != nil {
		if data["Mine"], err = s.store.ListsOf(v.r.Context(), v.user.UserID, ""); err != nil {
			return err
		}
	}
	return s.render(v, "lists", view{Title: "Listas", Desc: "Listas de obras feitas pelos leitores.", Data: data})
}

func (s *Server) list(v *visit) error {
	l, err := s.store.List(v.r.Context(), v.r.PathValue("id"))
	if err != nil {
		return err
	}
	mine := l.UserID == v.userID()
	if !mine && (!l.Public || l.Hidden) {
		return store.ErrNotFound
	}
	works, err := s.store.ListWorks(v.r.Context(), l.ID)
	if err != nil {
		return err
	}
	return s.render(v, "list", view{Title: l.Title, Desc: cut(l.Description, 200), Data: map[string]any{"List": l, "Works": works, "Mine": mine}})
}

func (s *Server) saveList(v *visit) error {
	title, err := v.text("titulo", "O nome", 80)
	if err != nil {
		return err
	}
	description, err := v.text("descricao", "A descrição", 500)
	if err != nil {
		return err
	}
	if title == "" {
		return problem{http.StatusBadRequest, "Dê um nome à lista."}
	}
	l := store.List{ID: v.r.PathValue("id"), UserID: v.user.UserID, Title: title, Description: description, Public: v.r.FormValue("publica") == "1"}
	if l.Public {
		if err := v.public(); err != nil {
			return err
		}
	}
	id, err := s.store.SaveList(v.r.Context(), l)
	if errors.Is(err, store.ErrConflict) {
		return problem{http.StatusBadRequest, "Cada pessoa pode ter até " + strconv.Itoa(store.MaxLists) + " listas."}
	}
	if err != nil {
		return err
	}
	return v.redirect("/listas/" + id)
}

func (s *Server) listAction(v *visit) error {
	ctx, id := v.r.Context(), v.r.PathValue("id")
	switch v.r.PathValue("do") {
	case "apagar":
		if err := s.store.DeleteList(ctx, id, v.user.UserID); err != nil {
			return err
		}
		return v.redirect("/listas")
	case "tirar":
		if err := s.store.RemoveFromList(ctx, v.user.UserID, id, v.r.FormValue("obra")); err != nil {
			return err
		}
		return v.redirect("/listas/" + url.PathEscape(id))
	case "denunciar":
		if err := s.reports(v); err != nil {
			return err
		}
		if err := s.store.ReportList(ctx, v.user.UserID, id); err != nil {
			return err
		}
		return problem{http.StatusOK, "Obrigado. A moderação vai ver a lista."}
	}
	return store.ErrNotFound
}

func (s *Server) setLists(v *visit) error {
	if err := v.r.ParseForm(); err != nil {
		return problem{http.StatusBadRequest, "O formulário não chegou inteiro. Tente de novo."}
	}
	ids := v.r.PostForm["lista"]
	if ids == nil {
		ids = []string{}
	}
	if err := s.store.SetInLists(v.r.Context(), v.user.UserID, v.r.PathValue("work"), ids); err != nil {
		return err
	}
	return v.back()
}

func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	slugs, err := s.store.Slugs(r.Context())
	if err != nil {
		http.Error(w, "indisponível", http.StatusServiceUnavailable)
		return
	}
	type entry struct {
		Loc string `xml:"loc"`
	}
	out := struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URL     []entry  `xml:"url"`
	}{URL: []entry{{s.cfg.AppURL + "/"}, {s.cfg.AppURL + "/catalogo"}}}
	for _, slug := range slugs {
		out.URL = append(out.URL, entry{s.cfg.AppURL + "/obras/" + slug})
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write([]byte(xml.Header))
	xml.NewEncoder(w).Encode(out)
}

func cut(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return strings.TrimSpace(string(r[:limit-1])) + "…"
}
