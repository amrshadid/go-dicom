#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Fetches the Main Profile video bitstreams of ISO/IEC 13818-4 (MPEG-2
# conformance testing), which ISO publishes freely, and unpacks them where
# internal/mpeg2's conformance test looks (GODICOM_MPEG2_CONFORMANCE=dir).
# They are 60 MB in all, too large to commit.
#
# The list is not kept twice: it is read from conformanceStreams in
# internal/mpeg2/conformance_test.go, which pins each bitstream by its
# SHA-256, and every unpacked stream is checked against it.
#
# Usage: scripts/tools/fetch-mpeg2-conformance.sh [dir]
#   dir defaults to ./.tools/mpeg2-conformance.
#
# Needs: curl, gzip, sed, and sha256sum or shasum.
set -euo pipefail

BASE="https://standards.iso.org/ittf/PubliclyAvailableStandards/ISO_IEC_13818-4_2004_Conformance_Testing/Video/bitstreams"
here=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=scripts/lib/sh/download.sh
. "$here/scripts/lib/sh/download.sh"
manifest="$here/internal/mpeg2/conformance_test.go"

dir=${1:-./.tools/mpeg2-conformance}
mkdir -p "$dir"

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

lines=$(sed -n 's/^[[:space:]]*{"\([^"]*\)", "\([^"]*\)", "\([0-9a-f]\{64\}\)"},$/\1 \2 \3/p' "$manifest")
if [ -z "$lines" ]; then
  echo "no stream found in $manifest" >&2
  exit 1
fi

n=0
while read -r path source want; do
  out="$dir/$path"
  if [ -f "$out" ] && [ "$(sum "$out")" = "$want" ]; then
    n=$((n + 1))
    continue
  fi
  mkdir -p "$(dirname "$out")"
  download "$BASE/$source" "$out.gz.part"
  gzip -dc "$out.gz.part" >"$out.part"
  rm -f "$out.gz.part"
  got=$(sum "$out.part")
  if [ "$got" != "$want" ]; then
    rm -f "$out.part"
    echo "checksum mismatch for $source: got $got, want $want" >&2
    exit 1
  fi
  mv "$out.part" "$out"
  n=$((n + 1))
done <<EOF
$lines
EOF
echo "$n bitstreams in $dir"
