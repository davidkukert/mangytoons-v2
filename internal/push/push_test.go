package push

import (
	"crypto/ecdh"
	"strings"
	"testing"

	"github.com/davidkukert/mangytoons-v2/internal/store"
)

// O exemplo do apêndice A da RFC 8291.
func TestEncrypt(t *testing.T) {
	raw := func(s string) []byte {
		b, err := b64.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	own, err := ecdh.P256().NewPrivateKey(raw("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	public, secret, err := Keys("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg")
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt([]byte("When I grow up, I want to be a watermelon"), public, secret, raw("DGv6ra1nlYgDCS1FRnbzlw"), own)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Errorf("cifrado: %s", b64.EncodeToString(got))
	}
}

func TestAllowed(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/x":           true,
		"https://jmt17.google.com/fcm/send/x":             true,
		"https://mail.google.com/x":                       false,
		"https://jmt17.google.com.x.test/x":               false,
		"https://web.push.apple.com/x":                    true,
		"https://updates.push.services.mozilla.com/x":     true,
		"https://wns2-bl2p.notify.windows.com/w/?token=x": true,
		"http://fcm.googleapis.com/x":                     false,
		"https://fcm.googleapis.com:8080/x":               false,
		"https://fcm.googleapis.com.x.test/x":             false,
		"https://x@fcm.googleapis.com/x":                  false,
		"https://push.apple.com.x.test/x":                 false,
		"https://127.0.0.1/x":                             false,
		"":                                                false,
	} {
		if Allowed(endpoint) != want {
			t.Errorf("%s: esperado %v", endpoint, want)
		}
	}
}

func TestCompose(t *testing.T) {
	for _, c := range []struct {
		e    store.PushEvent
		want string
	}{
		{store.PushEvent{Slug: "a", Title: "Obra", Number: "2", Last: "2", Chapters: 1}, `{"body":"Capítulo 2","title":"Obra","url":"/obras/a/2"}`},
		{store.PushEvent{Slug: "a", Title: "Obra", Number: "2", Last: "9", Chapters: 8}, `{"body":"8 capítulos novos, do 2 ao 9","title":"Obra","url":"/obras/a/2"}`},
		{store.PushEvent{Slug: "a", Title: "Obra", Number: "2", Comment: "x", Nick: "Bia", Body: "fim", Spoiler: true}, `{"body":"A resposta contém spoiler.","title":"Bia respondeu você","url":"/obras/a/2#c-x"}`},
	} {
		if got := compose(c.e); got != c.want {
			t.Errorf("%s, esperado %s", got, c.want)
		}
	}
	for _, n := range []int{0, 1, 3} {
		got := compose(store.PushEvent{Slug: "a", Title: "Segredo", Number: "2", Last: "4", Chapters: n, Nick: "Bia", Body: "Segredo", Adult: true})
		if strings.Contains(got, "Segredo") || strings.Contains(got, "Bia") {
			t.Error("obra 18+ citada:", got)
		}
	}
}
