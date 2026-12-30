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
  exec) case "$*" in *"spudrouter version") echo "v0.0.$n" ;; *update.json*) cat >"$FAKE/note" ;;
    *update.when*) cat "$FAKE/when" 2>/dev/null ;; *"rm -f"*) rm -f "$FAKE/now" ;; *update.now*) [ ! -e "$FAKE/now" ] || echo yes ;; esac ;;
esac
D
chmod +x "$t/bin/docker"
export PATH="$t/bin:$PATH" FAKE="$t" SPUDROUTER_HOME="$t/home" SPUDROUTER_RELEASE_BASE="file://$t/repo/dist" SPUDROUTER_HEALTH_WAIT=2
export SPUDROUTER_UNITS="$t/units" # never this machine's services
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
check "  and tells the panel" grep -q '"state":"failed","version":"v0.0.4"' "$t/note"
upd; check "holds the failed release back" grep -q "held back" "$t/out"
h=$(date +%-H); echo $(((h + 3) % 24)) >"$t/when"; rel 5; upd; check "waits for the chosen hour" is 2
check "  and tells the panel" grep -q '"state":"waiting","version":"v0.0.5"' "$t/note"
echo manual >"$t/when"; upd; check "waits for the owner" is 2
touch "$t/now"; upd; check "installs the fixed release when asked" is 5; check "  once" not test -e "$t/now"
echo "$h" >"$t/when"
openssl genpkey -algorithm ed25519 -out "$t/other"
check "a wrong signing key cannot make a release" not "$t/repo/scripts/release/package.sh" v0.0.6 "$(img 6)" "$t/other" 2>/dev/null
rel 6; line=$(grep -n '^__PAYLOAD__$' "$t/repo/dist/install.sh" | cut -d: -f1)
check "installer carries every file" test "$(tail -n "+$((line + 1))" "$t/repo/dist/install.sh" | base64 -d | tar -tz | wc -l)" = 8
echo "# new" >>"$t/repo/deploy/compose.yaml"; rel 6
sig() { base64 -d "$t/repo/dist/install.sh.sig" >"$t/sig"; openssl pkeyutl -verify -pubin -inkey "$t/repo/deploy/release.pub" -rawin -in "$1" -sigfile "$t/sig" >/dev/null 2>&1; }
check "installer is signed" sig "$t/repo/dist/install.sh"
{ cat "$t/repo/dist/install.sh"; echo; } >"$t/changed"; check "a changed installer is noticed" not sig "$t/changed"
upd; check "installs release 6" is 6
check "  with its files" grep -q "# new" "$t/home/compose.yaml"
echo "# broken" >>"$t/repo/deploy/compose.yaml"; touch "$t/broken-7"; rel 7
check "a failed release" not upd; check "  takes its files back" not grep -q "# broken" "$t/home/compose.yaml"
echo x >>"$t/repo/dist/host.tar.gz"
upd --retry || true; check "refuses files that were changed" grep -q "do not match" "$t/out"; check "  and stays" is 6
touch "$t/broken-6"; rel 7; upd --retry; check "a router in trouble still gets the next version" is 7
sed -i 's/^expires=.*/expires=1/' "$t/repo/dist/manifest.txt"; openssl pkeyutl -sign -rawin -inkey "$t/key" -in "$t/repo/dist/manifest.txt" | base64 -w0 >"$t/repo/dist/manifest.txt.sig"
upd; check "warns when signed releases stop coming" grep -q '"state":"stale"' "$t/note"

# The installer itself, in a folder of its own
export SPUDROUTER_TEST=1 SPUDROUTER_HOME="$t/inst"; mkdir -p "$t/units"; rm -f "$t"/broken-*
rel 8
sed 's|systemd=1|systemd=""|' "$t/repo/dist/install.sh" >"$t/install.sh" # never touch this machine's services
inst() { bash "$t/install.sh" "$@" >"$t/out" 2>&1; }
mode() { grep -c '^COMPOSE_FILE=.*managed' "$t/inst/.env" || true; }
inst; check "a new installation only observes" [ "$(mode)" = 0 ]
inst --managed; check "--managed gives permission" [ "$(mode)" = 1 ]
inst; check "running it again keeps that" [ "$(mode)" = 1 ]
inst --observe; check "--observe takes it away" [ "$(mode)" = 0 ]
inst --uninstall; check "uninstall gives the network back first" grep -q "routes by itself again" "$t/out"
