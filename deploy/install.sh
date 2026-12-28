#!/usr/bin/env bash
# spudrouter installer. The release build appends the files it installs after __PAYLOAD__.
#   install.sh              observe only: the container cannot change your network
#   install.sh --managed    may manage the network, after you confirm it in the panel
#   install.sh --no-auto-update
set -euo pipefail
home=/opt/spudrouter
managed="" auto=1
for a in "$@"; do
  case "$a" in
    --managed) managed=1 ;;
    --no-auto-update) auto="" ;;
    *) echo "unknown option $a" >&2; exit 1 ;;
  esac
done
[ "$(id -u)" = 0 ] || { echo "Run this with sudo." >&2; exit 1; }
for c in docker curl openssl base64 tar flock; do
  command -v "$c" >/dev/null || { echo "Install $c first." >&2; exit 1; }
done
docker compose version >/dev/null 2>&1 || { echo "Install the Docker Compose plugin first." >&2; exit 1; }
line="$(grep -n '^__PAYLOAD__$' "$0" | cut -d: -f1 || true)"
[ -n "$line" ] || { echo "This is the source template. Use install.sh from a release." >&2; exit 1; }

install -d -m 0755 "$home"
tail -n "+$((line + 1))" "$0" | base64 -d | tar -xz -C "$home"
chmod 0755 "$home/spudrouter-update"
touch "$home/.env"
files=compose.yaml
[ -z "$managed" ] || files=compose.yaml:compose.managed.yaml
{ grep -v '^COMPOSE_FILE=' "$home/.env" || true; echo "COMPOSE_FILE=$files"; } >"$home/.env.new"
mv "$home/.env.new" "$home/.env"

"$home/spudrouter-update"
(cd "$home" && docker compose up -d) # also applies a changed --managed option
if [ -n "$auto" ] && [ -d /run/systemd/system ]; then
  install -m 0644 "$home/spudrouter-update.service" "$home/spudrouter-update.timer" /etc/systemd/system/
  systemctl daemon-reload
  systemctl enable --now spudrouter-update.timer
fi
echo
echo "Open http://<this machine's address>:8480"
docker logs spudrouter 2>&1 | grep 'Setup code' | tail -n 1 || true
exit 0
