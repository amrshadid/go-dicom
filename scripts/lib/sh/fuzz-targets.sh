#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Lists the fuzz targets of the module, one "package target" per line.
#
#   scripts/lib/sh/fuzz-targets.sh            every target
#   scripts/lib/sh/fuzz-targets.sh 1 3        the targets of shard 1 of 3 (shards count from 0)
#
# Targets are found, not listed, so a new one is never left out of a run. A
# target belongs to the shard its package and name hash to (the POSIX cksum of
# "package target", modulo the number of shards), which does not depend on the
# other targets: adding one moves no other, and the CI job and the weekly run
# split the same way. Run from the module root, with Go on the PATH.
#
# Needs: go.
set -euo pipefail

shard="${1:-}"
shards="${2:-}"
if [ -n "$shard" ] && { [ -z "$shards" ] || [ "$shard" -ge "$shards" ]; }; then
  echo "usage: $0 [shard shards]   (shard counts from 0 and is below shards)" >&2
  exit 2
fi

# Only the packages with a fuzz target are asked, so the other packages'
# tests are not compiled to be listed. The packages come from go list, which
# leaves out what the go tool leaves out (testdata, and directories starting
# with "." or "_", such as other checkouts kept inside this one).
for line in $(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}={{.Dir}}{{end}}' ./...); do
  pkg=${line%%=*}
  dir=${line#*=}
  grep -qs '^func Fuzz' "$dir"/*_test.go || continue
  for target in $(go test -list '^Fuzz' "$pkg" | grep '^Fuzz' || true); do
    if [ -n "$shard" ]; then
      hash=$(printf '%s %s' "$pkg" "$target" | cksum | cut -d' ' -f1)
      [ $((hash % shards)) -eq "$shard" ] || continue
    fi
    echo "$pkg $target"
  done
done
