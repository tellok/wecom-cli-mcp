#!/usr/bin/env python3
"""Mirror only the matching stable WeCom CLI section into a release note."""
import argparse
import pathlib
import re
import sys
import time
import urllib.error
import urllib.request

REPO = "WecomTeam/wecom-cli"
VERSION = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+")
BEGIN = "<!-- upstream-changelog:start -->"
END = "<!-- upstream-changelog:end -->"
PENDING = "<!-- upstream-changelog:pending -->"
HEADING = re.compile(r"^\s{0,3}(#{1,6})\s+(.+?)\s*#*\s*$")
FENCE = re.compile(r"^\s{0,3}(`{3,}|~{3,})(.*)$")
RELEASE_HEADING = re.compile(r"^(?:\[v?([0-9]+\.[0-9]+\.[0-9]+)\](?:\([^)]+\))?|v?([0-9]+\.[0-9]+\.[0-9]+))(?=$|[ \t])")


def section(markdown, version):
    """Extract an exact level-two version heading, keeping child headings."""
    if not VERSION.fullmatch(version):
        raise ValueError("invalid stable version")
    captured, lines, fence = False, [], None
    for line in markdown.splitlines():
        fm = FENCE.match(line)
        if fm:
            style, rest = fm.groups()
            if fence is None:
                fence = style
            elif style[0] == fence[0] and len(style) >= len(fence) and not rest.strip():
                fence = None
        elif fence is None:
            heading = HEADING.match(line)
            if heading:
                level = len(heading[1])
                if captured and level <= 2:
                    break
                match = RELEASE_HEADING.match(heading[2]) if level == 2 else None
                if match and (match[1] or match[2]) == version:
                    captured = True
                    continue
        if captured:
            lines.append(line)
    return "\n".join(lines).strip()


def block(markdown, version, ref, problem):
    # Reserved markers must never be inherited from the mirrored source.
    for marker in (BEGIN, END, PENDING):
        markdown = markdown.replace(marker, "")
    source = f"https://github.com/{REPO}/blob/{ref}/CHANGELOG.md"
    parts = [BEGIN, f"## 上游 WeCom CLI {version} 更新日志", ""]
    if markdown:
        parts += [markdown, "", f"[原始 changelog]({source})"]
    else:
        parts += [problem, "", f"[查看上游 changelog]({source})", PENDING]
    return "\n".join(parts + [END])


def merge(body, changelog):
    start, end = body.find(BEGIN), body.find(END)
    if 0 <= start < end:
        return body[:start] + changelog + body[end + len(END):]
    return body.rstrip() + "\n\n" + changelog + "\n"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("version")
    parser.add_argument("--ref", required=True)
    parser.add_argument("--base", type=pathlib.Path, required=True)
    parser.add_argument("--out", type=pathlib.Path, required=True)
    parser.add_argument("--refresh", action="store_true",
                        help="only replace a prior pending block, and only with an exact match")
    args = parser.parse_args()
    if not VERSION.fullmatch(args.version) or not re.fullmatch(r"[0-9a-f]{40}|main", args.ref):
        parser.error("invalid version or upstream ref")
    body = args.base.read_text(encoding="utf-8")
    if args.refresh and PENDING not in body:
        args.out.write_text(body, encoding="utf-8")
        return
    matched = ""
    problem = "上游暂未在 CHANGELOG.md 中列出该版本，未用其他版本代替。"
    url = f"https://raw.githubusercontent.com/{REPO}/{args.ref}/CHANGELOG.md"
    for i in range(3):
        try:
            with urllib.request.urlopen(url, timeout=12) as stream:
                data = stream.read((2 << 20) + 1)
            if len(data) > (2 << 20):
                raise ValueError("upstream changelog too large")
            matched = section(data.decode("utf-8-sig"), args.version)
            break
        except (OSError, UnicodeError, ValueError):
            if i < 2:
                time.sleep(i + 1)
            else:
                problem = "本次未能读取上游 CHANGELOG.md，待后续检查补录。"
    if args.refresh and not matched:
        result = body
    else:
        result = merge(body, block(matched, args.version, args.ref, problem))
    args.out.write_text(result, encoding="utf-8")
    print(f"upstream changelog for {args.version}: {'matched' if matched else 'pending'}")


if __name__ == "__main__":
    main()
