package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	encoder "github.com/gen2brain/webp"
)

// photo é um degradê colorido com ruído: não cabe em 256 cores.
func photo(w, h int) *image.RGBA {
	rnd := rand.New(rand.NewPCG(1, 2))
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			n := rnd.IntN(9)
			m.SetRGBA(x, y, color.RGBA{uint8(40 + 150*x/w + n), uint8(60 + 150*y/h + n), uint8(200 - 150*x/w + n), 255})
		}
	}
	return m
}

func jpegOf(t *testing.T, m image.Image, q int) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func webpOf(t *testing.T, m image.Image, o encoder.Options) []byte {
	var b bytes.Buffer
	if err := encoder.Encode(&b, m, o); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngOf(t *testing.T, m image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// save grava pela mesma porta do painel e devolve as páginas e os arquivos.
func save(t *testing.T, body []byte) ([]Page, [][]byte) {
	t.Helper()
	root := t.TempDir()
	pages, err := SavePage(context.Background(), dir(root), body)
	if err != nil {
		t.Fatal(err)
	}
	var files [][]byte
	for _, p := range pages {
		file, err := os.ReadFile(filepath.Join(root, p.Key))
		if err != nil || !strings.HasSuffix(p.Key, ".webp") || string(file[8:12]) != "WEBP" {
			t.Fatal(p.Key, err)
		}
		files = append(files, file)
	}
	return pages, files
}

func pixelsOf(t *testing.T, file []byte) *image.NRGBA {
	t.Helper()
	p, err := decode(file, "webp")
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewNRGBA(p.pix.Bounds())
	draw.Draw(out, out.Rect, p.pix, image.Point{}, draw.Src)
	return out
}

func psnr(a, b image.Image) float64 {
	var sum float64
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p, q := color.NRGBAModel.Convert(a.At(x, y)).(color.NRGBA), color.NRGBAModel.Convert(b.At(x, y)).(color.NRGBA)
			for _, d := range []float64{float64(p.R) - float64(q.R), float64(p.G) - float64(q.G), float64(p.B) - float64(q.B)} {
				sum += d * d
			}
		}
	}
	return 10 * math.Log10(255*255/max(sum/float64(3*r.Dx()*r.Dy()), 1e-9))
}

func TestConversion(t *testing.T) {
	art := photo(200, 300)
	gray := image.NewGray(image.Rect(0, 0, 200, 300)) // retícula, como a de um mangá
	for y := range 300 {
		for x := range 200 {
			if gray.Pix[y*200+x] = 255; x%6 < 3 && y%6 < 3 {
				gray.Pix[y*200+x] = 20
			}
		}
	}
	for name, c := range map[string]struct {
		src  image.Image
		body []byte
		min  float64
	}{
		"jpeg":               {art, jpegOf(t, art, 95), 34},
		"png colorido":       {art, pngOf(t, art), 34},
		"webp sem perda":     {art, webpOf(t, art, encoder.Options{Lossless: true}), 34},
		"webp grande demais": {art, webpOf(t, art, encoder.Options{Quality: 100}), 34},
		"mangá em png":       {gray, pngOf(t, gray), 80}, // sem perda nenhuma
	} {
		pages, files := save(t, c.body)
		if len(files) != 1 || pages[0].Width != 200 || pages[0].Height != 300 || len(files[0]) >= len(c.body) {
			t.Errorf("%s: %v, %d de %d bytes", name, pages, len(files[0]), len(c.body))
			continue
		}
		if got := psnr(c.src, pixelsOf(t, files[0])); got < c.min {
			t.Errorf("%s: qualidade %.1f dB", name, got)
		}
	}
	ready := webpOf(t, art, encoder.Options{Quality: 82}) // já otimizado: não perde qualidade de novo
	if _, files := save(t, ready); !bytes.Equal(files[0], ready) {
		t.Error("um WebP já otimizado foi refeito")
	}
}

