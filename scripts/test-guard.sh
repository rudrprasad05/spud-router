# shellcheck shell=bash
# Sourced by test-netns.sh: every check here is a way in, or a way to break the router, that an
# independent review found in v0.2.0.
P="ping -c1 -W1"
code() { local ns="$1"; shift; in_ "$ns" curl -skm2 -o /dev/null -w '%{http_code}' "$@" || true; }
is() { [ "$2" = "$3" ] && ok "$1" || die "$1 (got '$2', wanted '$3')"; }
wait_() { local n="$1" s="$2"; shift 2; for _ in $(seq $((s * 4))); do "$@" >/dev/null 2>&1 && { ok "$n"; return; }; sleep .25; done; die "$n"; }
ask() { # namespace, server, name: the address it answers, or nothing
  in_ "$1" python3 -c "
import socket,sys
q=b'\x12\x34\x01\0\0\x01\0\0\0\0\0\0'+b''.join(bytes([len(p)])+p.encode() for p in '$3'.split('.'))+b'\0\0\x01\0\x01'
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.settimeout(2);s.sendto(q,('$2',53));r=s.recv(512)
print(socket.inet_ntoa(r[-4:]) if r[7] else '')" 2>/dev/null || true
}

if [ "$scenario" = guard ]; then
# --- Before anything is set up
in_ isp ip -6 addr add 2001:db8:1::1/64 dev eth0 nodad; ip -6 addr add 2001:db8:1::2/64 dev wan0 nodad
ip addr add 192.168.77.1/24 dev lan0; in_ home ip addr add 192.168.77.5/24 dev eth0
in_ isp ip route add 192.168.77.0/24 via 203.0.113.2
is "panel closed to the internet over IPv6 before setup" "$(code isp 'http://[2001:db8:1::2]:8480/')" 403
is "panel closed to the internet at the home address" "$(code isp http://192.168.77.1:8480/)" 403
is "panel open at home" "$(code home http://192.168.77.1:8480/)" 200
is "panel answers HTTPS on the same port" "$(code home https://192.168.77.1:8480/)" 200
in_ home curl -s http://192.168.77.1:8480/api/ca.crt >"$bin/ca.crt"
in_ home curl -sv --cacert "$bin/ca.crt" https://192.168.77.1:8480/ >"$bin/tls" 2>&1 && ok "its certificate is valid for the address" || { tail -5 "$bin/tls"; die "its certificate is valid for the address"; }
is "the cookie alone does not open the API" "$(curl -s -o /dev/null -w '%{http_code}' -b "$bin/jar" localhost:8480/api/config)" 401
for _ in 1 2 3 4 5 6; do in_ home curl -s -o /dev/null -H 'X-Spudrouter: 1' -d '{"password":"wrong"}' http://192.168.77.1:8480/api/login; done
is "a guesser is locked out" "$(code home -H 'X-Spudrouter: 1' -d '{"password":"correct horse"}' http://192.168.77.1:8480/api/login)" 429
signin login '{"password":"correct horse"}'; ok "others are not"
is "guessing does not fill the log" "$(api GET events | jq '[.[]|select(.kind=="security")]|length')" 1
ip addr del 192.168.77.1/24 dev lan0; in_ home ip addr del 192.168.77.5/24 dev eth0

r=$(api POST plan "$(cfg managed "del c['interfaces']['$wan']")")
grep >/dev/null "wan0 is connected to the internet but has no role" <<<"$r" && ok "refuses while an internet card has no role" || die "refuses while an internet card has no role: $r"
ip link add vpn0 type dummy; ip link set vpn0 up; ip addr add 10.99.0.2/24 dev vpn0
ip route add default dev vpn0 table 51820; ip rule add not fwmark 51820 table 51820 priority 32764
r=$(api POST plan "$(cfg managed)"); grep >/dev/null "sends all internet traffic through vpn0" <<<"$r" && ok "refuses to go around a VPN of the host" || die "refuses to go around a VPN of the host: $r"
ip rule del priority 32764; ip link del vpn0

