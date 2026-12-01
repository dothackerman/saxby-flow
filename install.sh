#!/bin/sh
set -eu

if [ "$#" -ne 0 ]; then
  echo 'install.sh takes no arguments' >&2
  exit 1
fi
system=$(uname -s)
machine=$(uname -m)
if [ "$system/$machine" != Linux/x86_64 ]; then
  echo "Unsupported system: $system/$machine. saxby-flow requires Linux on amd64." >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
binary=sxf_linux_amd64
gh release download -R dothackerman/saxby-flow -p "$binary" -p checksums.txt -D "$tmp"
if ! (
  cd "$tmp"
  awk -v name="$binary" '$2 == name || $2 == "*" name {print; count++} END {exit count != 1}' checksums.txt > binary.sha256 &&
    sha256sum --check --status binary.sha256
); then
  echo "Missing or incorrect checksum for $binary" >&2
  exit 1
fi
chmod +x "$tmp/$binary"
"$tmp/$binary" install
