package cast

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	castService = "_googlecast._tcp.local."
	airService  = "_airplay._tcp.local."
)

type screen struct {
	name string
	addr netip.AddrPort
}

func (s screen) Addr() netip.Addr { return s.addr.Addr() }
func (s screen) Name() string     { return s.name + " (" + s.Addr().String() + ")" }

// Ask for a unicast reply from an ephemeral port. This coexists with the
// operating system's own mDNS responder without taking ownership of port 5353.
func discoverCast(ctx context.Context) []Renderer {
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	for _, name := range []string{castService, airService} {
		query := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}}}
		data, err := query.Pack()
		if err == nil {
			_, _ = conn.WriteToUDP(data, group)
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(2300 * time.Millisecond))
	var found []Renderer
	seen := make(map[string]bool)
	buf := make([]byte, 16384)
	for len(found) < 32 {
		n, peer, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			break
		}
		if peer.Port() != 5353 {
			continue
		}
		for _, r := range bonjourDevices(buf[:n], peer.Addr().Unmap()) {
			if !seen[r.Name()] {
				seen[r.Name()] = true
				found = append(found, r)
			}
		}
	}
	return found
}

// Use the sender, never a hostname or a third party's address from the
// advertisement. Cast receivers advertise SRV and TXT as additional records.
func bonjourDevices(data []byte, peer netip.Addr) []Renderer {
	var msg dnsmessage.Message
	if !peer.Is4() || !peer.IsPrivate() || msg.Unpack(data) != nil || !msg.Response {
		return nil
	}
	records := append(msg.Answers, msg.Additionals...)
	friendly := map[string]string{}
	for _, r := range records {
		if txt, ok := r.Body.(*dnsmessage.TXTResource); ok {
			for _, v := range txt.TXT {
				if label, ok := strings.CutPrefix(v, "fn="); ok {
					friendly[r.Header.Name.String()] = label
				}
			}
		}
	}
	seen := map[string]bool{}
	var found []Renderer
	for _, r := range records {
		srv, ok := r.Body.(*dnsmessage.SRVResource)
		if !ok || srv.Port < 1024 || r.Header.TTL == 0 {
			continue
		}
		name := r.Header.Name.String()
		_, kind, ok := strings.Cut(strings.ToLower(name), "._")
		if !ok {
			continue
		}
		kind = "_" + kind
		if seen[kind] || (kind != airService && kind != castService) {
			continue
		}
		seen[kind] = true
		label := name[:len(name)-len(kind)-1]
		if friendly[name] != "" {
			label = friendly[name]
		}
		clean := []rune(strings.Join(strings.Fields(label), " "))
		s := screen{name: string(clean[:min(len(clean), 60)]), addr: netip.AddrPortFrom(peer, srv.Port)}
		if kind == airService {
			s.name += " · AirPlay"
			found = append(found, &airplay{screen: s})
		} else {
			s.name += " · Chromecast"
			found = append(found, &chromecast{screen: s})
		}
	}
	return found
}
