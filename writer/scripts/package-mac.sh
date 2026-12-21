#!/bin/bash
# Builds YesNAS Writer for macOS as a signed, notarized DMG that opens without a Gatekeeper warning.
#
#   scripts/package-mac.sh            → build/dist/YesNAS-Writer-<version>.dmg
#
# The version comes from info.productVersion in wails.json. Needs on this Mac:
#   - a "Developer ID Application" certificate in the keychain (SIGN_ID overrides which one)
#   - notarytool credentials saved as the keychain profile "yesnas-notary" (NOTARY_PROFILE overrides)
# Publishing is a separate step: see README.md.
set -euo pipefail
cd "$(dirname "$0")/.."

die() { echo "package: $*" >&2; exit 1; }
VERSION=$(jq -r .info.productVersion wails.json)
SIGN_ID=${SIGN_ID:-$(security find-identity -v -p codesigning | sed -n 's/.*"\(Developer ID Application: .*\)"/\1/p' | head -1)}
PROFILE=${NOTARY_PROFILE:-yesnas-notary}
[ -n "$SIGN_ID" ] || die "no Developer ID Application certificate in the keychain"

APP="build/bin/YesNAS Writer.app"
OUT=build/dist
DMG="$OUT/YesNAS-Writer-$VERSION.dmg"

echo "== build $VERSION (Intel + Apple silicon)"
wails build -clean -platform darwin/universal
# wails adds a replace comment with a local path to go.mod; keep it out of the repo
sed -i '' '/^\/\/ replace github.com\/wailsapp/d' go.mod

echo "== sign the app"
codesign --force --deep --options runtime --timestamp --entitlements build/darwin/entitlements.plist -s "$SIGN_ID" "$APP"
codesign --verify --strict --deep "$APP"

echo "== make the DMG"
rm -rf "$OUT" && mkdir -p "$OUT/root"
cp -R "$APP" "$OUT/root/"
ln -s /Applications "$OUT/root/Applications"
hdiutil create -quiet -volname "YesNAS Writer" -srcfolder "$OUT/root" -fs HFS+ -format UDZO -ov "$DMG"
rm -rf "$OUT/root"
codesign --force --timestamp -s "$SIGN_ID" "$DMG"

echo "== notarize (a few minutes)"
xcrun notarytool submit "$DMG" --keychain-profile "$PROFILE" --wait
xcrun stapler staple "$DMG"

echo "== check as Gatekeeper would"
spctl --assess --type open --context context:primary-signature -v "$DMG"
shasum -a 256 "$DMG"
echo "done: $DMG"
