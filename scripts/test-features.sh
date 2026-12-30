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

# --- Pausing by hand, without a review
web=http://198.51.100.7:82/
yes_ "home reaches the internet" get home $web
api POST pause '{"target":"network:home"}' >/dev/null
no_ "a paused network has no internet" get home $web
yes_ "but still reaches the router" in_ home $P 192.168.50.1
yes_ "and other networks go on" get guest $web
grep >/dev/null '"network:home":0' <<<"$(api GET pauses)" && ok "the panel sees the pause" || die "the panel sees the pause: $(api GET pauses)"
api POST pause '{"target":"network:home","resume":true}' >/dev/null
yes_ "resuming works at once" get home $web
api POST pause "{\"target\":\"device:$hmac\",\"minutes\":5}" >/dev/null
no_ "one device can be paused" get home $web
kill $pid; wait $pid 2>/dev/null || true; start; signin login '{"password":"correct horse"}'
no_ "a pause survives a restart" get home $web
api POST pause "{\"target\":\"device:$hmac\",\"resume\":true}" >/dev/null
yes_ "and ends when the owner says so" get home $web
is "an unknown network cannot be paused" "$(api POST pause '{"target":"network:x"}' | jq -r 'has("error")')" true

# --- New devices wait for approval
api POST devices/accept "{\"ids\":[\"$hmac\"],\"known\":false}" >/dev/null
r=$(api POST plan "$(cfg managed "c['askNew']=True")")
grep >/dev/null "not marked as known" <<<"$r" && ok "warns about devices that lose the internet" || die "warns about devices that lose the internet: $r"
change "$(cfg managed "c['askNew']=True")"
no_ "a new device has no internet" get home $web
yes_ "but reaches the router" in_ home $P 192.168.50.1
api POST devices/accept "{\"ids\":[\"$hmac\"],\"known\":true}" >/dev/null
yes_ "accepting it works at once" get home $web
api POST devices/accept "{\"ids\":[\"$hmac\"],\"known\":false}" >/dev/null
no_ "taking it back too" get home $web
api POST devices/accept '{"all":true,"known":true}' >/dev/null
yes_ "all devices can be accepted together" get home $web

# --- Ports that Docker publishes
ip netns add box; ip link add docker0 type bridge; ip addr add 172.17.0.1/16 dev docker0; ip link set docker0 up
ip link add veth9 type veth peer name eth0 netns box; ip link set veth9 master docker0 up
in_ box ip addr add 172.17.0.2/16 dev eth0; in_ box ip link set eth0 up; in_ box ip route add default via 172.17.0.1
in_ box python3 -m http.server 80 -d /proc/self/fdinfo >/dev/null 2>&1 &
nft -f - <<N
table ip nat { chain DOCKER { type nat hook prerouting priority dstnat;
 iifname != "docker0" tcp dport 7000 counter dnat to 172.17.0.2:80
 iifname != "docker0" tcp dport 7001 counter dnat to 172.17.0.2:80
}; }
table ip filter { chain FORWARD { oifname "docker0" accept; iifname "docker0" accept; }; }
N
sleep .6
yes_ "a container port is open as Docker wants it" get isp http://203.0.113.2:7000/
is "the report shows it" "$(api GET exposure | jq '[.ports[]|select(.kind=="container" and .open)]|length')" 2
change "$(cfg managed "c['closeContainers']=True; c['containerPorts']=[dict(name='web',proto='tcp',port=7001)]; c['forwards']=[$fwd]")"
no_ "closing containers works" get isp http://203.0.113.2:7000/
yes_ "except the chosen port" get isp http://203.0.113.2:7001/
yes_ "home still reaches the container" get home http://192.168.50.1:7000/
yes_ "and port forwards go on" get isp http://203.0.113.2:8000/
is "the report agrees" "$(api GET exposure | jq -c '[.ports[]|select(.open and .kind!="forward")|.port]')" '[7001]'

