# shellcheck shell=bash
# Sourced by test-wan.sh: a VPN provider with its own way out and its own DNS server.
ip netns add vpnco; in_ vpnco ip link set lo up
ip link add vp type veth peer name eth0 netns vpnco; ip link set vp netns isp name eth1
in_ isp ip addr add 203.0.114.1/24 dev eth1; in_ isp ip link set eth1 up; in_ isp sysctl -qw net.ipv4.ip_forward=1
in_ vpnco ip addr add 203.0.114.9/24 dev eth0; in_ vpnco ip link set eth0 up; in_ vpnco ip route add default via 203.0.114.1
in_ vpnco ip addr add 198.51.100.7/32 dev lo
ck=$(wg genkey); sk=$(wg genkey); psk=$(wg genpsk); sp=$(wg pubkey <<<"$sk")
in_ vpnco ip link add wg0 type wireguard; in_ vpnco ip addr add 10.66.0.1/24 dev wg0
in_ vpnco wg set wg0 listen-port 51820 private-key <(echo "$sk") peer "$(wg pubkey <<<"$ck")" preshared-key <(echo "$psk") allowed-ips 10.66.0.2/32
in_ vpnco ip link set wg0 up
in_ vpnco python3 scripts/fake-internet.py vpnco & : >"$bin/asked"
AT=10.66.0.1 in_ vpnco python3 scripts/fake-dns.py - - "$bin/asked" &
file() { printf '[Interface]\nPrivateKey = %s\nAddress = 10.66.0.2/32, fc00::2/128\nDNS = 10.66.0.1\n\n[Peer]\nPublicKey = %s\nPresharedKey = %s\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = 203.0.114.9:51820\n' "$ck" "$1" "$psk" | jq -Rs '{File:.}'; }
asks() { in_ "$1" python3 scripts/ask.py "$2" where.example.org 2>/dev/null || true; }

r=$(api POST vpn/import "$(file "$sp")")
grep >/dev/null '"address":"10.66.0.2/32"' <<<"$r" && ok "reads the provider's file" || die "reads the provider's file: $r"
api POST vpn/import '{"File":"hello"}' | grep >/dev/null "not a WireGuard file" && ok "refuses another file" || die "refuses another file"
dead=$(jq -c --arg k "$(wg genkey | wg pubkey)" '.key=$k' <<<"$r")
t="c['tunnels']=[dict(json.loads('''$r'''),id='t1',name='Provider')]"
t2="c['tunnels']=[dict(json.loads('''$dead'''),id='t1',name='Provider')]"
G="network:guest" H="device:$hmac"
L "$t"
runs "nothing uses the VPN by itself" isp 10; runs "nor do guests" isp 3 guest
L "$t; c['balance']=True"
for _ in 1 2 3 4 5 6 7 8; do who; echo; done | grep >/dev/null vpnco && die "balancing leaves the VPN alone" || ok "balancing leaves the VPN alone"
two="$two; c['balance']=False"
L "$t; c['paths']=[dict(target='$H',wan='vpn:t1',only=True)]"
runs "a chosen device comes out at the provider" vpnco 12; runs "the others do not" isp 2 guest
[ "$(curl -sm3 http://198.51.100.7/who)" = isp ] && ok "nor does the router itself" || die "nor does the router itself"
: >"$bin/asked"
[ "$(asks home 192.168.50.1)" = 1.1.1.1 ] && [ "$(wc -l <"$bin/asked")" = 1 ] && ok "its DNS questions go to the provider" || die "its DNS questions go to the provider"
asks guest 192.168.60.1 >/dev/null
[ "$(wc -l <"$bin/asked")" = 1 ] && ok "those of others do not" || die "those of others do not"
yes_ "it still reaches the other networks" in_ home ping -c1 -W1 192.168.60.77

ip link del spudc-t1
for _ in $(seq 30); do if [ "$(in_ home curl -sm.4 http://198.51.100.7/who || true)" = isp ]; then die "when the tunnel breaks nothing goes around it"; fi; done
ok "when the tunnel breaks nothing goes around it"
runs "and it is repaired" vpnco 45
api GET vpn | jq -c '.tunnels["vpn:t1"]' | grep >/dev/null '"endpoint":"203.0.114.9:51820"' && ok "the panel shows the tunnel" || die "the panel shows the tunnel"
api GET backup | grep >/dev/null -F "$ck" && die "the private key is in no backup" || ok "the private key is in no backup"

L "$t; c['paths']=[dict(target='$G',wan='vpn:t1',only=False)]"
runs "a whole network can use it" vpnco 12 guest; runs "without the others" isp 3
[ "$(asks guest 192.168.60.1)" = 1.1.1.1 ] && ok "guests get the provider's DNS too" || die "guests get the provider's DNS too"
L "$t2; c['paths']=[dict(target='$H',wan='vpn:t1',only=False)]"
runs "without a working tunnel the device uses the normal connection, if allowed" isp 8
L "$t2; c['paths']=[dict(target='$H',wan='vpn:t1',only=True)]"
no_ "and has no internet if not" who
two="$two; c['paths']=[]; c['tunnels']=[]"
