package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdvisorySchemas(t *testing.T) {
	oldList, oldMethods := generatedList, generatedMethods
	t.Cleanup(func() { generatedList, generatedMethods = oldList, oldMethods })
	dir := t.TempDir()
	path := filepath.Join(dir, "methods.json")
	bin := filepath.Join(dir, "mock-cli")
	const meta = `{"version":"test","methods":[
 {"method":"sheet.cells.get","request":{"type":"object","properties":{"include":{"description":"dimensions","type":"array","items":{"type":"string"},"enum":["formula","style"]}}}},
 {"method":"sheet.workbook.get","response":{"type":"object","properties":{"errcode":{"type":"integer"}},"additionalProperties":false}},
 {"method":"doc.contents.append","response":{"type":"object","additionalProperties":false}}
 ]}`
	const success = `{"errcode":0,"errmsg":"ok","security_notice":"notice","extra_identity_context":{"id":9007199254740993},"sheets":[{"name":"test"}]}`
	const script = `#!/bin/sh
case "$1 $2 $3" in
 "schema get sheet.cells.get") echo '{"method":"sheet.cells.get"}';;
 "sheet cells get") test "$4" = --json && echo "$5";;
 "sheet workbook get"|"doc contents append") echo '` + success + `';;
 *) exit 1;;
esac
`
	if err := os.WriteFile(path, []byte(meta), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := loadMetadata(path, "test"); err != nil {
		t.Fatal(err)
	}
	invoke := func(name string, args M) M {
		params, _ := json.Marshal(M{"name": name, "arguments": args})
		v, code, msg := respond(context.Background(), bin, request{Method: "tools/call", Params: params})
		if code != 0 {
			t.Fatal(msg)
		}
		return v.(M)
	}
	for name, args := range map[string]M{"wecom_method_sheet_workbook_get": {"arguments": M{}}, "wecom_doc_append": {"docid": "abcde", "content": "test"}} {
		r := invoke(name, args)
		obj, _ := r["structuredContent"].(M)
		if r["isError"] == true || toolText(r) != success || obj["security_notice"] != "notice" || !strings.Contains(string(mustJSON(t, obj)), "9007199254740993") {
			t.Errorf("%s lost response: %v", name, r)
		}
	}
	for _, name := range []string{"wecom_method_sheet_cells_get", "wecom_cli_call"} {
		for _, pair := range [][2]string{{`"formula"`, `["formula"]`}, {`["formula"]`, `["formula"]`}, {`["style","formula"]`, `["style","formula"]`}, {`["future"]`, `["future"]`}} {
			var include any
			json.Unmarshal([]byte(pair[0]), &include)
			args := M{"arguments": M{"include": include}}
			if name == "wecom_cli_call" {
				args["method"] = "sheet.cells.get"
			}
			if got := toolText(invoke(name, args)); got != `{"include":`+pair[1]+`}` {
				t.Errorf("%s %s: %s", name, pair[0], got)
			}
		}
	}
	for _, args := range []M{{"arguments": true}, {"files": "bad"}, {"arguments": M{"file_path": "/etc/passwd"}}, {"arguments": M{"value": strings.Repeat("x", 121*1024)}}} {
		if invoke("wecom_method_sheet_cells_get", args)["isError"] != true {
			t.Error("unsafe envelope accepted")
		}
	}
	props := generatedList[0]["inputSchema"].(M)["properties"].(M)["arguments"].(M)["properties"].(M)
	inc := props["include"].(M)
	if inc["enum"] != nil || inc["description"] != "dimensions" || len(inc["anyOf"].([]any)) != 2 {
		t.Fatalf("include: %v", inc)
	}
}
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
