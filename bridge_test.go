package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSendRechecksRecipient(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fixture")
	sh := `#!/bin/sh
if [ "$3" = sessions ]; then
 printf '%s' '{"sessions":[{"chat_id":"live-id","chat_name":"Exact Name"}]}'
elif [ "$3" = send ]; then
 [ "$4" = --json ] || exit 2
 printf '%s' "$5"
else
 exit 3
fi
`
	if e := os.WriteFile(bin, []byte(sh), 0700); e != nil {
		t.Fatal(e)
	}
	do := func(who string) M {
		return special(context.Background(), bin, "wecom_message_send", tools["wecom_message_send"], M{"recipient": who, "content": "fixture"})
	}
	if q := do("Exact Name"); q["isError"] != false || !strings.Contains(toolText(q), `"chat_id":"live-id"`) {
		t.Fatal(q)
	}
	if q := do("unverified-id"); q["isError"] != true || !strings.Contains(toolText(q), "nothing sent") {
		t.Fatal(q)
	}
}
func TestBridgeRejectsHostedPathsAndAdmin(t *testing.T) {
	if _, e := pathFor("auth.init", false); e == nil {
		t.Fatal("auth should only run directly")
	}
	if _, e := pathFor("doc.--help", false); e == nil {
		t.Fatal("CLI flag accepted in method")
	}
	if _, e := inline(M{"file_path": "/data/credentials.enc"}, nil, false, 0); e == nil {
		t.Fatal("host path accepted")
	}
	got, e := inline(M{"file_path": "@file:test.txt"}, map[string]string{"test.txt": "/tmp/private/test.txt"}, false, 0)
	if e != nil || got.(M)["file_path"] != "/tmp/private/test.txt" {
		t.Fatalf("got %v / %v", got, e)
	}
}

func TestGenericCallPrefersAvailableDedicatedTools(t *testing.T) {
	desc := tools["wecom_cli_call"].desc
	for _, name := range []string{"wecom_message_send", "wecom_doc_import_text", "wecom_doc_edit", smartpageGet, smartpageOverwrite} {
		if _, exists := tools[name]; !exists || !strings.Contains(desc, name) {
			t.Fatalf("missing typed preference for %s: %s", name, desc)
		}
	}
	for _, name := range []string{"wecom_doc_get", "wecom_doc_search"} {
		if strings.Contains(desc, name) {
			t.Fatalf("generic help promises a tool filtered at the gateway: %s", name)
		}
	}
}

func TestSmartpageAliases(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fixture")
	script := `#!/bin/sh
[ "$1" = smartpage ] && [ "$2" = pages ] && [ "$4" = --json ] || exit 2
case "$3" in
  get)
    printf '%s' 'existing page' > "$TMPDIR/page.md"
    printf '{"pages":[{"page_id":"sample","rev":9007199254740993,"file_path":"%s/page.md"}]}' "$TMPDIR"
    ;;
  overwrite)
    [ "$(cat page.md)" = 'new page' ] || exit 3
    case "$5" in
      *'"version":9007199254740993'*) ;;
      *) exit 4 ;;
    esac
    case "$5" in
      *'"content":'*) exit 5 ;;
    esac
    printf '%s' '{"errcode":0,"status":"success"}'
    ;;
  *) exit 6 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	get := special(context.Background(), bin, smartpageGet, tools[smartpageGet], M{"docid": "a1_sample"})
	if get["isError"] == true || !strings.Contains(toolText(get), `"content_file_inner":"existing page"`) ||
		!strings.Contains(toolText(get), `"rev":9007199254740993`) || strings.Contains(toolText(get), "file_path") {
		t.Fatal(get)
	}
	args := M{"docid": "a1_sample", "page_id": "sample", "content": "new page", "version": "9007199254740993"}
	overwrite := special(context.Background(), bin, smartpageOverwrite, tools[smartpageOverwrite], args)
	if overwrite["isError"] == true || !strings.Contains(toolText(overwrite), `"status":"success"`) {
		t.Fatal(overwrite)
	}
	args["url"] = "https://doc.weixin.qq.com/smartpage/a1_sample"
	invalid := special(context.Background(), bin, smartpageOverwrite, tools[smartpageOverwrite], args)
	if invalid["isError"] != true || !strings.Contains(toolText(invalid), "exactly one") {
		t.Fatal(invalid)
	}
}
