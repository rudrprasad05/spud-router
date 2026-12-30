package portmap

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"time"
)

// natpmp answers NAT-PMP (RFC 6886). Programs that speak its successor PCP ask again this way.
func (m *Manager) natpmp(ctx context.Context, n Network) error {
	c, err := listen(ctx, n.Link, net.JoinHostPort(n.Prefix.Addr().String(), "5351"), nil)
	if err != nil {
		return err
	}
	go func() {
		b := make([]byte, 1100)
		for {
			l, from, err := c.ReadFromUDPAddrPort(b)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			if a := m.pmp(b[:l], from.Addr().Unmap()); a != nil {
				_, _ = c.WriteToUDPAddrPort(a, from)
			}
		}
	}()
	return nil
}

func (m *Manager) pmp(q []byte, from netip.Addr) []byte {
	if len(q) < 2 || q[1]&0x80 != 0 {
		return nil
	}
	head := func(code uint16) []byte {
		b := []byte{0, q[1] | 0x80}
		b = binary.BigEndian.AppendUint16(b, code)
		return binary.BigEndian.AppendUint32(b, uint32(time.Since(m.start).Seconds()))
	}
	if q[0] != 0 {
		return head(1) // unsupported version
	}
	switch {
	case q[1] == 0:
		if a := m.External(); a.Is4() {
			return append(head(0), a.AsSlice()...)
		}
		return append(head(3), 0, 0, 0, 0)
	case (q[1] == 1 || q[1] == 2) && len(q) >= 12:
		proto := []string{"udp", "tcp"}[q[1]-1]
		to, port, lease := int(binary.BigEndian.Uint16(q[4:])), int(binary.BigEndian.Uint16(q[6:])), binary.BigEndian.Uint32(q[8:])
		answer := func(code uint16, port int, lease uint32) []byte {
			b := binary.BigEndian.AppendUint16(head(code), uint16(to))
			return binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint16(b, uint16(port)), lease)
		}
		if lease == 0 {
			for _, g := range m.List() {
				if g.IP == from.String() && g.Proto == proto && (g.ToPort == to || to == 0) {
					m.remove(from, proto, g.Port)
				}
			}
			return answer(0, 0, 0)
		}
		if port == 0 {
			port = to
		}
		for i := range 20 { // the asked port is a wish; another one is allowed
			p := port + i
			switch err := m.add(from, proto, p, to, "", time.Duration(lease)*time.Second); err {
			case nil:
				return answer(0, p, min(lease, uint32(maxLease.Seconds())))
			case errTaken:
			default:
				return answer(2, 0, 0)
			}
		}
		return answer(4, 0, 0)
	}
	return head(5)
}
