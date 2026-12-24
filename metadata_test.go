package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeneratedSchemaValidationAndStructuredResult(t *testing.T) {
	oldList, oldMethods, oldAliases := generatedList, generatedMethods, aliasSchemas
	t.Cleanup(func() { generatedList, generatedMethods, aliasSchemas = oldList, oldMethods, oldAliases })
	d := t.TempDir()
	p := filepath.Join(d, "metadata.json")
	if err := os.WriteFile(p, []byte(`{
	  "version":"1.2.3",
	  "methods":[{
	    "method":"doc.contents.append",
	    "description":"original description",
	    "request":{"$ref":"#/$defs/Req","$defs":{"Req":{"type":"object","required":["docid"],"properties":{"docid":{"type":"string","minLength":5}}}}},
	    "response":{"$ref":"#/$defs/Reply","$defs":{"Reply":{"type":"object","required":["errcode"],"properties":{"errcode":{"type":"integer"}}}}}
	  },{
	    "method":"sheet.cells.set",
	    "description":"original untyped description"
	  }]
	}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := loadMetadata(p, "1.2.0"); err == nil {
		t.Fatal("accepted mismatched upstream version")
	}
	if err := loadMetadata(p, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	method := generatedMethods["wecom_method_doc_contents_append"]
	if method.listing["description"] != "original description" || method.listing["outputSchema"] != nil {
		t.Fatalf("wrong generated listing: %v", method.listing)
	}
	if generatedMethods["wecom_method_sheet_cells_set"].listing["outputSchema"] != nil {
		t.Fatal("invented output schema")
	}
	invalid := method.call(context.Background(), "/not-executed", M{"arguments": M{"docid": float64(42)}})
	if invalid["isError"] != true || toolText(invalid) != "arguments do not match the official WeCom CLI input schema; check required fields and types" {
		t.Fatalf("unexpected validation result %v", invalid)
	}
	if aliasSchemas["wecom_doc_append"].out == nil || aliasSchemas["wecom_doc_edit"].out != nil {
		t.Fatal("wrong alias coverage")
	}
	valid := structuredResponse(toolResult(`{"errcode":0}`, false), method.out)
	got := valid["structuredContent"].(M)
	if got["errcode"] != json.Number("0") || toolText(valid) != `{"errcode":0}` {
		t.Fatalf("structured and text results differ: %v", valid)
	}
	if bad := structuredResponse(toolResult(`{"errcode":"0"}`, false), method.out); bad["isError"] != true || bad["structuredContent"] != nil {
		t.Fatalf("invalid response accepted: %v", bad)
	}
}

func TestRecursiveDiscovery(t *testing.T) {
	var schema M
	if err := json.Unmarshal([]byte(`{
   "type":"object","properties":{"arguments":{"$ref":"#/$defs/Formula"}},
   "$defs":{
     "Formula":{"type":"object","required":["name"],"properties":{
       "name":{"type":"string","minLength":2},
       "formatters":{"type":"array","items":{"$ref":"#/$defs/F%23~1","description":"local hint"}},
       "self":{"$ref":"#/$defs/Formula"}
     }},
     "F#/":{"type":"object","description":"formatter","properties":{"property_formula":{"$ref":"#/$defs/Formula"}}}
   }
 }`), &schema); err != nil {
		t.Fatal(err)
	}
	original, _ := json.Marshal(schema)
	full, err := compileSchema(schema)
	if err != nil {
		t.Fatal(err)
	}
	listed := discoveryInput(schema)
	encoded, _ := json.Marshal(listed)
	again, _ := json.Marshal(discoveryInput(schema))
	after, _ := json.Marshal(schema)
	if string(original) != string(after) || string(encoded) != string(again) || strings.Contains(string(encoded), `"$ref"`) || strings.Contains(string(encoded), `"$defs"`) {
		t.Fatalf("unstable or recursive listing: %s", encoded)
	}
	args := listed["properties"].(M)["arguments"].(M)
	props := args["properties"].(M)
	item := props["formatters"].(M)["items"].(M)
	if args["required"].([]any)[0] != "name" || props["name"].(M)["minLength"] != float64(2) || item["type"] != "object" || item["description"] != "local hint" || item["properties"] != nil || props["self"].(M)["properties"] != nil {
		t.Fatalf("bad projection: %s", encoded)
	}
	nested := M{"name": "x"}
	input := M{"arguments": M{"name": "ok", "formatters": []any{M{"property_formula": nested}}}}
	if full.Validate(input) == nil {
		t.Fatal("lost nested validation")
	}
	nested["name"] = "valid"
	if err := full.Validate(input); err != nil {
		t.Fatal(err)
	}
}
