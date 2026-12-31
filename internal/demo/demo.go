// Package demo cria obras fictícias, com capas e páginas desenhadas, para desenvolver sem conteúdo real.
package demo

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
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
		art      palette
		chapters int
	}{
		{store.Work{Title: "Rádio Fantasma", Kind: "webtoon", Status: "completa", Direction: "vertical", Author: "Helena Moura", Genres: []string{"Mistério", "Terror"},
			Synopsis: "Toda madrugada, uma estação desligada há vinte anos volta a transmitir."}, palette{0x1b2a49, 0x6f8fae, 0xe8e4d0, 0x0c1424}, 2},
		{store.Work{Title: "Café na Lua", Kind: "manga", Status: "hiato", Direction: "rtl", Author: "Aiko Tanabe", Genres: []string{"Cotidiano", "Drama"},
			Synopsis: "A barista do único café da base lunar ouve as histórias de quem está longe de casa."}, palette{0x2b1d14, 0xb9804e, 0xf6ddb0, 0x1a110c}, 1},
		{store.Work{Title: "Maré de Ferro", Kind: "manhwa", Status: "andamento", Direction: "vertical", Author: "Min-jun Park", Artist: "Min-jun Park", Genres: []string{"Ação", "Aventura"},
			Synopsis: "Piratas disputam navios que afundaram antes de o mar secar."}, palette{0x0f3d4c, 0x58b0a7, 0xfff1c9, 0x08222b}, 5},
		{store.Work{Title: "O Último Dragão de Jade", Kind: "manhua", Status: "completa", Direction: "vertical", Author: "Lin Wei", Artist: "Lin Wei", Genres: []string{"Aventura", "Fantasia"},
			Synopsis: "Um discípulo precisa proteger o ovo do último dragão de jade."}, palette{0x0e3b2e, 0x7fc08a, 0xf3f0c4, 0x061d17}, 12},
		{store.Work{Title: "Corte e Costura", Kind: "manga", Status: "andamento", Direction: "rtl", Author: "Aiko Tanabe", Genres: []string{"Comédia", "Romance"},
			Synopsis: "Duas rivais dividem o ateliê, a linha e o mesmo cliente impossível."}, palette{0x4a1f45, 0xe38fa0, 0xffe6d6, 0x260f26}, 7},
		{store.Work{Title: "A Lâmina do Crepúsculo", Kind: "manga", Status: "andamento", Direction: "rtl", Author: "Aiko Tanabe", Artist: "Aiko Tanabe", AltTitles: []string{"Twilight Edge"}, Genres: []string{"Ação", "Fantasia"},
			Synopsis: "Uma espadachim aprendiz descobre que sua lâmina guarda a memória de mil batalhas."}, palette{0x241a4d, 0xd8654f, 0xffd08a, 0x120c28}, 3},
		{store.Work{Title: "Jardim de Neon", Kind: "manhwa", Status: "andamento", Direction: "vertical", Author: "Helena Moura", Artist: "Min-jun Park", AltTitles: []string{"Neon Garden"}, Genres: []string{"Drama", "Ficção científica"},
			Synopsis: "Em uma metrópole sem céu, uma botânica hacker cultiva a última floresta do mundo."}, palette{0x3a0f2c, 0xfb542b, 0xffe0a3, 0x17060f}, 24},
	}
	for i, w := range works {
		w.Slug, w.Published = store.Slug(w.Title), true
		id, err := st.SaveWork(ctx, w.Work, nil)
		if err != nil {
			return err
		}
		cover, err := media.SaveCover(ctx, files, drawing(1080, 1539, w.art, i))
		if err != nil {
			return err
		}
		if err := st.SetCover(ctx, id, cover); err != nil {
			return err
		}
		var art [5][]byte // os capítulos repetem as páginas, para não demorar
		for p := range art {
			art[p] = drawing(800, 1150, w.art, i+p+1)
		}
		for n := 1; n <= w.chapters; n++ {
			when := time.Now().Add(-time.Duration((len(works)-i)*9+(w.chapters-n)*170) * time.Hour)
			chapter, err := st.SaveChapter(ctx, store.Chapter{WorkID: id, Number: strconv.Itoa(n), PublishedAt: &when})
			if err != nil {
				return err
			}
			for p := range art {
				pages, err := media.SavePage(ctx, files, art[(n+p)%len(art)])
				if err != nil {
					return err
				}
				if _, err := st.AddPages(ctx, chapter, pages); err != nil {
					return err
				}
			}
			for range (i*5+3)%11 + 1 {
				if err := st.CountRead(ctx, "", chapter, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// palette são as cores de uma paisagem: céu no alto, céu no horizonte, sol e silhuetas.
type palette [4]uint32

// drawing desenha um sol atrás de prédios (seed par) ou montanhas (seed ímpar).
func drawing(w, h int, p palette, seed int) []byte {
	rgb := func(c uint32) [3]float64 {
		return [3]float64{float64(c >> 16), float64(c >> 8 & 255), float64(c & 255)}
	}
	mix := func(a, b [3]float64, t float64) (out [3]float64) {
		t = min(max(t, 0), 1)
		for i := range out {
			out[i] = a[i] + (b[i]-a[i])*t
		}
		return out
	}
	high, low, sun, dark := rgb(p[0]), rgb(p[1]), rgb(p[2]), rgb(p[3])
	rnd := rand.New(rand.NewPCG(uint64(seed), 7))
	const layers = 4
	tops := make([][]float64, layers) // altura de cada silhueta, por coluna
	for l := range tops {
		tops[l] = make([]float64, w)
		base := float64(h) * (.5 + .12*float64(l))
		a, b, c := rnd.Float64()*6, rnd.Float64()*6, 3+rnd.Float64()*4
		step, top := 0, 0.0
		for x := range w {
			if seed%2 == 0 {
				if step == 0 {
					step, top = w/24+rnd.IntN(w/9), base-rnd.Float64()*float64(h)*.2
				}
				step--
				tops[l][x] = top
				continue
			}
			t := float64(x) / float64(w)
			tops[l][x] = base - float64(h)*(.08*math.Abs(math.Sin(t*c+a))+.05*math.Abs(math.Sin(t*c*2.7+b))+.012*math.Sin(t*47+a))
		}
	}
	cx, cy, r := float64(w)*(.3+.4*rnd.Float64()), float64(h)*(.26+.1*rnd.Float64()), float64(w)*(.17+.1*rnd.Float64())
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		sky := mix(high, low, math.Pow(float64(y)/float64(h)*1.6, 1.4))
		for x := range w {
			d := math.Hypot(float64(x)-cx, float64(y)-cy)
			c := mix(sky, sun, .35*math.Exp(-max(d-r, 0)/(r*.8)))
			c = mix(c, sun, r-d) // borda suave
			for l := range tops {
				c = mix(c, mix(low, dark, .4+.2*float64(l)), float64(y)-tops[l][x])
			}
			img.SetRGBA(x, y, color.RGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255})
		}
	}
	var out bytes.Buffer
	png.Encode(&out, img) // só falha se a escrita falhar
	return out.Bytes()
}
