#!/usr/bin/env bash
# Creates the release signing key once. The private key goes to the path you give, outside
# the repository; the public key goes to deploy/release.pub and is committed.
set -euo pipefail
cd "$(dirname "$0")/../.."
out="${1:?usage: keygen.sh /safe/path/spudrouter-release.key}"
[ ! -e "$out" ] || { echo "$out exists already" >&2; exit 1; }
(umask 077 && openssl genpkey -algorithm ed25519 -out "$out")
openssl pkey -in "$out" -pubout -out deploy/release.pub
echo "Store the content of $out as the GitHub secret RELEASE_SIGNING_KEY (environment: release)."
