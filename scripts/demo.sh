# shellcheck shell=bash
# Sourced by test-netns.sh: a made-up home, opened in a browser. Not part of the normal tests.
in_ home ip addr add 192.168.50.42/24 dev eth0; in_ home ip route add default via 192.168.50.1
in_ guest ip addr add 192.168.60.77/24 dev eth0; in_ guest ip route add default via 192.168.60.1
in_ home ip addr add 192.168.50.51/24 dev eth0
tun=$(api POST vpn/import "$(printf '[Interface]\nPrivateKey=%s\nAddress=10.66.0.2/32\nDNS=10.66.0.1\n[Peer]\nPublicKey=%s\nEndpoint=198.51.100.7:51820\nAllowedIPs=0.0.0.0/0\n' "$(wg genkey)" "$(wg genkey | wg pubkey)" | jq -Rs '{File:.}')")
change "$(cfg managed "c['networks'].append(dict(id='vpn',name='VPN',parent='vpn',vlan=0,address='10.8.0.1/24',access='full',dhcp=dict(mode='off',start='',end='',leaseMinutes=0,dns=[])))
c['dns']['filter'].update(block=['ads.example.com'],allow=['news.example.com'],free=['network:guest'])
c['tunnels']=[dict(json.loads('''$tun'''),id='t1',name='Provider')]; c['networks'][0]['autoPorts']=True; c['shield'].update(lists=['http://198.51.100.7:88/none'],block=['xx'])
c['paths']=[dict(target='device:$hmac',wan='vpn:t1',only=False),dict(target='network:guest',wan='$wan',only=False)]
c['vpn']=dict(port=51821,host='home.example.org',peers=[dict(name='Phone',key='$(wg genkey | wg pubkey)',ip='10.8.0.2',off=False)])
c['forwards']=[dict(name='Game server',proto='both',port=27015,portEnd=27020,toIp='192.168.50.42',toPort=27015,source='',off=False),
 dict(name='Camera',proto='tcp',port=8443,portEnd=0,toIp='192.168.50.51',toPort=443,source='198.51.100.0/24',off=True)]
c['rules']=[dict(name='Guests may print',action='allow',**{'from':'guest'},fromIp='',to='home',toIp='192.168.50.51',proto='tcp',ports='631, 9100',off=False),
 dict(name='No mail from guests',action='deny',**{'from':'guest'},fromIp='',to='internet',toIp='',proto='tcp',ports='25',off=False)]
c['openPorts']=[dict(name='VPN',proto='udp',port=51820)] and []
c['dns']['records']=[dict(name='*.apps.lan',ip='192.168.50.8')]; c['dns']['zones']=[dict(domain='corp.example',server='10.0.0.53')]
c['wans']=[dict(mac='$wan',name='Fibre',down=0,up=0,minDown=0,dataGb=300,resetDay=1,atLimit='switch')]
c['limits']=[dict(target='network:guest',down=20000,up=5000)]")"
for ip in 192.168.50.1 198.51.100.7; do in_ home ping -c3 -i.2 $ip >/dev/null || true; in_ guest ping -c2 -i.2 198.51.100.7 >/dev/null || true; done
sleep 8
api PATCH "devices/$hmac" '{"name":"Laptop"}' >/dev/null
api POST pause '{"target":"network:guest","minutes":60}' >/dev/null
api POST keys '{"name":"Home Assistant","write":true}' >/dev/null
api PUT ddns '[{"name":"home.example.org","provider":"cloudflare","secret":"made-up"}]' >/dev/null
node scripts/screenshots.mjs http://localhost:8480 "correct horse" "${PICTURES:?folder for the pictures}"; rc=$?
kill $pid; exit $rc
