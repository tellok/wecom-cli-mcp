package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCallUsesFixedArgv(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fixture")
	src := `#!/bin/sh
test "$#" = 5 && test "$1" = doc && test "$2" = contents && test "$3" = get && test "$4" = --json || exit 2
printf '%s\n' "$5"`
	if err := os.WriteFile(bin, []byte(src), 0700); err != nil {
		t.Fatal(err)
	}
	got := call(context.Background(), bin, tools["wecom_doc_get"], M{"docid": "$(exit 9); literal"})
	if got["isError"] != false || !strings.Contains(got["content"].([]M)[0]["text"].(string), "$(exit 9); literal") {
		t.Fatal(got)
	}
	got = call(context.Background(), bin, tools["wecom_doc_get"], M{"docid": "any", "--output": "/data/file"})
	if got["isError"] != true {
		t.Fatal(got)
	}
}
func TestAllToolsListedByDefault(t *testing.T) {
	input := `{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":42,"method":"tools/list"}
{"jsonrpc":"2.0","id":43,"method":"tools/call","params":{"name":"wecom_doc_append","arguments":{}}}`
	out := new(bytes.Buffer)
	if err := serve("no-executable", strings.NewReader(input), out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "wecom_doc_append") || !strings.Contains(out.String(), "wecom_cli_call") || strings.Count(out.String(), "\n") != 2 || !strings.Contains(out.String(), "missing field: docid") {
		t.Fatal(out.String())
	}
}

func TestWeComFailuresReachMCPClient(t *testing.T) {
	const original = "命令大小超限：单次提交的 Command 序列化大小超过限制，请将操作拆分为更小的命令，不要用相同载荷重试"
	const request = `{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"wecom_smartpage_pages_overwrite","arguments":{"docid":"a1_fixture","page_id":"home","content":"# Test"}}}`
	for _, tc := range []struct {
		name     string
		stdout   string
		exit     string
		isError  bool
		visible  []string
		redacted []string
	}{
		{
			name:   "CLI failure with command size guidance",
			stdout: `{"error":{"code":640463,"message":"` + original + ` (callid: trace-fixture)","body":"private-body"}}`,
			exit:   "1", isError: true,
			visible:  []string{"code 640463", "命令大小超限，请拆分提交", original, "callid: [redacted]"},
			redacted: []string{"trace-fixture", "private-body"},
		},
		{
			name:   "API failure on a zero exit code",
			stdout: `{"errcode":"640463","errmsg":"` + original + `, hint: [internal-trace], from ip: 192.0.2.15, more info at https://example.test/debug?access_token=secret-param","access_token":"ignored-token"}`,
			exit:   "0", isError: true,
			visible:  []string{"code 640463", "命令大小超限，请拆分提交", original},
			redacted: []string{"internal-trace", "192.0.2.15", "example.test", "secret-param", "ignored-token"},
		},
		{
			name:   "API failure on a nonzero exit code",
			stdout: `{"errcode":40001,"errmsg":"凭据无效。 access_token=plain-token, 文件路径 \"/data/private folder/config.json\"\nAuthorization: Basic abcdef1234\nCookie: session=cookie-value; id=private-cookie\nrequest body: {\"content\":\"private-body\"}"}`,
			exit:   "1", isError: true,
			visible:  []string{"code 40001", "凭据无效。"},
			redacted: []string{"plain-token", "/data", "private folder", "abcdef1234", "cookie-value", "private-cookie", "private-body"},
		},
		{
			name: "CLI failure with a zero exit code after a page",
			stdout: `{"errcode":0,"data":"previous-page"}
{
  "error": {"code":"9007199254740993","message":"查询失败，Bearer mock-bearer-token"}
}`,
			exit: "0", isError: true,
			visible:  []string{"code 9007199254740993", "查询失败"},
			redacted: []string{"previous-page", "mock-bearer-token"},
		},
		{
			name:   "CLI failure without a usable code",
			stdout: `{"error":{"code":"invalid-credential","message":"invalid-diagnostic"}}`,
			exit:   "1", isError: true,
			visible:  []string{"WeCom CLI returned an error"},
			redacted: []string{"invalid-credential", "invalid-diagnostic"},
		},
		{
			name:   "non-JSON stdout on a nonzero exit code",
			stdout: "invalid-stdout",
			exit:   "1", isError: true,
			visible:  []string{"WeCom CLI failed"},
			redacted: []string{"invalid-stdout"},
		},
		{
			name:    "API success",
			stdout:  `{"errcode":0,"errmsg":"ok"}`,
			exit:    "0",
			visible: []string{`{"errcode":0,"errmsg":"ok"}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "fixture")
			script := "#!/bin/sh\n" +
				"test \"$1 $2 $3\" = 'smartpage pages overwrite' || exit 99\n" +
				"printf '%s\\n' stderr-diagnostic >&2\n" +
				"cat <<'CLI_STDOUT'\n" + tc.stdout + "\nCLI_STDOUT\nexit " + tc.exit + "\n"
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := serve(bin, strings.NewReader(request), &out); err != nil {
				t.Fatal(err)
			}
			var response struct {
				ID     int
				Error  json.RawMessage
				Result struct {
					IsError *bool
					Content []struct {
						Type string
						Text string
					}
				}
			}
			if err := json.Unmarshal(out.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			result := response.Result
			if response.ID != 42 || response.Error != nil || result.IsError == nil ||
				*result.IsError != tc.isError || len(result.Content) != 1 || result.Content[0].Type != "text" {
				t.Fatalf("unexpected MCP response: %s", &out)
			}
			for _, text := range tc.visible {
				if !strings.Contains(result.Content[0].Text, text) {
					t.Errorf("MCP error text is missing %q: %s", text, result.Content[0].Text)
				}
			}
			for _, text := range append(tc.redacted, "stderr-diagnostic") {
				if strings.Contains(out.String(), text) {
					t.Errorf("MCP response leaked %q", text)
				}
			}
		})
	}
}

func TestRedactWeComErrorBounds(t *testing.T) {
	message := redactWecomError("token=short-token \x1b\u202e " + strings.Repeat("内容", maxErrorMessage))
	if !utf8.ValidString(message) || len(message) > maxErrorMessage || !strings.HasSuffix(message, "…") ||
		strings.ContainsAny(message, "\x1b\u202e") || strings.Contains(message, "short-token") {
		t.Fatal("unexpected sanitized message")
	}
}
