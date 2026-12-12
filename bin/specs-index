#!/bin/sh
# Runs the specs-index binary bundled for this OS and CPU.
# Exit 127 with a message when the plugin holds no binary for this platform.
dir=$(cd "$(dirname "$0")" && pwd)
case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  MINGW*|MSYS*|CYGWIN*) os=windows ;;
  *) os= ;;
esac
case "$(uname -m)" in
  arm64|aarch64) arch=arm64 ;;
  x86_64|AMD64|amd64) arch=amd64 ;;
  *) arch= ;;
esac
if [ -n "$os" ] && [ -n "$arch" ]; then
  bin="$dir/specs-index-$os-$arch"
  [ "$os" = windows ] && bin="$bin.exe"
  if [ -f "$bin" ]; then
    # A synced or copied plugin directory can lose the executable bit.
    [ -x "$bin" ] || chmod +x "$bin" 2>/dev/null
    [ -x "$bin" ] && exec "$bin" "$@"
  fi
fi
echo "specs-index: no bundled binary for ${os:-unknown}/${arch:-unknown} in $dir. Reinstall the plugin: claude plugin uninstall specs-index, then claude plugin install specs-index@wammy-plugins." >&2
exit 127
