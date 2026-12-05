#!/usr/bin/env python3
import json, subprocess, sys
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
expected = {"wecom_doc_search","wecom_doc_get","wecom_contact_search","wecom_cli_schema_list","wecom_cli_schema_get","wecom_cli_help",
            "wecom_doc_append","wecom_doc_import_text","wecom_doc_edit","wecom_message_send","wecom_cli_call","wecom_cli_helper_call"}
p = subprocess.run(["docker","run","--rm","--network","none","-i",image],
                   text=True, input="".join(json.dumps(x)+"\n" for x in req), capture_output=True, check=True, timeout=30)
result = [json.loads(line) for line in p.stdout.splitlines()]
assert [r["id"] for r in result] == [1,2,3], result
assert result[0]["result"]["serverInfo"]["version"] == version
catalog = {x["name"]: x for x in result[1]["result"]["tools"]}
assert expected <= catalog.keys()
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
        assert catalog[name].get("description") == original["description"], name
example_name = generated_name("doc.contents.append")
example = catalog[example_name]
official_example = upstream[example_name]
request_name = official_example["request"]["$ref"].split("/")[-1]
response_name = official_example["response"]["$ref"].split("/")[-1]
assert example["inputSchema"]["$defs"][request_name] == official_example["request"]["$defs"][request_name]
assert example["outputSchema"]["$defs"][response_name] == official_example["response"]["$defs"][response_name]
assert all("outputSchema" in catalog[name] for name in ("wecom_message_send", "wecom_doc_import_text", "wecom_doc_edit"))
invalid = dict(jsonrpc="2.0", id=4, method="tools/call", params={"name":example_name,"arguments":{"arguments":{"docid":42}}})
checked = subprocess.run(["docker","run","--rm","--network","none","-i",image], text=True, input=json.dumps(invalid)+"\n", capture_output=True, check=True, timeout=30)
assert "official WeCom CLI input schema" in json.loads(checked.stdout)["result"]["content"][0]["text"]
assert result[2]["result"]["isError"] and "docid" in result[2]["result"]["content"][0]["text"]
print("CLI version, stdio handshake, full tool list and argument rejection verified")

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
    print("Authenticated /mcp handshake, notification and tool discovery verified")
finally:
    run("rm","-f",cid)
