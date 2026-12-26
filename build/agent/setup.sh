#!/usr/bin/env bash
# The default setup step of an agent run. It runs before Claude, holds no
# token, and runs in the clone with HOME=/home/agent, the same home Claude
# gets. Replace or extend it in a repo image built FROM orthanc-agent.
# See docs/decisions.md, "A setup step downloads dependencies".
set -euo pipefail

export HOME="${HOME:-/home/agent}"

# Copies the image's compiled Go dependencies into Go's build cache. The home is
# an empty volume at the start of a run, so the image can't put them there. A
# run works without them, only slower, so no failure here is fatal.
copy_go_build_cache() {
  local seed="${ORTHANC_GO_CACHE_SEED:-/usr/local/share/orthanc/go-build}" cache
  if [ ! -d "$seed" ]; then
    echo "setup: no Go build cache at $seed; Go will compile the dependencies"
    return
  fi
  # Not cp -a: Go deletes entries whose timestamps are over 5 days old, and the
  # image may be older than that.
  if cache="$(go env GOCACHE)" && mkdir -p "$cache" && cp -r "$seed/." "$cache/"; then
    echo "setup: copied the Go build cache from $seed"
  else
    echo "setup: copying the Go build cache failed; Go will compile what is missing"
  fi
}

# Dependencies: warm the build and module caches for Go repos.
if [ -f go.mod ]; then
  copy_go_build_cache
  go mod download
  echo "setup: go mod download done"
fi
