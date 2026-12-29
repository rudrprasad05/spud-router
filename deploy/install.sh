#!/usr/bin/env bash
# spudrouter installer. The release build appends the files it installs after __PAYLOAD__.
#   install.sh              installs or updates. A new installation only observes.
#   install.sh --managed    may manage the network, after you confirm it in the panel
#   install.sh --observe    takes that permission away again
#   install.sh --no-auto-update
#   install.sh --uninstall  gives the network back to the host and removes everything
set -euo pipefail
home="${SPUDROUTER_HOME:-/opt/spudrouter}"
units="${SPUDROUTER_UNITS:-/etc/systemd/system}"
mode="" auto=1 uninstall=""
for a in "$@"; do
  case "$a" in
    --managed) mode=managed ;;
    --observe) mode=observe ;;
    --no-auto-update) auto="" ;;
    --uninstall) uninstall=1 ;;
    *) echo "unknown option $a" >&2; exit 1 ;;
  esac
done
[ "$(id -u)" = 0 ] || [ -n "${SPUDROUTER_TEST:-}" ] || { echo "Run this with sudo." >&2; exit 1; }
for c in docker curl openssl base64 tar flock; do
  command -v "$c" >/dev/null || { echo "Install $c first." >&2; exit 1; }
done
docker compose version >/dev/null 2>&1 || { echo "Install the Docker Compose plugin first." >&2; exit 1; }
systemd=""; [ ! -d /run/systemd/system ] || systemd=1

if [ -n "$uninstall" ]; then
  [ -f "$home/compose.yaml" ] || { echo "spudrouter is not installed in $home."; exit 1; }
  cd "$home"
  [ -z "$systemd" ] || systemctl disable --now spudrouter-update.timer spudrouter-early.service 2>/dev/null || true
  docker compose stop
  docker compose run --rm --no-deps spudrouter release || {
    echo "The network could not be given back, so nothing was removed. Start it again with: cd $home && docker compose up -d" >&2; exit 1; }
  docker compose down
  rm -f "$units"/spudrouter-{update.service,update.timer,early.service}
  [ -z "$systemd" ] || systemctl daemon-reload
  echo "spudrouter is removed and the host routes by itself again. Your settings are kept."
  echo "To delete them too: docker volume rm spudrouter_data && rm -r $home"
  exit 0
fi

line="$(grep -n '^__PAYLOAD__$' "$0" | cut -d: -f1 || true)"
[ -n "$line" ] || { echo "This is the source template. Use install.sh from a release." >&2; exit 1; }
install -d -m 0755 "$home"
touch "$home/.env"
# Running the installer again keeps what was chosen before.
if [ -z "$mode" ]; then
  mode=observe
  ! grep -q '^COMPOSE_FILE=.*managed' "$home/.env" || mode=managed
fi
tail -n "+$((line + 1))" "$0" | base64 -d | tar -xz -C "$home"
chmod 0755 "$home/spudrouter-update" "$home/spudrouter-early"
files=compose.yaml
[ "$mode" = observe ] || files=compose.yaml:compose.managed.yaml
{ grep -v '^COMPOSE_FILE=' "$home/.env" || true; echo "COMPOSE_FILE=$files"; } >"$home/.env.new"
mv "$home/.env.new" "$home/.env"

"$home/spudrouter-update"
(cd "$home" && docker compose up -d) # also applies a changed mode
if [ -n "$systemd" ]; then
  install -m 0644 "$home"/spudrouter-{update.service,update.timer,early.service} "$units/"
  systemctl daemon-reload
  [ "$mode" = observe ] || systemctl enable spudrouter-early.service
  [ -z "$auto" ] || systemctl enable --now spudrouter-update.timer
fi
echo
echo "spudrouter runs in $mode mode."
echo "Open http://<this machine's address>:8480 (HTTPS works on the same port)"
docker logs spudrouter 2>&1 | grep 'Setup code' | tail -n 1 || true
exit 0
