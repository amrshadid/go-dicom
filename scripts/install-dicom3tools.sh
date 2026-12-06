#!/usr/bin/env bash
# Installs David Clunie's dicom3tools, which provides dciodvfy (the IOD
# verifier) and dcdump, as the outside check for what this library writes.
#
# On Linux with apt, the distribution package is used when one exists.
# Otherwise (macOS, or no package) the pinned source snapshot below is
# downloaded, checked against its SHA-256 and built with imake.
#
# Pinned: dicom3tools_1.00.snapshot.20261125045859.tar.bz2
#   https://www.dclunie.com/dicom3tools/workinprogress/
#   SHA-256 4b3661fbf60f3a24f5bb61127baae427d7e792503f82556d516d45abc4db63c5
#
# Usage: scripts/install-dicom3tools.sh [prefix]
#   prefix defaults to ./.tools/dicom3tools; the tools end up in prefix/bin.
#   On macOS imake must be installed first: brew install imake
set -euo pipefail

VERSION=20261125045859
SHA256=4b3661fbf60f3a24f5bb61127baae427d7e792503f82556d516d45abc4db63c5
URL="https://www.dclunie.com/dicom3tools/workinprogress/dicom3tools_1.00.snapshot.${VERSION}.tar.bz2"

prefix=${1:-./.tools/dicom3tools}
mkdir -p "$prefix/bin"
prefix=$(cd "$prefix" && pwd)

if [ -x "$prefix/bin/dciodvfy" ] && [ -x "$prefix/bin/dcdump" ]; then
  echo "dicom3tools already installed in $prefix/bin"
  exit 0
fi

# The distribution package, when there is one.
if [ "$(uname -s)" = Linux ] && command -v apt-cache >/dev/null 2>&1; then
  candidate=$(apt-cache policy dicom3tools 2>/dev/null | sed -n 's/^ *Candidate: *//p')
  if [ -n "$candidate" ] && [ "$candidate" != "(none)" ]; then
    sudo apt-get install -y dicom3tools
    for t in dciodvfy dcdump; do
      ln -sf "$(command -v "$t")" "$prefix/bin/$t"
    done
    echo "dicom3tools $candidate (apt) linked into $prefix/bin"
    exit 0
  fi
fi

if ! command -v imake >/dev/null 2>&1; then
  if [ "$(uname -s)" = Darwin ]; then
    echo "imake is missing; run: brew install imake" >&2
  else
    echo "imake is missing; install it (Debian/Ubuntu: sudo apt-get install -y xutils-dev)" >&2
  fi
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tarball="$work/dicom3tools.tar.bz2"
curl -fsSL -o "$tarball" "$URL"
got=$(sum "$tarball")
if [ "$got" != "$SHA256" ]; then
  echo "checksum mismatch for $URL: got $got, want $SHA256" >&2
  exit 1
fi

tar -xjf "$tarball" -C "$work"
src="$work/dicom3tools_1.00.snapshot.${VERSION}"
cd "$src"
./Configure
imake -I./config -DInstallInTopDir
make World
make install

# InstallInTopDir leaves the programs under bin/<platform>/.
for t in dciodvfy dcdump; do
  found=$(find "$src/bin" -type f -name "$t" | head -1)
  if [ -z "$found" ]; then
    echo "$t was not built" >&2
    exit 1
  fi
  cp "$found" "$prefix/bin/$t"
done
echo "dicom3tools $VERSION installed in $prefix/bin"
