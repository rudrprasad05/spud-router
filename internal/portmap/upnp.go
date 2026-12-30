package portmap

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	igd      = "urn:schemas-upnp-org:device:InternetGatewayDevice:1"
	wanDev   = "urn:schemas-upnp-org:device:WANDevice:1"
	connDev  = "urn:schemas-upnp-org:device:WANConnectionDevice:1"
	service  = "urn:schemas-upnp-org:service:WANIPConnection:1"
	httpPort = "8482"
)

func itoa(n int) string { return strconv.Itoa(n) }

// id is the same after every start, and different for every router.
func id(data string) string {
	host, _ := os.ReadFile("/etc/machine-id")
	h := sha256.Sum256([]byte("spudrouter upnp " + data + string(host)))
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// clean keeps names of programs readable and harmless.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r > 126 || strings.ContainsRune(`<>&"'`, r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s[:min(len(s), 60)])
}

func control(link string, group net.IP) func(string, string, syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		i, err := net.InterfaceByName(link)
		if err != nil {
			return err
		}
		e := c.Control(func(fd uintptr) {
			_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
			err = unix.BindToDevice(int(fd), link)
			if err == nil && group != nil {
				err = unix.SetsockoptIPMreqn(int(fd), unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, &unix.IPMreqn{Multiaddr: [4]byte(group.To4()), Ifindex: int32(i.Index)})
			}
		})
		if e != nil {
			return e
		}
		return err
	}
}

func (m *Manager) upnp(ctx context.Context, n Network) error {
	group := net.IPv4(239, 255, 255, 250)
	c, err := listen(ctx, n.Link, "239.255.255.250:1900", group)
	if err != nil {
		return err
	}
	lc := net.ListenConfig{Control: control(n.Link, nil)}
	at := net.JoinHostPort(n.Prefix.Addr().String(), httpPort)
	l, err := lc.Listen(ctx, "tcp4", at)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: m.handler(at), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8 << 10}
	go func() { _ = srv.Serve(l) }()
	go func() { <-ctx.Done(); srv.Close() }()
	go func() {
		b := make([]byte, 2048)
		for {
			k, from, err := c.ReadFromUDPAddrPort(b)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			if !n.Prefix.Contains(from.Addr().Unmap()) {
				continue
			}
			for _, a := range m.found(b[:k], at) {
				_, _ = c.WriteToUDPAddrPort(a, from)
			}
		}
	}()
	return nil
}

// found answers a search for a router.
func (m *Manager) found(q []byte, at string) (out [][]byte) {
	r, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(q)))
	if err != nil || r.Method != "M-SEARCH" || !strings.Contains(r.Header.Get("Man"), "ssdp:discover") {
		return nil
	}
	uuid := "uuid:" + m.uuid
	for _, st := range []string{"upnp:rootdevice", uuid, igd, wanDev, connDev, service} {
		want := r.Header.Get("St")
		if want != st && (want != "ssdp:all" || st == uuid) {
			continue
		}
		usn := uuid + "::" + st
		if st == uuid {
			usn = uuid
		}
		out = append(out, fmt.Appendf(nil, "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nEXT:\r\nLOCATION: http://%s/igd.xml\r\nSERVER: Linux UPnP/1.1 spudrouter\r\nST: %s\r\nUSN: %s\r\n\r\n", at, st, usn))
	}
	return out
}

