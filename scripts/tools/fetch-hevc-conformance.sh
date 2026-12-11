#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Fetches the H.265.1 (ISO/IEC 23008-8) conformance bitstreams JCT-VC
# publishes for version 1 of H.265 (the Main, Main 10 and Main Still
# Picture profiles), where internal/hevc's conformance test looks
# (GODICOM_HEVC_CONFORMANCE=dir). Each is a zip of the bitstream and the
# MD5 of the reference decoder's output: 123 MB in all, too large to
# commit. The test reads the zips as they are.
#
# The list is not kept twice: it is read from conformanceStreams in
# internal/hevc/conformance_streams_test.go, which pins each zip by its
# SHA-256, and every zip fetched is checked against it.
#
# Usage: scripts/tools/fetch-hevc-conformance.sh [dir]
#   dir defaults to ./.tools/hevc-conformance.
#
# Needs: curl, sed, and sha256sum or shasum.
set -euo pipefail

BASE="https://www.itu.int/wftp3/av-arch/jctvc-site/bitstream_exchange/draft_conformance/HEVC_v1"
here=$(cd "$(dirname "$0")/../.." && pwd)
manifest="$here/internal/hevc/conformance_streams_test.go"

dir=${1:-./.tools/hevc-conformance}
mkdir -p "$dir"

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

lines=$(sed -n 's/^[[:space:]]*{"\([^"]*\.zip\)", "[^"]*", "[^"]*", "\([0-9a-f]\{64\}\)"},$/\1 \2/p' "$manifest")
if [ -z "$lines" ]; then
  echo "no stream found in $manifest" >&2
  exit 1
fi

n=0
while read -r path want; do
  out="$dir/$path"
  if [ -f "$out" ] && [ "$(sum "$out")" = "$want" ]; then
    n=$((n + 1))
    continue
  fi
  mkdir -p "$(dirname "$out")"
  curl -fsSL --retry 3 -o "$out.part" "$BASE/$path"
  got=$(sum "$out.part")
  if [ "$got" != "$want" ]; then
    rm -f "$out.part"
    echo "checksum mismatch for $path: got $got, want $want" >&2
    exit 1
  fi
  mv "$out.part" "$out"
  n=$((n + 1))
done <<EOF
$lines
EOF
echo "$n zips in $dir"