func TestTransparent(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(m, image.Rect(16, 16, 48, 48), image.NewUniform(color.NRGBA{200, 30, 40, 128}), image.Point{}, draw.Src)
	_, files := save(t, pngOf(t, m))
	if out := pixelsOf(t, files[0]); out.NRGBAAt(2, 2).A != 0 || out.NRGBAAt(30, 30) != (color.NRGBA{200, 30, 40, 128}) {
		t.Error(out.NRGBAAt(2, 2), out.NRGBAAt(30, 30))
	}
}

func TestLongStrip(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 20, 30_000))
	for y := range 30_000 {
		for x := range 20 {
			m.Pix[y*20+x] = uint8(y / 118)
		}
	}
	pages, files := save(t, pngOf(t, m))
	total := 0
	for i, p := range pages {
		out := pixelsOf(t, files[i])
		for _, y := range []int{0, p.Height - 1} {
			if out.NRGBAAt(5, y).R != m.GrayAt(5, total+y).Y {
				t.Errorf("pedaço %d, linha %d fora do lugar", i, y)
			}
		}
		total += p.Height
	}
	if len(pages) != 2 || total != 30_000 {
		t.Error(pages)
	}
}

func segment(id byte, data []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xff, id}, uint16(len(data)+2)), data...)
}

// A foto deitada no arquivo sai em pé, e o perfil de cor vai junto.
func TestJPEGExtras(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 80, 40))
	draw.Draw(m, m.Rect, image.NewUniform(color.RGBA{0, 0, 255, 255}), image.Point{}, draw.Src)
	draw.Draw(m, image.Rect(0, 0, 40, 40), image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
	icc := make([]byte, 201)
	copy(icc[16:], "RGB Display P3")
	exif := []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	plain := jpegOf(t, m, 95)
	body := append([]byte{0xff, 0xd8}, segment(0xe1, exif)...)
	body = append(body, segment(0xe2, append([]byte("ICC_PROFILE\x00\x01\x01"), icc...))...)
	body = append(body, plain[2:]...)

	pages, files := save(t, body)
	if pages[0].Width != 40 || pages[0].Height != 80 {
		t.Fatal(pages)
	}
	out := pixelsOf(t, files[0])
	if top, bottom := out.NRGBAAt(20, 10), out.NRGBAAt(20, 70); top.R < 200 || bottom.B < 200 {
		t.Error(top, bottom)
	}
	if !bytes.Equal(chunk(files[0], "ICCP"), icc) {
		t.Error("o perfil de cor se perdeu")
	}
}

// Um WebP que já veio pequeno fica com a mesma imagem, mas sem os metadados.
func TestMetadata(t *testing.T) {
	_, files := save(t, pngOf(t, photo(200, 300)))
	var plain []byte
	for id, data := range chunks(files[0]) {
		if id != "VP8X" {
			plain = appendChunk(plain, id, data)
		}
	}
	x := []byte{1<<2 | 1<<3, 0, 0, 0, 199, 0, 0, 43, 1, 0}
	body := appendChunk([]byte("WEBP"), "VP8X", x)
	body = appendChunk(append(body, plain...), "EXIF", []byte("GPS: casa"))
	body = appendChunk(body, "XMP ", []byte("autor"))
	file := append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
	_, out := save(t, file)
	if bytes.Contains(out[0], []byte("casa")) || bytes.Contains(out[0], []byte("autor")) || chunk(out[0], "VP8X")[0] != 0 {
		t.Error("sobraram metadados")
	}
	if got := int(binary.LittleEndian.Uint32(out[0][4:])) + 8; got != len(out[0]) {
		t.Error("tamanho no cabeçalho:", got, len(out[0]))
	}
	if !bytes.Equal(pixelsOf(t, out[0]).Pix, pixelsOf(t, files[0]).Pix) {
		t.Error("a imagem mudou")
	}
}

func TestDeepColor(t *testing.T) {
	deep := image.NewGray16(image.Rect(0, 0, 4000, 3001))
	var refused ErrImage
	if _, _, err := check(pngOf(t, deep)); !errors.As(err, &refused) {
		t.Error(err)
	}
	save(t, pngOf(t, image.NewNRGBA64(image.Rect(0, 0, 100, 100))))
}
