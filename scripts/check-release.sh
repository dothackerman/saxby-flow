#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
  echo 'Usage: scripts/check-release.sh <version>' >&2
  exit 1
fi
version=${1#v}
upstream=$(git rev-parse --abbrev-ref --symbolic-full-name '@{upstream}') || {
  echo 'Push this branch and set its upstream before tagging.' >&2
  exit 1
}
branch=$(git symbolic-ref --short HEAD)
git fetch --quiet "$(git config --get "branch.$branch.remote")"
if ! git merge-base --is-ancestor HEAD "$upstream"; then
  echo "Push the local commits to $upstream before tagging." >&2
  exit 1
fi
if ! git show HEAD:CHANGELOG.md | awk -v version="$version" '$1 == "##" && $2 == "[" version "]" {found=1} END {exit !found}'; then
  echo "Add and commit a CHANGELOG.md entry for [$version] before tagging." >&2
  exit 1
fi
echo "Checks passed for v$version."
