#!/usr/bin/env bash
# The default setup step of an agent run. It runs before Claude, holds no
# token, and runs in the clone with HOME=/home/agent, the same home Claude
# gets. Replace or extend it in a repo image built FROM orthanc-agent.
# See docs/decisions.md, "A setup step downloads dependencies".
set -euo pipefail

HOME="${HOME:-/home/agent}"

# Dependencies: warm the module cache for Go repos.
if [ -f go.mod ]; then
  go mod download
  echo "setup: go mod download done"
fi
