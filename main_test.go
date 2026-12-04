package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
func TestNoWritesByDefault(t *testing.T) {
	t.Setenv("WECOM_MCP_ENABLE_WRITES", "")
	input := `{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":42,"method":"tools/list"}
{"jsonrpc":"2.0","id":43,"method":"tools/call","params":{"name":"wecom_doc_append","arguments":{}}}`
	out := new(bytes.Buffer)
	if err := serve("no-executable", strings.NewReader(input), out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "wecom_doc_append") || strings.Count(out.String(), "\n") != 2 || !strings.Contains(out.String(), "-32602") {
		t.Fatal(out.String())
	}
}
