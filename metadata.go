package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"strings"
	"time"

	js "github.com/santhosh-tekuri/jsonschema/v6"
)

type upstreamMethod struct {
	Method           string `json:"method"`
	Description      string `json:"description"`
	Request          M      `json:"request"`
	Response         M      `json:"response"`
	RewritesResponse bool   `json:"rewrites_response"`
}

type generatedMethod struct {
	metadata upstreamMethod
	listing  M
	in, out  *js.Schema
}

var generatedList []M
var generatedMethods = map[string]generatedMethod{}
var aliasSchemas = map[string]generatedMethod{}

// These are adapter aliases, not separate upstream APIs. Their output
// contracts are compiled from the same CLI methods the aliases invoke.
var aliasUpstream = map[string][]string{
	"wecom_doc_search":      {"doc.search"},
	"wecom_doc_get":         {"doc.contents.get"},
	"wecom_doc_append":      {"doc.contents.append"},
	"wecom_doc_import_text": {"doc.import"},
	"wecom_doc_edit":        {"doc.contents.append", "doc.contents.overwrite"},
	"wecom_contact_search":  {"contact.users.search"},
	"wecom_message_send":    {"message.aibot.send"},
	smartpageOverwrite:      {"smartpage.pages.overwrite"},
}

type localSchemaOnly struct{}

// Reject outbound resolution: all upstream references must be bundled.
func (localSchemaOnly) Load(url string) (any, error) {
	return nil, fmt.Errorf("unexpected external schema reference: %s", url)
}

