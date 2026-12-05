package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	skillsExtension = "io.modelcontextprotocol/skills"
	guideName       = "wecom_get_skill_guide"
	skillRoot       = "skill://wecom-cli-mcp/"
	sharedSkill     = "wecomcli-shared"
	maxSkillBytes   = 16 << 20
)

var (
	activeSkills *skillPack
	skillName    = regexp.MustCompile(`^wecomcli-[a-z0-9-]+$`)
	skillPath    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)
	releaseHash  = regexp.MustCompile(`^[a-f0-9]{40}$`)
)

type skillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}
type skillEntry struct {
	URI         string      `json:"uri"`
	Frontmatter M           `json:"frontmatter"`
	Resources   []skillFile `json:"resources"`
}
type skillPack struct {
	entries []skillEntry
	index   map[string]skillEntry
	files   map[string][]byte
}

func parseSkillPack(in io.Reader, wantVersion string) (*skillPack, error) {
	const maxPack = 32 << 20
	raw, err := io.ReadAll(io.LimitReader(in, maxPack+1))
	if err != nil || len(raw) > maxPack {
		return nil, errors.New("unreadable or oversized skill pack")
	}
	var bundle struct {
		Version  string
		Revision string
		Skills   []struct {
			Name        string
			Frontmatter M
			Files       map[string][]byte
		}
	}
	if json.Unmarshal(raw, &bundle) != nil || wantVersion != bundle.Version || !releaseHash.MatchString(bundle.Revision) || len(bundle.Skills) == 0 {
		return nil, errors.New("invalid source revision or CLI version of skill pack")
	}
	p := &skillPack{index: make(map[string]skillEntry), files: make(map[string][]byte)}
	for _, s := range bundle.Skills {
		d, ok := s.Frontmatter["description"].(string)
		if !skillName.MatchString(s.Name) || s.Frontmatter["name"] != s.Name || !ok || strings.TrimSpace(d) == "" ||
			len(s.Files["SKILL.md"]) == 0 || len(s.Files) > 512 {
			return nil, errors.New("invalid official skill entry")
		}
		root := skillRoot + s.Name + "/"
		entry := skillEntry{URI: root + "SKILL.md", Frontmatter: s.Frontmatter}
		if _, exists := p.index[entry.URI]; exists {
			return nil, errors.New("duplicate official skill")
		}
		paths := make([]string, 0, len(s.Files))
		for name := range s.Files {
			paths = append(paths, name)
		}
		sort.Strings(paths)
		total := 0
		for _, name := range paths {
			b := s.Files[name]
			total += len(b)
			if !skillPath.MatchString(name) || path.Clean(name) != name || total > maxSkillBytes {
				return nil, errors.New("invalid path or oversized official skill")
			}
			uri := root + name
			entry.Resources = append(entry.Resources, skillFile{uri, fmt.Sprintf("sha256:%x", sha256.Sum256(b)), len(b)})
			p.files[uri] = b
		}
		p.entries = append(p.entries, entry)
		p.index[entry.URI] = entry
	}
	sort.Slice(p.entries, func(i, j int) bool { return p.entries[i].URI < p.entries[j].URI })
	if _, ok := p.index[skillRoot+sharedSkill+"/SKILL.md"]; !ok {
		return nil, errors.New("required shared official skill is missing")
	}
	return p, nil
}

func (p *skillPack) rpc(r request) (any, int, string) {
	if p == nil {
		return nil, -32601, "method not found"
	}
	var params struct{ URI, Cursor string }
	if len(r.Params) != 0 && json.Unmarshal(r.Params, &params) != nil {
		return nil, -32602, "invalid skill or resource params"
	}
	if params.Cursor != "" {
		return nil, -32602, "invalid cursor"
	}
	switch r.Method {
	case "skills/list":
		return M{"skills": p.entries, "resultType": "complete"}, 0, ""
	case "skills/get":
		if entry, ok := p.index[params.URI]; ok {
			return M{"skill": entry}, 0, ""
		}
	case "resources/list":
		resources := make([]M, 0, len(p.files))
		for _, entry := range p.entries {
			for _, f := range entry.Resources {
				resources = append(resources, M{"uri": f.URI, "name": path.Base(f.URI), "mimeType": resourceMime(f.URI)})
			}
		}
		return M{"resources": resources}, 0, ""
	case "resources/templates/list":
		return M{"resourceTemplates": []M{}}, 0, ""
	case "resources/read":
		if b, ok := p.files[params.URI]; ok {
			content := M{"uri": params.URI, "mimeType": resourceMime(params.URI)}
			if utf8.Valid(b) {
				content["text"] = string(b)
			} else {
				content["blob"] = b // encoding/json encodes []byte as Base64.
			}
			return M{"contents": []M{content}}, 0, ""
		}
	}
	return nil, -32602, "unknown bundled skill or resource URI"
}

