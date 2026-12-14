#!/bin/sh
set -eu

tmp=
staging=
modify_path=ask
repo_options=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --no-modify-path) modify_path=no ;;
    --yes|--no-input) repo_options="$repo_options $1" ;;
    --upgrade) ;; # The installer always upgrades a checkout at its root.
    *) echo 'Usage: install.sh [--no-modify-path] [--upgrade] [--yes | --no-input]' >&2; exit 1 ;;
  esac
  shift
done
case " $repo_options " in
  *' --yes '*|*' --no-input '*) modify_path=no ;;
esac
system=$(uname -s)
machine=$(uname -m)
case "$system/$machine" in
  Linux/x86_64) binary=sxf_linux_amd64; data=${XDG_DATA_HOME:-"$HOME/.local/share"} ;;
  Darwin/x86_64) binary=sxf_darwin_amd64; data="$HOME/Library/Application Support" ;;
  Darwin/arm64) binary=sxf_darwin_arm64; data="$HOME/Library/Application Support" ;;
  *)
    echo "Unsupported system: $system/$machine. saxby-flow requires Linux on amd64, or macOS on Apple silicon or Intel." >&2
    exit 1 ;;
esac
version=$(gh release view -R dothackerman/saxby-flow --json tagName --jq .tagName)
case "$version" in
  ''|-*|*[!a-zA-Z0-9._-]*|.|..) echo 'Invalid release tag' >&2; exit 1 ;;
esac
release_dir="$data/sxf/releases/$version"
program="$release_dir/$binary"
bin_dir="$HOME/.local/bin"
if [ ! -x "$program" ]; then
  if command -v sha256sum > /dev/null; then
    sha256check='sha256sum --check --status'
  else
    sha256check='shasum -a 256 --check --status'
  fi
  tmp=$(mktemp -d)
  trap 'rm -rf -- "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  gh release download "$version" -R dothackerman/saxby-flow -p "$binary" -p checksums.txt -D "$tmp"
  if ! (
    cd "$tmp"
    awk -v name="$binary" '$2 == name || $2 == "*" name {print; count++} END {exit count != 1}' checksums.txt > binary.sha256 &&
      $sha256check binary.sha256
  ); then
    echo "Missing or incorrect checksum for $binary" >&2
    exit 1
  fi
  mkdir -p "$release_dir"
  staging=$(mktemp "$release_dir/.sxf.XXXXXX")
  trap 'rm -f -- "$staging"; rm -rf -- "$tmp"' EXIT
  cp "$tmp/$binary" "$staging"
  chmod 755 "$staging"
  # Do not replace a version another installer already published.
  if ! ln "$staging" "$program" 2>/dev/null; then
    [ -x "$program" ] || { echo "Cannot install $program" >&2; exit 1; }
  fi
  rm -f -- "$staging"
fi
mkdir -p "$bin_dir"
if [ "$(readlink "$bin_dir/sxf" 2>/dev/null || :)" = "$program" ]; then
  echo "$version is already installed at $bin_dir/sxf"
else
  link=$(mktemp "$bin_dir/.sxf.XXXXXX")
  trap 'rm -f -- "$link" ${staging:+"$staging"}; if [ -n "${tmp-}" ]; then rm -rf -- "$tmp"; fi' EXIT
  rm -f -- "$link"
  ln -s "$program" "$link"
  mv -f "$link" "$bin_dir/sxf"
  echo "Installed $version at $bin_dir/sxf"
fi
if root=$(git rev-parse --show-toplevel 2>/dev/null) && [ "$root" = "$(pwd -P)" ]; then
  # Options are fixed strings accepted above and contain no shell metacharacters.
  # shellcheck disable=SC2086
  "$program" install --upgrade $repo_options
fi
case ":$PATH:" in
  *":$bin_dir:"*) exit 0 ;;
esac
instruction='export PATH="$HOME/.local/bin:$PATH"'
if [ "$modify_path" = ask ] && [ -t 2 ] && [ -r /dev/tty ] && [ -w /dev/tty ]; then
  case "${SHELL-}" in
    */zsh) profile="$HOME/.zshrc" ;;
    */bash) profile="$HOME/.bashrc" ;;
    *) profile="$HOME/.profile" ;;
  esac
  if [ -f "$profile" ] && grep -Fqx "$instruction" "$profile"; then
    printf 'To use sxf in this shell, run: %s\n' "$instruction"
    exit 0
  fi
  printf 'Add %s to %s? [y/N] ' "$instruction" "$profile" > /dev/tty
  answer=
  IFS= read -r answer < /dev/tty || :
  case "$answer" in
    y|Y|yes|YES)
      if ! [ -f "$profile" ] || ! grep -Fqx "$instruction" "$profile"; then
        printf '\n%s\n' "$instruction" >> "$profile"
      fi
      echo "Added PATH setup to $profile"
      exit 0 ;;
  esac
fi
printf 'Add this to your shell profile to use sxf: %s\n' "$instruction"
