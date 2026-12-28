#!/bin/sh
set -eu

RELEASES_URL="https://github.com/meap/runecs/releases"
DOWNLOAD_URL="$RELEASES_URL/latest/download"
INSTALL_DIR="${RUNECS_INSTALL_DIR:-$HOME/.local/bin}"

fail() {
  echo "runecs: $1" >&2
  exit 1
}

detect_os() {
  os="$(uname -s)"
  case "$os" in
    Linux | Darwin) echo "$os" ;;
    *) fail "unsupported OS: $os, see $RELEASES_URL" ;;
  esac
}

detect_arch() {
  arch="$(uname -m)"
  case "$arch" in
    x86_64 | amd64) echo x86_64 ;;
    aarch64 | arm64) echo arm64 ;;
    armv7*) echo armv7 ;;
    armv6*) echo armv6 ;;
    i386 | i686) echo i386 ;;
    *) fail "unsupported architecture: $arch, see $RELEASES_URL" ;;
  esac
}

sha256_check() {
  if command -v sha256sum >/dev/null; then
    sha256sum -c -
  else
    shasum -a 256 -c -
  fi
}

verify_checksum() (
  cd "$1" &&
    checksum_entry="$(grep -E "^[0-9a-f]{64}  $2\$" checksums.txt)" &&
    echo "$checksum_entry" | sha256_check >/dev/null 2>&1
)

print_path_hint() {
  case ":$PATH:" in
    *":$INSTALL_DIR:"*) ;;
    *) echo "Add it to your PATH: export PATH=\"$INSTALL_DIR:\$PATH\"" ;;
  esac
}

main() {
  [ ! -d "$INSTALL_DIR/runecs" ] || fail "$INSTALL_DIR/runecs is a directory, remove it or set RUNECS_INSTALL_DIR"
  release_os="$(detect_os)"
  release_arch="$(detect_arch)"
  archive="runecs_${release_os}_${release_arch}.tar.gz"
  workdir="$(mktemp -d)"
  trap 'rm -rf "$workdir"' EXIT

  echo "Downloading $archive"
  curl -fsSL -o "$workdir/$archive" "$DOWNLOAD_URL/$archive"
  curl -fsSL -o "$workdir/checksums.txt" "$DOWNLOAD_URL/checksums.txt"
  verify_checksum "$workdir" "$archive" || fail "checksum verification failed for $archive"

  tar -xzf "$workdir/$archive" -C "$workdir" runecs
  mkdir -p "$INSTALL_DIR"
  install -m 755 "$workdir/runecs" "$INSTALL_DIR/runecs"

  echo "Installed runecs to $INSTALL_DIR/runecs"
  print_path_hint
}

main
