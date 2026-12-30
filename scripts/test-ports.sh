# shellcheck shell=bash
# Sourced by test-netns.sh: ports that devices open themselves, address lists, live connections.
is() { [ "$2" = "$3" ] && ok "$1" || die "$1 (got '$2', wanted '$3')"; }
get() { in_ "$1" curl -fsm2 -o /dev/null "$2"; }
serve() { in_ "$1" python3 -m http.server "$2" -d "$bin/lists" >/dev/null 2>&1 & }
game() { in_ "${2:-home}" python3 scripts/upnp.py $1 2>&1 | tail -1; }
soon() { local i; for i in $(seq 40); do "${@:2}" >/dev/null 2>&1 && { ok "$1"; return; }; sleep .3; done; die "$1"; }
in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add 192.168.60.77/24 dev eth0; in_ guest ip route add default via 192.168.60.1
in_ isp ip addr add 198.51.100.8/32 dev lo; in_ isp ip addr add 5.5.5.5/32 dev lo
mkdir "$bin/lists"; printf '; attackers\n198.51.100.8 ; SBL1\n192.168.0.0/16\n' >"$bin/lists/bad"
echo 5.5.5.0/24 >"$bin/lists/xx"; echo 198.51.100.0/24 >"$bin/lists/yy"
serve home 80; serve isp 88
change "$(cfg managed)"
is "UPnP is off by default" "$(game find)" silent
change "$(cfg managed "c['networks'][0]['autoPorts']=True; c['closeContainers']=True")"
for _ in $(seq 20); do [ "$(game find)" != silent ] && break; sleep .3; done
is "a console finds the router and its address" "$(game find)" 203.0.113.2
is "guests do not" "$(game find guest)" silent
no_ "the port is closed first" get isp http://203.0.113.2:3074/
is "a device opens a port" "$(game 'open 3074')" "done"
yes_ "the internet reaches it" get isp http://203.0.113.2:3074/
is "not for another device" "$(game 'open 3075 192.168.50.9')" "refused 606"
is "nor a low port" "$(game 'open 443')" "refused 606"
is "nor one that is in use" "$(game 'open 8480')" "refused 718"
is "the owner sees it" "$(api GET exposure | jq -c '[.ports[]|select(.kind=="device")|[.port,.to,.name]]')" '[[3074,"192.168.50.42:80","Game"]]'
kill $pid; wait $pid 2>/dev/null || true; start; signin login '{"password":"correct horse"}'
soon "it stays open after a restart" get isp http://203.0.113.2:3074/
api POST ports/close '{"proto":"tcp","port":3074}' >/dev/null
no_ "the owner can close it" get isp http://203.0.113.2:3074/
is "NAT-PMP works too" "$(game 'pmp 4000 600')" "0 4000"
[ "$(nft list map inet spudrouter auto_port | grep -c 4000)" = 1 ] && ok "and is in the firewall" || die "and is in the firewall"
sleep 9; grep "Repairing" "$bin/log" && die "nothing was repaired" || ok "nothing was repaired"
is "a device opens a port again" "$(game 'open 3074')" "done"
change "$(cfg managed "c['networks'][0]['autoPorts']=False")"
no_ "without permission every such port closes" get isp http://203.0.113.2:3074/

W="c['forwards']=[dict(name='web',proto='tcp',port=8080,toIp='192.168.50.42',toPort=80,portEnd=0,source='',off=False)]"
S() { change "$(cfg managed "$W; c['shield']=dict(lists=[],block=[],only=[]); c['shield'].update($1)")"; }
S "lists=[]"
yes_ "without lists a stranger reaches a forward" in_ isp curl -fsm2 --interface 198.51.100.8 http://203.0.113.2:8080/
S "lists=['http://198.51.100.7:88/bad']"
soon "a listed address does not" sh -c "! ip netns exec isp curl -fsm1 --interface 198.51.100.8 http://203.0.113.2:8080/"
yes_ "others do" in_ isp curl -fsm2 --interface 198.51.100.7 http://203.0.113.2:8080/
no_ "no device reaches a listed address" get home http://198.51.100.8:88/
yes_ "but other addresses" get home http://198.51.100.7:88/
yes_ "home addresses in a list are ignored" get home http://192.168.50.1:8480/healthz
is "the panel counts" "$(api GET shield | jq -c '[.lists[0].count,.lists[0].error,(.in>0),(.out>0)]')" '[1,"",true,true]'
[ -n "$(grep 198.51.100.8 "$bin/data/early.nft")" ] && ok "the list is in force while the host starts" || die "the list is in force while the host starts"
S "block=['xx']"
soon "a blocked country cannot open connections" sh -c "! ip netns exec isp curl -fsm1 --interface 5.5.5.5 http://203.0.113.2:8080/"
yes_ "but can be visited" get home http://5.5.5.5:88/
S "only=['yy']"
soon "only chosen countries get in" in_ isp curl -fsm1 --interface 198.51.100.7 http://203.0.113.2:8080/
no_ "others stay out" in_ isp curl -fsm2 --interface 5.5.5.5 http://203.0.113.2:8080/
yes_ "home still reaches all" get home http://5.5.5.5:88/

in_ home python3 -c "import socket,time;s=socket.create_connection(('198.51.100.7',88));time.sleep(20)" & sleep 4
id=$(api GET devices | jq -r '.[]|select(.ips|index("192.168.50.42"))|.id')
is "the panel shows a device's connections" "$(api GET "connections?device=$id" | jq -c '[.[]|select(.to=="198.51.100.7" and .port==88)|.proto]|unique')" '["tcp"]'
echo "ports: $pass checks passed"; kill $pid
