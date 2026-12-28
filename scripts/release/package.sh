#!/usr/bin/env bash
# package.sh <version> <image@sha256:…> <private key>: signed manifest and installer in dist/
set -euo pipefail
cd "$(dirname "$0")/../.."
version="$1" image="$2" key="$3"
[ -f deploy/release.pub ] || { echo "deploy/release.pub is missing. Run scripts/release/keygen.sh first." >&2; exit 1; }
[ "$(openssl pkey -in "$key" -pubout)" = "$(cat deploy/release.pub)" ] || { echo "the signing key does not match deploy/release.pub" >&2; exit 1; }
mkdir -p dist
printf 'version=%s\nimage=%s\nexpires=%s\n' "$version" "$image" "$(($(date +%s) + 366 * 86400))" >dist/manifest.txt
openssl pkeyutl -sign -rawin -inkey "$key" -in dist/manifest.txt | base64 -w0 >dist/manifest.txt.sig
{
  cat deploy/install.sh
  echo __PAYLOAD__
  tar -cz --sort=name --owner=0 --group=0 -C deploy compose.yaml compose.managed.yaml release.pub \
    spudrouter-update spudrouter-update.service spudrouter-update.timer | base64
} >dist/install.sh
(cd dist && sha256sum manifest.txt install.sh >SHA256SUMS)
