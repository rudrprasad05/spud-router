#!/usr/bin/env bash
# Tests the updater with a throwaway key, a local release folder and a fake docker.
set -euo pipefail
cd "$(dirname "$0")/.."
root="$PWD" t="$(mktemp -d)"
mkdir -p "$t"/{bin,home,rel,repo/scripts/release}
cp -r deploy "$t/repo/"; cp scripts/release/*.sh "$t/repo/scripts/release/"
"$t/repo/scripts/release/keygen.sh" "$t/key" >/dev/null
cat >"$t/bin/docker" <<'D'
#!/usr/bin/env bash
# The running "container" is whatever image .env names; the image name ends in its version's digit.
img="$(sed -n 's/^SPUDROUTER_IMAGE=//p' "$SPUDROUTER_HOME/.env")"; n="${img: -1}"
case "$1" in
  inspect) [ -e "$FAKE/broken-$n" ] && echo unhealthy || echo healthy ;;
  exec) echo "v0.0.$n" ;;
esac
D
chmod +x "$t/bin/docker"
export PATH="$t/bin:$PATH" FAKE="$t" SPUDROUTER_HOME="$t/home" SPUDROUTER_RELEASE_BASE="file://$t/repo/dist" SPUDROUTER_HEALTH_WAIT=2
cp deploy/spudrouter-update "$t/repo/deploy/release.pub" "$t/home/"; touch "$t/home/.env"; echo "KEEP=1" >"$t/home/.env"
img() { printf 'ghcr.io/x/y@sha256:%063d%s' 0 "$1"; }
rel() { "$t/repo/scripts/release/package.sh" "v0.0.$1" "$(img "$1")" "$t/key"; }
upd() { "$t/home/spudrouter-update" "$@" >"$t/out" 2>&1; }
is()  { [ "$(cat "$t/home/version")" = "v0.0.$1" ] && grep -qx "SPUDROUTER_IMAGE=$(img "$1")" "$t/home/.env"; }
check() { local n="$1"; shift; if "$@"; then echo "ok   $n"; else echo "FAIL $n"; cat "$t/out"; exit 1; fi; }
not() { ! "$@"; }

rel 2; upd; check "installs a signed release" is 2
check "keeps other settings" grep -qx KEEP=1 "$t/home/.env"
upd; check "does nothing when up to date" grep -q "up to date" "$t/out"
rel 3; sed -i 's/v0.0.3/v0.0.9/' "$t/repo/dist/manifest.txt"
check "refuses a changed manifest" not upd; check "  and stays" is 2
rel 1; check "refuses an older release" not upd; check "  and stays" is 2
touch "$t/broken-4"; rel 4
check "reports an unhealthy release" not upd; check "  and goes back" is 2
upd; check "holds the failed release back" grep -q "held back" "$t/out"
rel 5; upd; check "installs the fixed release" is 5
openssl genpkey -algorithm ed25519 -out "$t/other"
check "a wrong signing key cannot make a release" not "$t/repo/scripts/release/package.sh" v0.0.6 "$(img 6)" "$t/other" 2>/dev/null
rel 6; line=$(grep -n '^__PAYLOAD__$' "$t/repo/dist/install.sh" | cut -d: -f1)
check "installer carries every file" test "$(tail -n "+$((line + 1))" "$t/repo/dist/install.sh" | base64 -d | tar -tz | wc -l)" = 6
