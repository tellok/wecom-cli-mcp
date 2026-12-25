package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	botIDHeader     = "X-WeCom-Bot-ID"
	botSecretHeader = "X-WeCom-Bot-Secret"
	botIDMeta       = "wecom-cli-mcp/bot-id"
	botSecretMeta   = "wecom-cli-mcp/bot-secret"
	bootstrapURL    = "https://qyapi.weixin.qq.com/cgi-bin/aibot/cli/get_cli_config"
)

var bootstrapClient = &http.Client{
	Timeout:       8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Match WecomTeam/wecom-cli auth/bootstrap.rs (interactive binding). Never
// forward the service Authorization header, follow redirects or expose errors.
func exchangeBot(ctx context.Context, id, secret string) string {
	now := time.Now()
	var random [4]byte
	if _, err := rand.Read(random[:]); err != nil {
		return ""
	}
	nonce := fmt.Sprintf("cli_%d_%x", now.UnixMilli(), random)
	sig := sha256.Sum256([]byte(fmt.Sprintf("%s%s%d%s", secret, id, now.Unix(), nonce)))
	payload, err := json.Marshal(M{"bot_id": id, "time": now.Unix(), "nonce": nonce, "signature": fmt.Sprintf("%x", sig), "bind_source": 1})
	if err != nil {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, bootstrapURL, bytes.NewReader(payload))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := bootstrapClient.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	const limit = 1 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	var result struct {
		Code  *int   `json:"errcode"`
		Token string `json:"token"`
	}
	if err != nil || len(b) > limit || json.Unmarshal(b, &result) != nil || result.Code == nil || *result.Code != 0 || !bearerToken.MatchString(result.Token) {
		return ""
	}
	return result.Token
}

// Reject repeated keys before JSON decoding can silently replace credentials.
func objectFields(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		k, err := d.Token()
		name, ok := k.(string)
		if err != nil || !ok || fields[name] != nil {
			return nil, false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, false
		}
		fields[name] = value
	}
	_, err := d.Token()
	return fields, err == nil
}

func hasCredentials(h http.Header) bool {
	return len(h.Values(callerHeader))+len(h.Values(botIDHeader))+len(h.Values(botSecretHeader)) > 0
}

func validBotField(v string) bool {
	return v != "" && len(v) <= 4096 && strings.IndexFunc(v, func(c rune) bool { return c < '!' || c > '~' || c == ',' }) < 0
}

func resolveCaller(ctx context.Context, mode string, params json.RawMessage, headers http.Header, server *mcpHTTP) (string, bool) {
	fields, ok := objectFields(params)
	if !ok {
		return "", false
	}
	if raw, present := fields["_meta"]; present {
		meta, ok := objectFields(raw)
		if !ok {
			return "", false
		}
		h := http.Header{}
		for key, value := range meta {
			var header string
			switch key {
			case tokenMeta:
				header = callerHeader
			case botIDMeta:
				header = botIDHeader
			case botSecretMeta:
				header = botSecretHeader
			default:
				if strings.HasPrefix(key, "wecom-cli-mcp/") {
					return "", false
				}
				continue
			}
			var v string
			if json.Unmarshal(value, &v) != nil {
				return "", false
			}
			h.Set(header, v)
		}
		if hasCredentials(h) {
			if hasCredentials(headers) {
				return "", false
			}
			headers = h
		}
	}
	if !hasCredentials(headers) {
		return "", mode == "hybrid" || mode == "server"
	}
	if mode == "server" {
		return "", false
	}
	for _, key := range []string{callerHeader, botIDHeader, botSecretHeader} {
		values := headers.Values(key)
		if len(values) > 1 || len(values) == 1 && (values[0] == "" || server != nil && server.authorized("Bearer "+values[0])) {
			return "", false
		}
	}
	token, id, secret := headers.Get(callerHeader), headers.Get(botIDHeader), headers.Get(botSecretHeader)
	if token != "" {
		return token, id == "" && secret == "" && bearerToken.MatchString(token)
	}
	if !validBotField(id) || !validBotField(secret) {
		return "", false
	}
	token = exchangeBot(ctx, id, secret)
	return token, token != "" && (server == nil || !server.authorized("Bearer "+token))
}
