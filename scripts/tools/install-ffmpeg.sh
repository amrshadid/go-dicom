#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Installs ffmpeg and ffprobe, the second decoder the video decoders are
# compared with and the writer of the generated test streams (libx264,
# libx265), at a pinned version, so that the comparison does not move with
# a distribution's package.
#
# The static build for Linux x86-64 is downloaded and checked against its
# pinned SHA-256 before it is unpacked; nothing is built and nothing is
# installed outside the prefix. On another platform, install ffmpeg
# yourself and point GODICOM_FFMPEG_BIN at its directory.
#
# Pinned: ffmpeg 9.1, the static Linux build of
# https://ffmpeg.martin-riedl.de (build 1795205506_9.1: x264 0.165, x265
# 4.2), whose SHA-256 the site publishes beside each zip.
#
# Usage: scripts/tools/install-ffmpeg.sh [prefix]
#   prefix defaults to ./.tools/ffmpeg; ffmpeg and ffprobe end up in
#   prefix/bin.
#
# Needs: curl, unzip, and sha256sum or shasum.
set -euo pipefail
# shellcheck source=scripts/lib/sh/download.sh
. "$(cd "$(dirname "$0")/../.." && pwd)/scripts/lib/sh/download.sh"

VERSION=9.1
BASE="https://ffmpeg.martin-riedl.de/download/linux/amd64/1795205506_$VERSION"
FFMPEG_SHA=707d4fa675932cc310e39e1506ac9224049786119689e345fed1c453a8a0896e
FFPROBE_SHA=5e4c53c9c86d6371027efa83d62c2cea00e02ded0234d8cc952d06c9259e4b33

if [ "$(uname -s)-$(uname -m)" != Linux-x86_64 ]; then
  echo "no pinned ffmpeg build for $(uname -s)-$(uname -m); install one and set GODICOM_FFMPEG_BIN" >&2
  exit 1
fi

prefix=${1:-./.tools/ffmpeg}
mkdir -p "$prefix/bin"
prefix=$(cd "$prefix" && pwd)

if [ -x "$prefix/bin/ffmpeg" ] && [ -x "$prefix/bin/ffprobe" ]; then
  echo "ffmpeg already installed in $prefix/bin"
  exit 0
fi

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
for pair in "ffmpeg $FFMPEG_SHA" "ffprobe $FFPROBE_SHA"; do
  read -r name want <<<"$pair"
  download "$BASE/$name.zip" "$work/$name.zip"
  got=$(sum "$work/$name.zip")
  if [ "$got" != "$want" ]; then
    echo "checksum mismatch for $BASE/$name.zip: got $got, want $want" >&2
    exit 1
  fi
  unzip -o -q "$work/$name.zip" -d "$work"
  install -m 0755 "$work/$name" "$prefix/bin/$name"
done
echo "ffmpeg $VERSION installed in $prefix/bin"
