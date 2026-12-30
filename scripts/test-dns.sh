# shellcheck shell=bash
# Sourced by test-netns.sh: encrypted DNS, block lists, forced DNS and device announcements.
is() { [ "$2" = "$3" ] && ok "$1" || die "$1 (got '$2', wanted '$3')"; }
ask() { in_ "${3:-home}" python3 scripts/ask.py "$1" "$2" 2>/dev/null || echo silent; }
soon() { local i; for i in $(seq 40); do [ "$(ask 192.168.50.1 "$2")" = "$3" ] && { ok "$1"; return; }; sleep .3; done; die "$1 (got '$(ask 192.168.50.1 "$2")')"; }
in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add 192.168.60.77/24 dev eth0; in_ guest ip route add default via 192.168.60.1
plain="$bin/plain"; : >"$plain"
in_ isp python3 scripts/fake-dns.py "$bin/dns.crt" "$bin/dns.key" "$plain" &
mkdir "$bin/lists"; printf '0.0.0.0 ads.example.com\n0.0.0.0 tracker.example.net\n' >"$bin/lists/hosts"
in_ isp python3 -m http.server 88 -d "$bin/lists" >/dev/null 2>&1 &
D() { change "$(cfg managed "c['dns']['upstreams']=['198.51.100.7']; c['dns'].update($1)")"; }

r=$(api POST plan "$(cfg managed "c['dns']['upstreams']=['203.0.113.1']; c['dns']['encrypt']=True")")
grep -q "None of the upstream DNS servers answers encrypted" <<<"$r" && ok "refuses servers without encryption" || die "refuses servers without encryption"
D "encrypt=False"
is "plain DNS works" "$(ask 192.168.50.1 a.example.org)" 1.1.1.1
[ -s "$plain" ] && ok "and is plain" || die "and is plain"
D "encrypt=True"; : >"$plain"
is "encrypted DNS works" "$(ask 192.168.50.1 b.example.org)" 1.1.1.1
is "for guests too" "$(ask 192.168.60.1 c.example.org guest)" 1.1.1.1
for i in $(seq 40); do ask 192.168.50.1 "n$i.example.org"; done | sort | uniq -c | grep >/dev/null "40 1.1.1.1" && ok "forty questions in a row" || die "forty questions in a row"
[ ! -s "$plain" ] && ok "nothing left the house in plain text" || die "nothing left the house in plain text"
no_ "the forwarder is not reachable from the network" in_ home python3 -c "import socket;socket.create_connection(('127.8.4.80',5300),1)"

F="encrypt=True, filter=dict(lists=['http://198.51.100.7:88/hosts'], block=['games.example.org'], allow=['ok.games.example.org'])"
D "$F"
soon "a name on a block list gets no answer" ads.example.com "none(3)"
is "nor one below it" "$(ask 192.168.50.1 x.tracker.example.net)" "none(3)"
is "nor one the owner blocked" "$(ask 192.168.50.1 www.games.example.org)" "none(3)"
is "an exception does" "$(ask 192.168.50.1 ok.games.example.org)" 1.1.1.1
is "other names still do" "$(ask 192.168.50.1 example.com)" 1.1.1.1
is "the panel counts the names" "$(api GET filter | jq -c '[.names,.lists[0].names,.lists[0].error]')" '[4,2,""]'
kill $pid; wait $pid 2>/dev/null || true; mv "$bin/lists/hosts" "$bin/lists/gone"; start; signin login '{"password":"correct horse"}'
is "after a restart the list works at once, without a download" "$(ask 192.168.50.1 ads.example.com)" "none(3)"
D "encrypt=True, filter=dict(lists=[],block=[],allow=[])"
soon "without lists the name is back" ads.example.com 1.1.1.1

