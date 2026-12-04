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
