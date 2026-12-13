#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Builds mpeg2decode, the MPEG Software Simulation Group's reference MPEG-2
# video decoder (the software of ISO/IEC TR 13818-5), as the outside check of
# internal/mpeg2. Run with -r it uses the IEEE 1180 double-precision IDCT,
# which internal/mpeg2's tests reproduce, so the two are compared sample for
# sample (GODICOM_MPEG2DECODE=prefix/bin/mpeg2decode).
#
# The source is the copy kept in the LLVM test suite, pinned to a commit and
# checked file by file against its SHA-256. It is built with
# -ffp-contract=off: a fused multiply-add in the reference IDCT moves
# samples by one level.
#
# Pinned: llvm/llvm-test-suite b93f949ca6c38da7cf2eea708b5a86a4a5c9f30b
#   MultiSource/Benchmarks/mediabench/mpeg2/mpeg2dec
#
# Usage: scripts/tools/install-mpeg2decode.sh [prefix]
#   prefix defaults to ./.tools/mpeg2decode; the program ends up in prefix/bin.
#
# Needs: curl, a C compiler (cc), and sha256sum or shasum.
set -euo pipefail

COMMIT=b93f949ca6c38da7cf2eea708b5a86a4a5c9f30b
BASE="https://raw.githubusercontent.com/llvm/llvm-test-suite/${COMMIT}/MultiSource/Benchmarks/mediabench/mpeg2/mpeg2dec"

# file and SHA-256 of each source file.
SOURCES="
config.h e549fc1e348f1e74aed29264a11f8fa75725d692c7c9dac2e148b672a020a5f6
display.c b72ee1984f5b748fdec639b7589dc40db1c1a137871b40a818c94bbbb6997ec2
getbits.c 1eb992dbb7283d97bcca00d9b4fdc041ca5c463a9fd6f2c424c2aa4d33ad26f2
getblk.c d1859890e4a75a19d1bd544b9551c9b6048c3029fa407b0dc244e9710e521fde
gethdr.c 26743034f10257a58c4f1742d1a88254aa6a6fdcb2f06b709db1abdc0d351c68
getpic.c 9b7fd7d625c652bcecc664a0744abece10eadc876cc3607151f328b57b80d506
getvlc.c fdd1e37b196c3b108f7a7d7c0859ee5e7820acc9d293e72ac4c57e544509f7d8
getvlc.h f8635c862c7f342dd2f7e75a8ae1d94ef823c360ee6e7ae1b4f714cdf95686c7
global.h ccff0df01d608ac1a2698b9f9824e083be48019a7045b761677d5d7b526ef0af
idct.c 1565216efa082974025571a6a54a9a302250f0151d095566c028c50b49617fb8
idctref.c 0dc3b0826c4561502b1d98fbded0623b355194b8d7e94438eff2402e7375a2c1
motion.c c77e47891ad50c737400ffc5765ba430512f4a3ec394120d6fea3a42360d3a9e
mpeg2dec.c 9f66ed078f080ffd4687cab0900841fb607d519bef849ef3e758d0bc377c534e
mpeg2dec.h d834d500a5726d6bc704de45ccf9d68c2e2aa4fd8ba859e256cb67acc506ec97
recon.c dc474232b9843ecec986a0b542d271928ed5147069e18c80f46979c57058a439
spatscal.c 2257eb7c25dad04c19a679802a2417fc30b80a9095e4c04cbf754c0b25980923
store.c c4c86845bc289f0c837a9b0ed3913045519e1d9fe99f9398f42d0bc09032f93e
subspic.c 1884d6e9a1e5276c6f6628970f57f8b71ff59b3a6231960e006a3ee85782fb64
systems.c 3da72a67966d11fdbc1c045e1fbbf18ede90466f443b714bdc77c61962054f00
verify.c ebaa2376c7e878a4c7d51d8e93882c7e0f4b53d25c20785860f44393889cbe6b
"

prefix=${1:-./.tools/mpeg2decode}
mkdir -p "$prefix/bin"
prefix=$(cd "$prefix" && pwd)

if [ -x "$prefix/bin/mpeg2decode" ]; then
  echo "mpeg2decode already installed in $prefix/bin"
  exit 0
fi

if command -v sha256sum >/dev/null 2>&1; then
  sum() { sha256sum "$1" | cut -d' ' -f1; }
else
  sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
echo "$SOURCES" | while read -r file want; do
  [ -n "$file" ] || continue
  curl -fsSL -o "$work/$file" "$BASE/$file"
  got=$(sum "$work/$file")
  if [ "$got" != "$want" ]; then
    echo "checksum mismatch for $file: got $got, want $want" >&2
    exit 1
  fi
done

cc -O2 -ffp-contract=off -w -o "$prefix/bin/mpeg2decode" "$work"/*.c -lm
echo "mpeg2decode installed in $prefix/bin"
