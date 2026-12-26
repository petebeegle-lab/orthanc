#!/usr/bin/env bash
# Checks that the agent image's Go build cache spares a run from compiling
# orthanc's dependencies. `make agent-image` runs it inside the image, set up as
# the Job sets it up, from a checkout of orthanc and with an empty home.
#
# Usage: check-cache.sh [setup script]
set -euo pipefail

setup="${1:-/usr/local/lib/orthanc/setup.sh}"
module="$(go list -m)"

# Prints the dependencies that `go test` with the given flags would compile.
# -n prints the commands without running them, and leaves out what is cached.
# "main" is a test binary's generated main package.
to_compile() {
  local commands
  if ! commands="$(go test -n "$@" ./... 2>&1)"; then
    echo "check-cache: go test -n $* failed:" >&2
    tail -20 <<<"$commands" >&2
    return 1
  fi
  awk -v module="$module" '
    $1 ~ /\/compile$/ {
      for (i = 2; i < NF; i++) if ($i == "-p") pkg = $(i + 1)
      if (pkg != "main" && pkg != module && index(pkg, module "/") != 1) print pkg
    }' <<<"$commands" | sort -u
}

bash "$setup"

failed=0
for flags in "" "-race"; do
  name="go test${flags:+ $flags}"
  # An empty cache must list dependencies, or this check would pass by finding
  # nothing to match.
  empty="$(mktemp -d)"
  cold="$(GOCACHE="$empty" to_compile ${flags:+"$flags"})"
  rm -rf "$empty"
  if [ -z "$cold" ]; then
    echo "check-cache: $name lists no dependencies on an empty cache; this check no longer works" >&2
    exit 1
  fi
  warm="$(to_compile ${flags:+"$flags"})"
  if [ -n "$warm" ]; then
    echo "check-cache: $name would still compile $(wc -l <<<"$warm") of $(wc -l <<<"$cold") dependencies:" >&2
    head -20 <<<"$warm" >&2
    failed=1
  else
    echo "check-cache: $name finds all $(wc -l <<<"$cold") dependencies compiled"
  fi
done
exit "$failed"
