#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Compares the exported Go API of this checkout with a released tag and fails
# on any removal or signature change. Additions are listed only with -v.
#
# For every package (internal packages and main excluded) it takes the
# declaration lines of `go doc -all` in both trees, drops comments and the
# indented prose, and reports each line the tag has that the checkout lacks.
# A changed signature shows up as a removed line.
#
# Usage: scripts/lib/sh/api-diff.sh [-v] [tag]      (tag defaults to v1.12.1)
#
# Needs: git and go.
set -euo pipefail

verbose=0
if [ "${1:-}" = "-v" ]; then
  verbose=1
  shift
fi
tag=${1:-v1.12.1}

root=$(git rev-parse --show-toplevel)
work=$(mktemp -d)
old="$work/old"
cleanup() {
  git -C "$root" worktree remove --force "$old" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

git -C "$root" worktree add --detach "$old" "$tag" >/dev/null 2>&1

# Declaration lines: no indent or one tab (struct fields, interface methods,
# grouped consts), not comments or blank lines. An indented line is prefixed
# with the declaration it belongs to ("type T struct {", "const (" ...), so
# a field removed from one struct is not hidden by the same line in another.
# Runs of spaces and tabs are folded to one space, so gofmt realigning the
# fields of a struct is not reported as a change. A constant's value is
# dropped: it may change (rules: an exported const may change value), and so
# is a variable's starting value.
declarations() {
  awk '
    # go doc -all prints the package overview first, as unindented prose;
    # the declarations start at the first section heading.
    /^(CONSTANTS|VARIABLES|FUNCTIONS|TYPES)$/ { started = 1; next }
    !started { next }
    /^[ \t]*$/ { next }
    /^\t?\/\// { next }
    /^[^\t ]/ {
      line = $0; gsub(/[ \t]+/, " ", line); sub(/ $/, "", line)
      if (line ~ /[{(]$/) { owner = line } else if (line ~ /^[})]/) { owner = "" }
      # A constant may change value between releases (a count, a version);
      # its name and type are the API.
      if (line ~ /^const /) sub(/ = .*/, "", line)
      # The starting value of a variable is not the API either; its name and type
      # are. "var X = T{...}" keeps T, "var X T = v" keeps T, and
      # "var X = f(...)" keeps only the name.
      if (line ~ /^var [A-Za-z_]/) {
        if (match(line, / = [A-Za-z_][A-Za-z0-9_.]*\{/)) {
          line = substr(line, 1, RSTART + RLENGTH - 1) "...}"
        } else {
          sub(/ = .*/, "", line)
        }
      }
      if (line !~ /^[})]/) print line
      next
    }
    /^\t[^\t ]/ {
      line = $0; sub(/^\t/, "", line); gsub(/[ \t]+/, " ", line); sub(/ $/, "", line)
      if (line ~ /^\/\//) next
      if (owner ~ /^const \(/) sub(/ = .*/, "", line)
      print (owner != "" ? owner " :: " : "") line
    }
  '
}

# Prints "importpath<TAB>dir" for each public package of the tree in $1.
packages() {
  (cd "$1" && go list -f '{{.ImportPath}} {{.Name}}' ./... |
    awk '$2 != "main" && $1 !~ /\/internal(\/|$)/ {print $1}')
}

# accepted reports whether a removed line is a change listed in
# scripts/lib/sh/api-diff-accepted.txt whose replacement is in the checkout's API
# (the declarations file $2).
accepted_file="$root/scripts/lib/sh/api-diff-accepted.txt"
accepted() {
  [ -f "$accepted_file" ] || return 1
  local prefix replacement reason
  while IFS=$'\t' read -r prefix replacement reason; do
    case "$prefix" in ''|'#'*) continue ;; esac
    if [[ "$1" == "$prefix"* ]] && grep -qxF -- "$replacement" "$2"; then
      return 0
    fi
  done <"$accepted_file"
  return 1
}

fail=0
for pkg in $(packages "$root"); do
  rel=${pkg#github.com/amrshadid/go-dicom}
  rel=${rel#/}
  new_doc="$work/new.txt"
  old_doc="$work/old.txt"
  (cd "$root" && go doc -all "./$rel") 2>/dev/null | declarations | sort -u >"$new_doc" || true
  if [ ! -d "$old/$rel" ] || [ -z "$(ls "$old/$rel"/*.go 2>/dev/null)" ]; then
    # A package that is new since the tag: nothing can have been removed.
    [ "$verbose" = 1 ] && echo "ADDED package $pkg"
    continue
  fi
  (cd "$old" && go doc -all "./$rel") 2>/dev/null | declarations | sort -u >"$old_doc" || true
  while IFS= read -r line; do
    if accepted "[$pkg] $line" "$new_doc"; then
      [ "$verbose" = 1 ] && echo "ACCEPTED [$pkg] $line"
      continue
    fi
    echo "REMOVED/CHANGED [$pkg] $line"
    fail=1
  done < <(comm -23 "$old_doc" "$new_doc")
  if [ "$verbose" = 1 ]; then
    while IFS= read -r line; do
      echo "ADDED [$pkg] $line"
    done < <(comm -13 "$old_doc" "$new_doc")
  fi
done

if [ "$fail" = 1 ]; then
  echo "api-diff: the exported API lost or changed lines against $tag" >&2
  exit 1
fi
echo "api-diff: no removals or changes against $tag"
