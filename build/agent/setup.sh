#!/usr/bin/env bash
# The default setup step of an agent run. It runs before Claude, holds no
# token, and runs in the clone with HOME=/home/agent, the same home Claude
# gets. Replace or extend it in a repo image built FROM orthanc-agent.
# See docs/decisions.md, "A setup step installs shared skills and dependencies".
set -euo pipefail

: "${POCOCK_SKILLS_REF:?set in the image}"
: "${POCOCK_SKILLS_SHA256:?set in the image}"
HOME="${HOME:-/home/agent}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Skills: a pinned commit, so only a reviewed bump changes what enters the
# agent's context. The checksum guards the download.
tarball="$work/skills.tar.gz"
curl --fail --silent --show-error --location --retry 3 --max-time 120 \
  --output "$tarball" \
  "https://codeload.github.com/mattpocock/skills/tar.gz/${POCOCK_SKILLS_REF}"
echo "${POCOCK_SKILLS_SHA256}  ${tarball}" | sha256sum --check --status \
  || { echo "setup: mattpocock/skills checksum mismatch" >&2; exit 1; }
mkdir "$work/src"
tar --extract --gzip --file "$tarball" --directory "$work/src" --strip-components=1

# Install the stable buckets; in-progress skills are left out.
dest="$HOME/.claude/skills"
mkdir -p "$dest"
count=0
for bucket in engineering productivity misc; do
  for skill in "$work"/src/skills/"$bucket"/*/; do
    [ -f "${skill}SKILL.md" ] || continue
    rm -rf "${dest:?}/$(basename "$skill")"
    cp -R "$skill" "$dest/"
    count=$((count + 1))
  done
done
echo "setup: installed $count skills from mattpocock/skills@${POCOCK_SKILLS_REF}"

# Dependencies: warm the module cache for Go repos.
if [ -f go.mod ]; then
  go mod download
  echo "setup: go mod download done"
fi
