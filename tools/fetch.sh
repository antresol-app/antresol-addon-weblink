#!/bin/sh
# Puts the pinned yt-dlp or Deno of a platform (tools/tools.lock) at OUT:
#   tools/fetch.sh yt-dlp|deno OS/ARCH OUT
# Downloads the release asset once into $ADDON_TOOLS_CACHE (default
# $HOME/.cache/antresol/tools)/<tool>/<version>/ and checks its sha256 every
# time; OUT is the yt-dlp asset itself, or the deno in Deno's zip.
# YTDLP_BIN=<file> / DENO_BIN=<file> put that file instead, unchecked (a
# development build with a stand-in).
set -eu
usage() { echo "usage: fetch.sh yt-dlp|deno OS/ARCH OUT" >&2; exit 2; }
[ $# = 3 ] || usage
tool=$1 platform=$2 out=$3
case $tool in
yt-dlp) own=${YTDLP_BIN:-} key=YTDLP_VERSION releases=https://github.com/yt-dlp/yt-dlp/releases/download ;;
deno) own=${DENO_BIN:-} key=DENO_VERSION releases=https://github.com/denoland/deno/releases/download ;;
*) usage ;;
esac
here=$(cd "$(dirname "$0")" && pwd)
lock=$here/tools.lock
mkdir -p "$(dirname "$out")"
if [ -n "$own" ]; then
	cp "$own" "$out"
	chmod 755 "$out"
	exit 0
fi
version=$(sed -n "s/^$key=//p" "$lock")
pin=$(awk -v tool="$tool" -v platform="$platform" '$1 == tool && $2 == platform { print $3, $4 }' "$lock")
[ -n "$version" ] && [ -n "$pin" ] || { echo "fetch.sh: no pin for $tool $platform in $lock" >&2; exit 1; }
asset=${pin% *} sum=${pin#* }
sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
cache=${ADDON_TOOLS_CACHE:-$HOME/.cache/antresol/tools}/$tool/$version
file=$cache/$asset
mkdir -p "$cache"
if [ ! -f "$file" ] || [ "$(sha "$file")" != "$sum" ]; then
	rm -f "$file" "$file.part"
	curl -fsSL -o "$file.part" "$releases/$version/$asset"
	[ "$(sha "$file.part")" = "$sum" ] || { rm -f "$file.part"; echo "fetch.sh: $asset $version: sha256 mismatch" >&2; exit 1; }
	mv "$file.part" "$file"
fi
if [ "$tool" = deno ]; then
	unzip -p "$file" deno >"$out"
else
	cp "$file" "$out"
fi
chmod 755 "$out"
