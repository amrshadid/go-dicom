#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Installs dcmqi (the QIICR converters: segimage2itkimage, itkimage2segimage,
# paramap2itkimage, itkimage2paramap, tid1500reader, tid1500writer) as an
# outside reader and writer of the objects this library authors.
#
# The release binary for the platform is downloaded and checked against its
# pinned SHA-256 before it is unpacked; nothing is built and nothing is
# installed outside the prefix.
#
# Pinned: dcmqi 1.5.7 (https://github.com/QIICR/dcmqi/releases/tag/v1.5.7)
#
# Usage: scripts/tools/install-dcmqi.sh [prefix]
#   prefix defaults to ./.tools/dcmqi; the tools end up in prefix/bin and
#   their shared data in prefix/share, as the release lays them out.
#
# Needs: curl, tar, and sha256sum or shasum.
set -euo pipefail

VERSION=1.5.7

case "$(uname -s)-$(uname -m)" in
  Linux-x86_64)  asset="dcmqi-$VERSION-linux.tar.gz";       sha=7c4f525a122ae5782b1cf7730d8deb9f7d43e218af13104377b615adbced2ddd; dir="dcmqi-$VERSION-linux" ;;
  Linux-aarch64) asset="dcmqi-$VERSION-linux-arm64.tar.gz"; sha=dcc605e05eafd6fc92981a16f5ca755f10b1ccceaad0cb2f4343930054ebe3ad; dir="dcmqi-$VERSION-linux-arm64" ;;
  Darwin-arm64)  asset="dcmqi-$VERSION-mac-arm64.tar.gz";   sha=ec17425d3eaa7b58db0924138569508c833e9774ef48052ca85d3e5a1b6cf9b9; dir="dcmqi-$VERSION-mac-arm64" ;;
  Darwin-x86_64) asset="dcmqi-$VERSION-mac-x86_64.tar.gz";  sha=3d9b88d3e628c3fbcb78f704d08cf438835e248c00601c234002d103c94410ca; dir="dcmqi-$VERSION-mac-x86_64" ;;
  *) echo "no dcmqi release binary for $(uname -s)-$(uname -m)" >&2; exit 1 ;;
esac
URL="https://github.com/QIICR/dcmqi/releases/download/v$VERSION/$asset"

prefix=${1:-./.tools/dcmqi}
mkdir -p "$prefix"
prefix=$(cd "$prefix" && pwd)

if [ -x "$prefix/bin/segimage2itkimage" ]; then
  echo "dcmqi already installed in $prefix/bin"
  exit 0
fi

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsSL -o "$work/dcmqi.tar.gz" "$URL"
got=$(sum "$work/dcmqi.tar.gz")
if [ "$got" != "$sha" ]; then
  echo "checksum mismatch for $URL: got $got, want $sha" >&2
  exit 1
fi
tar -xzf "$work/dcmqi.tar.gz" -C "$work"
cp -R "$work/$dir/." "$prefix/"
echo "dcmqi $VERSION installed in $prefix/bin"
