// Package tools holds small helpers for finding problems: wake a device, ping, trace, capture.
package tools

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"

	"golang.org/x/sys/unix"
)

// Wake sends the magic packet that switches on a sleeping device.
func Wake(ifname, mac string) error {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return errors.New("this device has no hardware address")
	}
	ifi, err := net.InterfaceByName(ifname)
	if err != nil {
		return err
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	p := []byte{255, 255, 255, 255, 255, 255}
	for range 16 {
		p = append(p, hw...)
	}
	return unix.Sendto(fd, p, 0, &unix.SockaddrLinklayer{Protocol: htons(0x0842), Ifindex: ifi.Index, Halen: 6,
		Addr: [8]byte{255, 255, 255, 255, 255, 255}})
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// Hop is one answer on the way to a target.
type Hop struct {
	TTL     int     `json:"ttl"`
	Address string  `json:"address"` // empty when nobody answered
	Millis  float64 `json:"ms"`
}

func checksum(b []byte) uint16 {
	var s uint32
	for i := 0; i+1 < len(b); i += 2 {
		s += uint32(b[i])<<8 | uint32(b[i+1])
	}
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

// Trace sends one echo request for each distance from first to last, until the target answers.
// With first and last at 64 it is a ping.
func Trace(ctx context.Context, target netip.Addr, first, last int, wait time.Duration) ([]Hop, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.IPPROTO_ICMP)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	id := uint16(time.Now().UnixNano())
	out := []Hop{}
	buf := make([]byte, 1500)
	for ttl := first; ttl <= last && ctx.Err() == nil; ttl++ {
		if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, ttl); err != nil {
			return nil, err
		}
		p := []byte{8, 0, 0, 0, byte(id >> 8), byte(id), 0, byte(ttl), 's', 'p', 'u', 'd'}
		c := checksum(p)
		p[2], p[3] = byte(c>>8), byte(c)
		start := time.Now()
		if err := unix.Sendto(fd, p, 0, &unix.SockaddrInet4{Addr: target.As4()}); err != nil {
			return out, err
		}
		h, done := Hop{TTL: ttl}, false
		for left := wait; left > 0 && h.Address == ""; left = wait - time.Since(start) {
			tv := unix.NsecToTimeval(left.Nanoseconds())
			if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv); err != nil {
				return out, err
			}
			n, from, err := unix.Recvfrom(fd, buf, 0)
			if err != nil {
				continue
			}
			kind, ok := match(buf[:n], id, byte(ttl))
			if f, isV4 := from.(*unix.SockaddrInet4); ok && isV4 {
				h.Address, h.Millis = netip.AddrFrom4(f.Addr).String(), float64(time.Since(start).Microseconds())/1000
				done = kind != 11 // anything but "too far"
			}
		}
		if out = append(out, h); done {
			break
		}
	}
	return out, nil
}

// match reports whether an ICMP packet answers our request, directly or by quoting it.
func match(b []byte, id uint16, seq byte) (kind byte, ok bool) {
	at := func(b []byte) []byte {
		if len(b) < 20 || b[0]>>4 != 4 {
			return nil
		}
		if h := int(b[0]&15) * 4; h >= 20 && len(b) >= h+8 {
			return b[h:]
		}
		return nil
	}
	p := at(b)
	if p == nil {
		return 0, false
	}
	kind = p[0]
	if kind == 11 || kind == 3 {
		if p = at(p[8:]); p == nil {
			return 0, false
		}
	} else if kind != 0 {
		return 0, false
	}
	return kind, binary.BigEndian.Uint16(p[4:]) == id && p[7] == seq
}

// Capture writes packets of one card in the format Wireshark reads, until ctx ends or limit
// bytes are written. host may be the zero address for everything.
func Capture(ctx context.Context, w io.Writer, ifname string, host netip.Addr, limit int) error {
	ifi, err := net.InterfaceByName(ifname)
	if err != nil {
		return err
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, int(htons(unix.ETH_P_ALL)))
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_ALL), Ifindex: ifi.Index}); err != nil {
		return err
	}
	_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, 4<<20)
	tv := unix.NsecToTimeval((200 * time.Millisecond).Nanoseconds())
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv); err != nil {
		return err
	}
	link := uint32(1) // ethernet
	if len(ifi.HardwareAddr) != 6 {
		link = 101 // plain IP, as on tunnels
	}
	head := binary.LittleEndian.AppendUint32(nil, 0xa1b2c3d4)
	head = binary.LittleEndian.AppendUint16(head, 2)
	head = binary.LittleEndian.AppendUint16(head, 4)
	for _, v := range []uint32{0, 0, 65535, link} {
		head = binary.LittleEndian.AppendUint32(head, v)
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	buf := make([]byte, 65536)
	for total := 0; total < limit && ctx.Err() == nil; {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			continue
		}
		if host.IsValid() && !about(buf[:n], link == 1, host) {
			continue
		}
		now := time.Now()
		rec := binary.LittleEndian.AppendUint32(nil, uint32(now.Unix()))
		for _, v := range []uint32{uint32(now.Nanosecond() / 1000), uint32(n), uint32(n)} {
			rec = binary.LittleEndian.AppendUint32(rec, v)
		}
		if _, err := w.Write(append(rec, buf[:n]...)); err != nil {
			return err
		}
		total += n + 16
	}
	return nil
}

// about reports whether an IPv4 or ARP packet names the host.
func about(b []byte, ether bool, host netip.Addr) bool {
	kind := uint16(unix.ETH_P_IP)
	if ether {
		if len(b) < 14 {
			return false
		}
		kind, b = binary.BigEndian.Uint16(b[12:]), b[14:]
		if kind == unix.ETH_P_8021Q && len(b) >= 4 {
			kind, b = binary.BigEndian.Uint16(b[2:]), b[4:]
		}
	}
	h := host.As4()
	is := func(at int) bool { return len(b) >= at+4 && [4]byte(b[at:at+4]) == h }
	switch kind {
	case unix.ETH_P_IP:
		return is(12) || is(16)
	case unix.ETH_P_ARP:
		return is(14) || is(24)
	}
	return false
}
