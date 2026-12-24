#!/usr/bin/env python3
import hashlib, json, subprocess, sys
image, version = sys.argv[1:]
def run(*args):
    return subprocess.run(["docker", *args], check=True, text=True, capture_output=True)
cli = run("run", "--rm", "--network", "none", "--entrypoint", "/usr/local/bin/wecom-cli", image, "--version").stdout.strip()
assert cli.split()[0:2] == ["wecom-cli", version], cli
req = [
    dict(jsonrpc="2.0", id=1, method="initialize", params={"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"smoke","version":"1"}}),
    dict(jsonrpc="2.0", method="notifications/initialized"),
    dict(jsonrpc="2.0", id=2, method="tools/list"),
    dict(jsonrpc="2.0", id=3, method="tools/call", params={"name":"wecom_doc_get","arguments":{}}),
]
def rpc(id, method, params=None):
    return dict(jsonrpc="2.0", id=id, method=method, params=params or {})

skill_uri = "skill://wecom-cli-mcp/wecomcli-message/SKILL.md"
req += [
    rpc(5, "skills/list"),
    rpc(6, "skills/get", {"uri": skill_uri}),
    rpc(7, "resources/read", {"uri": skill_uri}),
    rpc(8, "tools/call", {"name": "wecom_get_skill_guide", "arguments": {"skill": "wecomcli-message"}}),
    rpc(9, "resources/read", {"uri": "file:///etc/passwd"}),
]
expected = {"wecom_get_skill_guide","wecom_doc_search","wecom_doc_get","wecom_contact_search","wecom_cli_schema_list","wecom_cli_schema_get","wecom_cli_help",
            "wecom_doc_append","wecom_doc_import_text","wecom_doc_edit","wecom_message_send","wecom_cli_call","wecom_cli_helper_call",
            "wecom_smartpage_pages_get","wecom_smartpage_pages_overwrite"}
p = subprocess.run(["docker","run","--rm","--network","none","-i",image],
                   text=True, input="".join(json.dumps(x)+"\n" for x in req), capture_output=True, check=True, timeout=30)
result = [json.loads(line) for line in p.stdout.splitlines()]
assert [r["id"] for r in result] == [1,2,3,5,6,7,8,9], [r["id"] for r in result]
assert result[0]["result"]["serverInfo"]["version"] == version
catalog = {x["name"]: x for x in result[1]["result"]["tools"]}
assert expected <= catalog.keys()
assert catalog["wecom_get_skill_guide"]["description"].startswith("CALL THIS FIRST:"), "missing read-first guide cue"
assert all("wecom_get_skill_guide" in t["description"] for n, t in catalog.items() if n != "wecom_get_skill_guide")
fallback_desc = catalog["wecom_cli_call"]["description"]
assert all(name in catalog and name in fallback_desc for name in (
    "wecom_message_send", "wecom_doc_import_text", "wecom_doc_edit",
    "wecom_smartpage_pages_get", "wecom_smartpage_pages_overwrite",
)), fallback_desc
assert all(name not in fallback_desc for name in (
    "wecom_doc_get", "wecom_doc_search"
)), fallback_desc
assert "wecom_get_skill_guide" in fallback_desc and len(fallback_desc.encode("utf-8")) <= 1000, fallback_desc
assert "wecomcli-message/SKILL.md" in catalog["wecom_message_send"]["description"]
smartpage_get = catalog["wecom_smartpage_pages_get"]
smartpage_overwrite = catalog["wecom_smartpage_pages_overwrite"]
assert smartpage_get["annotations"]["readOnlyHint"]
assert smartpage_overwrite["annotations"]["destructiveHint"]
assert len(catalog) == len(result[1]["result"]["tools"])
for name, tool in catalog.items():
    assert "outputSchema" not in tool, name
    encoded = json.dumps(tool["inputSchema"])
    assert '"$ref":' not in encoded and '"$defs":' not in encoded, name
print(f"Discovery verified for {len(catalog)} tools, including {sum(n.startswith('wecom_method_sheet_') for n in catalog)} sheet methods")
assert all("wecomcli-smartpage/SKILL.md" in t["description"] for t in (smartpage_get, smartpage_overwrite))
assert "io.modelcontextprotocol/skills" in result[0]["result"]["capabilities"]["extensions"]
skills = {s["uri"]: s for s in result[3]["result"]["skills"]}
for name in ("wecomcli-shared", "wecomcli-doc", "wecomcli-message"):
    assert f"skill://wecom-cli-mcp/{name}/SKILL.md" in skills, name
entry = result[4]["result"]["skill"]
assert entry == skills[skill_uri]
raw = result[5]["result"]["contents"][0]["text"].encode()
smd = next(f for f in entry["resources"] if f["uri"] == skill_uri)
assert smd["size"] == len(raw) and smd["digest"] == "sha256:" + hashlib.sha256(raw).hexdigest()
assert result[6]["result"]["content"][0]["text"].encode() == raw
assert result[7]["error"]["code"] == -32602
import tempfile
from pathlib import Path
with tempfile.TemporaryDirectory() as work:
    cid = run("create", image).stdout.strip()
    try:
        local_file = Path(work, "schema.json")
        run("cp", cid + ":/usr/local/share/wecom-methods.json", str(local_file))
        snapshot = json.loads(local_file.read_text(encoding="utf-8"))
    finally:
        run("rm", "-f", cid)
assert snapshot["version"] == version
from re import sub
def generated_name(path):
    return "wecom_method_" + sub(r"[.\-]", "_", path)
upstream = {generated_name(m["method"]): m for m in snapshot["methods"]}
assert upstream and set(catalog) - expected == set(upstream)
for name, original in upstream.items():
    if original.get("description"):
        assert catalog[name].get("description").startswith(original["description"] + "\n\n"), name
example_name = generated_name("doc.contents.append")
example = catalog[example_name]
official_example = upstream[example_name]
request_name = official_example["request"]["$ref"].split("/")[-1]
assert example["inputSchema"]["properties"]["arguments"] == official_example["request"]["$defs"][request_name]
include = catalog[generated_name("sheet.cells.get")]["inputSchema"]["properties"]["arguments"]["properties"]["include"]
scalar, array = include["anyOf"]
assert "enum" not in array and array["items"] == scalar and {"style","formula"} <= set(scalar["enum"])
invalid = dict(jsonrpc="2.0", id=4, method="tools/call", params={"name":example_name,"arguments":{"arguments":{"file_path":"/etc/passwd"}}})
checked = subprocess.run(["docker","run","--rm","--network","none","-i",image], text=True, input=json.dumps(invalid)+"\n", capture_output=True, check=True, timeout=30)
assert "local files must be supplied" in json.loads(checked.stdout)["result"]["content"][0]["text"]
assert result[2]["result"]["isError"] and "docid" in result[2]["result"]["content"][0]["text"]
print("CLI version, stdio handshake, full tool list and local path rejection verified")

import secrets
import time
import urllib.error
import urllib.request
token = secrets.token_hex(32)
cid = run("run","--rm","-d","-p","127.0.0.1::8080","-e","WECOM_MCP_HTTP_TOKEN="+token,image,"--http").stdout.strip()
try:
    host = run("port",cid,"8080/tcp").stdout.strip()
    def query(body, secret, expect):
        headers = {"Content-Type":"application/json", "Accept":"application/json, text/event-stream"}
        if secret:
            headers["Authorization"] = "Bearer "+secret
        request = urllib.request.Request("http://"+host+"/mcp", data=json.dumps(body).encode(), headers=headers)
        try:
            with urllib.request.urlopen(request,timeout=4) as response:
                assert response.status == expect, response.status
                return json.load(response) if expect == 200 else None
        except urllib.error.HTTPError as err:
            assert err.code == expect, err.code
    for attempt in range(20):
        try:
            query(req[0], "", 401)
            break
        except (urllib.error.URLError, ConnectionError, TimeoutError):
            if attempt == 19:
                raise
            time.sleep(.2)
    assert query(req[0], token, 200)["result"]["serverInfo"]["version"] == version
    query(req[1], token, 202)
    assert {x["name"]: x for x in query(req[2],token,200)["result"]["tools"]} == catalog
    requests = {r["id"]: r for r in req if "id" in r}
    responses = {r["id"]: r for r in result}
    assert query(requests[5], "", 401) is None
    for request_id in (5, 6, 7):
        assert query(requests[request_id], token, 200)["result"] == responses[request_id]["result"]

    print("Authenticated /mcp handshake, notification and tool discovery verified")
finally:
    run("rm","-f",cid)
