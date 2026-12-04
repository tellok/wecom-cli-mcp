#!/bin/sh
set -eu
case "$1" in amd64) platform=x64;; arm64) platform=arm64;; *) exit 2;; esac
version=$2
out=$3
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'
package="cli-linux-$platform"
base=https://registry.npmjs.org/@wecom
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsS --retry 3 "$base/$package/$version" >"$work/meta"
expected=$(jq -er --arg n "@wecom/$package" --arg v "$version" 'select(.name==$n and .version==$v and .license=="MIT") | .dist.integrity | select(startswith("sha512-"))' "$work/meta")
url="$base/$package/-/$package-$version.tgz"
test "$(jq -er .dist.tarball "$work/meta")" = "$url"
curl -fsS --retry 3 "$url" >"$work/cli.tgz"
actual=$(openssl dgst -sha512 -binary "$work/cli.tgz" | openssl base64 -A)
test "$expected" = "sha512-$actual"
mkdir -p "$out"
tar -xOzf "$work/cli.tgz" package/bin/wecom-cli >"$out/wecom-cli"
tar -xOzf "$work/cli.tgz" package/LICENSE >"$out/LICENSE"
chmod 755 "$out/wecom-cli"
