package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
	if method.listing["description"] != "original description" || method.listing["outputSchema"] == nil {
		t.Fatalf("wrong generated listing: %v", method.listing)
	}
	if generatedMethods["wecom_method_sheet_cells_set"].listing["outputSchema"] != nil {
		t.Fatal("invented output schema")
	}
	invalid := method.call(context.Background(), "/not-executed", M{"arguments": M{"docid": float64(42)}})
	if invalid["isError"] != true || toolText(invalid) != "arguments do not match the official WeCom CLI input schema; check required fields and types" {
		t.Fatalf("unexpected validation result %v", invalid)
	}
	if aliasSchemas["wecom_doc_append"].listing["outputSchema"] == nil || aliasSchemas["wecom_doc_edit"].listing["outputSchema"] != nil {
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
