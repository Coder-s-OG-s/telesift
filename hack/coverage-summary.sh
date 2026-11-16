#!/usr/bin/env bash
# Print a Markdown coverage summary (total, then per package) from a Go
# coverage profile.
#
# Usage: hack/coverage-summary.sh coverage.out
#
# CI appends the output to $GITHUB_STEP_SUMMARY so it shows on the job's
# summary page. Run it locally after `go test -coverprofile=coverage.out ./...`.
set -euo pipefail

profile="${1:?usage: $0 <coverage profile>}"
module="$(go list -m)"
total="$(go tool cover -func="$profile" | awk '/^total:/ {print $NF}')"

echo "## Test coverage: ${total}"
echo
echo "| Package | Statements | Coverage |"
echo "| --- | ---: | ---: |"

# Each profile line after the "mode:" header is
#   <file>:<start>,<end> <statements> <hit count>
# Sum statements per package, counting those with a non-zero hit count.
awk -v module="$module/" '
	NR == 1 { next }
	{
		file = $1
		sub(/:.*/, "", file)
		pkg = file
		sub(/\/[^\/]*$/, "", pkg)
		sub("^" module, "", pkg)
		stmts[pkg] += $2
		if ($3 > 0) covered[pkg] += $2
	}
	END {
		for (p in stmts) {
			printf "| `%s` | %d | %.1f%% |\n", p, stmts[p], 100 * covered[p] / stmts[p]
		}
	}
' "$profile" | sort
