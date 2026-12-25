package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

var version = "dev"

const maxOutput = 2 << 20

type M = map[string]any

type tool struct {
	path          []string
	desc          string
	props         M
	required      []string
	write, upload bool
}

func field(desc string) M                       { return M{"type": "string", "description": desc, "minLength": 1} }
func enumeration(desc string, enum ...string) M { p := field(desc); p["enum"] = enum; return p }
func keywords() M {
	return M{"type": "array", "items": field("搜索词"), "minItems": 1, "maxItems": 10}
}

var tools = map[string]tool{
	"wecom_doc_search":      {[]string{"doc", "search"}, "搜索可访问的企业微信文档。", M{"keywords": keywords(), "limit": M{"type": "integer", "minimum": 1, "maximum": 50}, "cursor": field("上一页返回的游标"), "search_scope": enumeration("搜索范围", "title", "title_content", "content")}, []string{"keywords"}, false, false},
	"wecom_doc_get":         {[]string{"doc", "contents", "get"}, "按 docid 读取在线文档。", M{"docid": field("文档 ID"), "content_type": enumeration("返回格式，默认 markdown", "markdown", "text")}, []string{"docid"}, false, false},
	"wecom_doc_append":      {[]string{"doc", "contents", "append"}, "向已有在线文档末尾追加纯文本，不覆盖现有内容。", M{"docid": field("文档 ID"), "content": field("要追加的纯文本")}, []string{"docid", "content"}, true, false},
	"wecom_doc_import_text": {[]string{"doc", "import"}, "将给定纯文本导入为新的在线文档；不读取调用方或宿主机文件。", M{"title": field("文档名，不加扩展名"), "content": field("UTF-8 纯文本正文")}, []string{"title", "content"}, true, true},
	"wecom_contact_search":  {[]string{"contact", "users", "search"}, "按姓名、拼音、英文名或别名搜索通讯录。", M{"keywords": keywords()}, []string{"keywords"}, false, false},
}
var order = []string{"wecom_doc_search", "wecom_doc_get", "wecom_doc_append", "wecom_doc_import_text", "wecom_contact_search"}

type request struct {
	JSONRPC string
	ID      json.RawMessage
	Method  string
	Params  json.RawMessage
}
type capBuffer struct {
	bytes.Buffer
	overflow bool
}

func (b *capBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := maxOutput - b.Len()
	if left < n {
		b.overflow = true
		p = p[:left]
	}
	_, err := b.Buffer.Write(p)
	return n, err
}
func toolResult(msg string, isError bool) M {
	return M{"content": []M{{"type": "text", "text": msg}}, "isError": isError}
}
func validate(props M, required []string, args M) error {
	for _, k := range required {
		if _, ok := args[k]; !ok {
			return fmt.Errorf("missing field: %s", k)
		}
	}
	for k, v := range args {
		p, ok := props[k].(M)
		if !ok {
			return fmt.Errorf("unknown field: %s", k)
		}
		switch p["type"] {
		case "string":
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" || len(s) > 96*1024 || strings.ContainsRune(s, 0) {
				return fmt.Errorf("invalid text field: %s", k)
			}
			if list, ok := p["enum"].([]string); ok {
				found := false
				for _, e := range list {
					found = found || s == e
				}
				if !found {
					return fmt.Errorf("invalid choice: %s", k)
				}
			}
		case "array":
			a, ok := v.([]any)
			if !ok || len(a) < 1 || len(a) > 10 {
				return fmt.Errorf("invalid keyword list: %s", k)
			}
			for _, i := range a {
				s, ok := i.(string)
				if !ok || strings.TrimSpace(s) == "" || len(s) > 512 || strings.ContainsRune(s, 0) {
					return fmt.Errorf("invalid keyword: %s", k)
				}
			}
		case "object":
			if _, ok := v.(map[string]any); !ok {
				return fmt.Errorf("expected object: %s", k)
			}
		case "boolean":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("expected boolean: %s", k)
			}
		case "integer":
			n, ok := v.(float64)
			if !ok || n < 1 || n > 50 || n != float64(int(n)) {
				return fmt.Errorf("invalid integer: %s", k)
			}
		}
	}
	return nil
}
func call(ctx context.Context, bin string, t tool, args M) M {
	if e := validate(t.props, t.required, args); e != nil {
		return toolResult(e.Error(), true)
	}
	work, err := os.MkdirTemp("", "wecom-mcp-")
	if err != nil {
		return toolResult("cannot create private working directory", true)
	}
	defer os.RemoveAll(work)
	if t.upload {
		name := strings.TrimSpace(args["title"].(string))
		if len(name) > 180 || strings.ContainsAny(name, "/\\\r\n") {
			return toolResult("invalid document title", true)
		}
		path := filepath.Join(work, name+".txt")
		if err = os.WriteFile(path, []byte(args["content"].(string)), 0600); err != nil {
			return toolResult("cannot prepare document", true)
		}
		args = M{"doc_type": "doc", "file_name": name + ".txt", "file_path": path}
	}
	payload, e := json.Marshal(args)
	if e != nil || len(payload) > 120*1024 {
		return toolResult("arguments exceed limit", true)
	}
	argv := append(append([]string{}, t.path...), "--json", string(payload))
	return runCLI(ctx, bin, work, argv, false)
}

