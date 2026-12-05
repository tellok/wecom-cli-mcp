"""Package official WeCom skills from the exact CLI release source revision."""
import argparse
import base64
import json
from pathlib import Path, PurePosixPath
import re
import subprocess
import tempfile

import yaml

UPSTREAM = "https://github.com/WecomTeam/wecom-cli.git"
PINS = {"1.3.4": "f9b28151dc8d42f703db624fc9b26723c3c93fc5"}


def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args])


def package(repo, version, license_file):
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        raise ValueError("only exact stable CLI versions are accepted")
    subject = f"chore(release): v{version}"
    commit = PINS.get(version)
    if commit is None:
        lines = git(repo, "log", "--format=%H%x09%s", "refs/remotes/origin/main").decode().splitlines()
        candidates = [line.split("\t", 1)[0] for line in lines if line.split("\t", 1)[-1] == subject]
        if len(candidates) != 1:
            raise ValueError(f"no unique upstream release commit for {version}; not using HEAD")
        commit = candidates[0]
    if git(repo, "show", "-s", "--format=%s", commit).decode().strip() != subject:
        raise ValueError("upstream release commit subject does not match CLI version")
    info = json.loads(git(repo, "show", f"{commit}:package.json"))
    if (info.get("name"), info.get("version"), info.get("license")) != ("@wecom/cli", version, "MIT"):
        raise ValueError("upstream package name, version or license does not match")
    if git(repo, "show", f"{commit}:LICENSE") != license_file.read_bytes():
        raise ValueError("upstream skill license differs from the audited MIT license")
    grouped = {}
    count = 0
    for entry in git(repo, "ls-tree", "-r", "-z", commit, "--", "skills").split(b"\0"):
        if not entry:
            continue
        info, path = entry.decode().split("\t", 1)
        mode, kind, _ = info.split()
        if kind != "blob" or mode not in ("100644", "100755"):
            raise ValueError(f"non-regular skill file: {path}")
        pieces = PurePosixPath(path).parts
        if len(pieces) < 3 or not re.fullmatch(r"wecomcli-[a-z0-9-]+", pieces[1]) or not all(
            re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]*", p) for p in pieces[2:]
        ):
            raise ValueError(f"unexpected skill path: {path}")
        name, relative = pieces[1], "/".join(pieces[2:])
        blob = git(repo, "show", f"{commit}:{path}")
        folder = grouped.setdefault(name, {"name": name, "files": {}})
        folder["files"][relative] = base64.b64encode(blob).decode()
        count += 1
        if relative == "SKILL.md":
            text = blob.decode().splitlines()
            if not text or text[0] != "---":
                raise ValueError(f"invalid skill frontmatter: {path}")
            metadata = yaml.safe_load("\n".join(text[1:text.index("---", 1)]))
            if not isinstance(metadata, dict) or metadata.get("name") != name or not isinstance(metadata.get("description"), str):
                raise ValueError(f"invalid skill name/description: {path}")
            folder["frontmatter"] = metadata
    if not grouped or "wecomcli-shared" not in grouped or any("frontmatter" not in s for s in grouped.values()):
        raise ValueError("official skill collection is incomplete")
    print(f"Packaged {len(grouped)} skills and {count} files from official {version} release commit {commit}")
    return {"version": version, "revision": commit, "skills": list(grouped.values())}


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--version", required=True)
    p.add_argument("--license", required=True, type=Path)
    p.add_argument("--output", required=True, type=Path)
    p.add_argument("--repo", type=Path, help="already cloned official repository (local tests only)")
    args = p.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        repo = args.repo or Path(tmp) / "upstream"
        if args.repo is None:
            subprocess.run(["git", "clone", "--quiet", "--no-checkout", "--filter=blob:none",
                            "--single-branch", "--branch", "main", UPSTREAM, str(repo)], check=True)
        obj = package(repo, args.version, args.license)
        args.output.write_text(json.dumps(obj, sort_keys=True, separators=(",", ":"), ensure_ascii=False) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
