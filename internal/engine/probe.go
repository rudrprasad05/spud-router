package engine

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// ProbeDHCP broadcasts one DISCOVER on an interface and returns the servers that answer.
// It never accepts an offer.
func ProbeDHCP(ctx context.Context, ifname string, wait time.Duration) ([]string, error) {
	ifi, err := net.InterfaceByName(ifname)
	if err != nil {
		return nil, err
	}
	if len(ifi.HardwareAddr) != 6 {
		return nil, fmt.Errorf("%s has no hardware address", ifname)
	}
	// A packet socket both ways: the source must be 0.0.0.0, and an answer from another subnet
	// must not be dropped by reverse path filtering, because that is the server to find.
	raw, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, int(htons(unix.ETH_P_IP)))
	if err != nil {
		return nil, err
	}
	defer unix.Close(raw)
	if err := unix.Bind(raw, &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_IP), Ifindex: ifi.Index}); err != nil {
		return nil, err
	}

	p := make([]byte, 240, 260)
	p[0], p[1], p[2] = 1, 1, 6 // BOOTREQUEST, ethernet
	xid := p[4:8]
	_, _ = rand.Read(xid)
	p[10] = 0x80 // ask for a broadcast answer: we have no address
	copy(p[28:], ifi.HardwareAddr)
	copy(p[236:], []byte{99, 130, 83, 99})
	p = append(p, 53, 1, 1, 255)
	to := &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_IP), Ifindex: ifi.Index, Halen: 6,
		Addr: [8]byte{255, 255, 255, 255, 255, 255}}
	if err := unix.Sendto(raw, datagram(p), 0, to); err != nil {
		return nil, err
	}
	seen, out := map[string]bool{}, []string{}
	buf := make([]byte, 1500)
	for end := time.Now().Add(wait); ctx.Err() == nil; {
		left := time.Until(end)
		if left <= 0 {
			break
		}
		tv := unix.NsecToTimeval(min(left, 250*time.Millisecond).Nanoseconds())
		if err := unix.SetsockoptTimeval(raw, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv); err != nil {
			return nil, err
		}
		n, _, err := unix.Recvfrom(raw, buf, 0)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if ip, ok := offer(buf[:n], xid); ok && !seen[ip] {
			seen[ip] = true
			out = append(out, ip)
		}
	}
	return out, ctx.Err()
}

// datagram wraps p in IPv4 and UDP from 0.0.0.0:68 to 255.255.255.255:67.
func datagram(p []byte) []byte {
	b := make([]byte, 28, 28+len(p))
	b[0], b[8], b[9] = 0x45, 64, unix.IPPROTO_UDP
	binary.BigEndian.PutUint16(b[2:], uint16(28+len(p)))
	copy(b[16:], []byte{255, 255, 255, 255})
	var sum uint32
	for i := 0; i < 20; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	for sum>>16 != 0 {
		sum = sum&0xffff + sum>>16
	}
	binary.BigEndian.PutUint16(b[10:], ^uint16(sum))
	b[21], b[23] = 68, 67
	binary.BigEndian.PutUint16(b[24:], uint16(8+len(p))) // the UDP checksum is optional
	return append(b, p...)
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// offer returns the sender of an IPv4 packet that answers our DISCOVER.
func offer(b, xid []byte) (string, bool) {
	if len(b) < 28 || b[0]>>4 != 4 || b[9] != unix.IPPROTO_UDP {
		return "", false
	}
	h := int(b[0]&15) * 4
	if h < 20 || len(b) < h+8+240 {
		return "", false
	}
	d := b[h+8:]
	if b[h] != 0 || b[h+1] != 67 || d[0] != 2 || string(d[4:8]) != string(xid) {
		return "", false
	}
	return net.IP(b[12:16]).String(), true
}
