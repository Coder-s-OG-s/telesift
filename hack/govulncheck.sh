#!/usr/bin/env bash
# Run govulncheck and print a Markdown summary of what it found.
#
# Usage: hack/govulncheck.sh [packages]   (default ./...)
#
# Exits 1 when a vulnerability is reachable from telesift's code, that is,
# govulncheck found a call path to the vulnerable function. Vulnerabilities
# in packages or modules telesift imports or requires but never calls are
# listed and do not fail the run. A govulncheck error (for example, the
# vulnerability database can't be reached) also fails the run, so a check
# that didn't happen never passes.
#
# Needs govulncheck and jq. CI appends the output to $GITHUB_STEP_SUMMARY.
set -euo pipefail

if [ "$#" -eq 0 ]; then
  set -- ./...
fi

out="$(mktemp)"
trap 'rm -f "$out"' EXIT

# With -format json, govulncheck exits 0 when it finds vulnerabilities and
# non-zero only when the scan itself fails.
govulncheck -format json "$@" >"$out"

# One row per vulnerability. A finding whose first frame names a function
# is reachable. Findings at package or module level are not.
rows="$(jq -rs '
  (map(select(.osv) | {key: .osv.id, value: (.osv.summary // "")}) | from_entries) as $summary
  | map(select(.finding) | .finding)
  | group_by(.osv)
  | map({
      id: .[0].osv,
      reachable: any(.[]; (.trace[0].function // "") != ""),
      module: .[0].trace[0].module,
      version: (.[0].trace[0].version // ""),
      fixed: (.[0].fixed_version // "none"),
      summary: ($summary[.[0].osv] // "")
    })
  | sort_by(.id)
  | .[]
  | [(if .reachable then "reachable" else "unreachable" end), .id, .module, .version, .fixed, (.summary | gsub("\\|"; "/"))]
  | @tsv
' "$out")"

table() {
  local kind="$1"
  echo "| ID | Module | Version | Fixed in | Summary |"
  echo "| --- | --- | --- | --- | --- |"
  printf '%s\n' "$rows" | awk -F '\t' -v kind="$kind" '
    $1 == kind {
      printf "| [%s](https://pkg.go.dev/vuln/%s) | %s | %s | %s | %s |\n", $2, $2, $3, $4, $5, $6
    }'
}

reachable=0
unreachable=0
if [ -n "$rows" ]; then
  reachable="$(printf '%s\n' "$rows" | awk -F '\t' '$1 == "reachable"' | wc -l | tr -d ' ')"
  unreachable="$(printf '%s\n' "$rows" | awk -F '\t' '$1 == "unreachable"' | wc -l | tr -d ' ')"
fi

echo "## Vulnerability check"
echo
if [ "$reachable" -eq 0 ]; then
  echo "No vulnerabilities reachable from telesift's code."
else
  echo "**${reachable} reachable from telesift's code.** Fix each one or track it in an issue."
  echo
  table reachable
fi
echo
if [ "$unreachable" -gt 0 ]; then
  echo "${unreachable} more in imported packages or required modules that telesift doesn't call. These don't fail the check."
  echo
  table unreachable
else
  echo "None in imported packages or required modules either."
fi

if [ "$reachable" -gt 0 ]; then
  exit 1
fi
