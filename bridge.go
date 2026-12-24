package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	smartpageGet       = "wecom_smartpage_pages_get"
	smartpageOverwrite = "wecom_smartpage_pages_overwrite"
)

func init() {
	additions := []struct {
		name string
		t    tool
	}{
		{"wecom_message_send", tool{nil, "发送 Markdown 或已上传媒体给企业微信机器人最近会话。发送前按会话名称或 ID 实时核对，必须唯一匹配。", M{"recipient": field("本次发送目标的精确会话名称或 chat_id"), "content": field("Markdown / 普通文本，最多 20480 UTF-8 字节"), "media_id": field("已上传媒体 ID"), "msg_type": enumeration("缺省为 markdown", "markdown", "image", "file", "voice", "video")}, []string{"recipient"}, true, false}},
		{"wecom_doc_edit", tool{nil, "编辑指定在线文档。append 追加纯文本；overwrite 会替换整个文档，只有明确要求覆盖时才使用。", M{"docid": field("文档 ID"), "mode": enumeration("明确指定追加或覆盖", "append", "overwrite"), "content": field("要写入的内容"), "content_type": enumeration("仅覆盖时可选，缺省 markdown", "text", "markdown")}, []string{"docid", "mode", "content"}, true, false}},
		{smartpageGet, tool{
			desc: "读取企业微信智能文档（/smartpage/）。先读取页面结构，确定页面后再读取正文。",
			props: M{
				"docid":        field("智能文档 ID，与 url 二选一"),
				"url":          field("企业微信智能文档链接，与 docid 二选一"),
				"page_id":      field("目标页面 ID，省略时返回页面结构"),
				"content_type": enumeration("正文格式，默认 markdown", "markdown", "text", "block", "xml"),
			},
			required: []string{},
		}},
		{smartpageOverwrite, tool{
			desc: "全量覆盖企业微信智能文档（/smartpage/）的指定页面。确认目标页面并取得用户明确授权后调用。已有读取结果时可传版本进行并发校验。",
			props: M{
				"docid":   field("编辑态智能文档 ID，与 url 二选一"),
				"url":     field("企业微信智能文档编辑态链接，与 docid 二选一"),
				"page_id": M{"type": "string", "minLength": 1, "maxLength": 200, "description": "目标页面 ID"},
				"content": field("整页 Markdown 正文，最多 96 KiB UTF-8"),
				"version": M{"type": "string", "pattern": "^[0-9]{1,20}$", "description": "可选，读取结果的 rev 十进制文本，用于校验文档版本"},
			},
			required: []string{"page_id", "content"},
			write:    true,
		}},
		{"wecom_cli_schema_list", tool{nil, "读取官方 CLI 在线发现的全部服务与方法；权限由上游决定。", M{}, []string{}, false, false}},
		{"wecom_cli_schema_get", tool{nil, "读取 wecom-cli 某个服务或官方方法的请求与响应 schema。", M{"method": field("点分隔路径，如 calendar.schedules.list")}, []string{"method"}, false, false}},
		{"wecom_cli_help", tool{nil, "查看官方 CLI 服务、方法或 helper 的帮助；不执行该命令。", M{"method": field("可选点分隔路径；不传显示顶层帮助")}, []string{}, false, false}},
		{"wecom_cli_call", tool{nil, "优先使用当前会话已开放的专用工具：wecom_message_send 发送消息；wecom_doc_import_text 从纯文本创建文档；wecom_doc_edit 编辑文档；wecom_smartpage_pages_get 和 wecom_smartpage_pages_overwrite 读取或整页覆盖智能文档。没有匹配的专用工具时，才用此通用入口调用已登记的官方业务方法；如有 schema 查询工具，先核对方法参数。此工具可能写入数据，须获得对应授权。", M{"method": field("点分隔官方业务方法"), "arguments": M{"type": "object", "description": "依 schema 提供 JSON 请求体。上传文件引用 @file:文件名。", "additionalProperties": true}, "files": M{"type": "object", "description": "可选，文件名到 Base64 的映射，仅在临时目录落盘。", "additionalProperties": M{"type": "string"}}, "dry_run": M{"type": "boolean", "description": "只校验并打印请求，不实际调用。"}, "page_count": M{"type": "integer", "minimum": 1, "maximum": 50}, "page_delay": M{"type": "integer", "minimum": 1, "maximum": 50}}, []string{"method"}, true, false}},
		{"wecom_cli_helper_call", tool{nil, "调用官方 CLI 特定服务的本地 +helper；参数按 CLI 帮助传递，不接受任意 shell、路径或登录命令。", M{"method": field("service.+helper"), "flags": M{"type": "object", "description": "CLI 长选项名（不带 --）到文本、布尔值或字符串数组的映射；本地文件用 @file:文件名。", "additionalProperties": true}, "files": M{"type": "object", "additionalProperties": M{"type": "string"}}}, []string{"method"}, true, false}},
	}
	for _, entry := range additions {
		tools[entry.name] = entry.t
		order = append(order, entry.name)
	}
}

