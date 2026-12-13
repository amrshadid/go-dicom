#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Installs the dcm4che toolkit (stowrs, xml2dcm, mppsscu, mppsscp, upsscu,
# ...) as an outside peer of this library's network and DICOMweb code. Its
# scripts run on Java, which must be on PATH (Java 17 or later).
#
# The release archive is downloaded from dcm4che's Maven repository and
# checked against its pinned SHA-256 before it is unpacked; nothing is built
# and nothing is installed outside the prefix.
#
# Pinned: dcm4che 5.35.2 (dcm4che-assembly-5.35.2-bin.zip; the repository's
# own .sha1 is 2c91b01ad0764f8d5e2c12af7b8d545839f466b4)
#
# Usage: scripts/tools/install-dcm4che.sh [prefix]
#   prefix defaults to ./.tools/dcm4che; the scripts end up in prefix/bin,
#   which is what GODICOM_DCM4CHE_BIN names.
#
# Needs: curl, unzip, and sha256sum or shasum; Java to run what it installs.
set -euo pipefail

VERSION=5.35.2
SHA256=e7379ef8e584a60e35f346ba72bd6a5390b67f13aff0c7026bff856ed6019b04
URL="https://www.dcm4che.org/maven2/org/dcm4che/dcm4che-assembly/$VERSION/dcm4che-assembly-$VERSION-bin.zip"

prefix=${1:-./.tools/dcm4che}
mkdir -p "$prefix"
prefix=$(cd "$prefix" && pwd)

if [ -x "$prefix/bin/mppsscu" ]; then
  echo "dcm4che already installed in $prefix/bin"
  exit 0
fi

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsSL -o "$work/dcm4che.zip" "$URL"
got=$(sum "$work/dcm4che.zip")
if [ "$got" != "$SHA256" ]; then
  echo "checksum mismatch for $URL: got $got, want $SHA256" >&2
  exit 1
fi
unzip -q "$work/dcm4che.zip" -d "$work"
cp -R "$work/dcm4che-$VERSION/." "$prefix/"
echo "dcm4che $VERSION installed in $prefix/bin"