func (m *Manager) handler(at string) http.Handler {
	mux := http.NewServeMux()
	page := func(path, body string) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
			_, _ = io.WriteString(w, xml.Header+body)
		})
	}
	dev := func(typ, n, inner string) string {
		return fmt.Sprintf("<device><deviceType>%s</deviceType><friendlyName>spudrouter</friendlyName><manufacturer>spudrouter</manufacturer><modelName>spudrouter</modelName><UDN>uuid:%s%s</UDN>%s</device>", typ, m.uuid, n, inner)
	}
	page("/igd.xml", `<root xmlns="urn:schemas-upnp-org:device-1-0"><specVersion><major>1</major><minor>0</minor></specVersion>`+
		dev(igd, "", "<deviceList>"+dev(wanDev, "-1", "<deviceList>"+dev(connDev, "-2", "<serviceList><service><serviceType>"+service+
			"</serviceType><serviceId>urn:upnp-org:serviceId:WANIPConn1</serviceId><SCPDURL>/wan.xml</SCPDURL><controlURL>/control</controlURL><eventSubURL>/events</eventSubURL></service></serviceList>")+"</deviceList>")+"</deviceList>")+"</root>")
	page("/wan.xml", scpd())
	mux.HandleFunc("POST /control", m.control)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != at { // a web page that pretends to be this router
			http.Error(w, "wrong host", 421)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

var actions = map[string]struct{ in, out []string }{
	"AddPortMapping":              {in: []string{"NewRemoteHost", "NewExternalPort", "NewProtocol", "NewInternalPort", "NewInternalClient", "NewEnabled", "NewPortMappingDescription", "NewLeaseDuration"}},
	"DeletePortMapping":           {in: []string{"NewRemoteHost", "NewExternalPort", "NewProtocol"}},
	"GetExternalIPAddress":        {out: []string{"NewExternalIPAddress"}},
	"GetStatusInfo":               {out: []string{"NewConnectionStatus", "NewLastConnectionError", "NewUptime"}},
	"GetNATRSIPStatus":            {out: []string{"NewRSIPAvailable", "NewNATEnabled"}},
	"GetConnectionTypeInfo":       {out: []string{"NewConnectionType", "NewPossibleConnectionTypes"}},
	"GetSpecificPortMappingEntry": {in: []string{"NewRemoteHost", "NewExternalPort", "NewProtocol"}, out: []string{"NewInternalPort", "NewInternalClient", "NewEnabled", "NewPortMappingDescription", "NewLeaseDuration"}},
	"GetGenericPortMappingEntry":  {in: []string{"NewPortMappingIndex"}, out: []string{"NewRemoteHost", "NewExternalPort", "NewProtocol", "NewInternalPort", "NewInternalClient", "NewEnabled", "NewPortMappingDescription", "NewLeaseDuration"}},
}

// scpd describes the actions above to programs that ask.
func scpd() string {
	var b strings.Builder
	b.WriteString(`<scpd xmlns="urn:schemas-upnp-org:service-1-0"><specVersion><major>1</major><minor>0</minor></specVersion><actionList>`)
	vars := map[string]bool{}
	order := []string{}
	for _, name := range []string{"AddPortMapping", "DeletePortMapping", "GetExternalIPAddress", "GetStatusInfo", "GetNATRSIPStatus", "GetConnectionTypeInfo", "GetSpecificPortMappingEntry", "GetGenericPortMappingEntry"} {
		fmt.Fprintf(&b, "<action><name>%s</name><argumentList>", name)
		arg := func(l []string, dir string) {
			for _, a := range l {
				v := strings.TrimPrefix(a, "New")
				if !vars[v] {
					vars[v], order = true, append(order, v)
				}
				fmt.Fprintf(&b, "<argument><name>%s</name><direction>%s</direction><relatedStateVariable>%s</relatedStateVariable></argument>", a, dir, v)
			}
		}
		arg(actions[name].in, "in")
		arg(actions[name].out, "out")
		b.WriteString("</argumentList></action>")
	}
	b.WriteString("</actionList><serviceStateTable>")
	for _, v := range order {
		t := "string"
		switch v {
		case "ExternalPort", "InternalPort", "PortMappingIndex":
			t = "ui2"
		case "LeaseDuration", "Uptime":
			t = "ui4"
		case "Enabled", "NATEnabled", "RSIPAvailable":
			t = "boolean"
		}
		fmt.Fprintf(&b, `<stateVariable sendEvents="no"><name>%s</name><dataType>%s</dataType></stateVariable>`, v, t)
	}
	b.WriteString("</serviceStateTable></scpd>")
	return b.String()
}

// arguments reads the action and its values from a SOAP body.
func arguments(r io.Reader) (action string, args map[string]string, err error) {
	d, depth := xml.NewDecoder(io.LimitReader(r, 16<<10)), 0
	args = map[string]string{}
	key := ""
	for {
		t, e := d.Token()
		if e == io.EOF {
			return action, args, nil
		}
		if e != nil {
			return "", nil, e
		}
		switch x := t.(type) {
		case xml.StartElement:
			if depth++; depth == 3 {
				action = x.Name.Local
			} else if depth == 4 {
				key = x.Name.Local
			}
		case xml.EndElement:
			if depth--; depth == 3 {
				key = ""
			}
		case xml.CharData:
			if key != "" {
				args[key] += string(x)
			}
		}
	}
}

func (m *Manager) control(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	envelope := func(inner string) string {
		return xml.Header + `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>` + inner + `</s:Body></s:Envelope>`
	}
	fault := func(code int, why string) {
		w.WriteHeader(500)
		_, _ = io.WriteString(w, envelope(fmt.Sprintf(`<s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>%s</errorDescription></UPnPError></detail></s:Fault>`, code, why)))
	}
	head := strings.Trim(r.Header.Get("SOAPAction"), `"`)
	action, a, err := arguments(r.Body)
	from, e := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || e != nil || !strings.HasSuffix(head, "#"+action) { // pages in a browser cannot set this header
		fault(401, "Invalid Action")
		return
	}
	me := from.Addr().Unmap()
	reply := func(kv ...string) {
		var b strings.Builder
		fmt.Fprintf(&b, `<u:%sResponse xmlns:u="%s">`, action, service)
		for i := 0; i+1 < len(kv); i += 2 {
			fmt.Fprintf(&b, "<%s>%s</%s>", kv[i], kv[i+1], kv[i])
		}
		fmt.Fprintf(&b, "</u:%sResponse>", action)
		_, _ = io.WriteString(w, envelope(b.String()))
	}
	num := func(k string) int { n, _ := strconv.Atoi(strings.TrimSpace(a[k])); return n }
	proto := strings.ToLower(strings.TrimSpace(a["NewProtocol"]))
	entry := func(g Grant, full bool) {
		kv := []string{"NewInternalPort", itoa(g.ToPort), "NewInternalClient", g.IP, "NewEnabled", "1", "NewPortMappingDescription", g.Name, "NewLeaseDuration", itoa(int(max(0, g.Until-time.Now().Unix())))}
		if full {
			kv = append([]string{"NewRemoteHost", "", "NewExternalPort", itoa(g.Port), "NewProtocol", strings.ToUpper(g.Proto)}, kv...)
		}
		reply(kv...)
	}
	// A device sees and changes only what is its own.
	var own []Grant
	for _, g := range m.List() {
		if g.IP == me.String() {
			own = append(own, g)
		}
	}
	switch action {
	case "GetExternalIPAddress":
		ip := ""
		if x := m.External(); x.IsValid() {
			ip = x.String()
		}
		reply("NewExternalIPAddress", ip)
	case "GetStatusInfo":
		reply("NewConnectionStatus", "Connected", "NewLastConnectionError", "ERROR_NONE", "NewUptime", itoa(int(time.Since(m.start).Seconds())))
	case "GetNATRSIPStatus":
		reply("NewRSIPAvailable", "0", "NewNATEnabled", "1")
	case "GetConnectionTypeInfo":
		reply("NewConnectionType", "IP_Routed", "NewPossibleConnectionTypes", "IP_Routed")
	case "AddPortMapping":
		if c, err := netip.ParseAddr(strings.TrimSpace(a["NewInternalClient"])); err != nil || c != me {
			fault(606, "Action not authorized")
			return
		}
		if strings.TrimSpace(a["NewRemoteHost"]) != "" {
			fault(726, "RemoteHostOnlySupportsWildcard")
			return
		}
		switch err := m.add(me, proto, num("NewExternalPort"), num("NewInternalPort"), a["NewPortMappingDescription"], time.Duration(num("NewLeaseDuration"))*time.Second); err {
		case nil:
			reply()
		case errTaken:
			fault(718, "ConflictInMappingEntry")
		default:
			fault(606, "Action not authorized")
		}
	case "DeletePortMapping":
		if !m.remove(me, proto, max(num("NewExternalPort"), 1)) {
			fault(714, "NoSuchEntryInArray")
			return
		}
		reply()
	case "GetSpecificPortMappingEntry":
		for _, g := range own {
			if g.Proto == proto && g.Port == num("NewExternalPort") {
				entry(g, false)
				return
			}
		}
		fault(714, "NoSuchEntryInArray")
	case "GetGenericPortMappingEntry":
		if i := num("NewPortMappingIndex"); i >= 0 && i < len(own) {
			entry(own[i], true)
			return
		}
		fault(713, "SpecifiedArrayIndexInvalid")
	default:
		fault(401, "Invalid Action")
	}
}