# --- API keys
key=$(api POST keys '{"name":"test","write":false}' | jq -r .key); wkey=$(api POST keys '{"name":"test2","write":true}' | jq -r .key)
with() { curl -s -o /dev/null -m5 -w '%{http_code}' -H "Authorization: Bearer $1" -X "$2" ${4:+-d "$4"} "localhost:8480/$3"; }
is "a read key reads" "$(with "$key" GET api/devices)" 200
is "it cannot change anything" "$(with "$key" POST api/pause '{"target":"network:home"}')" 403
is "a write key can" "$(with "$wkey" POST api/pause '{"target":"network:home","resume":true}')" 200
is "no key opens secrets" "$(with "$wkey" GET api/notify)" 403
is "nor makes other keys" "$(with "$wkey" POST api/keys '{"name":"x"}')" 403
is "a wrong key gets nothing" "$(with "${key}0" GET api/devices)" 401
is "metrics need a key" "$(with x GET metrics)" 401
curl -s -H "Authorization: Bearer $key" localhost:8480/metrics >"$bin/metrics"
grep >/dev/null '^spudrouter_wan_active{name="wan0",interface="wan0"} 1$' "$bin/metrics" && ok "metrics show the connection" || die "metrics show the connection: $(head -40 "$bin/metrics")"
[ -z "$(grep -vE '^(# (HELP|TYPE) |spudrouter_[a-z_]+(\{.*\})? [0-9.e+-]+$)' "$bin/metrics")" ] && ok "and are well formed" || die "and are well formed"

# --- Tools
is "ping" "$(api POST tools/trace '{"target":"198.51.100.7","ping":true}' | jq -c '[.hops[]|.address]|unique')" '["198.51.100.7"]'
is "trace ends at the target" "$(api POST tools/trace '{"target":"198.51.100.7"}' | jq -r '.hops[-1].address')" 198.51.100.7
in_ home python3 -c "
import socket
s=socket.socket(socket.AF_PACKET,socket.SOCK_RAW,socket.htons(0x0842));s.bind(('eth0',0x0842));s.settimeout(4)
d=s.recv(200);print(d[14:20]==b'\xff'*6 and d[20:26].hex(':'))" >"$bin/wake" & w=$!
sleep .3; api POST tools/wake "{\"id\":\"$hmac\"}" >/dev/null; wait $w || true
is "wake signal reaches the device" "$(cat "$bin/wake")" "$hmac"
(sleep .7; in_ home $P 192.168.50.1; in_ guest $P 192.168.60.1) >/dev/null 2>&1 &
curl -s -b "$bin/jar" -H "X-Spudrouter-Key: $(cat "$bin/key")" -H 'X-Spudrouter: 1' -d '{"interface":"lan0","address":"192.168.50.42","seconds":2}' localhost:8480/api/tools/capture >"$bin/cap"
python3 - "$bin/cap" <<'Y' && ok "a recording has the device's packets and no others" || die "a recording has the device's packets and no others"
import struct,sys
b=open(sys.argv[1],'rb').read(); assert b[:4]==b'\xd4\xc3\xb2\xa1'; p,n=24,0
while p<len(b):
    l=struct.unpack('<I',b[p+8:p+12])[0]; f=b[p+16:p+16+l]; p+=16+l; n+=1
    assert bytes([192,168,50,42]) in f and bytes([192,168,60,77]) not in f
assert n>=2 and p==len(b)
Y
api POST viewer '{"password":"looking only"}' >/dev/null
look() { curl -s -o /dev/null -w '%{http_code}' -b "$bin/jar2" -c "$bin/jar2" -H "X-Spudrouter-Key: $(cat "$bin/key2" 2>/dev/null)" -H 'X-Spudrouter: 1' -H 'Content-Type: application/json' -X "$1" "localhost:8480/api/$2" ${3:+-d "$3"}; }
curl -s -c "$bin/jar2" -H 'X-Spudrouter: 1' -H 'Content-Type: application/json' -d '{"password":"looking only"}' localhost:8480/api/login | jq -r .key >"$bin/key2"
[ "$(look GET devices) $(look GET config) $(look POST pause '{}') $(look GET keys) $(look POST viewer '{"password":""}')" = "200 200 403 403 403" ] && ok "the second password only looks" || die "the second password only looks"
api POST update '{"when":"3"}' | grep >/dev/null '"when":"3"' && [ "$(cat "$bin/data/update.when")" = 3 ] && ok "the owner chooses when updates happen" || die "the owner chooses when updates happen"
api POST update '{"when":"$(id)"}' | grep >/dev/null error && ok "and nothing but a time" || die "and nothing but a time"
echo "features: $pass checks passed"; cat "$bin"/*.pid | xargs -r kill 2>/dev/null || true; kill $pid
