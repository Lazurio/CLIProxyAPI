#!/usr/bin/env bash
# The whole Go suite for lazurio-contract-tests, with one retry of failed
# packages (decided in HumanAndMachine-ai/Machines#1610, 28 Nov 14:11Z).
#
# 1. `go test ./... -count=1` with the default package parallelism.
# 2. If it fails, every package that failed runs once more with `-p 1`
#    (no parallel packages), so tests that only time out under the load of
#    the full run get a quiet second chance.
# 3. The job is green only if the second run passes. Both runs, the failed
#    packages and the failed tests are written to the job summary. Nothing is
#    skipped or disabled; a test red twice keeps the job red.
set -uo pipefail

summary="${GITHUB_STEP_SUMMARY:-/dev/null}"
first="$(mktemp)"; second="$(mktemp)"
trap 'rm -f "$first" "$second"' EXIT

failed_tests() { grep -E '^\s*--- FAIL: ' "$1" | sed -E 's/^\s*--- FAIL: ([^ ]+).*/\1/' | sort -u; }
# `FAIL <package> <time>` and `FAIL <package> [build failed]` / `[setup failed]`.
failed_packages() { sed -nE 's/^FAIL[[:space:]]+([^[:space:]]+)[[:space:]].*$/\1/p' "$1" | sort -u; }
list() { local any=0; while IFS= read -r x; do [ -n "$x" ] && { echo "- \`$x\`"; any=1; }; done; [ "$any" = 1 ] || echo "- (none named in the output)"; }
reason() { grep -E "^FAIL[[:space:]]+$1[[:space:]]" "$2" | grep -oE '\[(build|setup) failed\]' | head -n1; }

echo "## go test" >> "$summary"
go test ./... -count=1 2>&1 | tee "$first"
rc=${PIPESTATUS[0]}
if [ "$rc" -eq 0 ]; then
  echo "First run passed." >> "$summary"
  exit 0
fi

mapfile -t packages < <(failed_packages "$first")
{
  echo "First run failed in ${#packages[@]} package(s):"
  for p in "${packages[@]}"; do echo "- \`$p\` $(reason "$p" "$first")"; done
  echo; echo "Failed tests in the first run:"
  failed_tests "$first" | list
} >> "$summary"
if [ "${#packages[@]}" -eq 0 ]; then
  echo "No failed package could be read from the first run (build error?). Not retrying." >> "$summary"
  exit "$rc"
fi

echo "Retrying the failed package(s) once with -p 1." | tee -a "$summary"
go test -p 1 -count=1 "${packages[@]}" 2>&1 | tee "$second"
rc2=${PIPESTATUS[0]}
if [ "$rc2" -eq 0 ]; then
  echo "**Second run (\`-p 1\`) passed.** The job is green; the first-run failures above are flaky under load." >> "$summary"
  echo "::warning title=go test retried::First run failed in ${packages[*]}; the retry with -p 1 passed. See the job summary."
  exit 0
fi
mapfile -t still < <(failed_packages "$second")
{
  echo "**Second run (\`-p 1\`) failed too**, in ${#still[@]} package(s):"
  for p in "${still[@]}"; do echo "- \`$p\` $(reason "$p" "$second")"; done
  echo; echo "Failed tests in the second run:"
  failed_tests "$second" | list
} >> "$summary"
exit "$rc2"
