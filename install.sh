#!/bin/sh
set -eu

if [ "$#" -ne 0 ]; then
  echo 'install.sh takes no arguments' >&2
  exit 1
fi
system=$(uname -s)
machine=$(uname -m)
case "$system/$machine" in
  Linux/x86_64) binary=sxf_linux_amd64 ;;
  Darwin/x86_64) binary=sxf_darwin_amd64 ;;
  Darwin/arm64) binary=sxf_darwin_arm64 ;;
  *)
    echo "Unsupported system: $system/$machine. saxby-flow requires Linux on amd64, or macOS on Apple silicon or Intel." >&2
    exit 1
    ;;
esac
if command -v sha256sum > /dev/null; then
  sha256check='sha256sum --check --status'
else
  sha256check='shasum -a 256 --check --status'
fi

tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
gh release download -R dothackerman/saxby-flow -p "$binary" -p checksums.txt -D "$tmp"
if ! (
  cd "$tmp"
  awk -v name="$binary" '$2 == name || $2 == "*" name {print; count++} END {exit count != 1}' checksums.txt > binary.sha256 &&
    $sha256check binary.sha256
); then
  echo "Missing or incorrect checksum for $binary" >&2
  exit 1
fi
chmod +x "$tmp/$binary"
"$tmp/$binary" install
