# shellcheck shell=bash
# Sourced by test-netns.sh: rules between networks, port forwards and local names.
P="ping -c1 -W1"
is() { [ "$2" = "$3" ] && ok "$1" || die "$1 (got '$2', wanted '$3')"; }
ask() { in_ "$1" python3 -c "
import socket
q=b'\x12\x34\x01\0\0\x01\0\0\0\0\0\0'+b''.join(bytes([len(p)])+p.encode() for p in '$3'.split('.'))+b'\0\0\x01\0\x01'
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.settimeout(2);s.sendto(q,('$2',53));r=s.recv(512)
print(socket.inet_ntoa(r[-4:]) if r[7] else '')" 2>/dev/null || true; }
get() { in_ "$1" curl -fsm2 -o /dev/null "$2"; }

in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add 192.168.60.77/24 dev eth0; in_ guest ip route add default via 192.168.60.1
in_ isp ip addr add 203.0.113.50/24 dev eth0
for p in 8000 8001 8002; do in_ home python3 -m http.server $p -d /proc/self/fdinfo >/dev/null 2>&1 & done
in_ home dnsmasq -C /dev/null -k -p 5353 -u root -g root --no-resolv --no-hosts --address=/x.corp.example/10.77.0.1 -x "$bin/corp.pid" 2>/dev/null &
sleep .6
fwd="dict(name='range',proto='both',port=8000,portEnd=8001,toIp='192.168.50.42',toPort=8000,source='',off=False)"
only="dict(name='only',proto='tcp',port=9000,portEnd=0,toIp='192.168.50.42',toPort=8002,source='203.0.113.50',off=False)"
rules="c['rules']=[dict(name='one box',action='allow',**{'from':'guest'},fromIp='',to='home',toIp='192.168.50.42',proto='tcp',ports='8000-8001',off=False),
 dict(name='no web',action='deny',**{'from':'home'},fromIp='192.168.50.42',to='internet',toIp='',proto='tcp',ports='81',off=False),
 dict(name='panel',action='allow',**{'from':'guest'},fromIp='',to='router',toIp='',proto='tcp',ports='8480',off=False)]"
change "$(cfg managed "c['forwards']=[$fwd,$only]; $rules
c['dns']['records']=[dict(name='nas.lan',ip='192.168.50.9'),dict(name='*.apps.lan',ip='192.168.50.8')]")"
yes_ "forwards a port range: first" get isp http://203.0.113.2:8000/
yes_ "forwards a port range: last" get isp http://203.0.113.2:8001/
no_ "but not the port after it" get isp http://203.0.113.2:8002/
no_ "a forward with a sender refuses others" get isp http://203.0.113.2:9000/
yes_ "and serves that sender" in_ isp curl -fsm2 --interface 203.0.113.50 -o /dev/null http://203.0.113.2:9000/
yes_ "a rule lets guests reach one port at home" get guest http://192.168.50.42:8000/
no_ "and no other" get guest http://192.168.50.42:8002/
no_ "nor a ping" in_ guest $P 192.168.50.42
is "a rule opens the panel to guests" "$(in_ guest curl -s -o /dev/null -m2 -w '%{http_code}' http://192.168.60.1:8480/)" 200
in_ isp python3 -m http.server 81 -d /proc/self/fdinfo >/dev/null 2>&1 & in_ isp python3 -m http.server 82 -d /proc/self/fdinfo >/dev/null 2>&1 & sleep .5
no_ "a rule denies one port on the internet" get home http://198.51.100.7:81/
yes_ "and leaves the rest" get home http://198.51.100.7:82/
is "own DNS name" "$(ask home 192.168.50.1 nas.lan)" 192.168.50.9
is "wildcard DNS name" "$(ask home 192.168.50.1 git.apps.lan)" 192.168.50.8
change "$(cfg managed "c['rules'][0]['off']=True; c['forwards'][0]['off']=True")"
no_ "a rule can be switched off" get guest http://192.168.50.42:8000/
no_ "a forward can be switched off" get isp http://203.0.113.2:8000/
echo "features: $pass checks passed"; cat "$bin"/*.pid | xargs -r kill 2>/dev/null || true; kill $pid
