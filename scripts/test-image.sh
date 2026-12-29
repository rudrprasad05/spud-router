#!/usr/bin/env bash
# Runs the real image with the permissions from the compose files, inside Docker's own network:
# take over, set limits, leave again. With OLD set, OLD takes over first and is then replaced by
# IMAGE, like an update does. Touches only a container and a volume of its own.
set -euo pipefail
IMAGE=${IMAGE:-spudrouter:dev} OLD=${OLD:-}
n=spudrouter-test-$$
t=$(mktemp -d)
die() { echo "FAIL $*"; docker logs "$n" 2>&1 | tail -n 20; exit 1; }
ok() { echo "ok   $*"; }
trap 'docker rm -f "$n" >/dev/null 2>&1 || true; docker volume rm "$n" >/dev/null 2>&1 || true; rm -rf "$t"' EXIT
start() {
  docker rm -f "$n" >/dev/null 2>&1 || true
  docker run -d --name "$n" --mac-address 02:00:5e:10:00:01 --read-only --tmpfs /tmp --tmpfs /run --security-opt no-new-privileges:true \
    --cap-drop ALL --cap-add NET_RAW --cap-add NET_ADMIN --cap-add NET_BIND_SERVICE --cap-add SETGID ${2:-} \
    --sysctl net.ipv4.ip_forward=1 -e SPUDROUTER_VETH_AS_CARD=1 -v "$n:/data" "$1" >/dev/null
  docker exec "$n" sh -c 'ip link add wan0 type veth && ip link set wan0 address 02:00:5e:10:00:09 && ip link set veth0 up && ip link set wan0 up && ip addr add 203.0.113.2/24 dev wan0 && ip route del default && ip route add default via 203.0.113.1 dev wan0'
  addr=$(docker inspect -f '{{.NetworkSettings.Networks.bridge.IPAddress}}' "$n")
  for _ in $(seq 40); do curl -fs -o /dev/null -m 1 "http://$addr:8480/" && return; sleep .25; done
  die "panel does not start"
}
api() { curl -s -m 20 -H "X-Spudrouter-Key: $(cat "$t/key" 2>/dev/null)" -b "$t/jar" -c "$t/jar" -H 'X-Spudrouter: 1' -H 'Content-Type: application/json' -X "$1" "http://$addr:8480/api/$2" ${3:+-d "$3"}; }
signin() { local r; r=$(api POST "$1" "$2"); [[ $r != *error* ]] || die "$1: $r"; jq -r '.key // empty' <<<"$r" >"$t/key"; }
login() { signin login '{"password":"image test pass"}'; }

start "${OLD:-$IMAGE}"
signin setup "{\"code\":\"$(docker exec "$n" cat /data/setup-code)\",\"password\":\"image test pass\"}"
sleep 1
lan=$(docker exec "$n" cat /sys/class/net/eth0/address)
cfg() { # change in Python
  api GET config | python3 -c "
import json,sys
c=json.load(sys.stdin); lan='$lan'; wan='02:00:5e:10:00:09'
$1
print(json.dumps(c))"
}
apply() {
  local r; r=$(api POST apply "$1"); [[ $r != *'"error":"'[!\"]* ]] || die "apply: $r"
  r=$(api POST confirm '{}'); [[ $r != *'"error":"'[!\"]* ]] || die "confirm: $r"
}
apply "$(cfg "
c['mode']='managed'; c['interfaces']={lan:'lan',wan:'wan'}
c['networks']=[{'id':'home','name':'Home','parent':lan,'vlan':0,'address':'$addr/16','access':'full','dhcp':{'mode':'off','start':'','end':'','leaseMinutes':720,'dns':[]}}]")"
docker exec "$n" nft list table inet spudrouter >/dev/null || die "no firewall table"
docker exec "$n" spudrouter health || die "not healthy"
ok "takes over with only the listed permissions"
if [ -n "$OLD" ]; then
  start "$IMAGE"
  lan=$(docker exec "$n" cat /sys/class/net/eth0/address)
  login
  [ "$(api GET config | python3 -c 'import json,sys; c=json.load(sys.stdin); print(c["mode"],c["wans"],c["limits"],c["networks"][0]["name"])')" = "managed [] [] Home" ] || die "configuration lost: $(api GET config)"
  sleep 2
  docker exec "$n" nft list table inet spudrouter >/dev/null || die "firewall missing after the update"
  ok "keeps configuration, password and firewall from $OLD"
fi
apply "$(cfg "
c['interfaces']={lan:'lan',wan:'wan'}; c['networks'][0]['parent']=lan
c['wans']=[{'mac':wan,'name':'Line','down':20000,'up':5000,'minDown':0,'dataGb':0,'resetDay':1,'atLimit':'switch'}]
c['limits']=[{'target':'network:home','down':8000,'up':2000}]")"
q=$(docker exec "$n" tc qdisc show)
[[ $q == *"htb 5d0:"* && $q == *cake* && $q == *ingress* ]] || die "queues missing: $q"
ok "sets up limits and smart queues"
apply "$(cfg "c['mode']='observe'")"
q=$(docker exec "$n" sh -c 'tc qdisc show; nft list tables; ip rule')
[[ $q != *5d0:* && $q != *spudrouter* && $q != *"lookup 84"* ]] || die "left behind: $q"
ok "leaves nothing behind"
