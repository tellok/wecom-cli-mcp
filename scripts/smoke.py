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
    expected = {"wecom_doc_search","wecom_doc_get","wecom_contact_search","wecom_cli_schema_list","wecom_cli_schema_get","wecom_cli_help"}
    if writes == "1":
        expected |= {"wecom_doc_append","wecom_doc_import_text","wecom_doc_edit","wecom_message_send","wecom_cli_call","wecom_cli_helper_call"}
    assert {x["name"] for x in result[1]["result"]["tools"]} == expected
    assert result[2]["result"]["isError"] and "docid" in result[2]["result"]["content"][0]["text"]
print("CLI version, stdio handshake, tool modes and argument rejection verified")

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
        except urllib.error.URLError:
            if attempt == 19:
                raise
            time.sleep(.2)
    assert query(req[0], token, 200)["result"]["serverInfo"]["version"] == version
    query(req[1], token, 202)
    assert len(query(req[2],token,200)["result"]["tools"]) == 6
    print("Authenticated /mcp handshake, notification and tool discovery verified")
finally:
    run("rm","-f",cid)
