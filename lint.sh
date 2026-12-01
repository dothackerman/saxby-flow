#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

binary=bin/custom-gcl
version=$(sed -n 's/^version: *//p' .custom-gcl.yml)

if [[ ! -x $binary || -n $(find .custom-gcl.yml lint -newer "$binary" -print -quit) ]]; then
  echo "lint.sh: building $binary with golangci-lint $version"
  go run "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$version" custom
fi

modules=(. lint/*/)

if [[ ${1:-} != --check ]]; then
  for module in "${modules[@]}"; do
    (cd "$module" && "$OLDPWD/$binary" fmt ./...)
  done
fi

status=0
if git grep -nE --untracked '//[/ ]*nolint( |:|$)' -- '*.go'; then
  echo "lint.sh: nolint directives are not allowed: fix the finding instead"
  status=1
fi
for module in "${modules[@]}"; do
  (cd "$module" && "$OLDPWD/$binary" run ./...) || status=1
done
exit "$status"
