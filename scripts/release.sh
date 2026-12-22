#!/usr/bin/env bash
# Releases the version gopinfo.go names, unless its tag is already there: the
# tag and the GitHub release, on the commit CI has just passed on main. Raising
# the version in a pull request is therefore what makes a release.
#
#   GH_TOKEN=… GITHUB_REPOSITORY=owner/name GITHUB_SHA=… scripts/release.sh
set -euo pipefail
cd "$(dirname "$0")/.."
: "${GITHUB_REPOSITORY:?}" "${GITHUB_SHA:?}"

version="$(sed -n 's/^const Version = "\([0-9][0-9.]*\)"$/\1/p' gopinfo.go)"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "release: gopinfo.go names no version" >&2
  exit 1
fi
tag="v$version"

# 0 is a tag that is there, 2 one that is not, anything else a failed look
found=0
git ls-remote --exit-code origin "refs/tags/$tag" >/dev/null || found=$?
case "$found" in
  0)
    echo "release: $tag is already there"
    exit 0
    ;;
  2) ;;
  *)
    echo "release: cannot tell whether $tag is there" >&2
    exit 1
    ;;
esac

if ! grep -qF "## [$version] - " CHANGELOG.md; then
  echo "release: CHANGELOG.md has no section for $version" >&2
  exit 1
fi

gh release create "$tag" --repo "$GITHUB_REPOSITORY" --target "$GITHUB_SHA" --title "$tag" --generate-notes
