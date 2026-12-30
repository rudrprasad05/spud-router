#!/usr/bin/env bash
# End-to-end test: a fake ISP, a home client and a guest on a VLAN, each in its own network
# namespace, with the real daemon routing between them. Needs no root and cannot touch the
# host's network: everything runs inside a private user and network namespace.
set -euo pipefail
cd "$(dirname "$0")/.."
if [ "${1:-}" != inner ]; then
  bin="$(mktemp -d)"; trap 'rm -rf "$bin"' EXIT
  go build -o "$bin/spudrouter" ./cmd/spudrouter
  # The scenarios share nothing, so they run side by side.
  pids=(); rc=0
  for s in ${ONLY:-safety routing guard damage features vpn dns ports tunnel wan lines paths balance limits strict rules}; do
    mkdir "$bin/$s"; cp "$bin/spudrouter" "$bin/$s/"
    unshare -Urnm --map-auto --pid --fork --kill-child --mount-proc "$0" inner "$bin/$s" $s >"$bin/$s.out" 2>&1 & pids+=($!)
  done
  for p in "${pids[@]}"; do wait "$p" || rc=1; done
  cat "$bin"/*.out
  exit $rc
fi
bin="$2" scenario="$3"; mount -t tmpfs tmpfs /run; mkdir -p "$bin/data"
pass=0
ok()   { pass=$((pass + 1)); echo "ok   $1"; }
die()  { echo "FAIL $1"; echo "--- log"; tail -20 "$bin/log"; nft list table inet spudrouter 2>/dev/null | head -90; exit 1; }
yes_() { local n="$1"; shift; if "$@" >/dev/null 2>&1; then ok "$n"; else die "$n"; fi; }
no_()  { local n="$1"; shift; if "$@" >/dev/null 2>&1; then die "$n"; else ok "$n"; fi; }
in_()  { local ns="$1"; shift; ip netns exec "$ns" "$@"; }

for ns in isp home guest; do ip netns add $ns; in_ $ns ip link set lo up; done
# A DHCP client without an address must not drop the answer as "unroutable".
sysctl -qw net.ipv4.conf.all.rp_filter=2 net.ipv4.conf.default.rp_filter=2   # as on Debian and Fedora
for ns in home guest; do in_ $ns sysctl -qw net.ipv4.conf.all.rp_filter=0 net.ipv4.conf.default.rp_filter=0; done
ip link set lo up
ip link add wan0 type veth peer name eth0 netns isp
ip link add br0 type bridge                       # stands in for a VLAN-aware switch
ip link add lan0 type veth peer name sw0
ip link add p1 type veth peer name eth0 netns home
ip link add p2 type veth peer name trunk netns guest
for i in sw0 p1 p2; do ip link set $i master br0 up; done
ip link set br0 up; ip link set wan0 up; ip link set lan0 up
ip addr add 203.0.113.2/24 dev wan0; ip route add default via 203.0.113.1
in_ isp ip addr add 203.0.113.1/24 dev eth0; in_ isp ip link set eth0 up
in_ isp ip addr add 198.51.100.7/32 dev lo        # "the internet"
in_ home sysctl -qw net.ipv4.conf.eth0.rp_filter=0; in_ home ip link set eth0 up
in_ guest ip link set trunk up
in_ guest ip link add link trunk name eth0 type vlan id 20; in_ guest ip link set eth0 up
lan=$(ip -j link show lan0 | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["address"])')
hmac=$(in_ home ip -j link show eth0 | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["address"])')
wan=$(ip -j link show wan0 | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["address"])')

# Docker's default: its forward chain drops everything it does not know.
nft -f - <<N
table ip filter {
  chain DOCKER-USER { }
  chain FORWARD {
    type filter hook forward priority filter; policy drop;
    jump DOCKER-USER
  }
}
N

export SPUDROUTER_ZONES=http://198.51.100.7:88/%s SPUDROUTER_VETH_AS_CARD=1 SPUDROUTER_PING=198.51.100.7 SPUDROUTER_CHECK=off SPUDROUTER_DATA="$bin/data" SPUDROUTER_WINDOW=6s
start() { "$bin/spudrouter" >>"$bin/log" 2>&1 & pid=$!; for _ in $(seq 50); do curl -fs localhost:8480/healthz >/dev/null && return; sleep .1; done; die "daemon starts"; }
signin() { api POST "$1" "$2" | jq -r '.key // empty' >"$bin/key"; [ -s "$bin/key" ] || die "$1"; }
api() { curl -s -b "$bin/jar" -c "$bin/jar" -H "X-Spudrouter-Key: $(cat "$bin/key" 2>/dev/null)" -H 'X-Spudrouter: 1' -H 'Content-Type: application/json' -X "$1" "localhost:8480/api/$2" ${3:+-d "$3"}; }
case $scenario in wan | lines | limits | strict | rules | paths | balance | tunnel) # a real answer, not only a ping, and a second provider
  export SPUDROUTER_CHECK=http://198.51.100.7/204 SPUDROUTER_SPEED_DOWN='http://198.51.100.7/down?bytes=%d' SPUDROUTER_SPEED_UP=http://198.51.100.7/up
  ip netns add isp2; in_ isp2 ip link set lo up
  ip link add wan1 type veth peer name eth0 netns isp2; ip link set wan1 up
  ip addr add 192.0.2.2/24 dev wan1;
  ip route replace default via 203.0.113.1 metric 100; ip route del default via 203.0.113.1 metric 0
  ip route add default via 192.0.2.1 metric 50     # the host prefers the second one
  in_ isp2 ip addr add 192.0.2.1/24 dev eth0; in_ isp2 ip link set eth0 up; in_ isp2 ip addr add 198.51.100.7/32 dev lo
  for n in isp isp2; do in_ $n python3 scripts/fake-internet.py $n & done
  wan1=$(ip -j link show wan1 | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["address"])')
  sleep .5 ;;
esac
if [ $scenario = dns ]; then
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -keyout "$bin/dns.key" -out "$bin/dns.crt" -days 2 -subj /CN=dns.test -addext subjectAltName=IP:198.51.100.7 2>/dev/null
  export SSL_CERT_FILE="$bin/dns.crt"
fi
start
signin setup "{\"code\":\"$(cat "$bin/data/setup-code")\",\"password\":\"correct horse\"}"
cat >"$bin/dhcp.py" <<'P'
"""Minimal DHCP client: DISCOVER, REQUEST, then print address, router, DNS."""
import os, socket, struct, sys, fcntl
i = sys.argv[1]
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
s.setsockopt(socket.SOL_SOCKET, socket.SO_BINDTODEVICE, i.encode())
mac = fcntl.ioctl(s, 0x8927, struct.pack("256s", i.encode()))[18:24]
s.bind(("", 68)); s.settimeout(4)
x = os.urandom(4)
def send(opts):
    s.sendto(struct.pack("!BBBB4sHH16x6s10x192x", 1, 1, 6, 0, x, 0, 0x8000, mac) + b"\x63\x82\x53\x63" + opts + b"\xff", ("255.255.255.255", 67))
    d = s.recv(1500); o, p = {}, 240
    while d[p] != 255:
        o[d[p]] = d[p + 2:p + 2 + d[p + 1]]; p += 2 + d[p + 1]
    return d[16:20], o
ask = b"\x37\x03\x01\x03\x06"
if len(sys.argv) > 2: ask += b"\x0c" + bytes([len(sys.argv[2])]) + sys.argv[2].encode()  # a name of its own choice
ip, o = send(b"\x35\x01\x01" + ask)
ip, o = send(b"\x35\x01\x03\x32\x04" + ip + b"\x36\x04" + o[54] + ask)
assert o[53] == b"\x05", "no ACK"
print(*(socket.inet_ntoa(v[:4]) for v in (ip, o[3], o[6])))
P
cfg() { # mode, extra python on c
  api GET config | python3 -c "
import json,sys
c=json.load(sys.stdin); c['mode']='$1'
c['interfaces']={'$wan':'wan','$lan':'lan'}
d=lambda n:dict(mode='builtin',start=f'192.168.{n}.100',end=f'192.168.{n}.150',leaseMinutes=60,dns=[])
c['networks']=[dict(id='home',name='Home',parent='$lan',vlan=0,address='192.168.50.1/24',access='full',dhcp=d(50)),
 dict(id='guest',name='Guest',parent='$lan',vlan=20,address='192.168.60.1/24',access='internet',dhcp=d(60))]
c['reservations']=[dict(mac='$hmac',ip='192.168.50.42',name='laptop')]
${2:-}
print(json.dumps(c))"; }

change() { # apply and confirm; a refused change must never look like a passed test
  local r; r=$(api POST apply "$1"); grep -q '"pendingDeadline":[0-9]' <<<"$r" || die "change refused: $r"
  r=$(api POST confirm); grep -q '"pendingDeadline":null' <<<"$r" || die "confirm refused: $r"
}

case $scenario in wan | lines | limits | strict | rules | paths | balance | tunnel) . scripts/test-wan.sh; exit ;; esac

case $scenario in guard | damage) . scripts/test-guard.sh; exit ;; features) . scripts/test-features.sh; exit ;; vpn) . scripts/test-vpn.sh; exit ;; dns) . scripts/test-dns.sh; exit ;; ports) . scripts/test-ports.sh; exit ;; demo) . scripts/demo.sh; exit ;; esac

if [ $scenario = safety ]; then
before=$(nft list ruleset; ip -4 addr; ip -4 route)
sleep 3
[ "$before" = "$(nft list ruleset; ip -4 addr; ip -4 route)" ] && ok "observe mode changes nothing" || die "observe mode changes nothing"
[ "$(curl -s -o /dev/null -w '%{http_code}' localhost:8480/api/config)" = 401 ] && ok "API needs a session" || die "API needs a session"
[ "$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: evil.example' localhost:8480/)" = 421 ] && ok "foreign host name refused" || die "foreign host name refused"
[ "$(curl -s -o /dev/null -w '%{http_code}' -b "$bin/jar" -X POST localhost:8480/api/scan)" = 403 ] && ok "write without header refused" || die "write without header refused"

mkdir -p "$bin/rogue"
in_ home ip addr add 10.9.9.1/24 dev eth0
in_ home dnsmasq -k -p0 -u root -g root -i eth0 --bind-interfaces -F 10.9.9.10,10.9.9.20,1h -l "$bin/rogue/leases" -x "$bin/rogue/pid" 2>/dev/null & sleep .5
r=$(api POST plan "$(cfg managed)"); grep -q "already has a DHCP server at 10.9.9.1" <<<"$r" && ok "finds a second DHCP server in another subnet" || die "finds a second DHCP server in another subnet: $(jq -c .errors <<<"$r")"
kill "$(cat "$bin/rogue/pid")"; in_ home ip addr del 10.9.9.1/24 dev eth0; sleep .3

r=$(api POST plan "$(cfg managed)"); echo "$r" | python3 -c 'import json,sys;p=json.load(sys.stdin);assert not p["errors"],p["errors"];assert p["steps"]' || die "plan is clean"
ok "plan is clean"
r=$(api POST apply "$(cfg managed)"); grep -q pendingDeadline <<<"$r" && ok "apply" || die "apply: $r"
[ "$(in_ home python3 "$bin/dhcp.py" eth0)" = "192.168.50.42 192.168.50.1 192.168.50.1" ] && ok "DHCP gives the reserved address" || die "DHCP gives the reserved address"
sleep 7
no_ "unconfirmed change is undone: table" nft list table inet spudrouter
no_ "unconfirmed change is undone: VLAN" ip link show lan0.20
ip addr show lan0 | grep >/dev/null 192.168.50.1 && die "unconfirmed change is undone: address" || ok "unconfirmed change is undone: address"

api POST apply "$(cfg managed)" >/dev/null
kill -9 $pid; pkill -9 dnsmasq || true; sleep .3; start
no_ "crash before confirming restores the old state" nft list table inet spudrouter
echo "safety: $pass checks passed"; kill $pid; exit
fi

change "$(cfg managed)"; ok "apply and confirm"
read -r ip _ < <(in_ guest python3 "$bin/dhcp.py" eth0) || die "guest DHCP"
case $ip in 192.168.60.1[0-5]?) ok "guest VLAN gets its own range";; *) die "guest VLAN gets its own range ($ip)";; esac
in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add "$ip/24" dev eth0; in_ guest ip route add default via 192.168.60.1
P="ping -c1 -W1"
yes_ "home reaches the internet through a Docker drop policy" in_ home $P 198.51.100.7
yes_ "guest reaches the internet" in_ guest $P 198.51.100.7
no_  "guest cannot reach home" in_ guest $P 192.168.50.42
yes_ "home reaches guest" in_ home $P "$ip"
yes_ "home opens the panel" in_ home curl -fsm2 http://192.168.50.1:8480/healthz
no_  "guest cannot open the panel" in_ guest curl -fsm2 http://192.168.60.1:8480/healthz
no_  "internet side cannot open the panel" in_ isp curl -fsm2 http://203.0.113.2:8480/healthz
in_ isp ip route add 192.168.50.0/24 via 203.0.113.2
no_  "internet side cannot reach into home" in_ isp $P 192.168.50.42
in_ home python3 -c "
import socket
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.settimeout(2)
s.sendto(b'\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x06laptop\x03lan\x00\x00\x01\x00\x01',('192.168.50.1',53))
assert socket.inet_aton('192.168.50.42') in s.recv(512)" && ok "local name resolves" || die "local name resolves"

in_ home python3 -m http.server 8000 -d /proc/self/fdinfo >/dev/null 2>&1 & sleep .5
change "$(cfg managed "c['forwards']=[dict(name='web',proto='tcp',port=8080,toIp='192.168.50.42',toPort=8000)]")"
yes_ "port forward" in_ isp curl -fsm2 http://203.0.113.2:8080/
sleep 7; api GET devices | python3 -c "
import json,sys
d={x['id']:x for x in json.load(sys.stdin)}['$hmac']
assert d['online'] and d['ips']==['192.168.50.42'] and d['host']=='laptop',d
assert d['up']>0,d" && ok "device found, named and measured" || die "device found, named and measured"
change "$(cfg managed "c['blocked']=['$hmac']")"
no_ "blocked device has no internet" in_ home $P 198.51.100.7
change "$(cfg managed "c['blocked']=[]; c['forwards']=[]")"
yes_ "unblocked device is back online" in_ home $P 198.51.100.7

nft delete table inet spudrouter; pkill dnsmasq
for _ in $(seq 40); do nft list table inet spudrouter >/dev/null 2>&1 && pgrep dnsmasq >/dev/null && break; sleep .5; done
yes_ "deleted firewall table is repaired" nft list table inet spudrouter
yes_ "dead DHCP server is restarted" pgrep dnsmasq
kill $pid; wait $pid 2>/dev/null || true
yes_ "internet keeps working while the router program is stopped" in_ home $P 198.51.100.7
start; signin login '{"password":"correct horse"}'
api GET config | grep >/dev/null '"mode":"managed"' && ok "configuration survives a restart" || die "configuration survives a restart"

change "$(cfg observe)"
no_ "observe mode removes the table" nft list table inet spudrouter
no_ "observe mode removes the VLAN" ip link show lan0.20
ip addr show lan0 | grep >/dev/null 192.168.50.1 && die "observe mode removes the address" || ok "observe mode removes the address"
nft list chain ip filter DOCKER-USER | grep >/dev/null spudrouter && die "observe mode cleans Docker's chain" || ok "observe mode cleans Docker's chain"
ip addr show wan0 | grep >/dev/null 203.0.113.2 && ok "host's own addresses are untouched" || die "host's own addresses are untouched"
echo "routing: $pass checks passed"
kill $pid
