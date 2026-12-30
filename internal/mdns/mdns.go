// Package mdns carries device announcements (printers, speakers, screens) between networks.
// Multicast stops at the edge of a network, so without this a phone in one VLAN does not find
// a printer in another. Only names pass here; connections still need a firewall rule.
package mdns

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var group = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

const perSecond = 200 // packets from one network

type Reflector struct {
	mu    sync.Mutex
	links []string
	stop  context.CancelFunc
	done  *sync.WaitGroup
}

// Set reflects between these interfaces. Fewer than two stop it.
func (r *Reflector) Set(links []string) error {
	links = slices.Clone(links)
	slices.Sort(links)
	key := make([]string, len(links)) // a card that was removed and came back has another number
	for i, l := range links {
		if x, err := net.InterfaceByName(l); err == nil {
			key[i] = l + "#" + strconv.Itoa(x.Index)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.Equal(key, r.links) {
		return nil
	}
	if r.stop != nil {
		r.stop()
		r.done.Wait()
		r.stop, r.links = nil, nil
	}
	if len(links) < 2 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	var socks []*sock
	for _, l := range links {
		s, err := open(l)
		if err != nil {
			for _, s := range socks {
				s.c.Close()
			}
			cancel()
			return err
		}
		socks = append(socks, s)
	}
	r.links, r.stop, r.done = key, cancel, &sync.WaitGroup{}
	for _, s := range socks {
		r.done.Go(func() { s.run(ctx, socks) })
	}
	return nil
}

type sock struct {
	c   *net.UDPConn
	own []netip.Addr // our addresses here: what we sent ourselves must not come back
}

func open(name string) (*sock, error) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		_ = c.Control(func(fd uintptr) {
			// Other programs, such as avahi, listen on the same port.
			err = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
			_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
			if err == nil {
				err = unix.BindToDevice(int(fd), name)
			}
			if err == nil {
				err = unix.SetsockoptIPMreqn(int(fd), unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, &unix.IPMreqn{Multiaddr: [4]byte{224, 0, 0, 251}, Ifindex: int32(i.Index)})
			}
			if err == nil {
				err = unix.SetsockoptIPMreqn(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_IF, &unix.IPMreqn{Ifindex: int32(i.Index)})
			}
			_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, 255) // receivers require it
			_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_MULTICAST_LOOP, 0)
		})
		return err
	}}
	p, err := lc.ListenPacket(context.Background(), "udp4", "224.0.0.251:5353")
	if err != nil {
		return nil, err
	}
	s := &sock{c: p.(*net.UDPConn)}
	addrs, _ := i.Addrs()
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			s.own = append(s.own, p.Addr().Unmap())
		}
	}
	return s, nil
}

func (s *sock) run(ctx context.Context, all []*sock) {
	go func() { <-ctx.Done(); s.c.Close() }()
	b := make([]byte, 9000)
	n, second := 0, time.Now().Unix()
	for {
		l, from, err := s.c.ReadFromUDPAddrPort(b)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if now := time.Now().Unix(); now != second {
			n, second = 0, now
		}
		// Port 5353 only: other senders expect the answer for themselves alone.
		if n++; n > perSecond || l < 12 || from.Port() != 5353 || slices.Contains(s.own, from.Addr().Unmap()) {
			continue
		}
		for _, o := range all {
			if o != s {
				_, _ = o.c.WriteToUDP(b[:l], group)
			}
		}
	}
}
