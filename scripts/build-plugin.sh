#!/usr/bin/env bash
# Stage the installable plugin tree (launcher, six binaries, skills, manifest, licenses) into OUT.
# CI force-pushes OUT as the orphan "plugin" branch. Usage: scripts/build-plugin.sh OUT [VERSION [TAG]]
# TAG (vX.Y.Z) is the release tag: plugin.json then carries X.Y.Z. Without TAG plugin.json has no version.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PLUGIN="$ROOT/plugins/specs-index"
OUT="${1:?usage: build-plugin.sh OUT [VERSION [TAG]]}"
TAG="${3:-}"
if [ -n "$TAG" ] && ! [[ "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then echo "build-plugin.sh: tag '$TAG' is not vX.Y.Z" >&2; exit 2; fi
VERSION="${2:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}"
# OUT is deleted first: refuse anything that is not a dedicated output directory.
OUT_ABS="$(mkdir -p "$OUT" && cd "$OUT" && pwd -P)"
ROOT_ABS="$(cd "$ROOT" && pwd -P)"
HOME_ABS="$(cd "${HOME:-/}" 2>/dev/null && pwd -P || echo /)"
case "$OUT_ABS" in
  / | "$HOME_ABS" | "$ROOT_ABS") echo "build-plugin.sh: refusing to delete $OUT_ABS" >&2; exit 2 ;;
esac
case "$ROOT_ABS/" in
  "$OUT_ABS"/*) echo "build-plugin.sh: refusing to delete $OUT_ABS, which contains the repository" >&2; exit 2 ;;
esac
rm -rf "$OUT"; mkdir -p "$OUT/.claude-plugin" "$OUT/bin"
for t in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os="${t%/*}"; arch="${t#*/}"; ext=""; [ "$os" = windows ] && ext=".exe"
  ( cd "$ROOT" && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$OUT/bin/specs-index-$os-$arch$ext" ./cmd/specs-index )
done
cp "$ROOT/scripts/plugin-launcher.sh" "$OUT/bin/specs-index"
# The source plugin.json pins no version. A tag build adds the tag's X.Y.Z; a build without a tag
# leaves it out, so the commit SHA is the version.
cp "$PLUGIN/.claude-plugin/plugin.json" "$OUT/.claude-plugin/"
if [ -n "$TAG" ]; then
  node -e 'const fs=require("fs"),f=process.argv[1],j=JSON.parse(fs.readFileSync(f,"utf8"));if("version" in j)throw new Error("source plugin.json must not pin a version");j.version=process.argv[2];fs.writeFileSync(f,JSON.stringify(j,null,2)+"\n")' "$OUT/.claude-plugin/plugin.json" "${TAG#v}"
fi
for d in "$PLUGIN"/skills/*/; do mkdir -p "$OUT/skills/$(basename "$d")" && cp "$d/SKILL.md" "$OUT/skills/$(basename "$d")/"; done
# The plugin has no agents today; stage them when they appear.
[ -d "$PLUGIN/agents" ] && { mkdir -p "$OUT/agents" && cp "$PLUGIN"/agents/*.md "$OUT/agents/"; }
# Tests stay in the repository.
mkdir -p "$OUT/hooks" && cp "$PLUGIN/hooks/hooks.json" "$PLUGIN/hooks/register.ts" "$OUT/hooks/"
cp "$ROOT/LICENSE" "$ROOT/THIRD_PARTY_LICENSES.txt" "$ROOT/README.md" "$OUT/"
chmod +x "$OUT"/bin/*
