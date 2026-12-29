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
}
