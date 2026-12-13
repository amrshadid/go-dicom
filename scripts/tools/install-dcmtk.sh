#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Builds dcmdump, dcmencap and dcmdecap from DCMTK 3.7.0: dcmdump is the
# version `go-dicom show -format dcmdump` follows, for the test that compares
# the two (internal/cli/show_dcmdump_test.go); dcmencap and dcmdecap, which
# distributions' older DCMTK lacks, check encapdoc (encapdoc/interop_test.go,
# run with DCMTK_BIN=prefix/bin).
# A distribution's DCMTK is often older, and may be built with the private tag
# dictionary, so its dcmdump prints other names than 3.7.0's default build.
#
# The source release is downloaded from OFFIS, checked against its SHA-256 and
# built with CMake, with DCMTK's defaults (no private tag dictionary) and the
# data dictionary built in, so the program needs no dictionary file.
#
# Pinned: dcmtk-3.7.0.tar.gz
#   https://dicom.offis.de/download/dcmtk/dcmtk370/
#   SHA-256 f103df876040a4f904f01d2464f7868b4feb659d8cd3f46a5f1f61aa440be415
#
# Usage: scripts/tools/install-dcmtk.sh [prefix]
#   prefix defaults to ./.tools/dcmtk; the programs end up in prefix/bin.
#   Point the test at it with GODICOM_DCMDUMP=prefix/bin/dcmdump.
#
# Needs: curl, tar, cmake, a C++ compiler, and sha256sum or shasum.
set -euo pipefail

VERSION=3.7.0
SHA256=f103df876040a4f904f01d2464f7868b4feb659d8cd3f46a5f1f61aa440be415
URL="https://dicom.offis.de/download/dcmtk/dcmtk${VERSION//./}/dcmtk-${VERSION}.tar.gz"

prefix=${1:-./.tools/dcmtk}
mkdir -p "$prefix/bin"
prefix=$(cd "$prefix" && pwd)

programs=(dcmdump dcmencap dcmdecap)
if [ -x "$prefix/bin/dcmdump" ] && [ -x "$prefix/bin/dcmencap" ] && [ -x "$prefix/bin/dcmdecap" ]; then
  echo "DCMTK ${programs[*]} already installed in $prefix/bin"
  exit 0
fi

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tarball="$work/dcmtk.tar.gz"
curl -fsSL -o "$tarball" "$URL"
got=$(sum "$tarball")
if [ "$got" != "$SHA256" ]; then
  echo "checksum mismatch for $URL: got $got, want $SHA256" >&2
  exit 1
fi

tar -xzf "$tarball" -C "$work"
cmake -S "$work/dcmtk-${VERSION}" -B "$work/build" \
  -DCMAKE_BUILD_TYPE=Release \
  -DDCMTK_DEFAULT_DICT=builtin \
  -DDCMTK_WITH_OPENSSL=OFF -DDCMTK_WITH_PNG=OFF -DDCMTK_WITH_TIFF=OFF \
  -DDCMTK_WITH_XML=OFF -DDCMTK_WITH_ZLIB=ON -DDCMTK_WITH_ICONV=ON \
  -DDCMTK_WITH_DOXYGEN=OFF -DBUILD_APPS=ON >/dev/null
jobs=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 2)
cmake --build "$work/build" --target "${programs[@]}" -j "$jobs" >/dev/null

for program in "${programs[@]}"; do
  found=$(find "$work/build" -type f -name "$program" -perm -u+x | head -1)
  if [ -z "$found" ]; then
    echo "$program was not built" >&2
    exit 1
  fi
  cp "$found" "$prefix/bin/$program"
done
"$prefix/bin/dcmdump" --version | head -1
echo "DCMTK $VERSION ${programs[*]} installed in $prefix/bin"