# --- A card nobody configured, and a host with containers
ip netns add stranger; ip link add new0 type veth peer name eth0 netns stranger
in_ stranger ip link set eth0 up; in_ stranger ip addr add 172.31.9.9/24 dev eth0; in_ stranger ip route add default via 172.31.9.1
ip link set new0 up; ip addr add 172.31.9.1/24 dev new0
ip netns add box; ip link add br-app type bridge; ip link set br-app up; ip addr add 172.30.0.1/24 dev br-app
ip link add v1 type veth peer name eth0 netns box; ip link set v1 master br-app up
in_ box ip link set lo up; in_ box ip link set eth0 up; in_ box ip addr add 172.30.0.2/24 dev eth0; in_ box ip route add default via 172.30.0.1
nft -f - <<'N'
add rule ip filter FORWARD ct state established,related accept
add rule ip filter FORWARD iifname "br-app" accept
add rule ip filter FORWARD oifname "br-app" ct status dnat accept
table ip nat { chain pre { type nat hook prerouting priority dstnat;
  fib daddr type local tcp dport 9443 dnat to 172.30.0.2:9000
  fib daddr type local udp dport 53 iifname "lan0.20" dnat to 172.30.0.2:53
}
}
N
in_ box python3 -m http.server 9000 -d /proc/self/fdinfo >/dev/null 2>&1 &
in_ box dnsmasq -C /dev/null -k -u root -g root --no-resolv --no-hosts --address=/box.test/198.51.100.99 -x "$bin/box.pid" 2>/dev/null &
in_ isp ip addr add 10.66.0.1/24 dev lo; ip route add 10.66.0.0/24 via 203.0.113.1

change "$(cfg managed)"; ok "takes over"
in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add 192.168.60.77/24 dev eth0; in_ guest ip route add default via 192.168.60.1
is "unknown card cannot open the panel" "$(code stranger http://172.31.9.1:8480/)" 000
no_ "unknown card cannot reach home" in_ stranger $P 192.168.50.42
is "containers reach the router" "$(code box http://172.30.0.1:8480/)" 200
yes_ "containers reach the internet side" in_ box $P 203.0.113.2
yes_ "home opens a published container port" in_ home curl -fsm2 http://192.168.50.1:9443/
no_ "home cannot open an unpublished one" in_ home curl -fsm2 http://172.30.0.2:9000/
yes_ "guest reaches the internet" in_ guest $P 198.51.100.7
no_ "guest cannot reach private networks behind the internet card" in_ guest $P 10.66.0.1
yes_ "home can" in_ home $P 10.66.0.1
is "guest may use a DNS server in a container" "$(ask guest 192.168.60.1 box.test)" 198.51.100.99
in_ home dnsmasq -C /dev/null -k -u root -g root --no-resolv --no-hosts --address=/home.test/198.51.100.98 -x "$bin/home.pid" 2>/dev/null &
change "$(cfg managed "c['networks'][1]['dhcp']['dns']=['192.168.50.42']")"
is "guest may use a DNS server at home that DHCP names" "$(ask guest 192.168.50.42 home.test)" 198.51.100.98
no_ "and nothing else there" in_ guest $P 192.168.50.42

in_ isp nft -f - <<'N'
table ip t { set bad { type ipv4_addr; flags dynamic; size 64; }
  chain c { type filter hook prerouting priority 0; ip saddr 10.1.1.1 add @bad { ip saddr }
}
}
N
in_ home ip addr add 10.1.1.1/32 dev lo; in_ home $P -I 10.1.1.1 198.51.100.7 >/dev/null 2>&1 || true
in_ isp nft list set ip t bad | grep >/dev/null elements && die "made-up sources stay inside" || ok "made-up sources stay inside"

in_ home python3 "$bin/dhcp.py" eth0 wpad >/dev/null || die "DHCP with a name"
is "a device cannot become wpad" "$(ask home 192.168.50.1 wpad.lan)" ""
in_ guest python3 "$bin/dhcp.py" eth0 nas >/dev/null || die "guest DHCP with a name"
is "a guest cannot take a home name" "$(ask home 192.168.50.1 nas.lan)" ""
is "DHCP and DNS do not run as root" "$(ps -o user= -p "$(pgrep -f "$bin/data/dnsmasq" | head -1)")" dnsmasq

