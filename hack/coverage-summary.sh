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
# Deduplicate exact (file, start, end) blocks so repeated entries are not
# double-counted, and count a block as covered if any entry has hits > 0.
awk -v module="$module/" '
	NR == 1 { next }
	{
		sub(/\r$/, "")
		if ($0 == "") next
		hits = $NF + 0
		count = $(NF - 1) + 0
		key = $0
		sub(/[[:space:]]+[0-9]+[[:space:]]+[0-9]+[[:space:]]*$/, "", key)
		if (!(key in block_stmts)) {
			block_stmts[key] = count
			block_hit[key] = (hits > 0 ? 1 : 0)
		} else {
			if (block_stmts[key] != count) {
				printf "error: conflicting statement counts for %s (%d vs %d)\n", key, block_stmts[key], count > "/dev/stderr"
				failed = 1
				exit 1
			}
			if (hits > 0) block_hit[key] = 1
		}
	}
	END {
		if (failed) exit 1
		for (key in block_stmts) {
			file = key
			sub(/:[0-9]+\.[0-9]+,[0-9]+\.[0-9]+$/, "", file)
			pkg = file
			sub(/\/[^\/]*$/, "", pkg)
			sub("^" module, "", pkg)
			stmts[pkg] += block_stmts[key]
			if (block_hit[key]) covered[pkg] += block_stmts[key]
		}
		for (p in stmts) {
			pct = (stmts[p] > 0) ? (100 * covered[p] / stmts[p]) : 0
			printf "| `%s` | %d | %.1f%% |\n", p, stmts[p], pct
		}
	}
' "$profile" | sort
