package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const callerHeader = "X-WeCom-Access-Token"

var bearerToken = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

type callerKey struct{}
type callerCredentials struct {
	token, dir string
}

type mcpHTTP struct {
	mode               string
	bin, allowedOrigin string
	token              [32]byte
	active             chan struct{}
}

func newHTTP(bin, token, origin string) (*mcpHTTP, error) {
	if len(token) < 32 || token != strings.TrimSpace(token) || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("HTTP mode requires WECOM_MCP_HTTP_TOKEN (at least 32 non-whitespace characters)")
	}
	if origin != "" {
		u, e := url.Parse(origin)
		if e != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return nil, errors.New("WECOM_MCP_ALLOWED_ORIGIN must be an exact HTTP(S) origin without a path")
		}
	}
	m := &mcpHTTP{bin: bin, allowedOrigin: origin, token: sha256.Sum256([]byte(token)), active: make(chan struct{}, 1)}
	mode, err := authMode()
	if err != nil {
		return nil, err
	}
	m.mode = mode
	return m, nil
}
func (m *mcpHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if origin := r.Header.Get("Origin"); origin != "" {
		if origin != m.allowedOrigin {
			http.Error(w, "Origin not allowed", http.StatusForbidden)
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Add("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			headers := "Authorization, Content-Type, MCP-Protocol-Version"
			if m.mode != "server" {
				headers += ", " + callerHeader + ", " + botIDHeader + ", " + botSecretHeader
			}
			w.Header().Set("Access-Control-Allow-Headers", headers)
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	auth := r.Header.Values("Authorization")
	if len(auth) != 1 || !m.authorized(auth[0]) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="wecom-cli-mcp"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "application/json" {
		http.Error(w, "Expected application/json", http.StatusUnsupportedMediaType)
		return
	}
	switch r.Header.Get("MCP-Protocol-Version") {
	case "", "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
	default:
		http.Error(w, "Unsupported MCP protocol version", http.StatusBadRequest)
		return
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	var req request
	if e := d.Decode(&req); e != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(e, &tooLarge) {
			http.Error(w, "Request too large", http.StatusRequestEntityTooLarge)
			return
		}
		rpcError(w, http.StatusBadRequest, nil, -32700, "parse error")
		return
	}
	var extra any
	if e := d.Decode(&extra); !errors.Is(e, io.EOF) {
		rpcError(w, http.StatusBadRequest, nil, -32600, "invalid request")
		return
	}
	if req.JSONRPC != "2.0" {
		rpcError(w, http.StatusBadRequest, nil, -32600, "invalid request")
		return
	}
	if len(req.ID) == 0 || req.Method == "" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	if hasCredentials(r.Header) && m.mode == "server" {
		http.Error(w, "Caller credentials disabled", http.StatusBadRequest)
		return
	}
	if req.Method == "tools/call" {
		select {
		case m.active <- struct{}{}:
			defer func() { <-m.active }()
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "Another tool call is running", http.StatusTooManyRequests)
			return
		}
	}
	result, code, msg := respondWithAuth(r.Context(), m.mode, m.bin, req, r.Header, m)
	if code == credentialError {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	if code != 0 {
		rpcError(w, http.StatusOK, req.ID, code, msg)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(M{"jsonrpc": "2.0", "id": req.ID, "result": result})
}
func (m *mcpHTTP) authorized(header string) bool {
	scheme, value, ok := strings.Cut(header, " ")
	actual := sha256.Sum256([]byte(value))
	return ok && strings.EqualFold(scheme, "Bearer") && subtle.ConstantTimeCompare(actual[:], m.token[:]) == 1
}
func rpcError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(M{"jsonrpc": "2.0", "id": id, "error": M{"code": code, "message": msg}})
}
func runHTTP() error {
	m, e := newHTTP("/usr/local/bin/wecom-cli", os.Getenv("WECOM_MCP_HTTP_TOKEN"), os.Getenv("WECOM_MCP_ALLOWED_ORIGIN"))
	if e != nil {
		return e
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if p, e := strconv.Atoi(port); e != nil || p < 1 || p > 65535 {
		return errors.New("invalid PORT")
	}
	srv := &http.Server{Addr: net.JoinHostPort("", port), Handler: m, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 55 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10}
	ln, e := net.Listen("tcp", srv.Addr)
	if e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Print("Streamable HTTP listening on ", ln.Addr(), " at /mcp")
	e = srv.Serve(ln)
	if errors.Is(e, http.ErrServerClosed) {
		<-finished
		return nil
	}
	return e
}
