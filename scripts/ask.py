"""Asks a DNS server for one name and prints the address, or the error code."""
import socket, struct, sys

server, name = sys.argv[1:3]
q = struct.pack("!HHHHHH", 77, 0x100, 1, 0, 0, 0) + b"".join(bytes([len(p)]) + p.encode() for p in name.split(".")) + b"\0\0\1\0\1"
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(3)
s.sendto(q, (server, 53))
a, who = s.recvfrom(4096)
code, n = a[3] & 15, struct.unpack("!H", a[6:8])[0]
print(socket.inet_ntoa(a[-4:]) if n else f"none({code})")
