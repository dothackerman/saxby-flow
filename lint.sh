#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

shared=$(git rev-parse --path-format=absolute --git-common-dir)
recipe=$(find .custom-gcl.yml lint -type f | LC_ALL=C sort | xargs cat | sha256sum | cut -c1-12)
binary=$shared/custom-gcl-$recipe
version=$(sed -n 's/^version: *//p' .custom-gcl.yml)

if [[ ! -x $binary ]]; then
  echo "lint.sh: building $binary with golangci-lint $version"
  rm -f "$shared"/custom-gcl-*
  go run "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$version" custom --destination "$shared" --name "custom-gcl-$recipe"
fi

modules=(. lint/*/)

if [[ ${1:-} != --check ]]; then
  for module in "${modules[@]}"; do
    (cd "$module" && "$binary" fmt ./...)
  done
fi

status=0
if git grep -nE --untracked '//[/ ]*nolint( |:|$)' -- '*.go'; then
  echo "lint.sh: nolint directives are not allowed: fix the finding instead"
  status=1
fi
for module in "${modules[@]}"; do
  (cd "$module" && "$binary" run ./...) || status=1
done
exit "$status"
