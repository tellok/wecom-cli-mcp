#!/usr/bin/env python3
import json, subprocess, sys
image, version = sys.argv[1:]
def run(*args):
    return subprocess.run(["docker", *args], check=True, text=True, capture_output=True)
cli = run("run", "--rm", "--network", "none", "--entrypoint", "/usr/local/bin/wecom-cli", image, "--version").stdout.strip()
assert cli.split()[0:2] == ["wecom-cli", version], cli
for writes in ("0", "1"):
    req = [
        dict(jsonrpc="2.0", id=1, method="initialize", params={"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"smoke","version":"1"}}),
        dict(jsonrpc="2.0", method="notifications/initialized"),
        dict(jsonrpc="2.0", id=2, method="tools/list"),
        dict(jsonrpc="2.0", id=3, method="tools/call", params={"name":"wecom_doc_get","arguments":{}}),
    ]
    p = subprocess.run(["docker","run","--rm","--network","none","-i","-e","WECOM_MCP_ENABLE_WRITES="+writes,image],
                       text=True, input="".join(json.dumps(x)+"\n" for x in req), capture_output=True, check=True, timeout=30)
    result = [json.loads(line) for line in p.stdout.splitlines()]
    assert [r["id"] for r in result] == [1,2,3], result
    assert result[0]["result"]["serverInfo"]["version"] == version
    expected = {"wecom_doc_search","wecom_doc_get","wecom_contact_search"}
    if writes == "1":
        expected |= {"wecom_doc_append","wecom_doc_import_text"}
    assert {x["name"] for x in result[1]["result"]["tools"]} == expected
    assert result[2]["result"]["isError"] and "docid" in result[2]["result"]["content"][0]["text"]
print("CLI version, stdio handshake, tool modes and argument rejection verified")
