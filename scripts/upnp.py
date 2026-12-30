"""A small UPnP and NAT-PMP client, as in a game: upnp.py find | open|close PORT [CLIENT] | pmp PORT LEASE"""
import re, socket, struct, sys, urllib.error, urllib.request

what, rest = sys.argv[1], sys.argv[2:]
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(2)
if what == "pmp":
    s.connect(("192.168.50.1", 5351))
    s.send(struct.pack("!BBHHHI", 0, 1, 0, int(rest[0]), int(rest[0]), int(rest[1])))
    a = s.recv(100)
    print(*struct.unpack("!HIHHI", a[2:16])[0::3])
    sys.exit()
s.sendto(b'M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: "ssdp:discover"\r\nMX: 1\r\nST: urn:schemas-upnp-org:device:InternetGatewayDevice:1\r\n\r\n', ("239.255.255.250", 1900))
try:
    url = re.search(rb"LOCATION: (\S+)", s.recv(2000))[1].decode()
except TimeoutError:
    sys.exit("silent")
page = urllib.request.urlopen(url, timeout=2).read().decode()
base, service = url.rsplit("/", 1)[0], re.search(r"<serviceType>(.*?)</serviceType>", page)[1]
me = socket.create_connection((url.split("/")[2].split(":")[0], int(url.split(":")[2].split("/")[0])), 2).getsockname()[0]
if what == "find":
    action, args = "GetExternalIPAddress", ""
elif what == "open":
    action, args = "AddPortMapping", f"<NewRemoteHost></NewRemoteHost><NewExternalPort>{rest[0]}</NewExternalPort><NewProtocol>TCP</NewProtocol><NewInternalPort>80</NewInternalPort><NewInternalClient>{rest[1] if len(rest) > 1 else me}</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>Game</NewPortMappingDescription><NewLeaseDuration>0</NewLeaseDuration>"
else:
    action, args = "DeletePortMapping", f"<NewRemoteHost></NewRemoteHost><NewExternalPort>{rest[0]}</NewExternalPort><NewProtocol>TCP</NewProtocol>"
body = f'<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:{action} xmlns:u="{service}">{args}</u:{action}></s:Body></s:Envelope>'
r = urllib.request.Request(base + "/control", body.encode(), {"SOAPAction": f'"{service}#{action}"', "Content-Type": "text/xml"})
try:
    a = urllib.request.urlopen(r, timeout=5).read().decode()
    m = re.search(r"<NewExternalIPAddress>(.*?)<", a)
    print(m[1] if m else "done")
except urllib.error.HTTPError as e:
    print("refused", re.search(r"<errorCode>(\d+)", e.read().decode())[1])
