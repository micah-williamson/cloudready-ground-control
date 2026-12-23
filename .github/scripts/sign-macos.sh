#!/usr/bin/env bash
# Signs the macOS files with a Developer ID and has Apple notarize them. docs/releasing.md describes the secrets.
# Usage: PUBLISH=true|false .github/scripts/sign-macos.sh <file>...
#
# Without any of the secrets, a trial leaves the files unsigned and a release stops. With only some of them, both stop.
set -euo pipefail

names=(MACOS_CERTIFICATE MACOS_CERTIFICATE_KEY APPLE_API_KEY APPLE_API_KEY_ID APPLE_API_ISSUER_ID)
missing=()
for name in "${names[@]}"; do
  [ -n "${!name:-}" ] || missing+=("$name")
done
if [ ${#missing[@]} != 0 ]; then
  if [ "$PUBLISH" = true ]; then
    echo "::error title=The release stops::The macOS files of a release must be signed and notarized. Missing secrets: ${missing[*]}. See docs/releasing.md."
    exit 1
  fi
  if [ ${#missing[@]} != ${#names[@]} ]; then
    echo "::error title=Signing is set up only in part::Missing secrets: ${missing[*]}. See docs/releasing.md."
    exit 1
  fi
  echo "::warning title=macOS is unsigned::This trial has no secrets for signing, so the macOS files are not signed with a Developer ID and not notarized."
  echo "signed=false" >> "$GITHUB_OUTPUT"
  exit 0
fi

umask 077
work=$(mktemp -d)
keychain=$work/signing.keychain-db
trap 'security delete-keychain "$keychain" 2>/dev/null || true; rm -rf "$work"' EXIT
password=$(openssl rand -hex 24)

# The certificate and its key go into a keychain of their own, which is gone when this ends.
printf '%s' "$MACOS_CERTIFICATE" | base64 --decode > "$work/certificate.cer"
printf '%s\n' "$MACOS_CERTIFICATE_KEY" > "$work/certificate.key"
openssl x509 -inform DER -in "$work/certificate.cer" -out "$work/certificate.pem"
/usr/bin/openssl pkcs12 -export -inkey "$work/certificate.key" -in "$work/certificate.pem" -out "$work/identity.p12" -passout "pass:$password"
security create-keychain -p "$password" "$keychain"
security set-keychain-settings -lut 3600 "$keychain"
security unlock-keychain -p "$password" "$keychain"
security import "$work/identity.p12" -k "$keychain" -P "$password" -T /usr/bin/codesign
# Apple's intermediate certificate between a Developer ID certificate and Apple's root
curl -sSfLo "$work/intermediate.cer" https://www.apple.com/certificateauthority/DeveloperIDG2CA.cer
security import "$work/intermediate.cer" -k "$keychain"
security set-key-partition-list -S apple-tool:,apple: -s -k "$password" "$keychain" > /dev/null
# shellcheck disable=SC2046
security list-keychains -d user -s "$keychain" $(security list-keychains -d user | tr -d '"')

identity=$(security find-identity -p codesigning "$keychain" | awk '/"Developer ID Application:/ { print $2; exit }')
if [ -z "$identity" ]; then
  echo "::error title=No Developer ID::MACOS_CERTIFICATE and MACOS_CERTIFICATE_KEY don't give a Developer ID Application identity. See docs/releasing.md."
  exit 1
fi

mkdir "$work/notarize"
for file in "$@"; do
  codesign --force --sign "$identity" --keychain "$keychain" --options runtime --timestamp --identifier dev.cloudready.ground-control "$file"
  codesign --verify --strict --verbose=2 "$file"
  cp "$file" "$work/notarize/"
done

# The notary service takes an archive. A ticket can't be attached to a single program, so macOS asks Apple for it when the program is first run.
ditto -c -k "$work/notarize" "$work/notarize.zip"
printf '%s\n' "$APPLE_API_KEY" > "$work/api-key.p8"
key=(--key "$work/api-key.p8" --key-id "$APPLE_API_KEY_ID" --issuer "$APPLE_API_ISSUER_ID")
xcrun notarytool submit "$work/notarize.zip" "${key[@]}" --wait --timeout 45m --output-format json > "$work/result.json" || true
cat "$work/result.json"
echo
if [ "$(jq -r '.status // empty' "$work/result.json")" != Accepted ]; then
  id=$(jq -r '.id // empty' "$work/result.json")
  [ -z "$id" ] || xcrun notarytool log "$id" "${key[@]}" || true
  echo "::error title=Notarization failed::Apple didn't accept the macOS files. The log of this step says why."
  exit 1
fi
for file in "$@"; do
  # Apple can take a moment to publish the ticket
  for try in 1 2 3 4 5 6; do
    codesign --verify --strict --check-notarization -R=notarized "$file" && break
    [ "$try" != 6 ]
    sleep 20
  done
done
echo "signed=true" >> "$GITHUB_OUTPUT"
