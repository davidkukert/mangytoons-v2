package media

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"runtime/debug"

	encoder "github.com/gen2brain/webp"
	"golang.org/x/image/webp"
)

const (
	webpSide = 16_383 // maior lado que o formato aceita

	// Na qualidade 85 a diferença para o original não aparece nem com zoom. A 80 só entra quando o original
	// já veio tão comprimido que a 85 ficaria maior do que ele.
	quality    = 85
	minQuality = 80

	maxExact = 8_000_000 // pixels; acima disto, a compressão sem perda passaria de 1 GB de memória
)

// slot deixa uma conversão por vez: cada uma pode usar centenas de MB.
var slot = make(chan struct{}, 1)

func acquire(ctx context.Context) (release func(), err error) {
	select {
	case slot <- struct{}{}:
		return func() {
			debug.FreeOSMemory()
			<-slot
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// bitmap é uma imagem já decodificada e na posição certa, com o perfil de cor quando não é sRGB.
type bitmap struct {
	pix  draw.Image // *image.RGBA se for opaca, *image.NRGBA se não
	icc  []byte
	flat bool // até 256 cores: preto e branco, tons de cinza ou cores chapadas
}

func decode(body []byte, format string) (*bitmap, error) {
	var src image.Image
	var err error
	p, turn := &bitmap{}, 1
	switch r := bytes.NewReader(body); format {
	case "jpeg":
		src, err = jpeg.Decode(r)
		p.icc, turn = jpegExtras(body)
	case "png":
		src, err = png.Decode(r)
		p.icc = pngProfile(body)
	default:
		if src, err = webp.Decode(r); err == nil {
			src = videoRange(src)
		}
		p.icc = chunk(body, "ICCP")
	}
	if err != nil {
		return nil, ErrImage("a imagem está corrompida ou usa um formato que o site não lê")
	}
	// Só perfis RGB servem para o WebP, e sRGB já é o padrão.
	if len(p.icc) < 128 || string(p.icc[16:20]) != "RGB " || bytes.Contains(p.icc, []byte("sRGB")) || bytes.Contains(p.icc, []byte("s\x00R\x00G\x00B")) {
		p.icc = nil
	}
	b := src.Bounds()
	r := image.Rect(0, 0, b.Dx(), b.Dy())
	o, ok := src.(interface{ Opaque() bool })
	switch opaque := ok && o.Opaque(); {
	case !opaque && b.Dx()*b.Dy() <= maxExact:
		p.pix = image.NewNRGBA(r)
		draw.Draw(p.pix, r, src, b.Min, draw.Src)
	case !opaque: // a transparência é comprimida sem perda; numa imagem grande, vira fundo branco
		p.pix = image.NewRGBA(r)
		draw.Draw(p.pix, r, image.White, image.Point{}, draw.Src)
		draw.Draw(p.pix, r, src, b.Min, draw.Over)
	default:
		p.pix = image.NewRGBA(r)
		draw.Draw(p.pix, r, src, b.Min, draw.Src)
	}
	src = nil
	tidy(p.pix)
	p.pix = rotate(p.pix, turn)
	p.flat = flat(pixels(p.pix))
	return p, nil
}

// tidy devolve a memória da etapa anterior antes de começar outra. Em imagens comuns, não vale o tempo.
func tidy(m image.Image) {
	if b := m.Bounds(); b.Dx()*b.Dy() > 4_000_000 {
		debug.FreeOSMemory()
	}
}

func pixels(m image.Image) []byte {
	if m, ok := m.(*image.NRGBA); ok {
		return m.Pix
	}
	return m.(*image.RGBA).Pix
}

func flat(pix []byte) bool {
	seen := make(map[uint32]struct{}, 257)
	var last uint32
	for i := 0; i < len(pix); i += 4 {
		c := binary.LittleEndian.Uint32(pix[i:])
		if i > 0 && c == last {
			continue
		}
		last = c
		if seen[c] = struct{}{}; len(seen) > 256 {
			return false
		}
	}
	return true
}

// encode devolve o menor WebP sem perda visível; limit é o tamanho do original, ou 0 se não houver.
func (p *bitmap) encode(limit int) ([]byte, error) {
	try := func(o encoder.Options) ([]byte, error) {
		o.Method = 4
		tidy(p.pix)
		var out bytes.Buffer
		err := encoder.Encode(&out, p.pix, o)
		return out.Bytes(), err
	}
	best, err := try(encoder.Options{Quality: quality})
	if err != nil {
		return nil, err
	}
	if b := p.pix.Bounds(); p.flat && b.Dx()*b.Dy() <= maxExact { // aqui a compressão sem perda nenhuma costuma ganhar
		exact, err := try(encoder.Options{Quality: 75, Lossless: true})
		if err != nil {
			return nil, err
		}
		if len(exact) <= len(best) {
			best = exact
		}
	}
	if limit > 0 && len(best) > limit {
		smaller, err := try(encoder.Options{Quality: minQuality})
		if err != nil {
			return nil, err
		}
		if len(smaller) < len(best) {
			best = smaller
		}
	}
	return p.tag(best), nil
}

// tag acrescenta o perfil de cor, sem o qual as cores mudariam.
func (p *bitmap) tag(file []byte) []byte {
	if p.icc == nil {
		return file
	}
	size := p.pix.Bounds()
	head := make([]byte, 10)
	head[0] = 1 << 5 // tem perfil
	if _, ok := p.pix.(*image.NRGBA); ok {
		head[0] |= 1 << 4 // tem transparência
	}
	w, h := size.Dx()-1, size.Dy()-1
	copy(head[4:], []byte{byte(w), byte(w >> 8), byte(w >> 16), byte(h), byte(h >> 8), byte(h >> 16)})
	body := appendChunk([]byte("WEBP"), "VP8X", head)
	body = appendChunk(body, "ICCP", p.icc)
	for id, data := range chunks(file) {
		if id != "VP8X" {
			body = appendChunk(body, id, data)
		}
	}
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
}

func appendChunk(out []byte, id string, data []byte) []byte {
	out = binary.LittleEndian.AppendUint32(append(out, id...), uint32(len(data)))
	out = append(out, data...)
	if len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

// chunks percorre as partes de um WebP.
func chunks(file []byte) func(yield func(string, []byte) bool) {
	return func(yield func(string, []byte) bool) {
		for i := 12; i+8 <= len(file); {
			n := int(binary.LittleEndian.Uint32(file[i+4:]))
			if n > len(file)-i-8 || !yield(string(file[i:i+4]), file[i+8:i+8+n]) {
				return
			}
			i += 8 + n + n%2
		}
	}
}

// strip tira de um WebP pronto o que não é imagem: os metadados podem dizer quem fez e onde.
func strip(file []byte) []byte {
	size, body := 12, []byte("WEBP")
	for id, data := range chunks(file) {
		switch id {
		case "VP8X":
			data = bytes.Clone(data)
			data[0] &^= 1<<2 | 1<<3 // XMP e EXIF
		case "ICCP", "ANIM", "ANMF", "ALPH", "VP8 ", "VP8L":
		default:
			continue
		}
		size += 8 + len(data) + len(data)%2
		body = appendChunk(body, id, data)
	}
	if size == len(file) {
		return file // só tinha a imagem
	}
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
}

func chunk(file []byte, want string) []byte {
	for id, data := range chunks(file) {
		if id == want {
			return data
		}
	}
	return nil
}

// split corta em pedaços iguais as tiras mais altas do que o WebP aceita; no leitor eles ficam colados.
func (p *bitmap) split() []*bitmap {
	size := p.pix.Bounds()
	n := (size.Dy() + webpSide - 1) / webpSide
	if n <= 1 {
		return []*bitmap{p}
	}
	step := (size.Dy()/n + 2) &^ 1 // par, para a cor não borrar no corte
	var out []*bitmap
	for y := 0; y < size.Dy(); y += step {
		r := image.Rect(0, 0, size.Dx(), min(step, size.Dy()-y))
		stride := size.Dx() * 4
		part := pixels(p.pix)[y*stride : (y+r.Dy())*stride]
		piece := &bitmap{icc: p.icc, flat: p.flat}
		if _, ok := p.pix.(*image.NRGBA); ok {
			piece.pix = &image.NRGBA{Pix: part, Stride: stride, Rect: r}
		} else {
			piece.pix = &image.RGBA{Pix: part, Stride: stride, Rect: r}
		}
		out = append(out, piece)
	}
	return out
}

// videoRange corrige as cores do WebP com perda: ele guarda o brilho de 16 a 235, e o Go o lê como de 0 a 255.
func videoRange(src image.Image) image.Image {
	var y *image.YCbCr
	var alpha *image.NYCbCrA
	switch m := src.(type) {
	case *image.YCbCr:
		y = m
	case *image.NYCbCrA:
		y, alpha = &m.YCbCr, m
	default:
		return src
	}
	b := y.Rect
	out := image.NewNRGBA(b)
	clamp := func(v int) uint8 { return uint8(min(max((v+1<<15)>>16, 0), 255)) }
	for j := b.Min.Y; j < b.Max.Y; j++ {
		for i := b.Min.X; i < b.Max.X; i++ {
			c := y.COffset(i, j)
			l, u, v := 76309*(int(y.Y[y.YOffset(i, j)])-16), int(y.Cb[c])-128, int(y.Cr[c])-128
			a := uint8(255)
			if alpha != nil {
				a = alpha.A[alpha.AOffset(i, j)]
			}
			out.SetNRGBA(i, j, color.NRGBA{clamp(l + 104597*v), clamp(l - 25675*u - 53279*v), clamp(l + 132201*u), a})
		}
	}
	return out
}

// jpegExtras lê o perfil de cor e a orientação que a câmera ou o editor gravou (1 é a normal).
func jpegExtras(body []byte) (icc []byte, orientation int) {
	parts := map[byte][]byte{}
	orientation = 1
	for i := 2; i+4 <= len(body) && body[i] == 0xff; {
		if body[i+1] == 0xff { // preenchimento
			i++
			continue
		}
		n := int(binary.BigEndian.Uint16(body[i+2:]))
		if body[i+1] == 0xda || n < 2 || i+2+n > len(body) {
			break
		}
		data := body[i+4 : i+2+n]
		if rest, ok := bytes.CutPrefix(data, []byte("ICC_PROFILE\x00")); ok && body[i+1] == 0xe2 && len(rest) > 2 {
			parts[rest[0]] = rest[2:]
		}
		if rest, ok := bytes.CutPrefix(data, []byte("Exif\x00\x00")); ok && body[i+1] == 0xe1 {
			orientation = exifOrientation(rest)
		}
		i += 2 + n
	}
	for n := 1; n <= len(parts); n++ {
		icc = append(icc, parts[byte(n)]...)
	}
	return icc, orientation
}

func exifOrientation(tiff []byte) int {
	var order binary.ByteOrder = binary.BigEndian
	if len(tiff) < 8 {
		return 1
	}
	if tiff[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int(order.Uint32(tiff[4:]))
	if at < 8 || at+2 > len(tiff) {
		return 1
	}
	for n, i := int(order.Uint16(tiff[at:])), at+2; n > 0 && i+12 <= len(tiff); n, i = n-1, i+12 {
		if order.Uint16(tiff[i:]) == 0x0112 {
			if v := int(order.Uint16(tiff[i+8:])); v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

func pngProfile(body []byte) []byte {
	for i := 8; i+12 <= len(body); {
		n, id := int(binary.BigEndian.Uint32(body[i:])), string(body[i+4:i+8])
		if n > len(body)-i-12 || id == "IDAT" {
			return nil
		}
		if id == "iCCP" {
			_, rest, _ := bytes.Cut(body[i+8:i+8+n], []byte{0})
			if len(rest) < 2 {
				return nil
			}
			z, err := zlib.NewReader(bytes.NewReader(rest[1:]))
			if err != nil {
				return nil
			}
			icc, err := io.ReadAll(io.LimitReader(z, 4<<20))
			if err != nil {
				return nil
			}
			return icc
		}
		i += 12 + n
	}
	return nil
}

// rotate aplica a orientação do EXIF.
func rotate(m draw.Image, orientation int) draw.Image {
	if orientation == 1 {
		return m
	}
	w, h := m.Bounds().Dx(), m.Bounds().Dy()
	r := image.Rect(0, 0, w, h)
	if orientation >= 5 {
		r = image.Rect(0, 0, h, w)
	}
	src, out := pixels(m), image.NewRGBA(r)
	for y := range h {
		for x := range w {
			i, j := x, y
			switch orientation {
			case 2:
				i = w - 1 - x
			case 3:
				i, j = w-1-x, h-1-y
			case 4:
				j = h - 1 - y
			case 5:
				i, j = y, x
			case 6:
				i, j = h-1-y, x
			case 7:
				i, j = h-1-y, w-1-x
			case 8:
				i, j = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(i, j):][:4], src[(y*w+x)*4:])
		}
	}
	return out
}

// optimize converte a imagem e devolve também as medidas de cada pedaço. Um WebP só é refeito se encolher
// pelo menos um quarto, porque cada compressão com perda gasta um pouco da imagem.
func optimize(body []byte, format string) ([]Page, [][]byte, error) {
	if format == "webp" && chunk(body, "ANIM") != nil {
		return nil, [][]byte{strip(body)}, nil
	}
	p, err := decode(body, format)
	if err != nil {
		return nil, nil, err
	}
	var pages []Page
	var files [][]byte
	for _, piece := range p.split() {
		b := piece.pix.Bounds()
		limit := len(body) * b.Dy() / p.pix.Bounds().Dy()
		file, err := piece.encode(cmp.Or(limit, 1))
		if err != nil {
			return nil, nil, err
		}
		if format == "webp" && len(file) > len(body)*3/4 {
			file = strip(body)
		}
		pages, files = append(pages, Page{Width: b.Dx(), Height: b.Dy()}), append(files, file)
	}
	return pages, files, nil
}
