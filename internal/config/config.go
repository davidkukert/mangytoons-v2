// Package config lê as variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

type Config struct {
	Listen      string
	AppURL      string // só esquema e host, sem barra no fim
	DatabaseURL string

	Issuer       string
	ClientID     string
	ClientSecret string

	MediaDir string // pasta local; alternativa ao S3
	MediaURL string // endereço público do bucket
	S3       S3

	CloudflareAccount string
	CloudflareAIToken string // Workers AI; vazio desliga a tradução
}

type S3 struct{ Endpoint, Region, Bucket, AccessKey, SecretKey string }

func (c *Config) Secure() bool { return strings.HasPrefix(c.AppURL, "https://") }

func Load() (*Config, error) {
	c := &Config{
		Listen:       ":" + env("PORT", "8080"),
		AppURL:       strings.TrimRight(os.Getenv("APP_URL"), "/"),
		DatabaseURL:  os.Getenv("DATABASE_URL"),
		Issuer:       strings.TrimRight(os.Getenv("OIDC_ISSUER"), "/"),
		ClientID:     os.Getenv("OIDC_CLIENT_ID"),
		ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
		MediaDir:     os.Getenv("MEDIA_DIR"),
		MediaURL:     strings.TrimRight(os.Getenv("MEDIA_URL"), "/"),
		S3: S3{Endpoint: os.Getenv("S3_ENDPOINT"), Region: env("S3_REGION", "auto"), Bucket: os.Getenv("S3_BUCKET"),
			AccessKey: os.Getenv("S3_ACCESS_KEY"), SecretKey: os.Getenv("S3_SECRET_KEY")},
		CloudflareAccount: os.Getenv("CLOUDFLARE_ACCOUNT_ID"),
		CloudflareAIToken: os.Getenv("CLOUDFLARE_AI_TOKEN"),
	}
	required := [][2]string{{"APP_URL", c.AppURL}, {"DATABASE_URL", c.DatabaseURL}, {"OIDC_ISSUER", c.Issuer},
		{"OIDC_CLIENT_ID", c.ClientID}, {"OIDC_CLIENT_SECRET", c.ClientSecret}}
	if c.MediaDir == "" {
		required = append(required, [][2]string{{"S3_ENDPOINT", c.S3.Endpoint}, {"S3_BUCKET", c.S3.Bucket},
			{"S3_ACCESS_KEY", c.S3.AccessKey}, {"S3_SECRET_KEY", c.S3.SecretKey}, {"MEDIA_URL", c.MediaURL}}...)
	}
	var errs []error
	for _, r := range required {
		if r[1] == "" {
			errs = append(errs, fmt.Errorf("%s é obrigatória", r[0]))
		}
	}
	for _, v := range [][2]string{{"APP_URL", c.AppURL}, {"MEDIA_URL", c.MediaURL}} {
		if v[1] != "" && !origin(v[1]) {
			errs = append(errs, fmt.Errorf("%s deve ser só esquema e host, como https://exemplo.com", v[0]))
		}
	}
	if u, err := url.Parse(c.Issuer); c.Issuer != "" && (err != nil || u.Host == "") {
		errs = append(errs, errors.New("OIDC_ISSUER deve ser uma URL"))
	}
	if c.Secure() && c.Issuer != "" && !strings.HasPrefix(c.Issuer, "https://") {
		errs = append(errs, errors.New("OIDC_ISSUER deve usar https quando APP_URL usa"))
	}
	if c.CloudflareAccount == "" { // o endereço do R2 já traz a conta
		if u, err := url.Parse(c.S3.Endpoint); err == nil && strings.HasSuffix(u.Host, ".r2.cloudflarestorage.com") {
			c.CloudflareAccount, _, _ = strings.Cut(u.Host, ".")
		}
	}
	if c.CloudflareAIToken != "" && c.CloudflareAccount == "" {
		errs = append(errs, errors.New("CLOUDFLARE_AI_TOKEN precisa de CLOUDFLARE_ACCOUNT_ID quando as imagens não estão no R2"))
	}
	if c.MediaDir != "" {
		c.MediaURL = "" // a pasta local é servida pelo próprio app
	}
	return c, errors.Join(errs...)
}

func origin(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && u.User == nil
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
