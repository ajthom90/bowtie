#!/usr/bin/env bash
# One version scheme for every CI build (docs/dev/versioning.md has the why).
#
#   Release tag vX.Y.Z     -> version X.Y.Z               release=true
#   Other v* tag (v1.2.3-rc.1) -> version 1.2.3-rc.1      release=false
#   Anything else (main, PRs, manual runs)
#                          -> version A.B.(C+1)-dev.<sha7> release=false
#      where A.B.C is the newest released heading in CHANGELOG.md, so a dev
#      build sorts after the release it builds on and before the next one.
#
# Outputs (to $GITHUB_OUTPUT when set, and to stdout):
#   version  the full version string, safe as a Docker tag and file label
#   numeric  X.Y.Z with no suffix (for formats that only take numbers);
#            empty for dev builds, so callers pick their own test numbering
#   release  true only for a vX.Y.Z tag; only then may "latest" move
#
# Inputs come from the GitHub Actions environment; SHA may be overridden
# (pull requests pass the head commit, not the test merge commit).
set -euo pipefail

ref_type="${GITHUB_REF_TYPE:-}"
ref_name="${GITHUB_REF_NAME:-}"
sha="${SHA:-${GITHUB_SHA:-}}"
changelog="${CHANGELOG:-$(dirname "$0")/../../CHANGELOG.md}"

semver='^v([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?$'

if [ "$ref_type" = "tag" ] && [[ "$ref_name" =~ $semver ]]; then
  numeric="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}"
  version="${ref_name#v}"
  if [ -z "${BASH_REMATCH[4]}" ]; then release=true; else release=false; fi
else
  last="$(sed -nE 's/^## \[([0-9]+\.[0-9]+\.[0-9]+)\].*/\1/p' "$changelog" | head -n 1)"
  if [ -z "$last" ]; then
    echo "version.sh: no released version heading in $changelog" >&2
    exit 1
  fi
  if [ -z "$sha" ]; then
    echo "version.sh: no commit SHA (set GITHUB_SHA or SHA)" >&2
    exit 1
  fi
  IFS=. read -r major minor patch <<<"$last"
  version="${major}.${minor}.$((patch + 1))-dev.${sha:0:7}"
  numeric=""
  release=false
fi

{
  echo "version=$version"
  echo "numeric=$numeric"
  echo "release=$release"
} | tee -a "${GITHUB_OUTPUT:-/dev/null}"
