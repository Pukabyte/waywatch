#!/bin/sh
# Prints the CHANGELOG.md section of one version (without its heading) for
# the GitHub release notes. Fails if the version has no section or it is
# empty, so a release is never published without notes.
# Usage: scripts/release-notes.sh 0.1.0-beta.1
set -eu
version=${1:?usage: release-notes.sh VERSION}
notes=$(awk -v v="$version" '
  index($0, "## [" v "]") == 1 { found = 1; next }
  found && /^## \[/ { exit }
  found { print }
' "$(dirname "$0")/../CHANGELOG.md")
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
  echo "CHANGELOG.md has no notes for version $version" >&2
  exit 1
fi
printf '%s\n' "$notes"
