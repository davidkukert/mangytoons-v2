// Package demo cria obras fictícias, com capas e páginas desenhadas, para desenvolver sem conteúdo real.
package demo

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"
	"time"

	"github.com/davidkukert/mangytoons-v2/internal/media"
	"github.com/davidkukert/mangytoons-v2/internal/store"
)

func Load(ctx context.Context, st *store.Store, files media.Storage) error {
	if old, err := st.Works(ctx, store.Filter{Drafts: true, Limit: 1}); err != nil || len(old) > 0 {
		return errors.Join(err, errors.New("o banco já tem obras"))
	}
	works := []struct {
		store.Work
		color    color.RGBA
		chapters int
	}{
		{store.Work{Title: "A Lâmina do Crepúsculo", Kind: "manga", Status: "andamento", Direction: "rtl", Author: "Aiko Tanabe", Artist: "Aiko Tanabe", AltTitles: []string{"Twilight Edge"}, Genres: []string{"Ação", "Fantasia"},
			Synopsis: "Uma espadachim aprendiz descobre que sua lâmina guarda a memória de mil batalhas."}, color.RGBA{54, 57, 130, 255}, 3},
		{store.Work{Title: "O Último Dragão de Jade", Kind: "manhua", Status: "completa", Direction: "vertical", Author: "Lin Wei", Artist: "Lin Wei", Genres: []string{"Aventura", "Fantasia"},
			Synopsis: "Um discípulo precisa proteger o ovo do último dragão de jade."}, color.RGBA{28, 110, 80, 255}, 2},
		{store.Work{Title: "Café na Lua", Kind: "manga", Status: "hiato", Direction: "rtl", Author: "Aiko Tanabe", Genres: []string{"Cotidiano", "Drama"},
			Synopsis: "A barista do único café da base lunar ouve as histórias de quem está longe de casa."}, color.RGBA{112, 74, 52, 255}, 1},
		{store.Work{Title: "Jardim de Neon", Kind: "manhwa", Status: "andamento", Direction: "vertical", Author: "Helena Moura", Artist: "Min-jun Park", AltTitles: []string{"Neon Garden"}, Genres: []string{"Drama", "Ficção científica"},
			Synopsis: "Em uma metrópole sem céu, uma botânica hacker cultiva a última floresta do mundo."}, color.RGBA{150, 38, 92, 255}, 4},
	}
	for i, w := range works {
		w.Slug, w.Published = store.Slug(w.Title), true
		id, err := st.SaveWork(ctx, w.Work)
		if err != nil {
			return err
		}
		cover, err := media.SaveCover(ctx, files, drawing(640, 912, w.color, i+3))
		if err != nil {
			return err
		}
		if err := st.SetCover(ctx, id, cover); err != nil {
			return err
		}
		for n := 1; n <= w.chapters; n++ {
			when := time.Now().Add(-time.Duration((len(works)-i)*30+(w.chapters-n)*170) * time.Hour)
			chapter, err := st.SaveChapter(ctx, store.Chapter{WorkID: id, Number: strconv.Itoa(n), PublishedAt: &when})
			if err != nil {
				return err
			}
			for p := range 6 {
				page, err := media.SavePage(ctx, files, drawing(800, 1150, w.color, p+2))
				if err != nil {
					return err
				}
				if _, err := st.AddPage(ctx, chapter, *page); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// drawing desenha círculos concêntricos; a quantidade de anéis distingue uma imagem da outra.
func drawing(w, h int, base color.RGBA, rings int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(base), image.Point{}, draw.Src)
	light := color.RGBA{base.R/2 + 128, base.G/2 + 118, base.B/2 + 122, 255}
	radius := w * 2 / 5
	for y := range h {
		for x := range w {
			dx, dy := x-w/2, y-h*2/5
			d := dx*dx + dy*dy
			for r := range rings {
				edge := radius * (r + 1) / rings
				if d < edge*edge && d > (edge-10)*(edge-10) {
					img.SetRGBA(x, y, light)
				}
			}
		}
	}
	var out bytes.Buffer
	png.Encode(&out, img) // só falha se a escrita falhar
	return out.Bytes()
}
