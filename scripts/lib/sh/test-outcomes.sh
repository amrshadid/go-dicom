#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Records the outcome of every test CI runs, and names the tests that ran in
# no job: skipped everywhere they were tried, or never tried.
#
#   scripts/lib/sh/test-outcomes.sh install          in a job, after Go is set up
#   scripts/lib/sh/test-outcomes.sh report DIR       over every job's records
#
# A test that needs an outside tool skips where the tool is missing, which is
# right on a laptop. In CI it must run in at least one job, or it checks
# nothing while it looks like a pass: the video job failed on every run for a
# check that was never installed, and seven oracle tests skipped in every job,
# before this was written. The steps print what they print as before.
#
# install puts a go command first on the PATH that runs "go test" with -json,
# writes the events to OUTCOMES_DIR and prints the test output as go test
# would have, with the same exit status; every other go command is passed on
# as it is. report reads every DIR/**/*.json and lists each top-level test
# that passed in no job, with the last message it printed; with LIST_TESTS
# set it also lists, by go test -list, the tests no job started. Those not in
# scripts/lib/sh/skips-allowed.txt are the ones to explain.
#
# Needs: bash, jq; go for install.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

case "${1:-}" in
install)
  : "${GITHUB_ENV:?install runs in a GitHub Actions job}"
  real="$(command -v go)"
  bin="$RUNNER_TEMP/outcomes-bin"
  out="$RUNNER_TEMP/outcomes"
  mkdir -p "$bin" "$out"
  cat > "$bin/go" <<'EOF'
#!/usr/bin/env bash
# go, with every "go test" recorded (scripts/lib/sh/test-outcomes.sh).
set -uo pipefail
if [ "${1:-}" = test ] && [ -n "${OUTCOMES_DIR:-}" ]; then
  verbose=false
  for a in "$@"; do
    case "$a" in
      -json|-c|-fuzz=*|-list=*|-run=^\$) exec "$REAL_GO" "$@" ;;
      -v|-v=true) verbose=true ;;
    esac
  done
  shift
  file="$OUTCOMES_DIR/$$-$RANDOM$RANDOM.json"
  # -json reports every test as -v would; a step that did not ask for -v
  # gets the lines it would have had.
  if $verbose; then quiet='^$NEVER'; else quiet='^(=== (RUN|PAUSE|CONT|NAME)|[[:space:]]*--- (PASS|SKIP)|PASS$)'; fi
  "$REAL_GO" test -json "$@" | tee "$file" |
    jq --unbuffered -j 'select(.Action == "output" or .Action == "build-output") | .Output' |
    grep --line-buffered -Ev "$quiet"
  status=("${PIPESTATUS[@]}")
  exit "${status[0]}"
fi
exec "$REAL_GO" "$@"
EOF
  chmod +x "$bin/go"
  echo "REAL_GO=$real" >> "$GITHUB_ENV"
  echo "OUTCOMES_DIR=$out" >> "$GITHUB_ENV"
  echo "$bin" >> "$GITHUB_PATH"
  ;;
report)
  dir="${2:?usage: $0 report DIR}"
  allowed="$here/skips-allowed.txt"
  # One line per top-level test: package, name, pass or skip, and the skip
  # message (the output line the testing package prints before "--- SKIP").
  find "$dir" -name '*.json' -print0 | xargs -0 cat | jq -r '
    select(.Test != null and (.Test | contains("/") | not)) |
    if .Action == "pass" then [.Package, .Test, "pass", ""]
    elif .Action == "skip" then [.Package, .Test, "skip", ""]
    elif .Action == "output" and (.Output | test("^    [^ ].*_test\\.go:[0-9]+: ")) then [.Package, .Test, "msg", (.Output | rtrimstr("\n") | sub("^ +"; ""))]
    else empty end | @tsv' > "$dir/events.tsv"
  # Tests that passed somewhere; every other test seen is listed with the
  # last message it printed.
  awk -F'\t' '
    $3 == "pass" { passed[$1 "\t" $2] = 1 }
    $3 == "skip" { seen[$1 "\t" $2] = 1 }
    $3 == "msg"  { msg[$1 "\t" $2] = $4 }
    END {
      for (k in seen) if (!(k in passed)) print k "\t" msg[k]
    }' "$dir/events.tsv" | sed 's#^github.com/amrshadid/go-dicom/\{0,1\}#./#' | sort > "$dir/nowhere.tsv"
  # Tests that no job started at all: every top-level test of the module, by
  # go test -list on this runner, that has no event.
  if [ -n "${LIST_TESTS:-}" ]; then
    go test -list '^Test' ./... 2>/dev/null | awk '
      /^ok[ \t]/ { pkg = $2; for (i = 0; i < n; i++) print pkg "\t" names[i]; n = 0; next }
      /^Test/ { names[n++] = $1 }' | sed 's#^github.com/amrshadid/go-dicom/\{0,1\}#./#' | sort -u > "$dir/listed.tsv"
    cut -f1,2 "$dir/events.tsv" | sed 's#^github.com/amrshadid/go-dicom/\{0,1\}#./#' | sort -u > "$dir/started.tsv"
    comm -23 "$dir/listed.tsv" "$dir/started.tsv" | awk -F'\t' '{print $1 "\t" $2 "\tnever started in any job"}' >> "$dir/nowhere.tsv"
    sort -o "$dir/nowhere.tsv" "$dir/nowhere.tsv"
  fi
  total=$(wc -l < "$dir/nowhere.tsv" | tr -d ' ')
  # A test listed in skips-allowed.txt ("package test  reason") is one that
  # runs nowhere in CI on purpose.
  if [ -f "$allowed" ]; then
    grep -v '^#' "$allowed" | awk 'NF {print $1 "\t" $2}' | sort > "$dir/allowed.tsv"
  else
    : > "$dir/allowed.tsv"
  fi
  awk -F'\t' 'FILENAME == ARGV[1] { ok[$1 "\t" $2] = 1; next } !(($1 "\t" $2) in ok)' "$dir/allowed.tsv" "$dir/nowhere.tsv" > "$dir/unexplained.tsv"
  bad=$(wc -l < "$dir/unexplained.tsv" | tr -d ' ')
  echo "tests that ran in no job: $total; not in skips-allowed.txt: $bad"
  cat "$dir/unexplained.tsv"
  ;;
*)
  echo "usage: $0 install | report DIR" >&2
  exit 2
  ;;
esac
