// Package media converte as imagens enviadas para WebP e as guarda no R2 (ou outro S3) ou em uma pasta local.
package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // formatos aceitos
	_ "image/png"  // formatos aceitos
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // formatos aceitos

	"github.com/davidkukert/mangytoons-v2/internal/config"
)

const (
	MaxBytes  = 20 << 20
	maxSide   = 30_000
	maxPixels = 24_000_000 // uma tira de 800 x 30.000 pixels
	forever   = "public, max-age=31536000, immutable"
)

// ErrImage descreve um arquivo recusado; o texto pode ser mostrado a quem enviou.
type ErrImage string

func (e ErrImage) Error() string { return string(e) }

type Storage interface {
	Put(ctx context.Context, key, contentType string, body []byte) error
	Delete(ctx context.Context, key string) error
}

func Open(c *config.Config) (Storage, error) {
	if c.MediaDir != "" {
		return dir(c.MediaDir), os.MkdirAll(c.MediaDir, 0o755)
	}
	u, err := url.Parse(c.S3.Endpoint)
	if err != nil || u.Host == "" || strings.Trim(u.Path, "/") != "" {
		return nil, errors.New("S3_ENDPOINT deve ser só esquema e host, como https://CONTA.r2.cloudflarestorage.com")
	}
	client, err := minio.New(u.Host, &minio.Options{
		Creds: credentials.NewStaticV4(c.S3.AccessKey, c.S3.SecretKey, ""), Secure: u.Scheme == "https",
		Region: c.S3.Region, BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, err
	}
	return &bucket{client, c.S3.Bucket}, nil
}

type bucket struct {
	client *minio.Client
	name   string
}

func (b *bucket) Put(ctx context.Context, key, contentType string, body []byte) error {
	_, err := b.client.PutObject(ctx, b.name, key, bytes.NewReader(body), int64(len(body)),
		minio.PutObjectOptions{ContentType: contentType, CacheControl: forever})
	return err
}

func (b *bucket) Delete(ctx context.Context, key string) error {
	return b.client.RemoveObject(ctx, b.name, key, minio.RemoveObjectOptions{})
}

type dir string

func (d dir) Put(_ context.Context, key, _ string, body []byte) error {
	path := filepath.Join(string(d), filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

func (d dir) Delete(_ context.Context, key string) error {
	err := os.Remove(filepath.Join(string(d), filepath.FromSlash(key)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Handler serve a pasta local, sem listar diretórios.
func Handler(root string) http.Handler {
	files := http.FileServer(http.Dir(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") || r.URL.Path == "" {
			http.NotFound(w, r)
			return
		}
		if info, err := os.Stat(filepath.Join(root, filepath.Clean("/"+r.URL.Path))); err == nil && info.Mode().IsRegular() {
			w.Header().Set("Cache-Control", forever)
		}
		files.ServeHTTP(w, r)
	})
}

type Page struct {
	Key           string
	Width, Height int
}

// SavePage guarda a página em WebP. Uma tira alta demais para o formato vira mais de uma página, na ordem.
func SavePage(ctx context.Context, s Storage, body []byte) ([]Page, error) {
	c, format, err := check(body)
	if err != nil {
		return nil, err
	}
	pages, files, err := convert(ctx, body, format)
	if err != nil {
		return nil, err
	}
	if pages == nil { // animação, guardada como veio
		pages = []Page{{Width: c.Width, Height: c.Height}}
	}
	for i, file := range files {
		pages[i].Key = "paginas/" + name() + ".webp"
		if err := s.Put(ctx, pages[i].Key, "image/webp", file); err != nil {
			for _, p := range pages[:i] {
				err = errors.Join(err, s.Delete(context.WithoutCancel(ctx), p.Key))
			}
			return nil, err
		}
	}
	return pages, nil
}

// convert espera a vez e a devolve mesmo que o conversor quebre.
func convert(ctx context.Context, body []byte, format string) ([]Page, [][]byte, error) {
	release, err := acquire(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	return optimize(body, format)
}

// Larguras geradas para cada capa.
var CoverWidths = []int{320, 640, 1080}

// CoverKey dá o arquivo de uma largura. As capas de antes da conversão para WebP não têm a extensão na base.
func CoverKey(base string, width int) string {
	if stem, ok := strings.CutSuffix(base, ".webp"); ok {
		return fmt.Sprintf("%s-%d.webp", stem, width)
	}
	return fmt.Sprintf("%s-%d.jpeg", base, width)
}

// SaveCover gera as cópias da capa em WebP e devolve a chave base delas.
func SaveCover(ctx context.Context, s Storage, body []byte) (string, error) {
	_, format, err := check(body)
	if err != nil {
		return "", err
	}
	files, err := covers(ctx, body, format)
	if err != nil {
		return "", err
	}
	base := "capas/" + name() + ".webp"
	for i, width := range CoverWidths {
		if err := s.Put(ctx, CoverKey(base, width), "image/webp", files[i]); err != nil {
			return "", err
		}
	}
	return base, nil
}

func covers(ctx context.Context, body []byte, format string) ([][]byte, error) {
	release, err := acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	src, err := decode(body, format)
	if err != nil {
		return nil, err
	}
	size := src.pix.Bounds()
	var files [][]byte
	for _, width := range CoverWidths {
		w := min(width, size.Dx())
		dst := image.NewRGBA(image.Rect(0, 0, w, min(webpSide, max(1, size.Dy()*w/size.Dx()))))
		draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src.pix, size, draw.Over, nil)
		file, err := (&bitmap{pix: dst, icc: src.icc, flat: src.flat}).encode(0)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

// heavy diz se a imagem tem 16 bits por cor, que ocupam o dobro da memória ao abrir.
func heavy(m color.Model) bool {
	return m == color.RGBA64Model || m == color.NRGBA64Model || m == color.Gray16Model
}

func check(body []byte) (image.Config, string, error) {
	c, format, err := image.DecodeConfig(bytes.NewReader(body))
	switch {
	case err != nil:
		return c, "", ErrImage("envie uma imagem JPEG, PNG ou WebP")
	case c.Width < 1 || c.Height < 1 || c.Width > maxSide || c.Height > maxSide || c.Width*c.Height > maxPixels:
		return c, "", ErrImage("a imagem é grande demais; o limite é de 24 megapixels")
	case heavy(c.ColorModel) && c.Width*c.Height > maxPixels/2:
		return c, "", ErrImage("a imagem é grande demais para 16 bits por cor; salve em 8 bits")
	}
	if c.Width > webpSide {
		return c, "", ErrImage("a imagem é larga demais; o limite é de 16383 pixels de largura")
	}
	return c, format, nil
}

func name() string { return strings.ToLower(rand.Text()) }
