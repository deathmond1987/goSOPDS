#!/bin/sh
set -e
DIR=$(cd "$(dirname "$0")" && pwd)
BIN="$DIR/stubconvert"
if [ ! -x "$BIN" ]; then
	BIN=$(command -v stubconvert 2>/dev/null || true)
fi
if [ -n "$BIN" ] && [ -x "$BIN" ]; then
	exec "$BIN" -format mobi "$1" "$2"
fi
printf 'BOOKMOBIstub-mobi' > "$2"