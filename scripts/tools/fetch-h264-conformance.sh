#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Fetches the H.264.1 (ISO/IEC 14496-4) conformance bitstreams the JVT
# publishes that internal/h264 decodes: the Baseline, Main, Extended and
# High profiles, the High 10, High 4:2:2 and professional profiles, and
# the base views of the MVC profiles,
# where internal/h264's conformance test looks
# (GODICOM_H264_CONFORMANCE=dir). Each is a zip of the bitstream, most
# with the reference decoder's output and its trace, or a plain
# bitstream (.bits, or .264 for MVC): 3.9 GB in all, too large to
# commit. The test reads the files as they are.
#
# The list is not kept twice: it is read from conformanceStreams and
# conformanceProStreams in internal/h264/conformance_streams_test.go and
# conformance_pro_streams_test.go, which pin each file by its
# SHA-256, and every file fetched is checked against it.
#
# Usage: scripts/tools/fetch-h264-conformance.sh [dir]
#   dir defaults to ./.tools/h264-conformance.
#
# Needs: curl, sed, and sha256sum or shasum.
set -euo pipefail

BASE="https://www.itu.int/wftp3/av-arch/jvt-site/draft_conformance"
here=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=scripts/lib/sh/download.sh
. "$here/scripts/lib/sh/download.sh"
manifests=("$here/internal/h264/conformance_streams_test.go" "$here/internal/h264/conformance_pro_streams_test.go")

dir=${1:-./.tools/h264-conformance}
mkdir -p "$dir"

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

lines=$(sed -n 's/^[[:space:]]*{"\([^"]*\.[a-z0-9]*\)", "[^"]*", "[^"]*", "\([0-9a-f]\{64\}\)"},$/\1 \2/p' "${manifests[@]}")
if [ -z "$lines" ]; then
  echo "no stream found in ${manifests[*]}" >&2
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
  download "$BASE/$path" "$out.part"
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
echo "$n streams in $dir"
