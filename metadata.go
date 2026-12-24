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
}

var generatedList []M
var generatedMethods = map[string]generatedMethod{}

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
					children, _ := v.(M)
					for field, sub := range children {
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

// The CLI expects an array but publishes an enum of strings on the
// array itself. Keep the official hints on each item and accept shorthand.
func describeInclude(input M) {
	props, _ := input["properties"].(M)
	args, _ := props["arguments"].(M)
	fields, _ := args["properties"].(M)
	include, _ := fields["include"].(M)
	if include["type"] != "array" {
		return
	}
	item, _ := include["items"].(M)
	if item == nil {
		item = M{"type": "string"}
	}
	if choices, ok := include["enum"].([]any); ok && len(choices) > 0 {
		for _, choice := range choices {
			if _, ok := choice.(string); !ok {
				return
			}
		}
		item = maps.Clone(item)
		item["enum"] = choices
		delete(include, "enum")
	}
	include["items"] = item
	hint := M{"anyOf": []any{item, include}}
	if desc, ok := include["description"]; ok {
		hint["description"] = desc
	}
	fields["include"] = hint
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
		input := discoveryInput(schema)
		if m.Method == "sheet.cells.get" {
			describeInclude(input)
		}
		entry := M{"name": name, "description": m.Description, "inputSchema": input}
		if m.Description == "" {
			delete(entry, "description")
		}
		// Do not infer read/write hints from names. MCP defaults apply.
		next[name] = generatedMethod{metadata: m, listing: entry}
		list = append(list, entry)
	}
	generatedMethods, generatedList = next, list
	return nil
}

// Only the MCP envelope is adapter-owned. The CLI decides which
// business fields and values it accepts.
func businessPayload(method string, args M) (M, error) {
	payload := M{}
	if raw, ok := args["arguments"]; ok {
		obj, ok := raw.(M)
		if !ok {
			return nil, errors.New("arguments must be an object")
		}
		payload = maps.Clone(obj)
	}
	if method == "sheet.cells.get" {
		if value, ok := payload["include"].(string); ok {
			payload["include"] = []any{value}
		}
	}
	return payload, nil
}

func (t generatedMethod) call(ctx context.Context, bin string, args M) M {
	for key := range args {
		if key != "arguments" && key != "files" {
			return toolResult("expected arguments and optional files", true)
		}
	}
	payload, err := businessPayload(t.metadata.Method, args)
	if err != nil {
		return toolResult(err.Error(), true)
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
	if _, err := inline(payload, files, false, 0); err != nil {
		return toolResult(err.Error(), true)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res := withJSON(ctx, bin, work, strings.Split(t.metadata.Method, "."), payload, nil)
	return structuredResponse(res)
}

func structuredResponse(res M) M {
	if res["isError"] == true {
		return res
	}
	var value M
	decoded := json.NewDecoder(bytes.NewBufferString(toolText(res)))
	decoded.UseNumber()
	if err := decoded.Decode(&value); err == nil && value != nil {
		res["structuredContent"] = value
	}
	return res
}
