package config

import "testing"

func TestLoad(t *testing.T) {
	set := func(kv ...string) {
		for i := 0; i < len(kv); i += 2 {
			t.Setenv(kv[i], kv[i+1])
		}
	}
	set("APP_URL", "https://site.test/", "DATABASE_URL", "postgres://x", "OIDC_ISSUER", "https://login.test/t/a", "OIDC_CLIENT_ID", "a", "OIDC_CLIENT_SECRET", "b", "MEDIA_DIR", "/dados")
	c, err := Load()
	if err != nil || c.AppURL != "https://site.test" || !c.Secure() || c.Listen != ":8080" {
		t.Fatal(c, err)
	}
	set("OIDC_ISSUER", "http://login.test")
	if _, err := Load(); err == nil {
		t.Error("aceitou login sem https")
	}
	set("OIDC_ISSUER", "https://login.test", "MEDIA_DIR", "")
	if _, err := Load(); err == nil {
		t.Error("aceitou ficar sem armazenamento")
	}
	set("S3_ENDPOINT", "https://conta1.r2.cloudflarestorage.com", "S3_BUCKET", "b", "S3_ACCESS_KEY", "a", "S3_SECRET_KEY", "s", "MEDIA_URL", "https://img.test", "CLOUDFLARE_AI_TOKEN", "t")
	if c, err := Load(); err != nil || c.CloudflareAccount != "conta1" {
		t.Error("conta do Cloudflare:", c.CloudflareAccount, err)
	}
	set("S3_ENDPOINT", "https://s3.test")
	if _, err := Load(); err == nil {
		t.Error("aceitou o token sem a conta")
	}
}