else # damage
change "$(cfg managed)"
nft flush table inet spudrouter
wait_ "a flushed table is repaired" 20 sh -c 'nft list chain inet spudrouter forward | grep drop'
nft add rule inet spudrouter input accept
wait_ "a foreign rule in our table is removed" 20 sh -c '! nft list chain inet spudrouter input | tail -3 | grep -x "[[:space:]]*accept"'
is "healthy" "$(curl -s -o /dev/null -w '%{http_code}' localhost:8480/healthz)" 200
pkill -f "$bin/data/dnsmasq"; python3 -c "
import socket,time
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.bind(('192.168.50.1',53)); time.sleep(60)" & blocker=$!
wait_ "health check fails while DNS cannot start" 25 sh -c '[ "$(curl -s -o /dev/null -w "%{http_code}" localhost:8480/healthz)" = 503 ]'
no_ "so does the container's own check" "$bin/spudrouter" health
kill $blocker; wait $blocker 2>/dev/null || true
wait_ "a failed repair is tried again" 30 curl -fs localhost:8480/healthz

in_ guest ip link add link trunk name eth1 type vlan id 30; in_ guest ip link set eth1 up; in_ guest ip addr add 10.8.8.1/24 dev eth1
in_ guest dnsmasq -C /dev/null -k -p0 -u root -g root -i eth1 --bind-interfaces -F 10.8.8.10,10.8.8.20,1h -l "$bin/l2" -x "$bin/p2" 2>/dev/null & sleep .4
r=$(api POST plan "$(cfg managed "c['networks'].append(dict(id='iot',name='IoT',parent='$lan',vlan=30,address='192.168.70.1/24',access='isolated',dhcp=d(70)))")")
grep >/dev/null "IoT already has a DHCP server at 10.8.8.1" <<<"$r" && ok "finds a DHCP server inside a new VLAN" || die "finds a DHCP server inside a new VLAN: $(jq -c .errors <<<"$r")"
ip link | grep >/dev/null spudprobe && die "and removes the probe link" || ok "and removes the probe link"

r=$(api POST apply "$(cfg managed "c['networks'][0].update(address='192.168.51.1/24'); c['networks'][0]['dhcp'].update(start='192.168.51.100',end='192.168.51.150'); c['reservations']=[]")")
grep >/dev/null '"pendingDeadline":[0-9]' <<<"$r" || die "move the router: $r"
in_ home ip addr add 192.168.50.42/24 dev eth0 2>/dev/null || true
is "the router answers at its old address until the move is confirmed" "$(code home http://192.168.50.1:8480/)" 200
in_ home ip addr add 192.168.51.42/24 dev eth0
is "and at the new one" "$(code home http://192.168.51.1:8480/)" 200
api POST confirm >/dev/null
ip addr show lan0 | grep >/dev/null 192.168.50.1/ && die "the old address goes after that" || ok "the old address goes after that"

kill $pid; wait $pid 2>/dev/null || true
nft delete table inet spudrouter
nft -f "$bin/data/early.nft" && ok "the ruleset for the start of the host loads by itself" || die "early ruleset"
echo '{ broken' >"$bin/data/config.json"; echo '{' >"$bin/data/devices.json"
start; signin login '{"password":"correct horse"}'
api GET config | grep >/dev/null '"mode":"managed"' && ok "a damaged configuration falls back to the last good one" || die "a damaged configuration falls back to the last good one"
kill $pid; wait $pid 2>/dev/null || true
echo '{ broken' >"$bin/data/config.json"
yes_ "release works with a damaged configuration" "$bin/spudrouter" release
no_ "and removes the table" nft list table inet spudrouter
[ ! -e "$bin/data/early.nft" ] && ok "and the ruleset for the start" || die "and the ruleset for the start"
fi
echo "$scenario: $pass checks passed"; cat "$bin"/*.pid "$bin/p2" 2>/dev/null | xargs -r kill 2>/dev/null || true; kill $pid 2>/dev/null || true
