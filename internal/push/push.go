// Package push envia avisos aos aparelhos pelo serviço de push de cada navegador (RFC 8030, 8291 e 8292).
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/davidkukert/mangytoons-v2/internal/store"
)

var b64 = base64.RawURLEncoding

type Sender struct {
	store  *store.Store
	site   string
	key    *ecdsa.PrivateKey
	Public string // o navegador pede esta chave ao ligar os avisos
	Client *http.Client
}

func New(ctx context.Context, st *store.Store, site string) (*Sender, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	raw, err := key.Bytes()
	if err != nil {
		return nil, err
	}
	if raw, err = st.PushKey(ctx, raw); err != nil {
		return nil, err
	}
	if key, err = ecdsa.ParseRawPrivateKey(elliptic.P256(), raw); err != nil {
		return nil, err
	}
	public, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	return &Sender{store: st, site: site, key: key, Public: b64.EncodeToString(public), Client: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Versões novas do Chrome usam um endereço numerado do Google, como jmt17.google.com.
var google = regexp.MustCompile(`^jmt\d{1,3}\.google\.com$`)

// Allowed diz se o endereço é de um serviço de push conhecido. Ele vem do navegador, e o servidor não pode
// ser levado a chamar um endereço qualquer.
func Allowed(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(endpoint) > 2000 {
		return false
	}
	host := u.Hostname()
	return host == "fcm.googleapis.com" || google.MatchString(host) || host == "updates.push.services.mozilla.com" ||
		strings.HasSuffix(host, ".push.apple.com") || strings.HasSuffix(host, ".notify.windows.com")
}

// Keys lê as chaves que o navegador informa.
func Keys(p256dh, auth string) (public, secret []byte, err error) {
	if public, err = b64.DecodeString(p256dh); err != nil {
		return nil, nil, err
	}
	if _, err = ecdh.P256().NewPublicKey(public); err != nil {
		return nil, nil, err
	}
	if secret, err = b64.DecodeString(auth); err == nil && len(secret) != 16 {
		err = fmt.Errorf("segredo com %d bytes", len(secret))
	}
	return public, secret, err
}

// Run procura novidades a cada minuto, até o contexto acabar.
func (s *Sender) Run(ctx context.Context) {
	for {
		if err := s.Once(ctx); err != nil && ctx.Err() == nil {
			slog.Error("falha nos avisos do celular", "erro", err)
		}
		select {
		case <-time.After(time.Minute):
		case <-ctx.Done():
			return
		}
	}
}

func (s *Sender) Once(ctx context.Context) error {
	if err := s.store.QueuePushes(ctx, compose); err != nil {
		return err
	}
	for {
		batch, err := s.store.TakePushes(ctx, 50)
		if err != nil || len(batch) == 0 {
			return err
		}
		var wg sync.WaitGroup
		free := make(chan struct{}, 10)
		for _, p := range batch {
			free <- struct{}{}
			wg.Go(func() {
				defer func() { <-free }()
				if err := s.deliver(ctx, p); err != nil && ctx.Err() == nil {
					u, _ := url.Parse(p.Endpoint) // o endereço completo é segredo do aparelho
					slog.Warn("aviso não entregue", "serviço", u.Host, "erro", err)
				}
			})
		}
		wg.Wait()
	}
}

// ErrGone quer dizer que o navegador desligou os avisos e o aparelho saiu da lista.
var ErrGone = errors.New("aparelho desligado")

// Test manda na hora um aviso de teste, sem passar pela fila.
func (s *Sender) Test(ctx context.Context, d *store.Device) error {
	payload, _ := json.Marshal(map[string]string{"title": "Aviso de teste", "body": "Os avisos do Mangytoons chegam neste aparelho.", "url": "/avisos"})
	return s.deliver(ctx, store.Push{Payload: string(payload), Device: d.ID, Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth})
}

// deliver conclui o envio ou devolve o erro. Só as falhas passageiras continuam na fila.
func (s *Sender) deliver(ctx context.Context, p store.Push) error {
	req, err := s.request(ctx, p)
	if err != nil {
		s.store.DonePush(ctx, p.ID)
		return err
	}
	res, err := s.Client.Do(req)
	if err != nil {
		if e, ok := err.(*url.Error); ok {
			err = e.Err // sem o endereço
		}
		return err
	}
	res.Body.Close()
	switch code := res.StatusCode; {
	case code < 300:
		slog.Info("aviso entregue ao serviço", "serviço", req.URL.Host)
		return s.store.DonePush(ctx, p.ID)
	case code == http.StatusNotFound || code == http.StatusGone:
		if err := s.store.DropDevice(ctx, p.Device); err != nil {
			return err
		}
		return ErrGone
	case code == http.StatusTooManyRequests || code >= 500:
	default:
		if err := s.store.DonePush(ctx, p.ID); err != nil {
			return err
		}
	}
	return fmt.Errorf("o serviço respondeu %s", res.Status)
}

func (s *Sender) request(ctx context.Context, p store.Push) (*http.Request, error) {
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	body, err := encrypt([]byte(p.Payload), p.P256dh, p.Auth, salt, own)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	token, err := s.token(req.URL.Scheme+"://"+req.URL.Host, time.Now().Add(12*time.Hour))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "vapid t="+token+", k="+s.Public)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400")
	req.Header.Set("Urgency", "high") // sem isto, um celular parado pode segurar o aviso por horas
	return req, nil
}

// token prova ao serviço de push que o aviso é deste site.
func (s *Sender) token(audience string, until time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": until.Unix(), "sub": s.site})
	if err != nil {
		return "", err
	}
	signed := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, v, err := ecdsa.Sign(rand.Reader, s.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	v.FillBytes(sig[32:])
	return signed + "." + b64.EncodeToString(sig), nil
}

// encrypt cifra o aviso para o aparelho: o serviço de push entrega sem conseguir ler.
func encrypt(text, public, secret, salt []byte, own *ecdh.PrivateKey) ([]byte, error) {
	peer, err := ecdh.P256().NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	shared, err := own.ECDH(peer)
	if err != nil {
		return nil, err
	}
	mine := own.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, secret, "WebPush: info\x00"+string(public)+string(mine), 32)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(append(out, byte(len(mine))), mine...)
	return gcm.Seal(out, nonce, append(bytes.Clone(text), 2), nil), nil // 2 marca o último bloco
}

// compose escreve o aviso. Ele aparece na tela bloqueada, então uma obra 18+ não é citada.
func compose(e store.PushEvent) string {
	title, body, link := e.Title, "Capítulo "+e.Number, "/obras/"+e.Slug+"/"+e.Number
	switch {
	case e.Chapters == 0:
		link += "#c-" + e.Comment
		title = "Alguém respondeu você"
		if e.Nick != "" && !e.Adult {
			title = e.Nick + " respondeu você"
		}
		body = e.Body
		if e.Adult {
			body = "Toque para ler a resposta."
		} else if e.Spoiler {
			body = "A resposta contém spoiler."
		} else if r := []rune(body); len(r) > 140 {
			body = string(r[:139]) + "…"
		}
	case e.Adult:
		title, body = "Mangytoons", "Saiu capítulo novo em uma obra que você segue."
	case e.Chapters == 2:
		body = "Capítulos " + e.Number + " e " + e.Last
	case e.Chapters > 2:
		body = fmt.Sprintf("%d capítulos novos, do %s ao %s", e.Chapters, e.Number, e.Last)
	}
	out, _ := json.Marshal(map[string]string{"title": title, "body": body, "url": link})
	return string(out)
}
