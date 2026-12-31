package web

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/davidkukert/mangytoons-v2/internal/media"
	"github.com/davidkukert/mangytoons-v2/internal/source"
	"github.com/davidkukert/mangytoons-v2/internal/store"
	"github.com/davidkukert/mangytoons-v2/internal/translate"
)

// sourceProblem explica uma falha do MangaDex para quem está no painel.
func sourceProblem(err error) error {
	switch {
	case errors.Is(err, source.ErrNothing):
		return problem{http.StatusNotFound, "O MangaDex não tem mais esta obra."}
	case errors.Is(err, source.ErrBusy):
		return problem{http.StatusServiceUnavailable, "O MangaDex pediu para esperar um pouco. Tente de novo em um minuto."}
	}
	slog.Warn("falha no MangaDex", "erro", err)
	return problem{http.StatusBadGateway, "O MangaDex não respondeu. Tente de novo em alguns minutos."}
}

type hit struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Label      string `json:"label"`
	Thumb      string `json:"thumb"` // data:, porque o MangaDex não deixa apontar para as imagens dele
	Portuguese bool   `json:"portuguese"`
	WorkID     string `json:"workId"` // já importada
}

func (s *Server) apiSearchSource(v *staff) (any, error) {
	ctx := v.r.Context()
	q := strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(v.r.FormValue("q"), "\x00", ""), ""))
	if q == "" || len(q) > 300 {
		return nil, bad("Informe o título ou o link do MangaDex.")
	}
	works, err := s.source.Search(ctx, q)
	if err != nil {
		return nil, sourceProblem(err)
	}
	ids := make([]string, len(works))
	for i, w := range works {
		ids[i] = w.ID
	}
	have, err := s.store.Imported(ctx, ids)
	if err != nil {
		return nil, err
	}
	hits := make([]hit, len(works))
	var wg sync.WaitGroup
	for i, w := range works {
		hits[i] = hit{ID: w.ID, Title: w.Title, Label: w.Label(labels[w.Kind]), Portuguese: w.Portuguese, WorkID: have[w.ID]}
		wg.Go(func() {
			// Sem a miniatura, a busca continua útil.
			body, err := s.source.Cover(ctx, w, true)
			if err != nil {
				slog.Warn("falha na miniatura do MangaDex", "obra", w.ID, "erro", err)
			} else if http.DetectContentType(body) == "image/jpeg" {
				hits[i].Thumb = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(body)
			}
		})
	}
	wg.Wait()
	return hits, nil
}

