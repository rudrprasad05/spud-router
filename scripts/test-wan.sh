# shellcheck shell=bash
# Sourced by test-netns.sh: two providers, switching, limits, data plans and schedules.
P="ping -c1 -W1"
who() { in_ "${1:-home}" curl -sm3 http://198.51.100.7/who; }
runs() { # name, wanted provider, seconds, network
  local w="" _; for _ in $(seq $(($3 * 2))); do w=$(who "${4:-home}" || true); [ "$w" = "$2" ] && { ok "$1"; return; }; sleep .5; done; die "$1 (runs through '$w')"
}
wan_() { api GET wan | python3 -c "import json,sys;l={x['interface']:x for x in json.load(sys.stdin)};print($1)"; }
kbit() { # direction, namespace: speed of a two second transfer
  in_ "${2:-home}" python3 - "$1" <<'P'
import socket, sys, time
s = socket.create_connection(("198.51.100.7", 80), 5); s.settimeout(4)
if sys.argv[1] == "down":
    s.sendall(b"GET /down?bytes=100000000000 HTTP/1.0\r\n\r\n"); n = 0
    s.recv(65536); time.sleep(.7); t = time.time()
    s.setblocking(True); s.settimeout(4)
    while time.time() - t < 2.5: n += len(s.recv(65536))
else:
    s.setsockopt(socket.SOL_SOCKET, socket.SO_SNDBUF, 30000)
    s.sendall(b"POST /up HTTP/1.0\r\nContent-Length: 100000000000\r\n\r\n"); b = bytes(8000)
    t = time.time()
    while time.time() - t < .8: s.sendall(b)
    n, t = 0, time.time()
    while time.time() - t < 2.5: n += s.send(b)
print(int(n * 8 / 1000 / (time.time() - t)))
P
}
about() { [ "$2" -ge $(($3 * 60 / 100)) ] && [ "$2" -le $(($3 * 130 / 100)) ] && ok "$1 ($2 of $3 kbit/s)" || die "$1 ($2, wanted about $3 kbit/s)"; }
free_() { [ "$2" -gt 20000 ] && ok "$1" || die "$1 ($2 kbit/s)"; }

L() { change "$(cfg managed "$two; $1")"; sleep 4; }
seen() { change "$(cfg managed "$two")"; runs "online" isp 10; who guest >/dev/null; sleep 8; api GET devices | grep >/dev/null '192.168.50.42' || die "device seen"; }

two="c['interfaces']['$wan1']='wan'; c['wans']=[dict(mac='$wan',name='Fibre'),dict(mac='$wan1',name='Mobile')]"
before=$(ip -4 rule; ip -4 route show table all | sort; tc qdisc show; ip -br link | awk '{print $1}')
in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add 192.168.60.77/24 dev eth0; in_ guest ip route add default via 192.168.60.1

if [ "$scenario" = wan ]; then
main=$(ip -4 route)
change "$(cfg managed "$two")"
runs "priority order beats the host's own metric" isp 10
[ "$main" = "$(ip -4 route | grep -v 192.168.)" ] && ok "the host's own routes are not edited" || die "the host's own routes are not edited"
wan_ "l['wan0']['active'] and not l['wan1']['active'] and l['wan1']['internet']" | grep >/dev/null True && ok "panel shows the connection in use" || die "panel shows the connection in use"

api POST wan/select "{\"mac\":\"$wan1\"}" | grep >/dev/null '"pinned":true' && ok "switch by hand" || die "switch by hand"
runs "traffic follows at once" isp2 1
[ "$(curl -sm3 http://198.51.100.7/who)" = isp2 ] && ok "the router itself follows" || die "the router itself follows"
kill $pid; wait $pid 2>/dev/null || true
runs "the choice holds while the router program is stopped" isp2 1
start; signin login '{"password":"correct horse"}'
runs "and after its restart" isp2 1

in_ isp2 ip addr del 198.51.100.7/32 dev lo; t=$SECONDS
runs "fails over when the internet behind a live cable dies" isp 25; echo "     after $((SECONDS - t)) s"
api POST wan/select "{\"mac\":\"$wan1\"}" | grep >/dev/null "does not reach the internet" && ok "refuses to switch to a dead connection" || die "refuses to switch to a dead connection"
in_ isp2 ip addr add 198.51.100.7/32 dev lo
runs "returns to the chosen one" isp2 60
api POST wan/select '{"mac":""}' >/dev/null; runs "automatic again" isp 2
ip link set wan0 down; t=$SECONDS
runs "fails over when the cable is pulled" isp2 10; echo "     after $((SECONDS - t)) s"
ip link set wan0 up; ip route add default via 203.0.113.1 metric 100
runs "returns to the first one" isp 60

in_ home python3 -m http.server 8000 -d /proc/self/fdinfo >/dev/null 2>&1 & sleep .5
change "$(cfg managed "$two; c['forwards']=[dict(name='web',proto='tcp',port=8080,toIp='192.168.50.42',toPort=8000)]")"
yes_ "port forward on the connection in use" in_ isp curl -fsm3 http://203.0.113.2:8080/
yes_ "port forward on the spare connection" in_ isp2 curl -fsm3 http://192.0.2.2:8080/
yes_ "port forward from inside the house" in_ home curl -fsm3 http://203.0.113.2:8080/
yes_ "guests may use a public port" in_ guest curl -fsm3 http://203.0.113.2:8080/
no_ "guests still cannot reach it directly" in_ guest curl -fsm2 http://192.168.50.42:8000/

elif [ "$scenario" = lines ]; then
change "$(cfg managed "$two; c['wans'][0].update(dataGb=10)")"; runs "online" isp 10
api POST wan/used "{\"mac\":\"$wan\",\"gb\":10.5}" >/dev/null
runs "leaves a connection whose data plan is used up" isp2 6
ip link set wan1 down
runs "but still uses it when it is the only one" isp 15
change "$(cfg managed "$two; c['wans'][0].update(dataGb=10,atLimit='stop')")"; sleep 4
no_ "unless it must stop at the limit" in_ home curl -fsm2 http://198.51.100.7/who
ip link set wan1 up; ip route add default via 192.0.2.1 metric 50
change "$(cfg managed "$two")"; runs "no plan, no limit" isp 60

in_ isp tc qdisc add dev eth0 root tbf rate 600kbit burst 4k latency 100ms
change "$(cfg managed "$two; c['wans'][0].update(minDown=1000)")"
api POST wan/test "{\"mac\":\"$wan\"}" | python3 -c "
import json,sys
l=[x for x in json.load(sys.stdin) if x['interface']=='wan0'][0]; assert 300<l['down']<900 and l['up']>5000,l" && ok "measures download and upload" || die "measures download and upload: $(api GET wan)"
runs "leaves a line below the minimum speed" isp2 40
elif [ "$scenario" = limits ]; then
seen
L "c['limits']=[dict(target='device:$hmac',down=4000,up=2000)]"
about "device download limit" "$(kbit down)" 4000
about "device upload limit" "$(kbit up)" 2000
in_ home ip addr add 192.168.50.177/24 dev eth0; in_ home ip route replace default via 192.168.50.1 src 192.168.50.177
about "a second address does not shed the limit" "$(kbit down)" 4000
in_ home ip addr del 192.168.50.177/24 dev eth0; in_ home ip route replace default via 192.168.50.1
free_ "other devices keep full speed" "$(kbit down guest)"
in_ home python3 -c "
import socket,threading,time
s=socket.create_server(('192.168.50.42',9000)); c,_=s.accept(); n=0; t=time.time()
while time.time()-t<2:
    b=c.recv(1<<20)
    if not b: break
    n+=len(b)
print(n)" >"$bin/lan" & p=$!; sleep .5
timeout 3 python3 -c "
import socket
s=socket.create_connection(('192.168.50.42',9000))
while 1: s.sendall(bytes(1<<16))" 2>/dev/null || true
wait $p; [ "$(cat "$bin/lan")" -gt 20000000 ] && ok "traffic inside the house is not limited" || die "traffic inside the house is not limited ($(cat "$bin/lan") bytes)"
api POST wan/select "{\"mac\":\"$wan1\"}" >/dev/null; runs "second connection" isp2 3
about "the limit follows to the other connection" "$(kbit up)" 2000
api POST wan/select '{"mac":""}' >/dev/null

elif [ "$scenario" = paths ]; then
D="device:$hmac"
L "c['paths']=[dict(target='$D',wan='$wan1',only=False)]"
runs "a device can have its own connection" isp2 10
runs "the others keep the first one" isp 20 guest
in_ home ping -c1 -W1 192.168.60.77 >/dev/null && ok "and it still reaches the other networks" || die "and it still reaches the other networks"
in_ isp2 ip addr del 198.51.100.7/32 dev lo
runs "without internet there it uses the other one" isp 25
in_ isp2 ip addr add 198.51.100.7/32 dev lo
runs "and returns" isp2 60
L "c['paths']=[dict(target='network:guest',wan='$wan1',only=True)]"
runs "a network too" isp2 5 guest; runs "not the others" isp 5
ip link set wan1 down
no_ "with a kill switch nothing leaves through another connection" who guest
sleep 6; no_ "also after the switch" who guest
runs "the others are not touched" isp 5
ip link set wan1 up; ip addr replace 192.0.2.2/24 dev wan1; ip route replace default via 192.0.2.1 metric 50
runs "and it works again with its connection" isp2 60 guest
[ "$(ip netns exec guest curl -sm2 -o /dev/null -w '%{http_code}' http://192.168.60.1:8480/)" = 000 ] && ok "guests still cannot open the panel" || die "guests still cannot open the panel"

elif [ "$scenario" = balance ]; then
L "c['balance']=True"; sleep 4
in_ isp ip addr add 198.51.100.64/26 dev lo; in_ isp2 ip addr add 198.51.100.64/26 dev lo
spread() { for i in $(seq 70 109); do in_ home curl -sm3 "http://198.51.100.$i/who"; echo; done | sort | uniq -c | awk '{print $2 "=" $1}' | xargs; }
n=$(spread); a=$(sed -n 's/.*isp=\([0-9]*\).*/\1/p' <<<"$n"); [ "${a:-0}" -ge 8 ] && [ "$a" -le 32 ] && ok "devices are spread over both ($n)" || die "devices are spread over both ($n)"
[ "$n" = "$(spread)" ] && ok "a site always sees the same address" || die "a site always sees the same address"
in_ isp2 ip addr del 198.51.100.7/32 dev lo; sleep 22
n=$(spread); [ "$n" = "isp=40" ] && ok "a dead connection gets none ($n)" || die "a dead connection gets none ($n)"
in_ isp2 ip addr add 198.51.100.7/32 dev lo

two="$two; c['wans'][0].update(dataGb=10,resetDay=1); c['wans'][1]['sharesWith']='$wan'"
L "pass"
api POST wan/used "{\"mac\":\"$wan1\",\"gb\":4}" >/dev/null; sleep 4
[ "$(wan_ "[round(l[x]['used']/1e9) for x in ('wan0','wan1')]+[l[x]['plan']//10**9 for x in ('wan0','wan1')]")" = "[4, 4, 10, 10]" ] && ok "two connections share one data plan" || die "two connections share one data plan"
api POST wan/used "{\"mac\":\"$wan\",\"gb\":11}" >/dev/null; sleep 4
[ "$(wan_ "[l[x]['over'] for x in ('wan0','wan1')]")" = "[True, True]" ] && ok "and are used up together" || die "and are used up together"
two=${two%%; c\[\'wans\'\]\[0\]*}
elif [ "$scenario" = tunnel ]; then . scripts/test-tunnel.sh
elif [ "$scenario" = strict ]; then
seen
L "c['limits']=[dict(target='network:guest',down=3000,up=1500),dict(target='device:$hmac',down=9000,up=0)]"
about "network download limit" "$(kbit down guest)" 3000
about "network upload limit" "$(kbit up guest)" 1500
free_ "only the limited direction is slowed" "$(kbit up)"
L "c['limits']=[dict(target='network:home',down=3000,up=0),dict(target='device:$hmac',down=9000,up=0)]"
about "strictest wins: network" "$(kbit down)" 3000
L "c['limits']=[dict(target='device:$hmac',down=9000,up=9000)]; c['wans'][0].update(down=5000,up=2500)"
about "strictest wins: connection download" "$(kbit down)" 5000
about "strictest wins: connection upload" "$(kbit up)" 2500
tc qdisc show dev lan0 | grep >/dev/null 'htb 5d0:' || die "queue is ours"
tc qdisc del dev lan0 root; tc qdisc del dev wan0 ingress
for _ in $(seq 44); do tc qdisc show dev lan0 | grep >/dev/null 'htb 5d0:' && tc qdisc show dev wan0 | grep >/dev/null ingress && break; sleep .5; done
tc qdisc show dev lan0 | grep >/dev/null 'htb 5d0:' && tc qdisc show dev wan0 | grep >/dev/null ingress && ok "removed limits are repaired" || die "removed limits are repaired"

L "c['wans'][0].update(down=5000)"
else
seen
L "c['limits']=[]"
tc qdisc add dev lan0 root handle 1: htb default 1
r=$(api POST plan "$(cfg managed "$two; c['limits']=[dict(target='device:$hmac',down=4000,up=0)]")"); echo "$r" | grep >/dev/null "Another program already limits speeds on lan0" && ok "refuses to replace another program's limits" || die "refuses to replace another program's limits"
tc qdisc show dev lan0 | grep >/dev/null 'htb 1:' && ok "and leaves them in place" || die "and leaves them in place"
tc qdisc del dev lan0 root

t() { date -u -d "$1 min" +%H:%M; }
night="c['schedules']=[dict(name='Night',targets=['device:$hmac'],days=[0,1,2,3,4,5,6]"
change "$(cfg managed "$two; $night,**{'from':'$(t -2)','to':'$(t +9)'})]")"; sleep 4
no_ "schedule pauses the internet of a device" in_ home curl -fsm2 http://198.51.100.7/who
yes_ "its home network keeps working" in_ home $P 192.168.50.1
yes_ "others stay online" in_ guest curl -fsm2 http://198.51.100.7/who
change "$(cfg managed "$two; $night,**{'from':'$(t +5)','to':'$(t +9)'})]")"
runs "the pause ends" isp 8

in_ home curl -s -o /dev/null 'http://198.51.100.7/down?bytes=3000000'
api POST wan/select "{\"mac\":\"$wan1\"}" >/dev/null; runs "second connection" isp2 3
in_ home curl -s -o /dev/null 'http://198.51.100.7/down?bytes=2000000'
sleep 7; api GET usage?days=1 | python3 -c "
import json,sys
r=json.load(sys.stdin); d=r['devices']['$hmac']; day=r['days'][0]['cards']
assert 3e6<d['$wan']['down']<4e6 and 2e6<d['$wan1']['down']<3e6,d
assert day['$wan']['down']>=d['$wan']['down'],(day,d)" && ok "usage is kept per device and connection" || die "usage is kept per device and connection: $(api GET usage?days=1)"
api GET backup >"$bin/backup.json"; grep -q "$(cat "$bin/data/auth.json" | python3 -c 'import json,sys;print([v for v in json.load(sys.stdin).values() if isinstance(v,str) and len(v)>15][0])')" "$bin/backup.json" && die "backup holds no password" || ok "backup holds no password"
api POST restore "$(cat "$bin/backup.json")" | grep >/dev/null '"schedules":\[{"name":"Night"' && ok "backup can be restored" || die "backup can be restored"
fi

if [ "$scenario" = rules ] || [ "$scenario" = limits ]; then # nothing was damaged, so nothing may be repaired
  sleep 18; n=$(api GET events | jq '[.[]|select(.text|startswith("Repairing"))]|length')
  [ "$n" = 0 ] && ok "a quiet router repairs nothing" || die "a quiet router repairs nothing: $(api GET events | jq -c '[.[]|select(.text|startswith("Repairing"))|.text]')"
fi
if [ "$scenario" = strict ]; then # the way out without the panel
  no_ "release refuses while the program runs" "$bin/spudrouter" release
  kill $pid; wait $pid 2>/dev/null || true
  yes_ "release gives everything back" "$bin/spudrouter" release
  start; signin login '{"password":"correct horse"}'
  api GET config | grep >/dev/null '"mode":"observe"' && ok "and stays in observe mode after a restart" || die "and stays in observe mode after a restart"
else change "$(cfg observe "$two")"; fi
after=$(ip -4 rule; ip -4 route show table all | sort; tc qdisc show; ip -br link | awk '{print $1}')
if [ "$scenario" != wan ] && [ "$scenario" != lines ]; then
  [ "$before" = "$after" ] && ok "observe mode leaves no route, rule, queue or link behind" || { diff <(echo "$before") <(echo "$after") || true; die "observe mode leaves nothing behind"; }
else
  ip -4 rule | grep >/dev/null -E '84[89]|suppress' && die "observe mode removes the routing rules" || ok "observe mode removes the routing rules"
  [ "$(curl -sm3 http://198.51.100.7/who)" = isp2 ] && ok "the host's own order is back" || die "the host's own order is back"
fi
echo "$scenario: $pass checks passed"; kill $pid; pkill -f fake-internet.py || true
