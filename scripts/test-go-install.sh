#!/usr/bin/env bash
# Exercise the published module layout without creating or fetching a release.
set -euo pipefail
tmp="$(mktemp -d)"
trap 'chmod -R u+w "$tmp" && rm -rf "$tmp"' EXIT
module=github.com/tripsyapp/cli/v2
version=v2.0.0-test
proxy="$tmp/proxy/$module/@v"
mkdir -p "$proxy"
printf '%s\n' "$version" > "$proxy/list"
printf '{"Version":"%s","Time":"2026-01-01T00:00:00Z"}\n' "$version" > "$proxy/$version.info"
cp go.mod "$proxy/$version.mod"
git archive --format=zip --prefix="$module@$version/" HEAD -- cmd internal go.mod go.sum LICENSE > "$proxy/$version.zip"

go mod download
export GOBIN="$tmp/bin" GOPROXY="file://$tmp/proxy,file://$(go env GOMODCACHE)/cache/download"
export GONOSUMDB="$module" GOMODCACHE="$tmp/cache"
cd "$tmp"
for binary in tripsy tripsy-mcp; do
  go install "$module/cmd/$binary@latest"
  "$GOBIN/$binary" --version | grep -Fx "$binary version ${version#v}"
done
