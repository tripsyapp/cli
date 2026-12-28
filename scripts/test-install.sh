#!/usr/bin/env bash
# Smoke-test the installer against locally built release assets.
set -euo pipefail
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export HOME="$tmp/home" TRIPSY_BIN_DIR="$tmp/bin" TRIPSY_VERSION=1.0.0
export PATH="$tmp/mock:$PATH" ASSETS="$tmp/assets" SHELL=/bin/bash
mkdir -p "$HOME" "$tmp/mock" "$ASSETS"
archive="tripsy_${TRIPSY_VERSION}_$(go env GOOS)_$(go env GOARCH).tar.gz"
tar -czf "$ASSETS/$archive" -C bin tripsy tripsy-mcp
(cd "$ASSETS" && shasum -a 256 "$archive" > checksums.txt)
cat > "$tmp/mock/curl" <<'MOCK'
#!/usr/bin/env bash
set -eu
[[ "$1" == -fsSL && "$3" == -o ]]
cp "$ASSETS/${2##*/}" "$4"
MOCK
chmod +x "$tmp/mock/curl"
printf '# %s\nexport PATH="%s-other:$PATH"\n' "$TRIPSY_BIN_DIR" "$TRIPSY_BIN_DIR" > "$HOME/.bashrc"
bash scripts/install.sh
cmp bin/tripsy "$TRIPSY_BIN_DIR/tripsy"
cmp bin/tripsy-mcp "$TRIPSY_BIN_DIR/tripsy-mcp"
bash scripts/install.sh
[[ $(grep -cxF "export PATH=\"$TRIPSY_BIN_DIR:\$PATH\"" "$HOME/.bashrc") == 1 ]]
