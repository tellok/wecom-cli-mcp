#!/usr/bin/env python3
"""Generate deterministic MCP metadata using the exact packaged wecom-cli."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

METHOD = re.compile(r"[A-Za-z0-9][A-Za-z0-9_-]*(\.[A-Za-z0-9][A-Za-z0-9_-]*)+")


def normalize(root, definitions):
    """Convert the CLI's bare refs into self-contained JSON Schema pointers."""
    if root is None:
        return None
    reachable = {}

    def rewrite(node):
        if isinstance(node, list):
            return [rewrite(entry) for entry in node]
        if not isinstance(node, dict):
            return node
        result = {}
        for key, value in node.items():
            if key == "$ref":
                if value not in definitions:
                    raise ValueError(f"unresolved upstream reference: {value!r}")
                if value not in reachable:
                    reachable[value] = None
                    reachable[value] = rewrite(definitions[value])
                result[key] = "#/$defs/" + value.replace("~", "~0").replace("/", "~1")
            else:
                result[key] = rewrite(value)
        return result

    rewritten = rewrite(root)
    if reachable:
        rewritten["$defs"] = reachable
    return rewritten


def build(binary, version, directory):
    # Keep public HTTPS/proxy settings, but never inherit login state or tokens.
    public_env = (
        "PATH", "LANG", "LC_ALL", "SSL_CERT_FILE", "SSL_CERT_DIR",
        "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
    )
    env = {key: os.environ[key] for key in public_env if key in os.environ}
    env.update(HOME=directory, WECOM_CLI_CONFIG_DIR=directory, XDG_CACHE_HOME=directory)
    executable = str(Path(binary).resolve())

    def invoke(*args):
        return subprocess.run(
            [executable, *args], cwd=directory, env=env, text=True, capture_output=True,
            timeout=30, check=True,
        ).stdout

    if invoke("--version").split()[:2] != ["wecom-cli", version]:
        raise ValueError("upstream CLI version does not match the image version")
    summaries = {}
    for service in json.loads(invoke("schema", "list")):
        for entry in service["methods"]:
            method = entry["name"]
            if not METHOD.fullmatch(method) or method in summaries:
                raise ValueError(f"invalid or duplicate upstream method: {method!r}")
            summaries[method] = entry

    def describe(method):
        schema = json.loads(invoke("schema", "get", method))
        if schema["method"] != method:
            raise ValueError(f"upstream schema did not match {method}")
        defs = schema["schemas"]
        request = normalize(schema["request"], defs)
        response = normalize(schema["response"], defs)
        # The transport rewrites CLI-local file paths into inline content. Do
        # not advertise the original business response as that wire contract.
        rewrites_response = any(
            flag in json.dumps([request, response], ensure_ascii=False)
            for flag in ('"x-wecom-octet-stream"', '"x-wecom-file-save"')
        ) or '"file_path"' in json.dumps(response, ensure_ascii=False)
        return {
            "method": method,
            "description": schema.get("description") or summaries[method].get("description"),
            "request": request,
            "response": response,
            "rewrites_response": rewrites_response,
        }

    if not summaries:
        raise ValueError("no upstream methods discovered")
    with ThreadPoolExecutor(max_workers=4) as pool:
        methods = list(pool.map(describe, sorted(summaries)))
    if not any(entry["response"] and entry["request"] for entry in methods):
        raise ValueError("upstream did not return any typed business schemas")
    return {"version": version, "source": "wecom-cli schema list/get", "methods": methods}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="wecom-metadata-") as directory:
        metadata = build(args.cli, args.version, directory)
    args.output.write_text(json.dumps(metadata, ensure_ascii=False, sort_keys=True, separators=(",", ":")) + "\n", encoding="utf-8")
    print(f"Generated {len(metadata['methods'])} methods for WeCom CLI {args.version}")


if __name__ == "__main__":
    main()