func runCLI(ctx context.Context, bin, work string, argv []string, textOK bool) M {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = work
	caller, isolated := ctx.Value(callerKey{}).(callerCredentials)
	if isolated {
		// Keep server credentials, config, logs and additional headers out of caller requests.
		cmd.Env = []string{"HOME=" + caller.dir, "WECOM_CLI_CONFIG_DIR=" + caller.dir,
			"WECOM_CLI_LOG_DIR=" + caller.dir, "WECOM_CLI_ACCESS_TOKEN=" + caller.token, "TMPDIR=" + work}
		for _, key := range []string{"PATH", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
			if v, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+v)
			}
		}
	} else if len(argv) >= 3 && argv[0] == "smartpage" && argv[1] == "pages" && argv[2] == "get" {
		cmd.Env = append(cmd.Environ(), "TMPDIR="+work)
	}
	buf := new(capBuffer)
	cmd.Stdout = buf
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if ctx.Err() != nil {
		return toolResult("WeCom CLI timed out; write operations are not retried", true)
	}
	if buf.overflow {
		return toolResult("WeCom CLI response exceeds 2 MiB", true)
	}
	output := bytes.TrimSpace(buf.Bytes())
	if isolated && bytes.Contains(output, []byte(caller.token)) {
		return toolResult("WeCom CLI response contained caller credentials", true)
	}
	var object M
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	// A paginated command can emit successful pages before the CLI prints its error.
	for {
		var value any
		if decoder.Decode(&value) != nil {
			break
		}
		object, _ = value.(M)
		if failure := wecomFailure(object); failure != nil {
			return failure
		}
	}
	if err != nil {
		return toolResult("WeCom CLI failed; check authorization, API permissions, and input", true)
	}
	if !json.Valid(output) {
		if textOK {
			return toolResult(string(output), false)
		}
		var items []json.RawMessage
		for _, line := range bytes.Split(output, []byte{'\n'}) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			if !json.Valid(line) {
				return toolResult("unexpected non-JSON CLI response", true)
			}
			items = append(items, json.RawMessage(line))
		}
		if len(items) == 0 {
			return toolResult("unexpected empty CLI response", true)
		}
		output, _ = json.Marshal(items)
	} else if f, ok := object["file_path"].(string); ok {
		b, err := readCLIOutputFile(work, f)
		if err != nil {
			return toolResult(err.Error(), true)
		}
		delete(object, "file_path")
		if utf8.Valid(b) {
			object["content"] = string(b)
		} else {
			object["content_base64"] = base64.StdEncoding.EncodeToString(b)
		}
		output, _ = json.Marshal(object)
		if len(output) > maxOutput {
			return toolResult("encoded output exceeds 2 MiB", true)
		}
	}
	return toolResult(string(output), false)
}
func readCLIOutputFile(work, name string) ([]byte, error) {
	if !filepath.IsAbs(name) {
		name = filepath.Join(work, name)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(name))
	root, rootErr := filepath.EvalSymlinks(work)
	if err != nil || rootErr != nil || !strings.HasPrefix(real, root+string(os.PathSeparator)) {
		return nil, fmt.Errorf("CLI returned a file outside the disposable working directory")
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxOutput {
		return nil, fmt.Errorf("CLI returned an unreadable or oversized file")
	}
	data, err := os.ReadFile(real)
	if err != nil || len(data) > maxOutput {
		return nil, fmt.Errorf("cannot read CLI output file")
	}
	return data, nil
}

type modeKey struct{}

const credentialError = -32001
const tokenMeta = "wecom-cli-mcp/access-token"

func authGuide(mode string) string {
	return "当前企微凭证模式 " + mode + "。server 使用服务端身份，caller 必须由客户端提供令牌，hybrid 仅在未传时使用服务端身份。令牌错误或权限不足时禁止改用默认身份重试。凭证由可信客户端注入，勿向用户索取或写入工具参数。"
}

func respond(ctx context.Context, bin string, r request) (any, int, string) {
	mode, _ := ctx.Value(modeKey{}).(string)
	switch r.Method {
	case "initialize":
		var p struct{ ProtocolVersion string }
		_ = json.Unmarshal(r.Params, &p)
		v := p.ProtocolVersion
		switch v {
		case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			v = "2025-11-25"
		}
		caps := M{"tools": M{}}
		result := M{"protocolVersion": v, "capabilities": caps, "serverInfo": M{"name": "wecom-cli-mcp", "version": version}}
		if activeSkills != nil {
			caps["resources"] = M{}
			caps["extensions"] = M{skillsExtension: M{}}
			result["instructions"] = "Use the matching official WeCom CLI skill before calling a tool; discover via skills/list or wecom_get_skill_guide."
		}
		if mode != "" {
			instructions, _ := result["instructions"].(string)
			result["instructions"] = strings.TrimSpace(instructions + " " + authGuide(mode))
		}
		return result, 0, ""
	case "skills/list", "skills/get", "resources/list", "resources/templates/list", "resources/read":
		return activeSkills.rpc(r)
	case "ping":
		return M{}, 0, ""
	case "tools/list":
		names := []M{}
		for _, name := range order {
			t := tools[name]
			entry := M{"name": name, "description": t.desc, "inputSchema": M{"type": "object", "properties": t.props, "required": t.required, "additionalProperties": false}, "annotations": M{"readOnlyHint": !t.write, "destructiveHint": name == "wecom_doc_edit" || name == smartpageOverwrite || name == "wecom_cli_call" || name == "wecom_cli_helper_call", "idempotentHint": !t.write, "openWorldHint": true}}
			names = append(names, entry)
		}
		names = activeSkills.guideDescriptions(append(names, generatedList...))
		if mode != "" {
			for i, t := range names {
				entry := M{}
				for k, v := range t {
					entry[k] = v
				}
				hint := "企微凭证 " + mode + "，由客户端管理，勿在参数中传密钥。"
				if t["name"] == guideName || activeSkills == nil {
					hint = authGuide(mode)
				}
				entry["description"] = t["description"].(string) + "\n" + hint
				names[i] = entry
			}
		}
		return M{"tools": names}, 0, ""
	case "tools/call":
		var p struct {
			Name      string
			Arguments M
		}
		if json.Unmarshal(r.Params, &p) != nil {
			return nil, -32602, "invalid tool parameters"
		}
		if p.Name == guideName && activeSkills != nil {
			return activeSkills.guide(p.Arguments), 0, ""
		}
		t, ok := tools[p.Name]
		if gen, found := generatedMethods[p.Name]; !ok && found {
			return gen.call(ctx, bin, p.Arguments), 0, ""
		}
		if !ok {
			return nil, -32602, "unknown tool"
		}
		switch p.Name {
		case "wecom_doc_edit", "wecom_message_send", smartpageGet, smartpageOverwrite, "wecom_cli_schema_list", "wecom_cli_schema_get", "wecom_cli_help", "wecom_cli_call", "wecom_cli_helper_call":
			return structuredResponse(special(ctx, bin, p.Name, t, p.Arguments)), 0, ""
		}
		return structuredResponse(call(ctx, bin, t, p.Arguments)), 0, ""
	default:
		return nil, -32601, "method not found"
	}
}

func authMode() (string, error) {
	switch mode := os.Getenv("WECOM_MCP_AUTH_MODE"); mode {
	case "":
		return "server", nil
	case "server", "caller", "hybrid":
		return mode, nil
	default:
		return "", fmt.Errorf("WECOM_MCP_AUTH_MODE must be server, caller or hybrid")
	}
}

// Transport credentials never belong in business tool arguments.
func respondWithAuth(ctx context.Context, mode, bin string, r request, headers []string, httpServer *mcpHTTP) (any, int, string) {
	ctx = context.WithValue(ctx, modeKey{}, mode)
	if r.Method == "tools/call" {
		var p struct {
			Meta map[string]json.RawMessage `json:"_meta"`
		}
		if json.Unmarshal(r.Params, &p) != nil {
			return nil, -32602, "invalid tool metadata"
		}
		if raw, ok := p.Meta[tokenMeta]; ok {
			var token string
			if json.Unmarshal(raw, &token) != nil || len(headers) > 0 {
				return nil, credentialError, "invalid or conflicting caller credentials"
			}
			headers = []string{token}
		}
		if len(headers) > 0 || mode == "caller" {
			if mode == "server" || len(headers) != 1 || !bearerToken.MatchString(headers[0]) || (httpServer != nil && httpServer.authorized("Bearer "+headers[0])) {
				return nil, credentialError, "Expected one distinct caller credential"
			}
			dir, err := temporary()
			if err != nil {
				return nil, -32603, "cannot isolate caller credentials"
			}
			defer os.RemoveAll(dir)
			ctx = context.WithValue(ctx, callerKey{}, callerCredentials{headers[0], dir})
		}
	}
	return respond(ctx, bin, r)
}

func serve(bin string, in io.Reader, out io.Writer) error {
	mode, err := authMode()
	if err != nil {
		return err
	}
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 65536), 512<<10)
	w := json.NewEncoder(out)
	for s.Scan() {
		var r request
		reply := M{"jsonrpc": "2.0", "id": nil}
		if e := json.Unmarshal(s.Bytes(), &r); e != nil {
			reply["error"] = M{"code": -32700, "message": "parse error"}
		} else if r.JSONRPC != "2.0" || r.Method == "" {
			reply["error"] = M{"code": -32600, "message": "invalid request"}
		} else {
			if len(r.ID) == 0 {
				continue
			}
			reply["id"] = r.ID
			res, code, msg := respondWithAuth(context.Background(), mode, bin, r, nil, nil)
			if code != 0 {
				reply["error"] = M{"code": code, "message": msg}
			} else {
				reply["result"] = res
			}
		}
		if e := w.Encode(reply); e != nil {
			return e
		}
	}
	return s.Err()
}
func main() {
	if file := os.Getenv("WECOM_MCP_SKILLS"); file != "" {
		in, err := os.Open(file)
		if err == nil {
			activeSkills, err = parseSkillPack(in, version)
			in.Close()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "invalid generated WeCom skill pack:", err)
			os.Exit(1)
		}
	}
	if path := os.Getenv("WECOM_MCP_METADATA"); path != "" {
		if err := loadMetadata(path, version); err != nil {
			fmt.Fprintln(os.Stderr, "invalid generated WeCom metadata:", err)
			os.Exit(1)
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--http" {
		if e := runHTTP(); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "Usage: wecom-cli-mcp [--version|--http]")
		os.Exit(2)
	}
	if e := serve("/usr/local/bin/wecom-cli", os.Stdin, os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
