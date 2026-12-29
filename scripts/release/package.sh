#!/usr/bin/env bash
# package.sh <version> <image@sha256:…> <private key>: signed manifest and installer in dist/
set -euo pipefail
cd "$(dirname "$0")/../.."
version="$1" image="$2" key="$3"
[ -f deploy/release.pub ] || { echo "deploy/release.pub is missing. Run scripts/release/keygen.sh first." >&2; exit 1; }
[ "$(openssl pkey -in "$key" -pubout)" = "$(cat deploy/release.pub)" ] || { echo "the signing key does not match deploy/release.pub" >&2; exit 1; }
mkdir -p dist
# What the host needs beside the image: compose files, updater and services.
tar -cz --sort=name --mtime=@0 --owner=0 --group=0 -C deploy compose.yaml compose.managed.yaml release.pub \
  spudrouter-update spudrouter-update.service spudrouter-update.timer spudrouter-early spudrouter-early.service >dist/host.tar.gz
files="$(sha256sum dist/host.tar.gz | cut -d' ' -f1)"
printf 'version=%s\nimage=%s\nexpires=%s\nfiles=%s\n' "$version" "$image" "$(($(date +%s) + 120 * 86400))" "$files" >dist/manifest.txt
openssl pkeyutl -sign -rawin -inkey "$key" -in dist/manifest.txt | base64 -w0 >dist/manifest.txt.sig
{
  cat deploy/install.sh
  echo __PAYLOAD__
  base64 dist/host.tar.gz
} >dist/install.sh
# The first installation has no trusted copy of anything yet, so the installer is signed too.
openssl pkeyutl -sign -rawin -inkey "$key" -in dist/install.sh | base64 -w0 >dist/install.sh.sig
cp deploy/release.pub dist/
(cd dist && sha256sum manifest.txt install.sh host.tar.gz >SHA256SUMS)
