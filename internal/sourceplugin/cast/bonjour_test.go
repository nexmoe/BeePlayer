package cast

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// Surface: LAN discovery and the classic AirPlay HTTP interface.
func TestBonjourCast(t *testing.T) {
	t.Run("user can choose both protocols advertised by a single television", func(t *testing.T) {
		// Given service records for the same screen, including one retransmission.
		var msg dnsmessage.Message
		msg.Response = true
		for _, service := range []string{"_airplay._tcp.local.", "_googlecast._tcp.local.", "_ipp._tcp.local."} {
			name := dnsmessage.MustNewName("Lounge." + service)
			rr := dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: name, Class: dnsmessage.ClassINET, TTL: 120}, Body: &dnsmessage.SRVResource{Port: 8009, Target: dnsmessage.MustNewName("screen.local.")}}
			msg.Answers = append(msg.Answers, rr, rr)
		}
		data, err := msg.Pack()
		if err != nil {
			t.Fatal(err)
		}
		// When a receiver advertises services on the local network.
		peer := netip.MustParseAddr("192.168.1.50")
		devices := bonjourDevices(data, peer)
		// Then both options show the actual sender address, without duplicates or unrelated services.
		if len(devices) != 2 || devices[0].Addr() != peer || devices[1].Addr() != peer || devices[0].Name() == devices[1].Name() {
			t.Fatalf("unexpected devices: %v", devices)
		}
		if len(bonjourDevices(data, netip.MustParseAddr("203.0.113.5"))) != 0 {
			t.Fatal("non-LAN advertisement was accepted")
		}
	})
	t.Run("user resumes a video on an AirPlay screen and pauses it", func(t *testing.T) {
		// Given a legacy receiver that accepts an unpaired HTTP session.
		paused := false
		session := ""
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Apple-Session-ID")
			if id == "" || session != "" && session != id {
				http.Error(w, "invalid session", 401)
				return
			}
			session = id
			switch r.RequestURI {
			case "/play":
				body, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(body), "Content-Location: https://example.org/video.mp4\r\nStart-Position: 0.250000") {
					http.Error(w, "invalid media", 400)
				}
			case "/rate?value=0.000000":
				paused = true
			case "/playback-info":
				rate := 1
				if paused {
					rate = 0
				}
				fmt.Fprintf(w, xml.Header+"<plist><dict><key>position</key><real>30.9</real><key>duration</key><real>120</real><key>rate</key><real>%d</real></dict></plist>", rate)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		r := &airplay{screen: screen{addr: netip.MustParseAddrPort(server.Listener.Addr().String())}}
		// When the user casts at 30 seconds and pauses.
		if err := r.Load(t.Context(), Media{URL: "https://example.org/video.mp4", Position: 30, Duration: 120}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Control(t.Context(), "pause", 0); err != nil {
			t.Fatal(err)
		}
		// Then status comes from the receiving screen.
		if s, err := r.Control(t.Context(), "status", 0); err != nil || s != (Status{State: "paused", Position: 30, Duration: 120}) {
			t.Fatal(s, err)
		}
	})
}
