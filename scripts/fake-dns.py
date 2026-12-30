"""DNS for tests on 198.51.100.7: plain on 53, encrypted on 853. Every name is 1.1.1.1 (dnsmasq
refuses the ranges for documentation as answers), and
plain questions are written to the file given last. AT is another address, without encryption."""
import os, socket, ssl, struct, sys, threading

cert, key, log = sys.argv[1:]


def answer(q):
    i = 12
    while q[i]:
        i += q[i] + 1
    end = i + 5
    if q[i + 1 : i + 3] != b"\0\1":  # only A records exist
        return q[:2] + b"\x81\x80\0\1\0\0\0\0\0\0" + q[12:end]
    return q[:2] + b"\x81\x80\0\1\0\1\0\0\0\0" + q[12:end] + b"\xc0\x0c\0\1\0\1\0\0\0\x3c\0\4" + socket.inet_aton("1.1.1.1")


def tls(c):
    try:
        c = ctx.wrap_socket(c, server_side=True)
        while (n := c.recv(2)) and len(n) == 2:
            q = b""
            size = struct.unpack("!H", n)[0]
            while len(q) < size:
                q += c.recv(size - len(q))
            a = answer(q)
            c.sendall(struct.pack("!H", len(a)) + a)
    except OSError:
        pass


def serve():
    l = socket.create_server(("198.51.100.7", 853))
    while True:
        threading.Thread(target=tls, args=(l.accept()[0],), daemon=True).start()


at = os.environ.get("AT")
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
if not at:
    ctx.load_cert_chain(cert, key)
    threading.Thread(target=serve, daemon=True).start()
u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
u.bind((at or "198.51.100.7", 53))
while True:
    q, a = u.recvfrom(4096)
    open(log, "a").write("plain\n")
    u.sendto(answer(q), a)