var segment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
var fileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)

func pathFor(v string, helper bool) ([]string, error) {
	p := strings.Split(v, ".")
	if len(v) > 256 || len(p) > 8 {
		return nil, fmt.Errorf("invalid method path")
	}
	for i, x := range p {
		if helper && i == len(p)-1 && strings.HasPrefix(x, "+") {
			x = x[1:]
		}
		if !segment.MatchString(x) {
			return nil, fmt.Errorf("invalid method segment")
		}
	}
	switch strings.ToLower(p[0]) {
	case "auth", "cache", "schema", "help", "completion", "completions", "config":
		return nil, fmt.Errorf("this administrative command is not exposed over MCP; run the native CLI locally")
	}
	return p, nil
}
func temporary() (string, error) { return os.MkdirTemp("", "wecom-mcp-") }
func addFiles(work string, args M) (map[string]string, error) {
	mapped := map[string]string{}
	incoming, valid := args["files"].(map[string]any)
	if _, present := args["files"]; present && !valid {
		return nil, fmt.Errorf("files must be an object")
	}
	if len(incoming) > 6 {
		return nil, fmt.Errorf("at most 6 files")
	}
	for n, v := range incoming {
		b, ok := v.(string)
		if !ok || !fileName.MatchString(n) {
			return nil, fmt.Errorf("invalid inline file entry")
		}
		data, e := base64.StdEncoding.DecodeString(b)
		if e != nil || len(data) > 256*1024 {
			return nil, fmt.Errorf("invalid or oversized inline file")
		}
		p := filepath.Join(work, n)
		if e = os.WriteFile(p, data, 0600); e != nil {
			return nil, fmt.Errorf("cannot stage inline file")
		}
		mapped[n] = p
	}
	return mapped, nil
}
func localString(v string, files map[string]string, restricted bool) (string, error) {
	if strings.HasPrefix(v, "@file:") {
		p, ok := files[strings.TrimPrefix(v, "@file:")]
		if !ok {
			return "", fmt.Errorf("unknown inline file reference")
		}
		return p, nil
	}
	if restricted {
		return "", fmt.Errorf("local files must be supplied via @file: references")
	}
	return v, nil
}
func inline(v any, files map[string]string, restricted bool, depth int) (any, error) {
	if depth > 24 {
		return nil, fmt.Errorf("request nested too deeply")
	}
	switch value := v.(type) {
	case string:
		return localString(value, files, restricted)
	case map[string]any:
		for k, x := range value {
			field := strings.ToLower(strings.ReplaceAll(k, "-", "_"))
			pl := restricted || field == "file_path" || field == "file_paths" || field == "filepath" || field == "local_path" || field == "local_file" || field == "output_path"
			y, e := inline(x, files, pl, depth+1)
			if e != nil {
				return nil, e
			}
			value[k] = y
		}
	case []any:
		for i, x := range value {
			y, e := inline(x, files, restricted, depth+1)
			if e != nil {
				return nil, e
			}
			value[i] = y
		}
	}
	return v, nil
}
func toolText(q M) string {
	a, _ := q["content"].([]M)
	if len(a) == 0 {
		return ""
	}
	s, _ := a[0]["text"].(string)
	return s
}
func special(ctx context.Context, bin, name string, t tool, args M) M {
	if err := validate(t.props, t.required, args); err != nil {
		return toolResult(err.Error(), true)
	}
	work, e := temporary()
	if e != nil {
		return toolResult("cannot create private working directory", true)
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if name == "wecom_message_send" {
		return sendWeCom(ctx, bin, work, args)
	}
	if name == "wecom_doc_edit" {
		mode := args["mode"].(string)
		delete(args, "mode")
		if mode == "append" {
			delete(args, "content_type")
		}
		return withJSON(ctx, bin, work, []string{"doc", "contents", mode}, args, nil)
	}
	if name == smartpageGet || name == smartpageOverwrite {
		return callSmartpage(ctx, bin, work, name, args)
	}
	if name == "wecom_cli_schema_list" {
		return runCLI(ctx, bin, work, []string{"schema", "list"}, false)
	}
	method, _ := args["method"].(string)
	if name == "wecom_cli_help" && method == "" {
		return runCLI(ctx, bin, work, []string{"--help"}, true)
	}
	path, e := pathFor(method, name == "wecom_cli_helper_call" || name == "wecom_cli_help")
	if e != nil {
		return toolResult(e.Error(), true)
	}
	switch name {
	case "wecom_cli_schema_get":
		return runCLI(ctx, bin, work, []string{"schema", "get", method}, false)
	case "wecom_cli_help":
		return runCLI(ctx, bin, work, append(path, "--help"), true)
	case "wecom_cli_call":
		if len(path) < 2 {
			return toolResult("provide a concrete method returned by the official schema", true)
		}
		q := runCLI(ctx, bin, work, []string{"schema", "get", method}, false)
		if q["isError"] == true {
			return q
		}
		var schema M
		if json.Unmarshal([]byte(toolText(q)), &schema) != nil || schema["method"] == nil {
			return toolResult("no official business method matches this path", true)
		}
		files, e := addFiles(work, args)
		if e != nil {
			return toolResult(e.Error(), true)
		}
		params, e := businessPayload(method, args)
		if e != nil {
			return toolResult(e.Error(), true)
		}
		if _, e = inline(params, files, false, 0); e != nil {
			return toolResult(e.Error(), true)
		}
		var flags []string
		if args["dry_run"] == true {
			flags = append(flags, "--dry-run")
		}
		for _, k := range []string{"page_count", "page_delay"} {
			if n, ok := args[k].(float64); ok {
				flags = append(flags, "--"+strings.ReplaceAll(k, "_", "-"), fmt.Sprintf("%.0f", n))
			}
		}
		return withJSON(ctx, bin, work, path, params, flags)
	case "wecom_cli_helper_call":
		if len(path) != 2 || !strings.HasPrefix(path[1], "+") {
			return toolResult("expected service.+helper", true)
		}
		files, e := addFiles(work, args)
		if e != nil {
			return toolResult(e.Error(), true)
		}
		flags, _ := args["flags"].(map[string]any)
		for k, v := range flags {
			key := strings.ToLower(k)
			if !segment.MatchString(k) || strings.Contains(key, "config") || strings.Contains(key, "endpoint") || strings.Contains(key, "token") || strings.Contains(key, "secret") || strings.HasPrefix(key, "output") || key == "help" {
				return toolResult("unsupported or unsafe helper option", true)
			}
			add := func(x any) error {
				s, ok := x.(string)
				if !ok || len(s) > 96*1024 || strings.ContainsRune(s, 0) {
					return fmt.Errorf("invalid helper option value")
				}
				if filepath.IsAbs(s) || strings.HasPrefix(s, "..") || strings.HasPrefix(s, "~") {
					return fmt.Errorf("use an inline file reference, not an absolute or parent path")
				}
				s, e := localString(s, files, strings.HasSuffix(key, "-file") || strings.HasSuffix(key, "-path") || key == "file" || key == "path")
				if e != nil {
					return e
				}
				path = append(path, "--"+k+"="+s)
				return nil
			}
			switch v := v.(type) {
			case bool:
				if v {
					path = append(path, "--"+k)
				}
			case []any:
				for _, x := range v {
					if e := add(x); e != nil {
						return toolResult(e.Error(), true)
					}
				}
			default:
				if e := add(v); e != nil {
					return toolResult(e.Error(), true)
				}
			}
		}
		return runCLI(ctx, bin, work, path, true)
	}
	return toolResult("unknown adapter tool", true)
}
func callSmartpage(ctx context.Context, bin, work, name string, args M) M {
	if (args["docid"] == nil) == (args["url"] == nil) {
		return toolResult("provide exactly one of docid or url", true)
	}
	if name == smartpageGet {
		res := withJSON(ctx, bin, work, []string{"smartpage", "pages", "get"}, args, nil)
		return inlineSmartpageResults(work, res)
	}

	if len(args["page_id"].(string)) > 200 {
		return toolResult("page_id exceeds 200 bytes", true)
	}
	payload := M{"page_id": args["page_id"], "content_type": "markdown"}
	for _, key := range []string{"docid", "url"} {
		if value, ok := args[key]; ok {
			payload[key] = value
		}
	}
	if value, ok := args["version"].(string); ok {
		revision, err := strconv.ParseUint(value, 10, 64)
		if err != nil || len(value) > 20 {
			return toolResult("invalid document version", true)
		}
		payload["version"] = revision
	}
	path := filepath.Join(work, "page.md")
	if err := os.WriteFile(path, []byte(args["content"].(string)), 0600); err != nil {
		return toolResult("cannot stage SmartPage Markdown", true)
	}
	payload["file_path"] = path
	return withJSON(ctx, bin, work, []string{"smartpage", "pages", "overwrite"}, payload, nil)
}

func inlineSmartpageResults(work string, res M) M {
	if res["isError"] == true {
		return res
	}
	var reply M
	decoder := json.NewDecoder(strings.NewReader(toolText(res)))
	decoder.UseNumber()
	if err := decoder.Decode(&reply); err != nil {
		return res
	}
	pages, _ := reply["pages"].([]any)
	changed := false
	for _, value := range pages {
		page, _ := value.(map[string]any)
		path, _ := page["file_path"].(string)
		if path == "" {
			continue
		}
		data, err := readCLIOutputFile(work, path)
		if err != nil {
			return toolResult(err.Error(), true)
		}
		if !utf8.Valid(data) {
			return toolResult("SmartPage content is not UTF-8", true)
		}
		delete(page, "file_path")
		page["content_file_inner"] = string(data)
		changed = true
	}
	if !changed {
		return res
	}
	output, err := json.Marshal(reply)
	if err != nil || len(output) > maxOutput {
		return toolResult("encoded SmartPage output exceeds response limit", true)
	}
	return toolResult(string(output), false)
}

func withJSON(ctx context.Context, bin, work string, path []string, args M, flags []string) M {
	b, e := json.Marshal(args)
	if e != nil || len(b) > 120*1024 {
		return toolResult("arguments exceed limit", true)
	}
	cmd := append(append([]string{}, path...), "--json", string(b))
	return runCLI(ctx, bin, work, append(cmd, flags...), false)
}
func sendWeCom(ctx context.Context, bin, work string, args M) M {
	who := args["recipient"].(string)
	kind, _ := args["msg_type"].(string)
	if kind == "" {
		kind = "markdown"
	}
	var message M
	if kind == "markdown" {
		content, _ := args["content"].(string)
		if content == "" || len(content) > 20480 || args["media_id"] != nil {
			return toolResult("Markdown requires content of at most 20480 bytes and no media_id", true)
		}
		message = M{"content": content}
	} else {
		media, _ := args["media_id"].(string)
		if media == "" || args["content"] != nil {
			return toolResult("media messages require a media_id and no content", true)
		}
		message = M{"media_id": media}
	}
	recent := runCLI(ctx, bin, work, []string{"message", "aibot", "sessions", "list"}, false)
	if recent["isError"] == true {
		return recent
	}
	var sessions struct {
		Sessions []struct {
			ID   string `json:"chat_id"`
			Name string `json:"chat_name"`
		}
	}
	if json.Unmarshal([]byte(toolText(recent)), &sessions) != nil {
		return toolResult("unexpected WeCom sessions response; nothing sent", true)
	}
	ids := []string{}
	for _, row := range sessions.Sessions {
		if row.ID != "" && (row.Name == who || row.ID == who) {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) != 1 {
		return toolResult("recipient must uniquely match a current recent session; nothing sent", true)
	}
	return withJSON(ctx, bin, work, []string{"message", "aibot", "send"}, M{"chat_id": ids[0], "msg_type": kind, kind: message}, nil)
}
