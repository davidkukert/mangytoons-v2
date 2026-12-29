// Package translate passa textos para o português do Brasil pelo Azure Translator.
package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// MaxChars é o limite de um texto.
const MaxChars = 10_000

var ErrQuota = errors.New("a cota de tradução acabou")

type Client struct {
	URL, key, region string
	http             *http.Client
}

// New devolve nil sem a chave: a tradução é opcional.
func New(key, region string) *Client {
	if key == "" {
		return nil
	}
	return &Client{URL: "https://api.cognitive.microsofttranslator.com", key: key, region: region, http: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Client) Translate(ctx context.Context, text string) (string, error) {
	in, err := json.Marshal([]map[string]string{{"Text": text}})
	if err != nil {
		return "", err
	}
	// "pt" é o português do Brasil; o de Portugal é "pt-pt".
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/translate?api-version=3.0&to=pt", bytes.NewReader(in))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Ocp-Apim-Subscription-Key", c.key)
	if c.region != "" {
		r.Header.Set("Ocp-Apim-Subscription-Region", c.region)
	}
	res, err := c.http.Do(r)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		var out struct {
			Error struct {
				Code    int
				Message string
			}
		}
		json.Unmarshal(body, &out)
		if out.Error.Code == 403001 {
			return "", ErrQuota
		}
		return "", fmt.Errorf("tradução: %s: %d %s", res.Status, out.Error.Code, out.Error.Message)
	}
	var out []struct{ Translations []struct{ Text string } }
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("tradução: %w", err)
	}
	if len(out) != 1 || len(out[0].Translations) != 1 || out[0].Translations[0].Text == "" {
		return "", errors.New("tradução: resposta vazia")
	}
	return out[0].Translations[0].Text, nil
}