// apiImport cria a obra em rascunho. Capa ou tradução que falham viram aviso, não erro.
func (s *Server) apiImport(v *staff) (any, error) {
	ctx, id := v.r.Context(), v.r.PathValue("id")
	have, err := s.store.Imported(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	if have[id] != "" {
		return nil, problem{http.StatusConflict, "Esta obra já foi importada."}
	}
	found, err := s.source.Find(ctx, id)
	if err != nil {
		return nil, sourceProblem(err)
	}
	warnings := []string{}
	if found.Synopsis != "" && !found.Portuguese {
		switch text, err := s.toPortuguese(v, found.Synopsis, false); {
		case err == nil:
			found.Synopsis = text
		case s.translate == nil:
			warnings = append(warnings, "A sinopse está em inglês: a tradução não está configurada.")
		default:
			warnings = append(warnings, "A sinopse está em inglês. "+err.Error())
		}
	}
	w := store.Work{MangaDex: found.ID, Title: found.Title, AltTitles: found.AltTitles, Synopsis: found.Synopsis, Author: found.Author, Artist: found.Artist,
		Kind: found.Kind, Status: found.Status, Direction: found.Direction, Adult: found.Adult, Genres: found.Genres}
	for _, title := range append([]string{w.Title}, w.AltTitles...) { // um título só em japonês não vira endereço
		slug := store.Slug(title)
		if w.Slug = strings.Trim(slug[:min(len(slug), 120)], "-"); w.Slug != "" {
			break
		}
	}
	if w.Slug == "" {
		w.Slug = "obra-" + found.ID[:8]
	}
	// Depois do endereço, que fica com o título original: ele não depende da tradução.
	if s.translate != nil {
		if title, err := s.toPortuguese(v, w.Title, true); err != nil {
			warnings = append(warnings, "O título ficou o original. "+err.Error())
		} else if title != w.Title {
			others := slices.DeleteFunc(w.AltTitles, func(t string) bool { return t == title })
			w.Title, w.AltTitles = title, append([]string{w.Title}, others...)
		}
	}
	work, err := s.store.SaveWork(ctx, w, nil)
	if errors.Is(err, store.ErrConflict) {
		return nil, problem{http.StatusConflict, "Já existe uma obra com o endereço " + w.Slug + ". Confira se é a mesma."}
	}
	if err != nil {
		return nil, err
	}
	if _, err := s.importCover(ctx, work, *found); err != nil {
		warnings = append(warnings, err.Error())
	}
	return map[string]any{"id": work, "warnings": warnings}, nil
}

// importCover copia a capa do MangaDex. O erro diz a quem está no painel em que passo parou.
func (s *Server) importCover(ctx context.Context, work string, from source.Work) (string, error) {
	body, err := s.source.Cover(ctx, from, false)
	if err == nil && body == nil {
		return "", problem{http.StatusNotFound, "Esta obra não tem capa no MangaDex. Envie uma na página da obra."}
	}
	if err != nil {
		slog.Warn("falha na capa importada", "obra", work, "passo", "baixar", "erro", err)
		return "", problem{http.StatusBadGateway, "O MangaDex não entregou a capa. Tente de novo na página da obra ou envie uma."}
	}
	key, err := media.SaveCover(ctx, s.media, body)
	if err == nil {
		err = s.store.SetCover(ctx, work, key)
	}
	if err != nil {
		slog.Warn("falha na capa importada", "obra", work, "passo", "guardar", "bytes", len(body), "erro", err)
		return "", problem{http.StatusInternalServerError, "A capa veio do MangaDex, mas não foi possível guardá-la aqui."}
	}
	return s.coverURL(key, 320), nil
}

func (s *Server) apiImportCover(v *staff) (any, error) {
	ctx := v.r.Context()
	w, err := s.store.WorkByID(ctx, v.r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if w.MangaDex == "" {
		return nil, bad("Esta obra não veio do MangaDex.")
	}
	found, err := s.source.Find(ctx, w.MangaDex)
	if err != nil {
		return nil, sourceProblem(err)
	}
	address, err := s.importCover(ctx, w.ID, *found)
	return map[string]string{"coverUrl": address}, err
}

func (s *Server) apiTranslate(v *staff) (any, error) {
	var in struct {
		Text  string
		Title bool // o texto é o título da obra
	}
	if err := v.read(&in); err != nil {
		return nil, err
	}
	text, err := s.toPortuguese(v, in.Text, in.Title)
	return map[string]string{"text": text}, err
}

func (s *Server) toPortuguese(v *staff, text string, title bool) (string, error) {
	switch {
	case s.translate == nil:
		return "", problem{http.StatusServiceUnavailable, "A tradução não está configurada."}
	case strings.TrimSpace(text) == "":
		return "", bad("Não há texto para traduzir.")
	case utf8.RuneCountInString(text) > translate.MaxChars:
		return "", bad("O texto é longo demais para traduzir.")
	}
	ask := s.translate.Synopsis
	if title {
		ask = s.translate.Title
	}
	out, err := ask(v.r.Context(), text)
	if errors.Is(err, translate.ErrQuota) {
		return "", problem{http.StatusServiceUnavailable, "A cota de tradução de hoje acabou. Ela volta às 21h, no horário de Brasília."}
	}
	if err != nil {
		slog.Warn("falha na tradução", "erro", err)
		return "", problem{http.StatusBadGateway, "O serviço de tradução não respondeu. Tente de novo."}
	}
	return out, nil
}
