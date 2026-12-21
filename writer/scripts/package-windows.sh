#!/bin/bash
# Builds YesNAS Writer for Windows: one exe per architecture, nothing to install.
#
#   scripts/package-windows.sh                 → build/dist/YesNAS-Writer-<version>-windows-amd64.exe and -arm64.exe
#   ARCHS=amd64 scripts/package-windows.sh     → only x64
#
# Runs on a Mac or Linux (Wails cross-compiles; no cgo is needed on Windows). The version comes from
# info.productVersion in wails.json.
#
# Code signing is optional. Without it Windows SmartScreen warns "Windows protected your PC" on first start and
# the UAC prompt names an "Unknown publisher". To sign, install osslsigncode and set:
#   WINDOWS_CERT       a .pfx code signing certificate
#   WINDOWS_CERT_PASS  its password
# Publishing is a separate step: see README.md.
set -euo pipefail
cd "$(dirname "$0")/.."

die() { echo "package: $*" >&2; exit 1; }
VERSION=$(jq -r .info.productVersion wails.json)
ARCHS=${ARCHS:-amd64 arm64}

sign() {
  [ -n "${WINDOWS_CERT:-}" ] || return 0
  command -v osslsigncode >/dev/null || die "WINDOWS_CERT is set but osslsigncode is not installed"
  osslsigncode sign -pkcs12 "$WINDOWS_CERT" -pass "${WINDOWS_CERT_PASS:-}" -n "YesNAS Writer" -i https://yesnas.com \
    -t http://timestamp.digicert.com -h sha256 -in "$1" -out "$1.signed"
  mv "$1.signed" "$1"
}

mkdir -p build/dist
for arch in $ARCHS; do
  case $arch in amd64|arm64) ;; *) die "unknown arch $arch" ;; esac
  echo "== build $VERSION for windows/$arch"
  # a PC without the WebView2 runtime (Windows 10 before 2021, trimmed Windows builds) gets Wails' prompt to install
  # it; with "embed" Microsoft's 2 MB bootstrapper is inside the exe, so only the runtime itself is downloaded
  wails build -clean -platform "windows/$arch" -webview2 embed -trimpath -ldflags "-s -w"
  # wails adds a replace comment with a local path to go.mod; keep it out of the repo
  sed -i.bak '/^\/\/ replace github.com\/wailsapp/d' go.mod && rm -f go.mod.bak
  out="build/dist/YesNAS-Writer-$VERSION-windows-$arch.exe"
  cp "build/bin/YesNAS Writer.exe" "$out"
  if [ -n "${WINDOWS_CERT:-}" ]; then
    echo "== sign"
    sign "$out"
  else
    echo "== not signed (set WINDOWS_CERT to sign): SmartScreen will warn on first start"
  fi
  shasum -a 256 "$out"
done
echo "done"
