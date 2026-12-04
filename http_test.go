package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPTransport(t *testing.T) {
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
