#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
DIR="$ROOT/tools/sdl2padproxy"
OUT="$ROOT/engine/sdl2-pad-proxy-win32.dll"

python3 "$DIR/gen_def.py" "$ROOT/engine/xash3d-fwgs-win32-i386.zip" "$DIR/sdl2_proxy.def"

i686-w64-mingw32-gcc \
  -O2 -Wall -Wextra -shared \
  -static-libgcc \
  -Wl,--enable-stdcall-fixup \
  -Wl,--kill-at \
  -o "$OUT" \
  "$DIR/sdl2_proxy.c" \
  "$DIR/sdl2_proxy.def"

i686-w64-mingw32-strip --strip-unneeded "$OUT"
ls -lh "$OUT"
