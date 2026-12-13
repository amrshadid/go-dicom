#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Fetches the H.265.1 (ISO/IEC 23008-8) conformance bitstreams JCT-VC
# publishes for version 1 of H.265 (the Main, Main 10 and Main Still
# Picture profiles), for its range extensions (RExt), its screen content
# coding extensions (SCC) and its multiview (MV-HEVC) and scalable (SHVC)
# extensions, where internal/hevc's conformance tests look
# (GODICOM_HEVC_CONFORMANCE=dir). Each is a zip of the bitstream and the
# MD5 of the reference decoder's output: about 231 MB in all, too large to
# commit. The tests read the zips as they are.
#
# The lists are not kept twice: they are read from the pinned lists in
# internal/hevc/conformance_*streams_test.go (conformanceStreams,
# conformanceRExtStreams, conformanceSCCStreams, conformanceMVHEVCStreams
# and conformanceSHVCStreams), which pin each zip by its SHA-256, and every
# zip fetched is checked against them.
#
# Usage: scripts/tools/fetch-hevc-conformance.sh [dir]
#   dir defaults to ./.tools/hevc-conformance.
#
# Needs: curl, sed, and sha256sum or shasum.
set -euo pipefail

SITE="https://www.itu.int/wftp3/av-arch/jctvc-site/bitstream_exchange/draft_conformance"
here=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=scripts/lib/sh/download.sh
. "$here/scripts/lib/sh/download.sh"

dir=${1:-./.tools/hevc-conformance}
mkdir -p "$dir"

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

n=0
# fetch fetches the zips the manifest $1 pins from the folder $2 of SITE.
fetch() {
  local manifest=$1 base="$SITE/$2" lines path want out got
  lines=$(sed -n 's/^[[:space:]]*{"\([^"]*\.zip\)", "[^"]*", "[^"]*", "\([0-9a-f]\{64\}\)"},$/\1 \2/p' "$manifest")
  if [ -z "$lines" ]; then
    echo "no stream found in $manifest" >&2
    exit 1
  fi
  while read -r path want; do
    out="$dir/$path"
    if [ -f "$out" ] && [ "$(sum "$out")" = "$want" ]; then
      n=$((n + 1))
      continue
    fi
    mkdir -p "$(dirname "$out")"
    download "$base/$path" "$out.part"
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
}

fetch "$here/internal/hevc/conformance_streams_test.go" HEVC_v1
fetch "$here/internal/hevc/conformance_rext_streams_test.go" RExt
fetch "$here/internal/hevc/conformance_scc_streams_test.go" SCC
fetch "$here/internal/hevc/conformance_mvhevc_streams_test.go" MV-HEVC
fetch "$here/internal/hevc/conformance_shvc_streams_test.go" SHVC
echo "$n zips in $dir"
