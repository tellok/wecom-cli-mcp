package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

type bootstrapTransport func(*http.Request) (*http.Response, error)

func (f bootstrapTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockBootstrap(t *testing.T, reply *string, status *int) *int {
	t.Helper()
	calls := 0
	old := bootstrapClient.Transport
	t.Cleanup(func() { bootstrapClient.Transport = old })
	nonces := map[string]bool{}
	bootstrapClient.Transport = bootstrapTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var p struct {
			ID               string `json:"bot_id"`
			Time             int64
			Nonce, Signature string
			Source           int `json:"bind_source"`
		}
		b, err := io.ReadAll(r.Body)
		if err != nil || json.Unmarshal(b, &p) != nil || r.Method != "POST" || r.URL.String() != bootstrapURL || r.Header.Get("Authorization") != "" || strings.Contains(string(b), "test-secret") || p.ID != "bot-123" || p.Source != 1 || time.Since(time.Unix(p.Time, 0)).Abs() > time.Minute || !regexp.MustCompile(`^cli_[0-9]+_[a-f0-9]{8}$`).MatchString(p.Nonce) || nonces[p.Nonce] {
			t.Fatal("invalid bootstrap request")
		}
		nonces[p.Nonce] = true
		if p.Signature != fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("test-secretbot-123%d%s", p.Time, p.Nonce)))) {
			t.Fatal("invalid signature")
		}
		if *status == 0 {
			return nil, fmt.Errorf("test-secret")
		}
		return &http.Response{StatusCode: *status, Header: http.Header{"Location": {"https://example.invalid/"}}, Body: io.NopCloser(strings.NewReader(*reply))}, nil
	})
	return &calls
}

func TestBootstrapRejectsFailures(t *testing.T) {
	var reply string
	var status int
	calls := mockBootstrap(t, &reply, &status)
	for _, c := range []struct {
		status int
		body   string
	}{
		{0, ""}, {302, ""}, {500, `{"errcode":0,"token":"unexpected"}`}, {200, "invalid"}, {200, `{"errcode":1,"token":"unexpected"}`}, {200, `{"token":"unexpected"}`}, {200, `{"errcode":0,"token":"bad value"}`}, {200, `{"errcode":0,"token":""}`}, {200, `{"errcode":0,"token":"valid"}{}`},
	} {
		status, reply = c.status, c.body
		before := *calls
		if exchangeBot(context.Background(), "bot-123", "test-secret") != "" || *calls != before+1 {
			t.Fatal("accepted failure or retried")
		}
	}
}
