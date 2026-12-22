#!/bin/sh
set -eu

if [ "$#" -gt 1 ]; then
  echo "usage: sh scripts/test-install.sh [goreleaser-dist]" >&2
  exit 1
fi
dist=
if [ "$#" -eq 1 ]; then
  dist="$(CDPATH='' cd "$1" && pwd)"
fi

installer="$(CDPATH='' cd "$(dirname "$0")/.." && pwd)/docs/static/install.sh"
fixture="$(mktemp -d "${TMPDIR:-/tmp}/nida-install-test.XXXXXXXX")"
trap 'rm -rf "$fixture"' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$fixture/tools" "$fixture/package" "$fixture/previous install"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "install smoke test requires Linux or macOS" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=x86_64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) echo "install smoke test requires x86_64 or arm64" >&2; exit 1 ;;
esac

# Serve fixture assets without accessing GitHub.
cat > "$fixture/tools/curl" <<'EOF'
#!/bin/sh
set -eu
asset=
output=
while [ "$#" -gt 0 ]; do
  case "$1" in
    https://api.github.com/*/releases/latest)
      printf '%s\n' '{"tag_name":"v0.8.12-rc.1"}'
      exit 0
      ;;
    https://github.com/*/releases/download/*) asset="${1##*/}" ;;
    -o) shift; output="$1" ;;
  esac
  shift
done
test -n "$asset" && test -n "$output"
cp "$INSTALL_TEST_ASSETS/$asset" "$output"
EOF
chmod +x "$fixture/tools/curl"

printf '%s\n' '#!/bin/sh' 'echo "nida version 0.8.11"' > "$fixture/previous install/nida"
chmod +x "$fixture/previous install/nida"

version=0.8.12-rc.1
archive="nida_${version}_${os}_${arch}.tar.gz"
package() {
  printf '%s\n' '#!/bin/sh' "$1" > "$fixture/package/nida"
  chmod +x "$fixture/package/nida"
  tar -czf "$fixture/$archive" -C "$fixture/package" nida
  (
    cd "$fixture"
    if command -v sha256sum >/dev/null 2>&1; then
      sha256sum "$archive" >checksums.txt
    else
      shasum -a 256 "$archive" >checksums.txt
    fi
  )
}

run_installer() (
  cd "$fixture"
  INSTALL_TEST_ASSETS="${2:-$fixture}" PATH="$fixture/tools:$PATH" \
    NIDA_VERSION="${1:-$version}" NIDA_INSTALL_SYSTEM=0 NIDA_INSTALL_DIR='previous install' \
    sh "$installer"
)

expect_rejection() {
  if run_installer "${2:-$version}" > "$fixture/log" 2>&1; then
    cat "$fixture/log" >&2
    echo "installer accepted an unusable release" >&2
    exit 1
  fi
  grep -F "$1" "$fixture/log"
  test "$("$fixture/previous install/nida" version)" = 'nida version 0.8.11'
  for stage in "$fixture/previous install"/.nida-install.*; do
    test ! -e "$stage"
  done
}

package 'exit 42'
expect_rejection 'staged binary could not run'
package 'echo "nida version 0.8.12-rc.10"'
expect_rejection 'staged binary did not report version 0.8.12-rc.1'
package 'echo "nida version 0.8.12-rc.1"'
cp "$fixture/checksums.txt" "$fixture/correct-checksums.txt"
printf '%064d  %s\n' 0 "$archive" > "$fixture/checksums.txt"
expect_rejection 'checksum mismatch'
mv "$fixture/correct-checksums.txt" "$fixture/checksums.txt"
expect_rejection 'latest release has a prerelease tag' latest
run_installer
test "$("$fixture/previous install/nida" version)" = "nida version $version"

if [ -n "$dist" ]; then
  # Use the actual snapshot metadata, archive and checksums from GoReleaser.
  snapshot="$(jq -er '.version | strings | select(length > 0)' "$dist/metadata.json")"
  run_installer "v$snapshot" "$dist"
  test "$("$fixture/previous install/nida" version)" = "nida version $snapshot"
fi
