package cast

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Discovery, description and control traffic stays on the LAN. Do not use a
// system proxy or follow redirects to an endpoint not advertised by the peer.
var lanHTTP = &http.Client{
	Timeout: 3500 * time.Millisecond, Transport: &http.Transport{MaxResponseHeaderBytes: 32 << 10, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func endpoint(raw string, peer netip.Addr) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Hostname() != peer.String() || !peer.Is4() || !peer.IsPrivate() {
		return nil, false
	}
	return u, true
}

func discoverDLNA(ctx context.Context) []Renderer {
	socket, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil
	}
	defer socket.Close()
	defer context.AfterFunc(ctx, func() { socket.Close() })()
	target := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	for _, st := range []string{"device:MediaRenderer:1", "service:AVTransport:1"} {
		query := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: urn:schemas-upnp-org:" + st + "\r\n\r\n"
		if _, err := socket.WriteToUDP([]byte(query), target); err != nil {
			return nil
		}
	}
	_ = socket.SetReadDeadline(time.Now().Add(2300 * time.Millisecond))
	seen := map[string]bool{}
	var wg sync.WaitGroup
	responses := make(chan Renderer, 32)
	buffer := make([]byte, 8192)
	for len(seen) < cap(responses) {
		n, addr, err := socket.ReadFromUDPAddrPort(buffer)
		if err != nil {
			break
		}
		response, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(buffer[:n])), nil)
		if err != nil {
			continue
		}
		response.Body.Close()
		location := response.Header.Get("Location")
		u, ok := endpoint(location, addr.Addr().Unmap())
		if !ok || response.StatusCode != 200 || seen[location] {
			continue
		}
		seen[location] = true
		wg.Go(func() {
			if d, err := readRenderer(ctx, u); err == nil {
				responses <- d
			}
		})
	}
	wg.Wait()
	close(responses)
	var devices []Renderer
	for d := range responses {
		devices = append(devices, d)
	}
	return devices
}

type service struct {
	Type    string `xml:"serviceType"`
	Control string `xml:"controlURL"`
}

const transport = "urn:schemas-upnp-org:service:AVTransport:"

type dlna struct {
	name, service, control string
	addr                   netip.Addr
}

func (d *dlna) Name() string     { return fmt.Sprintf("%s · DLNA (%s)", d.name, d.addr) }
func (d *dlna) Addr() netip.Addr { return d.addr }

func readRenderer(ctx context.Context, location *url.URL) (*dlna, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", location.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := lanHTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fs.ErrInvalid
	}
	var root struct {
		Base     string    `xml:"URLBase"`
		Name     string    `xml:"device>friendlyName"`
		Services []service `xml:"device>serviceList>service"`
	}
	if err := xml.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&root); err != nil {
		return nil, err
	}
	addr, err := netip.ParseAddr(location.Hostname())
	if err != nil {
		return nil, err
	}
	base := location
	if root.Base != "" {
		base, err = location.Parse(strings.TrimSpace(root.Base))
		if err != nil {
			return nil, err
		}
	}
	for _, s := range root.Services {
		if (s.Type != transport+"1" && s.Type != transport+"2" && s.Type != transport+"3") || strings.TrimSpace(s.Control) == "" {
			continue
		}
		u, err := base.Parse(strings.TrimSpace(s.Control))
		if err != nil || u.User != nil || u.Scheme != "http" || u.Hostname() != location.Hostname() {
			continue
		}
		name := strings.Join(strings.Fields(root.Name), " ")
		if name == "" {
			name = "TV"
		}
		if r := []rune(name); len(r) > 60 {
			name = string(r[:60])
		}
		return &dlna{name, s.Type, u.String(), addr}, nil
	}
	return nil, fs.ErrNotExist
}