func resourceMime(uri string) string {
	switch path.Ext(uri) {
	case ".md":
		return "text/markdown"
	case ".py", ".txt":
		return "text/plain"
	default:
		return "application/octet-stream"
	}
}

func skillForTool(name string) string {
	op := strings.TrimPrefix(name, "wecom_")
	op = strings.TrimPrefix(op, "method_")
	// Management workflows are distinct from document content workflows.
	if strings.HasPrefix(op, "doc_members_") || strings.HasPrefix(op, "doc_rules_") || strings.HasPrefix(op, "doc_names_") {
		return "wecomcli-doc-manage"
	}
	domain, _, _ := strings.Cut(op, "_")
	switch domain {
	case "calendar", "contact", "disk", "doc", "email", "media", "meeting", "message", "pptx", "sheet", "smartpage", "smartsheet", "todo":
		return "wecomcli-" + domain
	case "mail":
		return "wecomcli-email"
	}
	return sharedSkill
}

func (p *skillPack) guideTool() M {
	names := []string{}
	for _, entry := range p.entries {
		names = append(names, entry.Frontmatter["name"].(string))
	}
	return M{"name": guideName,
		"description": "CALL THIS FIRST: Before the first WeCom CLI business tool call for a task, read the relevant official guide if you have not already loaded it through native MCP Skills. Pass the skill named by the business tool, such as wecomcli-message or wecomcli-doc. If you do not know the skill name, call with no arguments to list skills, then call again with the chosen skill. Omit file to read SKILL.md, then read only the referenced text files relevant to the task. This read-only tool does not execute scripts, activate skills, or call WeCom.",
		"inputSchema": M{"type": "object", "additionalProperties": false, "properties": M{
			"skill": M{"type": "string", "enum": names, "description": "Official skill name; omit to list bundled skill names."},
			"file":  M{"type": "string", "maxLength": 512, "description": "Exact bundled relative path. Default: SKILL.md."}}},
		"annotations": M{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}}
}

func (p *skillPack) guide(args M) M {
	for k := range args {
		if k != "skill" && k != "file" {
			return toolResult("unknown guide argument", true)
		}
	}
	if len(args) == 0 {
		var titles []string
		for _, e := range p.entries {
			titles = append(titles, fmt.Sprintf("%s — %s", e.Frontmatter["name"], e.Frontmatter["description"]))
		}
		return toolResult(strings.Join(titles, "\n"), false)
	}
	name, ok := args["skill"].(string)
	if !ok || !skillName.MatchString(name) {
		return toolResult("skill must be a bundled skill name", true)
	}
	file := "SKILL.md"
	if v, exists := args["file"]; exists {
		file, ok = v.(string)
		if !ok || len(file) > 512 || !skillPath.MatchString(file) || path.Clean(file) != file {
			return toolResult("file must be an exact bundled relative path", true)
		}
	}
	b, ok := p.files[skillRoot+name+"/"+file]
	if !ok || !utf8.Valid(b) || len(b) > 256<<10 {
		return toolResult("unknown, oversized or non-text skill file; use resources/read for binary files", true)
	}
	return toolResult(string(b), false)
}

func (p *skillPack) guideDescriptions(names []M) []M {
	if p == nil {
		return names
	}
	out := make([]M, 0, len(names)+1)
	for _, t := range names {
		entry := make(M, len(t)+1)
		for k, v := range t {
			entry[k] = v
		}
		skill := skillForTool(t["name"].(string))
		if _, exists := p.index[skillRoot+skill+"/SKILL.md"]; !exists {
			skill = sharedSkill
		}
		desc, _ := entry["description"].(string)
		entry["description"] = strings.TrimSpace(desc + fmt.Sprintf(
			"\n\nBefore use, activate the official WeCom CLI skill %sSKILL.md if supported; otherwise call %s with skill=%q to read it. Then use only the tools authorized by the user and available in this session.", skillRoot+skill+"/", guideName, skill))
		out = append(out, entry)
	}
	return append(out, p.guideTool())
}
