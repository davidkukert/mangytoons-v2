// Package auth faz o login pelo Tifaages (OpenID Connect).
package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/davidkukert/mangytoons-v2/internal/config"
)

// ErrEnded: o Tifaages encerrou o acesso (logout, bloqueio ou prazo). A pessoa precisa entrar de novo.
var ErrEnded = errors.New("acesso encerrado no Tifaages")

const CallbackPath = "/entrar/retorno"

type Auth struct {
	cfg  *config.Config
	seal cipher.AEAD

	mu     sync.Mutex
	remote *remote
	down   error // última falha ao conectar
	downAt time.Time
}

// remote só existe depois que o Tifaages responde; até lá o site funciona sem login.
type remote struct {
	provider   *oidc.Provider
	oauth      oauth2.Config
	endSession string
}

type Identity struct {
	Subject     string   `json:"-"`
	Name        string   `json:"name"`
	Email       string   `json:"email"`
	Permissions []string `json:"permissions"`
	IDToken     []byte   `json:"-"` // cifrado
	Refresh     []byte   `json:"-"` // cifrado
}

func New(c *config.Config) (*Auth, error) {
	key, err := hkdf.Key(sha256.New, []byte(c.ClientSecret), nil, "mangytoons: tokens de sessão", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	return &Auth{cfg: c, seal: seal}, err
}

func client(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Timeout: 10 * time.Second})
}

func (a *Auth) connect() (*remote, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.remote != nil {
		return a.remote, nil
	}
	if a.down != nil && time.Since(a.downAt) < 10*time.Second {
		return nil, a.down // sem isto, cada pessoa esperaria a sua vez de tentar
	}
	// O provider guarda este contexto para buscar as chaves depois, por isso ele não é o da requisição.
	p, err := oidc.NewProvider(client(context.Background()), a.cfg.Issuer)
	if err != nil {
		a.down, a.downAt = fmt.Errorf("Tifaages indisponível: %w", err), time.Now()
		return nil, a.down
	}
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := p.Claims(&extra); err != nil {
		return nil, err
	}
	a.remote = &remote{p, oauth2.Config{ClientID: a.cfg.ClientID, ClientSecret: a.cfg.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: a.cfg.AppURL + CallbackPath, Scopes: []string{oidc.ScopeOpenID, "profile", "email", oidc.ScopeOfflineAccess}}, extra.EndSession}
	return a.remote, nil
}

// Start devolve o endereço de login e o que precisa voltar em Finish.
func (a *Auth) Start() (to, state, nonce, pkce string, err error) {
	r, err := a.connect()
	if err != nil {
		return "", "", "", "", err
	}
	state, nonce, pkce = rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	return r.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(pkce)), state, nonce, pkce, nil
}

func (a *Auth) Finish(ctx context.Context, code, nonce, pkce string) (*Identity, error) {
	r, err := a.connect()
	if err != nil {
		return nil, err
	}
	ctx = client(ctx)
	token, err := r.oauth.Exchange(ctx, code, oauth2.VerifierOption(pkce))
	if err != nil {
		return nil, err
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := r.provider.Verifier(&oidc.Config{ClientID: a.cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, err
	}
	if nonce == "" || id.Nonce != nonce {
		return nil, errors.New("nonce não confere")
	}
	out, err := a.identity(ctx, r, token, id.Subject)
	if err != nil {
		return nil, err
	}
	out.IDToken = a.encrypt(raw)
	return out, nil
}

// Renew troca o refresh token e relê as permissões. Devolve ErrEnded quando não há mais acesso. Se a falha vier
// depois da troca, a identidade volta junto com o erro, só com o refresh token novo.
func (a *Auth) Renew(ctx context.Context, refresh []byte) (*Identity, error) {
	r, err := a.connect()
	if err != nil {
		return nil, err
	}
	plain, err := a.decrypt(refresh)
	if err != nil || plain == "" {
		return nil, ErrEnded // o segredo do app mudou
	}
	ctx = client(ctx)
	token, err := r.oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: plain}).Token()
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) && refused.ErrorCode == "invalid_grant" {
		return nil, ErrEnded
	}
	if err != nil {
		return nil, err
	}
	id, err := a.identity(ctx, r, token, "")
	if err != nil {
		return &Identity{Refresh: a.encrypt(token.RefreshToken)}, err
	}
	return id, nil
}

func (a *Auth) identity(ctx context.Context, r *remote, token *oauth2.Token, subject string) (*Identity, error) {
	info, err := r.provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
	if err != nil {
		return nil, err
	}
	if subject != "" && info.Subject != subject {
		return nil, errors.New("o userinfo é de outra pessoa")
	}
	out := &Identity{Subject: info.Subject, Permissions: []string{}}
	if err := info.Claims(out); err != nil {
		return nil, err
	}
	out.Refresh = a.encrypt(token.RefreshToken)
	return out, nil
}

// LogoutURL encerra também a sessão no Tifaages.
func (a *Auth) LogoutURL(idToken []byte) string {
	home := a.cfg.AppURL + "/"
	r, err := a.connect()
	if err != nil || r.endSession == "" {
		return home
	}
	q := url.Values{"client_id": {a.cfg.ClientID}, "post_logout_redirect_uri": {home}}
	if hint, err := a.decrypt(idToken); err == nil && hint != "" {
		q.Set("id_token_hint", hint)
	}
	return r.endSession + "?" + q.Encode()
}

func (a *Auth) encrypt(s string) []byte { return a.seal.Seal(nil, nil, []byte(s), nil) }

func (a *Auth) decrypt(b []byte) (string, error) {
	out, err := a.seal.Open(nil, nil, b, nil)
	return string(out), err
}
