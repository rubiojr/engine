#!/usr/bin/env bash
# Copyright (c) the go-webengine/engine authors.
# SPDX-License-Identifier: BSD-3-Clause
#
# Fuzz every fuzz target of the module for a fixed time, with `go test -fuzz`
# and nothing else. `go test -fuzz` takes one target of one package at a time,
# so this finds the targets, runs each one, keeps a log per target and gives
# every run a verdict:
#
#   PASS      go test exited 0 and its log shows inputs were executed
#   CRASH     the log says "Failing input written to ...": a crasher was found
#   DEADLINE  go test exited non-zero with the fuzzing engine's own
#             "context deadline exceeded" line and wrote no failing input: a
#             worker did not wind down within -fuzztime, and nothing was found
#   TIMEOUT   go test was still running FUZZ_GRACE_SECONDS after -fuzztime,
#             and was killed with its workers
#   NOTRUN    go test exited 0 and no input was executed
#   FAIL      any other non-zero exit
#
# The targets are not listed here: `go test -list '^Fuzz'` names them, package
# by package, so a new target is fuzzed without anyone adding it.
#
# Exit status: 0 when every target is a PASS or a DEADLINE, 1 when one is a
# CRASH, FAIL, TIMEOUT or NOTRUN, 2 when the run could not be made (a package
# whose tests do not build, no target at all). A CRASH is looked for first: a
# target that writes a failing input and then reaches the deadline is a CRASH.
#
# Environment:
#   FUZZ_SECONDS        -fuzztime of each target, in seconds (default 180)
#   FUZZ_JOBS           targets fuzzed at the same time (default 2)
#   FUZZ_PARALLEL       -parallel of each target, its worker count (default 2)
#   FUZZ_GRACE_SECONDS  seconds past -fuzztime before go test is killed (default 180)
#   FUZZ_LOGS           directory of the per-target logs (default fuzz-logs)
set -uo pipefail

FUZZ_SECONDS="${FUZZ_SECONDS:-180}"
FUZZ_JOBS="${FUZZ_JOBS:-2}"
FUZZ_PARALLEL="${FUZZ_PARALLEL:-2}"
FUZZ_GRACE_SECONDS="${FUZZ_GRACE_SECONDS:-180}"
FUZZ_LOGS="${FUZZ_LOGS:-fuzz-logs}"

export GOWORK=off

module=$(go list -m) || { echo "fuzz: cannot read the module"; exit 2; }
packages=$(go list ./...) || { echo "fuzz: cannot list the packages"; exit 2; }

# One "package target" pair per line.
targets=""
for pkg in $packages; do
  if ! listed=$(go test -list '^Fuzz' "$pkg" 2>&1); then
    echo "$listed"
    echo "fuzz: cannot list the fuzz targets of $pkg"
    exit 2
  fi
  for name in $(printf '%s\n' "$listed" | grep -E '^Fuzz[A-Za-z0-9_]*$'); do
    targets="${targets}${pkg} ${name}"$'\n'
  done
done
if [ -z "$targets" ]; then
  echo "fuzz: no fuzz target found"
  exit 2
fi

mkdir -p "$FUZZ_LOGS"
verdicts=$(mktemp -d)
trap 'rm -rf "$verdicts"' EXIT

# fuzz_one PACKAGE TARGET fuzzes one target and writes its verdict line.
fuzz_one() {
  local pkg=$1 name=$2 rel log start rc verdict note
  rel=${pkg#"$module"}
  rel=${rel#/}
  rel=${rel//\//-}
  log="$FUZZ_LOGS/${rel:-root}-$name.log"
  start=$(date +%s)
  timeout --kill-after=10 "$((FUZZ_SECONDS + FUZZ_GRACE_SECONDS))" \
    go test -run='^$' -fuzz="^${name}\$" -fuzztime="${FUZZ_SECONDS}s" -parallel="$FUZZ_PARALLEL" "$pkg" >"$log" 2>&1
  rc=$?
  note="exit status $rc; log $log"
  if grep -q 'Failing input written to ' "$log"; then
    verdict=CRASH
    note="$(grep -o 'Failing input written to [^ ]*' "$log" | head -1); log $log"
  elif [ "$rc" -eq 124 ] || [ "$rc" -eq 137 ]; then
    verdict=TIMEOUT
  elif [ "$rc" -eq 0 ]; then
    if grep -Eq '^fuzz: elapsed: .*execs: [1-9][0-9]*' "$log"; then
      verdict=PASS
      note=""
    else
      verdict=NOTRUN
    fi
  elif grep -Eq '^[[:blank:]]*fuzzing process hung or terminated unexpectedly: context deadline exceeded[[:blank:]]*$' "$log"; then
    verdict=DEADLINE
  else
    verdict=FAIL
  fi
  printf '%-8s %s %s %ss %s\n' "$verdict" "$pkg" "$name" "$(($(date +%s) - start))" "$note" >"$verdicts/$rel-$name"
}

running=0
while read -r pkg name; do
  [ -n "$pkg" ] || continue
  fuzz_one "$pkg" "$name" &
  running=$((running + 1))
  if [ "$running" -ge "$FUZZ_JOBS" ]; then
    wait -n
    running=$((running - 1))
  fi
done <<<"$targets"
wait

summary=$(cat "$verdicts"/*)
printf '%s\n' "$summary"
count() { printf '%s\n' "$summary" | grep -c "^$1 " || true; }
total=$(printf '%s\n' "$summary" | grep -c .)
wanted=$(printf '%s' "$targets" | grep -c .)
bad=$(($(count CRASH) + $(count FAIL) + $(count TIMEOUT) + $(count NOTRUN)))
echo "$total targets: $(count PASS) PASS, $(count FAIL) FAIL, $(count CRASH) CRASH, $(count DEADLINE) DEADLINE, $(count TIMEOUT) TIMEOUT, $(count NOTRUN) NOTRUN"
if [ "$total" -ne "$wanted" ]; then
  echo "fuzz: $wanted targets were found and $total have a verdict"
  exit 1
fi
if [ "$bad" -ne 0 ]; then
  # The logs of what went wrong, in the job's own output.
  printf '%s\n' "$summary" | grep -Ev '^(PASS|DEADLINE) ' | grep -o 'log [^ ]*$' | while read -r _ log; do
    echo "::group::$log"
    tail -n 60 "$log"
    echo "::endgroup::"
  done
  exit 1
fi
exit 0
