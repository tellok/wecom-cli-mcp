package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPTransport(t *testing.T) {
	t.Setenv("WECOM_MCP_AUTH_MODE", "")
	token := strings.Repeat("test", 8)
	m, e := newHTTP("unused", token, "https://client.example")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = newHTTP("unused", "", ""); e == nil {
		t.Fatal("accepted missing token")
	}
	test := func(method, auth, origin, body string, want int, contains string) {
		t.Helper()
		req := httptest.NewRequest(method, "http://localhost/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != want || !strings.Contains(w.Body.String(), contains) {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
	test("POST", "", "", "{}", 401, "Unauthorized")
	test("POST", token, "https://other.example", "{}", 403, "Origin")
	test("POST", token, "", "{", 400, "parse error")
	test("GET", token, "", "", 405, "")
	test("OPTIONS", "", "https://client.example", "", 204, "")
	test("POST", token, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, 202, "")
	test("POST", token, "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, 200, `"protocolVersion"`)
	test("POST", token, "", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, 200, `"wecom_doc_get"`)
}

func TestHTTPCallerCredentials(t *testing.T) {
	server := strings.Repeat("test", 8)
	bin := filepath.Join(t.TempDir(), "fixture")
	script := `#!/bin/sh
set -eu
if [ "$WECOM_CLI_ACCESS_TOKEN" = server-secret ]; then
 echo '{"sessions":[{"chat_id":"default","chat_name":"group"}],"identity":"default"}'
 exit 0
fi
test -z "${WECOM_MCP_HTTP_TOKEN-}${WECOM_CLI_ADDITIONAL_HEADERS-}"
test "$HOME" = "$WECOM_CLI_CONFIG_DIR"
test "$HOME" != /data
case "$*" in *"$WECOM_CLI_ACCESS_TOKEN"*) exit 2;; esac
case "$WECOM_CLI_ACCESS_TOKEN" in
  fake-token-a) id=alpha;;
  fake-token-b) id=beta;;
  fake-expired) echo '{"errcode":42001,"errmsg":"expired"}'; exit 1;;
  fake-leak) echo "{\"errmsg\":\"$WECOM_CLI_ACCESS_TOKEN\"}"; exit 1;;
  *) id=default;;
esac
if [ "$3" = sessions ]; then
    test ! -f "$HOME/session"
    echo "$id" > "$HOME/session"
    printf '{"sessions":[{"chat_id":"%s","chat_name":"group"}]}' "$id"
else
    test "$3" = send
    test "$(cat "$HOME/session")" = "$id"
    printf '%s' "$5"
fi`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WECOM_MCP_HTTP_TOKEN", server)
	t.Setenv("WECOM_CLI_ACCESS_TOKEN", "server-secret")
	t.Setenv("WECOM_CLI_CONFIG_DIR", "/data")
	t.Setenv("WECOM_CLI_ADDITIONAL_HEADERS", "server-only")
	t.Setenv("WECOM_MCP_AUTH_MODE", "typo")
	if _, err := newHTTP(bin, server, ""); err == nil {
		t.Fatal("unknown mode accepted")
	}
	t.Setenv("WECOM_MCP_AUTH_MODE", "caller")
	m, err := newHTTP(bin, server, "")
	if err != nil {
		t.Fatal(err)
	}
	const send = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wecom_message_send","arguments":{"recipient":"group","content":"hello"}}}`
	extra := map[string][]string{}
	check := func(body string, status int, want string, tokens ...string) {
		t.Helper()
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+server)
		r.Header.Set("Content-Type", "application/json")
		for key, vals := range extra {
			for _, v := range vals {
				r.Header.Add(key, v)
			}
		}
		for _, v := range tokens {
			r.Header.Add(callerHeader, v)
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		got := w.Body.String()
		if w.Code != status || !strings.Contains(got, want) || strings.Contains(got, "fake-") || strings.Contains(got, server) || strings.Contains(got, "test-secret") || strings.Contains(got, "bot-123") {
			t.Fatalf("%d %s", w.Code, got)
		}
	}
	check(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200, "wecom_message_send")
	check(send, 400, "Expected")
	check(send, 400, "Expected", "")
	check(send, 400, "Expected", server)
	check(send, 400, "Expected", "fake-token-a", "fake-token-b")
	check(send, 400, "Expected", "fake-token-a,fake-token-b")
	check(send, 200, "alpha", "fake-token-a")
	check(send, 200, "expired", "fake-expired")
	check(send, 200, "beta", "fake-token-b")
	check(send, 200, "caller credentials", "fake-leak")
	check(send, 400, "Expected")
	if os.Getenv("WECOM_CLI_ACCESS_TOKEN") != "server-secret" {
		t.Fatal("process credentials changed")
	}
	t.Setenv("WECOM_MCP_AUTH_MODE", "hybrid")
	m, err = newHTTP(bin, server, "")
	if err != nil {
		t.Fatal(err)
	}
	check(send, 200, "default")
	check(send, 200, "alpha", "fake-token-a")
	check(send, 400, "Expected", "")
	check(send, 400, "Expected", "fake-token-a", "fake-token-b")
	check(send, 200, "expired", "fake-expired")
	check(send, 200, "default")
	for meta, want := range map[string]string{"": "default", `"fake-token-b"`: "beta", `"fake-expired"`: "expired", `""`: "Expected", "null": "Expected"} {
		body := send
		if meta != "" {
			body = strings.Replace(send, `"params":{`, `"params":{"_meta":{"wecom-cli-mcp/access-token":`+meta+`},`, 1)
		}
		var out strings.Builder
		if err := serve(bin, strings.NewReader(body), &out); err != nil || !strings.Contains(out.String(), want) {
			t.Fatal(err, out.String())
		}
	}
	status, reply := 200, `{"errcode":0,"token":"fake-token-a"}`
	calls := mockBootstrap(t, &reply, &status)
	for _, mode := range []string{"caller", "hybrid"} {
		t.Setenv("WECOM_MCP_AUTH_MODE", mode)
		m, err = newHTTP(bin, server, "")
		if err != nil {
			t.Fatal(err)
		}
		extra = map[string][]string{botIDHeader: {"bot-123"}, botSecretHeader: {"test-secret"}}
		before := *calls
		check(send, 200, "alpha")
		if *calls != before+1 {
			t.Fatal("must exchange once per multi-step tool call")
		}
		check(send, 400, "Expected", "fake-token-a")
		extra[botIDHeader] = []string{"bot-123", "bot-123"}
		check(send, 400, "Expected")
		delete(extra, botIDHeader)
		check(send, 400, "Expected")
		extra[botIDHeader] = []string{"bot-123"}
		extra[botSecretHeader] = []string{""}
		check(send, 400, "Expected")
		delete(extra, botSecretHeader)
		check(send, 400, "Expected")
		const pair = `"wecom-cli-mcp/bot-id":"bot-123","wecom-cli-mcp/bot-secret":"test-secret"`
		body := func(meta string) string {
			return strings.Replace(send, `"params":{`, `"params":{"_meta":{`+meta+`},`, 1)
		}
		check(body(pair), 400, "Expected")
		extra = nil
		check(body(pair), 400, "Expected", "fake-token-a")
		if *calls != before+1 {
			t.Fatal("invalid input reached bootstrap")
		}
		check(body(pair), 200, "alpha")
		stdio := func(meta, want string) {
			var out strings.Builder
			if err := serve(bin, strings.NewReader(body(meta)), &out); err != nil || !strings.Contains(out.String(), want) || strings.Contains(out.String(), "test-secret") || strings.Contains(out.String(), "fake-") {
				t.Fatal("invalid stdio result")
			}
		}
		stdio(pair, "alpha")
		for _, bad := range []string{pair + `,"wecom-cli-mcp/access-token":"fake-token-a"`, pair + `,"wecom-cli-mcp/bot-id":"bot-123"`, `"wecom-cli-mcp/bot-id":"bot-123"`, `"wecom-cli-mcp/bot-secret":"test-secret"`, strings.Replace(pair, "test-secret", "", 1), strings.Replace(pair, `"bot-123"`, "null", 1)} {
			stdio(bad, "Expected")
			check(body(bad), 400, "Expected")
		}
		good := reply
		reply = `{"errcode":1,"errmsg":"test-secret"}`
		stdio(pair, "Expected")
		check(body(pair), 400, "Expected")
		reply = good
	}
	t.Setenv("WECOM_MCP_AUTH_MODE", "server")
	m, err = newHTTP(bin, server, "")
	if err != nil {
		t.Fatal(err)
	}
	check(send, 400, "disabled", "fake-token-a")
}
