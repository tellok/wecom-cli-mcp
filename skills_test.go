package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func fixtureSkillPack(t *testing.T) *skillPack {
	t.Helper()
	front := M{"name": sharedSkill, "description": "Read the safe upstream guide."}
	files := map[string][]byte{"SKILL.md": []byte("---\nname: " + sharedSkill + "\ndescription: Read the safe upstream guide.\n---\nRead this first.\n"), "references/example.md": []byte("Reference\n")}
	raw, err := json.Marshal(M{"version": "1.3.4", "revision": strings.Repeat("a", 40), "skills": []M{{"name": sharedSkill, "frontmatter": front, "files": files}}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := parseSkillPack(strings.NewReader(string(raw)), "1.3.4")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseSkillPack(strings.NewReader(string(raw)), "1.3.5"); err == nil {
		t.Fatal("accepted wrong CLI release")
	}
	return p
}
func TestSkillDiscoveryAndFallback(t *testing.T) {
	activeSkills = fixtureSkillPack(t)
	t.Cleanup(func() { activeSkills = nil })
	uri := skillRoot + sharedSkill + "/SKILL.md"
	callRPC := func(method string, args M) (M, int) {
		t.Helper()
		b, _ := json.Marshal(args)
		out, code, _ := respond(context.WithValue(context.Background(), modeKey{}, "hybrid"), "not-an-executable", request{Method: method, Params: b})
		m, _ := out.(M)
		return m, code
	}
	r, code := callRPC("initialize", M{})
	caps := r["capabilities"].(M)
	if code != 0 || caps["extensions"].(M)[skillsExtension] == nil || caps["resources"] == nil {
		t.Fatalf("skills capability missing: %v", r)
	}
	r, code = callRPC("skills/list", M{})
	entries := r["skills"].([]skillEntry)
	if code != 0 || len(entries) != 1 || entries[0].URI != uri {
		t.Fatalf("invalid catalog: %v", r)
	}
	r, code = callRPC("skills/get", M{"uri": uri})
	entry := r["skill"].(skillEntry)
	if code != 0 || entry.URI != uri || len(entry.Resources) != 2 {
		t.Fatalf("invalid manifest: %v", r)
	}
	for _, file := range entry.Resources {
		r, code := callRPC("resources/read", M{"uri": file.URI})
		raw := []byte(r["contents"].([]M)[0]["text"].(string))
		if code != 0 || file.Size != len(raw) || file.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) {
			t.Fatalf("digest or size mismatch for %v", file.URI)
		}
	}
	r, code = callRPC("tools/list", M{})
	for _, t0 := range r["tools"].([]M) {
		if !strings.Contains(t0["description"].(string), "hybrid") {
			t.Fatal("missing auth mode")
		}
		if t0["name"] != guideName && !strings.Contains(t0["description"].(string), guideName) {
			t.Fatalf("tool is missing guide pointer: %s", t0["name"])
		}
	}
	r, code = callRPC("tools/call", M{"name": guideName, "arguments": M{"skill": sharedSkill, "file": "references/example.md"}})
	if code != 0 || r["isError"] == true || r["content"].([]M)[0]["text"] != "Reference\n" {
		t.Fatalf("wrong guide: %v", r)
	}
	for _, method := range []string{"skills/get", "resources/read"} {
		_, code = callRPC(method, M{"uri": "file:///etc/passwd"})
		if code != -32602 {
			t.Fatalf("accepted unlisted URI with %s", method)
		}
	}
	r, _ = callRPC("tools/call", M{"name": guideName, "arguments": M{"skill": sharedSkill, "file": "../secret"}})
	if r["isError"] != true {
		t.Fatalf("accepted unsafe relative path: %v", r)
	}
}
