#!/usr/bin/env bash
# Checks test coverage per layer from a Go coverage profile.
#
# Usage: scripts/check-coverage.sh <unit|integration> <coverage profile>
#
# Layers are defined by file patterns, not by a list of services, so a new
# service that follows the project conventions is included automatically:
#   unit         every non-generated file except repositories and storage
#                (business logic, gRPC servers and clients, GraphQL gateway)
#   integration  repositories and storage adapters only (they need a real
#                Postgres / Elasticsearch / S3)
#
# Each layer must reach MIN_TOTAL overall and MIN_PACKAGE in every package, so a
# new service without tests cannot hide behind the coverage of the others.
#
# Run it locally the same way CI does:
#   go test -coverprofile=unit.out ./... && scripts/check-coverage.sh unit unit.out
#   go test -tags integration -coverprofile=int.out ./... && scripts/check-coverage.sh integration int.out
set -euo pipefail

# Thresholds in percent; they can be overridden with environment variables
MIN_TOTAL="${MIN_TOTAL:-75}"
MIN_PACKAGE="${MIN_PACKAGE:-60}"

# Code that is not ours to test: generated code (protoc, gqlgen), entry points
# that only wire things together, scripts and test helpers
EXCLUDE='/pb/|/cmd/|/scripts/|/internal/testutil/|generated[.]go:|models_gen[.]go:'

# Adapters to external systems: repository.go, *repository*.go, *storage*.go or a
# repository/ folder
REPOSITORY='/repository/|/[^/]*(repository|storage)[^/]*[.]go:'

layer="${1:?usage: $0 <unit|integration> <coverage profile>}"
profile="${2:?usage: $0 <unit|integration> <coverage profile>}"

case "$layer" in
  unit) select_repos=0 ;;
  integration) select_repos=1 ;;
  *) echo "unknown layer '$layer' (use unit or integration)" >&2; exit 2 ;;
esac

# Profile lines: <file>:<start>,<end> <statements> <hit count>
report=$(awk -v exclude="$EXCLUDE" -v repo="$REPOSITORY" -v select_repos="$select_repos" '
  NR == 1 { next } # "mode: ..." header
  $1 ~ exclude { next }
  {
    is_repo = ($1 ~ repo) ? 1 : 0
    if (is_repo != select_repos) next

    file = $1; sub(/:.*/, "", file)
    pkg = file; sub(/\/[^\/]*$/, "", pkg); sub(/^.*mini-ecommerce\//, "", pkg)
    # The same block can appear more than once; count it once, covered if any hit
    key = $1
    if (!(key in stmts)) { stmts[key] = $2; block_pkg[key] = pkg }
    if ($3 > 0) covered[key] = 1
  }
  END {
    for (key in stmts) {
      p = block_pkg[key]
      total[p] += stmts[key]; all += stmts[key]
      if (key in covered) { hit[p] += stmts[key]; all_hit += stmts[key] }
    }
    for (p in total) printf "%s %.1f\n", p, 100 * hit[p] / total[p]
    if (all > 0) printf "TOTAL %.1f\n", 100 * all_hit / all
  }
' "$profile" | sort)

if [ -z "$report" ]; then
  echo "::error::No code found for the $layer layer in $profile"
  exit 1
fi

failed=0
summary="### Coverage: $layer layer\n\n| Package | Coverage | Minimum |\n|---|---|---|\n"
while read -r pkg pct; do
  if [ "$pkg" = "TOTAL" ]; then
    min="$MIN_TOTAL"; label="**Total**"
  else
    min="$MIN_PACKAGE"; label="\`$pkg\`"
  fi
  if awk -v p="$pct" -v m="$min" 'BEGIN { exit !(p < m) }'; then
    status="❌"; failed=1
    echo "::error::Coverage of ${pkg} (${layer} layer) is ${pct}%, below the minimum of ${min}%"
  else
    status="✅"
  fi
  printf '%-10s %-28s %6s%%  (min %s%%)\n' "$status" "$pkg" "$pct" "$min"
  summary+="| $label | $status $pct% | $min% |\n"
done <<< "$report"

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  printf "%b" "$summary" >> "$GITHUB_STEP_SUMMARY"
fi

exit "$failed"