func compileSchema(s M) (*js.Schema, error) {
	const url = "https://schema.invalid/wecom.json"
	c := js.NewCompiler()
	c.DefaultDraft(js.Draft2020)
	c.UseLoader(localSchemaOnly{})
	if err := c.AddResource(url, s); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

// discoveryInput copies the wire schema for tools/list only. Expand the
// request once, regardless of how many times a nested definition is used.
// Never traverse a reference from inside its target, even for acyclic graphs.
func discoveryInput(schema M) M {
	defs, _ := schema["$defs"].(M)
	var project func(any, bool) any
	project = func(value any, expand bool) any {
		switch node := value.(type) {
		case []any:
			out := make([]any, len(node))
			for i, v := range node {
				out[i] = project(v, expand)
			}
			return out
		case M:
			out := M{}
			if ref, ok := node["$ref"].(string); ok && strings.HasPrefix(ref, "#/$defs/") {
				token, _ := url.PathUnescape(strings.TrimPrefix(ref, "#/$defs/"))
				name := strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
				target, _ := defs[name].(M)
				if expand {
					maps.Copy(out, project(target, false).(M))
				} else {
					for _, key := range []string{"type", "description", "title"} {
						if v, ok := target[key]; ok {
							out[key] = v
						}
					}
				}
			}
			// Inline constraints and field-specific descriptions take precedence.
			for k, v := range node {
				switch k {
				case "$ref", "$defs":
					continue
				case "properties", "patternProperties", "dependentSchemas":
					fields := M{}
					for field, sub := range v.(M) {
						fields[field] = project(sub, expand)
					}
					out[k] = fields
				case "items", "additionalProperties", "oneOf", "anyOf", "allOf", "not", "if", "then", "else", "contains", "prefixItems", "propertyNames", "unevaluatedProperties", "unevaluatedItems":
					out[k] = project(v, expand)
				default:
					out[k] = v
				}
			}
			return out
		default:
			return value
		}
	}
	return project(schema, true).(M)
}

func loadMetadata(path, wantVersion string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var catalog struct {
		Version string           `json:"version"`
		Methods []upstreamMethod `json:"methods"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return err
	}
	if catalog.Version != wantVersion || len(catalog.Methods) == 0 {
		return errors.New("generated catalog is empty or does not match CLI version")
	}
	next := make(map[string]generatedMethod, len(catalog.Methods))
	list := make([]M, 0, len(catalog.Methods))
	for _, m := range catalog.Methods {
		if _, err := pathFor(m.Method, false); err != nil {
			return fmt.Errorf("%s: %w", m.Method, err)
		}
		name := "wecom_method_" + strings.NewReplacer(".", "_", "-", "_").Replace(m.Method)
		if _, ok := next[name]; ok || len(name) > 128 {
			return fmt.Errorf("duplicate or oversized generated tool name: %s", name)
		}
		args := M{"type": "object", "description": "Raw CLI request. This CLI version does not publish field-level schema for this method."}
		schema := M{"type": "object", "additionalProperties": false}
		if m.Request != nil {
			args = M{"type": "object"}
			for k, v := range m.Request {
				if k == "$defs" {
					schema[k] = v
				} else {
					args[k] = v
				}
			}
			schema["required"] = []any{"arguments"}
		}
		schema["properties"] = M{
			"arguments": args,
			"files": M{
				"type": "object", "maxProperties": float64(6), "additionalProperties": M{"type": "string"},
				"description": "Optional filename-to-Base64 map. Refer to staged inputs using @file:filename.",
			},
		}
		entry := M{"name": name, "description": m.Description, "inputSchema": schema}
		if m.Description == "" {
			delete(entry, "description")
		}
		// Do not infer read/write hints from names. MCP defaults apply.
		in, err := compileSchema(schema)
		if err != nil {
			return fmt.Errorf("%s request: %w", m.Method, err)
		}
		var out *js.Schema
		if m.Response != nil && !m.RewritesResponse {
			reply := M{"type": "object"}
			for k, v := range m.Response {
				reply[k] = v
			}
			out, err = compileSchema(reply)
			if err != nil {
				return fmt.Errorf("%s response: %w", m.Method, err)
			}
		}
		entry["inputSchema"] = discoveryInput(schema)
		next[name] = generatedMethod{m, entry, in, out}
		list = append(list, entry)
	}
	aliases := make(map[string]generatedMethod)
	for alias, methods := range aliasUpstream {
		reply := M{"type": "object"}
		definitions := M{}
		var alternatives []any
		for _, method := range methods {
			key := "wecom_method_" + strings.ReplaceAll(method, ".", "_")
			origin, ok := next[key]
			if !ok || origin.out == nil {
				break
			}
			sub := M{}
			for k, v := range origin.metadata.Response {
				if k == "$defs" {
					for n, def := range v.(map[string]any) {
						definitions[n] = def
					}
				} else {
					sub[k] = v
				}
			}
			alternatives = append(alternatives, sub)
		}
		if len(alternatives) != len(methods) {
			continue
		}
		if len(definitions) > 0 {
			reply["$defs"] = definitions
		}
		reply["anyOf"] = alternatives
		compiled, err := compileSchema(reply)
		if err != nil {
			return fmt.Errorf("%s response: %w", alias, err)
		}
		aliases[alias] = generatedMethod{out: compiled}
	}
	generatedMethods, generatedList, aliasSchemas = next, list, aliases
	return nil
}

func (t generatedMethod) call(ctx context.Context, bin string, args M) M {
	if args == nil {
		args = M{}
	}
	if err := t.in.Validate(args); err != nil {
		// Do not echo caller data in a validation error.
		return toolResult("arguments do not match the official WeCom CLI input schema; check required fields and types", true)
	}
	work, err := temporary()
	if err != nil {
		return toolResult("cannot create private working directory", true)
	}
	defer os.RemoveAll(work)
	files, err := addFiles(work, args)
	if err != nil {
		return toolResult(err.Error(), true)
	}
	payload, _ := args["arguments"].(map[string]any)
	if payload == nil {
		payload = M{}
	}
	if _, err := inline(payload, files, false, 0); err != nil {
		return toolResult(err.Error(), true)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res := withJSON(ctx, bin, work, strings.Split(t.metadata.Method, "."), payload, nil)
	return structuredResponse(res, t.out)
}

func structuredResponse(res M, out *js.Schema) M {
	if res["isError"] == true {
		return res
	}
	var value M
	decoded := json.NewDecoder(bytes.NewBufferString(toolText(res)))
	decoded.UseNumber()
	if err := decoded.Decode(&value); err == nil && value != nil {
		if out != nil && out.Validate(value) != nil {
			return toolResult("WeCom CLI completed, but its response did not match the published schema. Do not retry a write on this basis.", true)
		}
		res["structuredContent"] = value
	} else if out != nil {
		return toolResult("WeCom CLI completed, but its response was not the declared JSON object. Do not retry a write on this basis.", true)
	}
	return res
}
