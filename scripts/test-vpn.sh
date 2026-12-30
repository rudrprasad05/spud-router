# shellcheck shell=bash
# Sourced by test-netns.sh: a phone on the internet side connects through WireGuard.
P="ping -c1 -W1"
is() { [ "$2" = "$3" ] && ok "$1" || die "$1 (got '$2', wanted '$3')"; }
get() { in_ "$1" curl -fsm2 -o /dev/null "$2"; }
serve() { in_ "$1" python3 -m http.server "$2" -d /proc/self/fdinfo >/dev/null 2>&1 & }
in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add 192.168.60.77/24 dev eth0; in_ guest ip route add default via 192.168.60.1
serve home 80; serve isp 82

r=$(api POST vpn/keys); priv=$(jq -r .private <<<"$r"); pub=$(jq -r .public <<<"$r")
is "keys match what WireGuard computes" "$(wg pubkey <<<"$priv")" "$pub"
srv=$(api GET vpn | jq -r .key)
net() { echo "c['networks'].append(dict(id='vpn',name='VPN',parent='vpn',vlan=0,address='10.8.0.1/24',access='$1',dhcp=dict(mode='off',start='',end='',leaseMinutes=0,dns=[])))
c['vpn']=dict(port=51820,host='home.example.org',peers=[dict(name='Phone',key='$pub',ip='10.8.0.2',off=$2)])"; }
change "$(cfg managed "$(net full False); c['openPorts']=[dict(name='panel',proto='tcp',port=8480)]")"

ip netns add phone; ip link add iphone type veth peer name eth0 netns phone; ip link set iphone netns isp name eth1
in_ isp ip addr add 203.0.114.1/24 dev eth1; in_ isp ip link set eth1 up; in_ isp sysctl -qw net.ipv4.ip_forward=1
in_ phone ip addr add 203.0.114.9/24 dev eth0; in_ phone ip link set eth0 up; in_ phone ip route add 203.0.113.0/24 via 203.0.114.1
in_ phone ip link add wg0 type wireguard; in_ phone ip addr add 10.8.0.2/32 dev wg0
in_ phone wg set wg0 private-key <(echo "$priv") peer "$srv" endpoint 203.0.113.2:51820 allowed-ips 0.0.0.0/0
in_ phone ip link set wg0 up; in_ phone ip route add default dev wg0

yes_ "a phone reaches the router through the VPN" in_ phone ping -c3 -W2 10.8.0.1
yes_ "and a device at home" get phone http://192.168.50.42/
yes_ "and the internet through home" get phone http://198.51.100.7:82/
is "and the panel" "$(in_ phone curl -s -o /dev/null -m2 -w '%{http_code}' http://10.8.0.1:8480/)" 200
is "the panel shows it connected" "$(api GET vpn | jq --arg k "$pub" '[.devices[]|select(.key==$k and .handshake>0 and .down>0)]|length')" 1
is "the port is in the exposure report" "$(api GET exposure | jq -c '[.ports[]|select(.port==51820)|.open]')" '[true]'
in_ isp ip addr add 10.8.0.7/32 dev lo; in_ isp ip route add 10.8.0.1 via 203.0.113.2
no_ "a forged VPN address opens nothing" in_ isp curl -fsm2 --interface 10.8.0.7 http://10.8.0.1:8480/
no_ "nor does the VPN's address from outside" in_ isp curl -fsm2 http://10.8.0.1:8480/

api POST pause '{"target":"network:vpn"}' >/dev/null
no_ "a pause stops its internet" get phone http://198.51.100.7:82/
yes_ "but not home" get phone http://192.168.50.42/
api POST pause '{"target":"network:vpn","resume":true}' >/dev/null

change "$(cfg managed "$(net full False); c['askNew']=True; c['limits']=[dict(target='network:vpn',down=20000,up=20000)]")"
yes_ "approval of new devices does not stop it, nor does a speed limit" get phone http://198.51.100.7:82/
change "$(cfg managed "$(net internet False)")"
yes_ "with internet access only it reaches the internet" get phone http://198.51.100.7:82/
no_ "and not home" get phone http://192.168.50.42/
change "$(cfg managed "$(net internet False); c['rules']=[dict(name='files',action='allow',**{'from':'vpn'},fromIp='10.8.0.2',to='home',toIp='',proto='tcp',ports='80',off=False)]")"
yes_ "a rule lets one phone in" get phone http://192.168.50.42/

change "$(cfg managed "$(net full False)")"
ip link del spudvpn   # the phone itself waits 15 seconds before it opens a new session
yes_ "a removed VPN interface comes back" in_ phone timeout 50 sh -c 'until ping -c1 -W1 10.8.0.1; do sleep 1; done'
site() { net full False | sed "s|off=False)|off=False,networks=['$1'])|"; }
in_ phone ip addr add 10.77.0.1/24 dev lo
grep >/dev/null "overlaps" <<<"$(api POST plan "$(cfg managed "$(site 192.168.50.0/24)")")" && ok "refuses another house with the same addresses" || die "refuses another house with the same addresses"
grep >/dev/null "overlaps" <<<"$(api POST plan "$(cfg managed "$(site 203.0.113.0/24)")")$(api POST plan "$(cfg managed "$(site 10.0.0.0/8)")")" && ok "or with those of the VPN" || die "or with those of the VPN"
change "$(cfg managed "$(site 10.77.0.0/24)")"
yes_ "home reaches the network behind another router" in_ home $P 10.77.0.1
yes_ "and is reached from there" in_ phone curl -fsm2 -o /dev/null --interface 10.77.0.1 http://192.168.50.42/
is "and the panel is, too" "$(in_ phone curl -s -o /dev/null -m2 -w '%{http_code}' --interface 10.77.0.1 http://10.8.0.1:8480/)" 200
in_ isp ip addr add 10.77.0.7/32 dev lo
no_ "a forged address of that network opens nothing" in_ isp curl -fsm2 --interface 10.77.0.7 http://203.0.113.2:8480/
ip route del 10.77.0.0/24; for _ in $(seq 50); do ip route | grep >/dev/null 10.77.0.0 && break; sleep .5; done
yes_ "a removed route comes back" in_ home $P 10.77.0.1
change "$(cfg managed "$(net full False)")"
is "without the network its route is gone" "$(ip route | grep -c 10.77.0.0)" 0
change "$(cfg managed "$(net full True)")"
no_ "a device can be switched off" in_ phone $P 10.8.0.1
change "$(cfg managed "c['rules']=[]; c['limits']=[]")"
no_ "without a VPN network the interface is gone" ip link show spudvpn
is "the private key is in no backup" "$(api GET backup | grep -c "$(jq -r .private "$bin/data/vpn.json")")" 0
echo "vpn: $pass checks passed"; kill $pid