is "a device can ask another server" "$(ask 198.51.100.7 nas.home.lan)" 1.1.1.1
F="encrypt=True, force=True, filter=dict(lists=[], block=['ads.example.com'], allow=[])"
D "$F"; soon "blocked here" ads.example.com "none(3)"
is "forced: the other server's name now answers from here" "$(ask 198.51.100.7 ads.example.com)" "none(3)"
is "for guests too" "$(ask 198.51.100.7 ads.example.com guest)" "none(3)"
no_ "and devices cannot use encrypted DNS elsewhere" in_ home python3 -c "import socket;socket.create_connection(('198.51.100.7',853),2)"
change "$(cfg managed "c['dns']['upstreams']=['198.51.100.7']; c['dns'].update($F); c['networks'][0]['dhcp']['dns']=['192.168.50.42']")"
is "a DNS server at home still reaches the internet" "$(ask 198.51.100.7 ads.example.com)" 1.1.1.1

change "$(cfg managed "c['dns']['upstreams']=['198.51.100.7']; c['dns'].update(force=True, filter=dict(lists=[],block=['ads.example.com'],allow=[],free=['network:guest'])); c['dns']['records']=[dict(name='box.home.lan',ip='192.168.50.9')]")"
soon "with an exception for guests, home is still blocked" ads.example.com "none(3)"
is "and guests are not" "$(ask 192.168.60.1 ads.example.com guest)" 1.1.1.1
is "also when they ask another server" "$(ask 198.51.100.7 ads.example.com guest)" 1.1.1.1
is "they find the names of home" "$(ask 192.168.60.1 box.home.lan guest)" 192.168.50.9
no_ "the second server is closed to the internet side" in_ isp python3 -c "import socket;socket.create_connection(('203.0.113.2',5354),1)"
pkill -f dnsmasq-open; for _ in $(seq 60); do [ "$(ask 192.168.60.1 ads.example.com guest)" = 1.1.1.1 ] && break; sleep .5; done
is "the second server comes back" "$(ask 192.168.60.1 ads.example.com guest)" 1.1.1.1
change "$(cfg managed "c['dns']['upstreams']=['198.51.100.7']; c['dns'].update(force=False, filter=dict(lists=[],block=['ads.example.com'],allow=[],free=['device:$hmac']))")"
is "one device can be exempt" "$(ask 192.168.50.1 ads.example.com)" 1.1.1.1
is "and others are not" "$(ask 192.168.60.1 ads.example.com guest)" "none(3)"

cat >"$bin/mdns.py" <<'P'
"""listen SECONDS: print announcements. Otherwise announce one text."""
import socket, struct, sys, time
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("", 5353))
i = socket.if_nametoindex("eth0")
s.setsockopt(socket.IPPROTO_IP, socket.IP_ADD_MEMBERSHIP, struct.pack("4s4si", socket.inet_aton("224.0.0.251"), b"\0" * 4, i))
s.setsockopt(socket.IPPROTO_IP, socket.IP_MULTICAST_IF, struct.pack("4s4si", b"\0" * 4, b"\0" * 4, i))
s.setsockopt(socket.IPPROTO_IP, socket.IP_MULTICAST_LOOP, 0)
if sys.argv[1] == "listen":
    end = time.time() + float(sys.argv[2])
    while (left := end - time.time()) > 0:
        s.settimeout(left)
        try: b, a = s.recvfrom(9000)
        except TimeoutError: break
        print(a[0], b[12:].decode())
else:
    s.sendto(b"\0" * 12 + sys.argv[1].encode(), ("224.0.0.251", 5353))
P
hear() { in_ home python3 "$bin/mdns.py" listen 1.5 >"$bin/heard" & local h=$!; sleep .4; in_ guest python3 "$bin/mdns.py" printer; wait $h; cat "$bin/heard"; }
is "a printer in another network is not found" "$(hear)" ""
change "$(cfg managed "for n in c['networks']: n['discover']=True")"
is "with sharing it is, exactly once" "$(hear)" "192.168.50.1 printer"
echo "dns: $pass checks passed"; kill $pid
