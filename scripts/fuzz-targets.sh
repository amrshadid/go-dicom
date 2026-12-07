#!/usr/bin/env bash
# Lists the fuzz targets of the module, one "package target" per line.
#
#   scripts/fuzz-targets.sh            every target
#   scripts/fuzz-targets.sh 1 3        the targets of shard 1 of 3 (shards count from 0)
#
# Targets are found, not listed, so a new one is never left out of a run. A
# target belongs to the shard its package and name hash to (the POSIX cksum of
# "package target", modulo the number of shards), which does not depend on the
# other targets: adding one moves no other, and the CI job and the weekly run
# split the same way. Run from the module root, with Go on the PATH.
set -euo pipefail

shard="${1:-}"
shards="${2:-}"
if [ -n "$shard" ] && { [ -z "$shards" ] || [ "$shard" -ge "$shards" ]; }; then
  echo "usage: $0 [shard shards]   (shard counts from 0 and is below shards)" >&2
  exit 2
fi

# Only the directories with a fuzz target are asked, so the other packages'
# tests are not compiled to be listed.
dirs=$(grep -rl --include='*_test.go' '^func Fuzz' . | xargs -n1 dirname | sort -u)
for dir in $dirs; do
  pkg=$(go list "$dir")
  for target in $(go test -list '^Fuzz' "$pkg" | grep '^Fuzz' || true); do
    if [ -n "$shard" ]; then
      hash=$(printf '%s %s' "$pkg" "$target" | cksum | cut -d' ' -f1)
      [ $((hash % shards)) -eq "$shard" ] || continue
    fi
    echo "$pkg $target"
  done
done
