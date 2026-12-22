#!/bin/sh
set -eu

repo="MohamedElashri/nida"
version="${NIDA_VERSION:-latest}"
system_install="${NIDA_INSTALL_SYSTEM:-0}"

default_install_dir() {
  if [ "$system_install" = "1" ] || [ "$system_install" = "true" ]; then
    printf '%s\n' "/usr/local/bin"
    return
  fi
  if [ -n "${XDG_BIN_HOME:-}" ]; then
    printf '%s\n' "$XDG_BIN_HOME"
    return
  fi
  if [ -n "${HOME:-}" ]; then
    printf '%s\n' "$HOME/.local/bin"
    return
  fi
  echo "nida install: HOME is not set; set NIDA_INSTALL_DIR to a writable directory" >&2
  exit 1
}

install_dir="${NIDA_INSTALL_DIR:-$(default_install_dir)}"
case "$install_dir" in
  /*) install_root="$install_dir" ;;
  *) install_root="$(pwd)/$install_dir" ;;
esac

need() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "nida install: missing required command: $1" >&2
    exit 1
  fi
}

need curl
need sed
need head
need mktemp
need tar
need uname
need awk
need install
need mkdir
need mv
need rm
need rmdir

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256; }
else
  echo "nida install: sha256sum or shasum is required to verify the archive" >&2
  exit 1
fi

download() {
  curl -q --proto '=https' --proto-redir '=https' -fsSL "$@"
}

os="$(uname -s)"
arch="$(uname -m)"

case "$os" in
  Linux) os="linux" ;;
  Darwin) os="darwin" ;;
  *)
    echo "nida install: unsupported operating system: $os" >&2
    exit 1
    ;;
esac

case "$arch" in
  x86_64|amd64) arch="x86_64" ;;
  arm64|aarch64) arch="arm64" ;;
  *)
    echo "nida install: unsupported CPU architecture: $arch" >&2
    exit 1
    ;;
esac

if [ "$version" = "latest" ]; then
  release="$(download "https://api.github.com/repos/${repo}/releases/latest")"
  version="$(printf '%s\n' "$release" | sed -n 's/.*"tag_name":[[:space:]]*"\(v[^"]*\)".*/\1/p' | head -n 1)"
  if [ -z "$version" ]; then
    echo "nida install: could not resolve latest release" >&2
    exit 1
  fi
  case "$version" in
    *-*)
      echo "nida install: latest release has a prerelease tag; set NIDA_VERSION explicitly to install it" >&2
      exit 1
      ;;
  esac
fi

case "$version" in
  v*) tag="$version" ;;
  *) tag="v$version" ;;
esac

if ! printf '%s\n' "$tag" | LC_ALL=C awk '
  NR == 1 && /^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$/ { valid = 1 }
  END { exit !(NR == 1 && valid) }
'; then
  echo "nida install: expected a release version like v0.8.11 or v0.8.11-rc.1" >&2
  exit 1
fi

plain_version="${tag#v}"
archive="nida_${plain_version}_${os}_${arch}.tar.gz"
base_url="https://github.com/${repo}/releases/download/${tag}"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/nida-install.XXXXXXXX")"
install_stage=
use_sudo=0

run_install() {
  if [ "$use_sudo" = "1" ]; then
    sudo "$@"
  else
    "$@"
  fi
}

cleanup() {
  if [ -n "$install_stage" ]; then
    run_install rm -f "$install_stage/nida" || :
    run_install rmdir "$install_stage" || :
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir "$tmp/extract"

echo "nida install: downloading ${archive}"
download "$base_url/$archive" -o "$tmp/$archive"

echo "nida install: verifying checksum"
download "$base_url/checksums.txt" -o "$tmp/checksums.txt"
if ! expected="$(LC_ALL=C awk -v archive="$archive" '
  $2 == archive { matches++; hash = $1 }
  END {
    if (matches != 1 || length(hash) != 64 || hash !~ /^[0-9a-fA-F]+$/) exit 1
    print tolower(hash)
  }
' "$tmp/checksums.txt")"; then
  echo "nida install: expected one valid SHA-256 checksum for ${archive}" >&2
  exit 1
fi

actual="$(sha256 < "$tmp/$archive")"
if [ "${actual%% *}" != "$expected" ]; then
  echo "nida install: checksum mismatch" >&2
  exit 1
fi

tar -xzf "$tmp/$archive" -C "$tmp/extract" nida
if [ ! -f "$tmp/extract/nida" ] || [ -L "$tmp/extract/nida" ]; then
  echo "nida install: archive did not contain a nida binary" >&2
  exit 1
fi

if { [ "$system_install" = "1" ] || [ "$system_install" = "true" ]; } && [ ! -w "$install_root" ]; then
  if ! command -v sudo >/dev/null 2>&1; then
    echo "nida install: ${install_dir} is not writable and sudo is not available" >&2
    exit 1
  fi
  need chmod
  use_sudo=1
fi

run_install mkdir -p "$install_root"
if [ -d "$install_root/nida" ]; then
  echo "nida install: ${install_dir}/nida is a directory" >&2
  exit 1
fi

# Stage on the destination filesystem so promotion is a single rename.
install_stage="$(run_install mktemp -d "$install_root/.nida-install.XXXXXXXX")"
run_install install -m 0755 "$tmp/extract/nida" "$install_stage/nida"
if [ "$use_sudo" = "1" ]; then
  # Let the caller run the staged binary without granting it elevated privileges.
  run_install chmod 0711 "$install_stage"
fi
if ! installed_version="$("$install_stage/nida" version)"; then
  echo "nida install: staged binary could not run" >&2
  exit 1
fi
if [ "$installed_version" != "nida version $plain_version" ]; then
  echo "nida install: staged binary did not report version ${plain_version}" >&2
  exit 1
fi
run_install mv -f "$install_stage/nida" "$install_root/"

echo "nida install: installed to ${install_dir}/nida"
case ":${PATH:-}:" in
  *:"$install_dir":*) ;;
  *)
    echo "nida install: add ${install_dir} to PATH to run nida from any shell" >&2
    ;;
esac
printf '%s\n' "$installed_version"
