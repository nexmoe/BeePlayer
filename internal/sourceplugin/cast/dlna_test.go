package cast

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// surface: cast
// Protocol-level receiver for an isolated LAN. No request to a household
// device should ever be issued by the test suite.
func TestCast(t *testing.T) {
	t.Run("user casts the current file, seeks, pauses, resumes and stops sharing", func(t *testing.T) {
		// Given a renderer with an AVTransport service and a local movie
		var mu sync.Mutex
		var link, position, state string
		receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/device.xml" {
				fmt.Fprint(w, `<root><device><friendlyName>TV &amp; speakers</friendlyName><serviceList><service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>/av</controlURL></service></serviceList></device></root>`)
				return
			}

			// The local action name varies across AVTransport methods.
			var envelope struct {
				Body struct {
					Action struct {
						XMLName  xml.Name
						URI      string `xml:"CurrentURI"`
						Target   string `xml:"Target"`
						Instance string `xml:"InstanceID"`
					} `xml:",any"`
				}
			}
			if r.URL.Path != "/av" || r.Method != "POST" || xml.NewDecoder(r.Body).Decode(&envelope) != nil {
				http.Error(w, "bad SOAP request", 400)
				return
			}
			cmd := envelope.Body.Action
			action := cmd.XMLName.Local
			if r.Header.Get("SOAPAction") != `"urn:schemas-upnp-org:service:AVTransport:1#`+action+`"` || cmd.Instance != "0" {
				http.Error(w, "bad service", 400)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			fields := ""
			switch action {
			case "SetAVTransportURI":
				link = cmd.URI
			case "Play":
				state = "PLAYING"
			case "Pause":
				state = "PAUSED_PLAYBACK"
			case "Stop":
				state = "STOPPED"
			case "Seek":
				position = cmd.Target
			case "GetTransportInfo":
				fields = "<CurrentTransportState>" + state + "</CurrentTransportState>"
			case "GetPositionInfo":
				fields = "<TrackDuration>02:00:00</TrackDuration><RelTime>" + position + "</RelTime>"
			default:
				http.Error(w, "bad request", 500)
				return
			}
			fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%[1]sResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">%[2]s</u:%[1]sResponse></s:Body></s:Envelope>`, action, fields)
		}))
		defer receiver.Close()
		base, _ := url.Parse(receiver.URL + "/device.xml")
		screen, err := readRenderer(t.Context(), base)
		if err != nil || !strings.Contains(screen.Name(), "TV & speakers") {
			t.Fatal(screen, err)
		}
		path := filepath.Join(t.TempDir(), "A & B.mp4")
		if err := os.WriteFile(path, []byte("0123456789"), 0600); err != nil {
			t.Fatal(err)
		}
		session := New(t.Context())
		defer session.Close()
		session.devices = []Renderer{screen}

		// When sending the video from the current position
		v := session.Do("start", 0, Media{URL: path, Position: 82, Title: "A & B"})
		if v.Error != "" || v.State != "playing" {
			t.Fatal(v)
		}
		mu.Lock()
		remote := link
		mu.Unlock()

		// Then only the requested bytes of this video are accessible
		req, err := http.NewRequest("GET", remote, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=2-5")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 206 || !bytes.Equal(body, []byte("2345")) || res.Header.Get("Content-Type") != "video/mp4" {
			t.Fatal(string(body), err, res.Status)
		}
		res, err = http.Get(remote + "other")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatal(res.Status)
		}
		for _, step := range []struct {
			action   string
			pos      int
			expected string
		}{{"status", 82, "playing"}, {"pause", 82, "paused"}, {"seek", 184, "paused"}, {"resume", 184, "playing"}} {
			x := session.Do(step.action, step.pos, Media{})
			v := session.Do("status", 0, Media{})
			if x.Error != "" || v.Error != "" || v.State != step.expected || v.Position != step.pos || v.Duration != 7200 {
				t.Fatal(step, x, v)
			}
		}
		if v := session.Do("stop", 0, Media{}); v.Error != "" || v.State != "stopped" {
			t.Fatal(v)
		}
		if r, err := http.Get(remote); err == nil {
			r.Body.Close()
			t.Fatal("stopped cast still serves its file")
		}
	})
	t.Run("user keeps private files and host services off the TV", func(t *testing.T) {
		// Given a device announcing a different IP, a loopback or an external endpoint
		for _, raw := range []string{"http://10.0.0.2/svc", "http://localhost/", "http://127.0.0.1/", "http://8.8.8.8/", "http://user@10.0.0.1/", "file:///tmp/a"} {
			// When parsing a discovery response
			// Then no third-party request is allowed
			if _, ok := endpoint(raw, netip.MustParseAddr("10.0.0.1")); ok {
				t.Fatal(raw)
			}
		}
		for _, raw := range []string{"file://host/path.mp4", "https://key@host/movie", "http://127.0.0.1:5555/movie", "http://localhost/movie", "ftp://host/movie.mkv", t.TempDir()} {
			if _, cleanup, err := prepare(Media{URL: raw}, netip.MustParseAddr("127.0.0.1")); err == nil {
				cleanup()
				t.Fatal(raw)
			}
		}
	})
}

func TestReceiverFailure(t *testing.T) {
	t.Run("user can retry after a rejected stream and a disconnected TV loses file access", func(t *testing.T) {
		// Given a receiver that accepts local video but cannot play a remote URL.
		links := make(chan string, 2)
		tv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			request, _ := io.ReadAll(r.Body)
			switch {
			case bytes.Contains(request, []byte("https://example.org")):
				http.Error(w, "unsupported", 500)
			case bytes.Contains(request, []byte("SetAVTransportURI")):
				var body struct {
					URI string `xml:"Body>SetAVTransportURI>CurrentURI"`
				}
				if xml.Unmarshal(request, &body) != nil || body.URI == "" {
					http.Error(w, "invalid", 400)
					return
				}
				links <- body.URI
			case bytes.Contains(request, []byte("GetTransportInfo")):
				http.Error(w, "disconnected", 503)
			}
		}))
		defer tv.Close()
		target := netip.MustParseAddrPort(tv.Listener.Addr().String())
		session := New(t.Context())
		defer session.Close()
		session.devices = []Renderer{&dlna{name: "TV", addr: target.Addr(), control: tv.URL, service: transport + "1"}}
		path := filepath.Join(t.TempDir(), "clip.mp3")
		if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, scenario := range []struct{ media, code string }{{"", "noMedia"}, {"file://other/nas.mp3", "unsupported"}, {"https://example.org/bad.mp4", "failed"}} {
			if v := session.Do("start", 0, Media{URL: scenario.media}); v.Error != scenario.code || v.Selected != "" {
				t.Fatal(scenario.code, v)
			}
		}
		// When the receiver loses its connection during local playback
		for _, operation := range []string{"disconnect", "close"} {
			if v := session.Do("start", 0, Media{URL: path, Duration: 35}); v.Error != "" || v.Duration != 35 {
				t.Fatal(v)
			}
			remote := <-links
			if v := session.Do("seek", 36, Media{}); v.Error != "failed" || v.Position != 0 {
				t.Fatal("seek past end", v)
			}
			if operation == "close" {
				session.Close()
			} else {
				for i := 0; i < 3; i++ {
					v := session.Do("status", 0, Media{})
					if v.Error != "failed" || (v.Selected == "") != (i == 2) {
						t.Fatal("unexpected disconnect policy", v)
					}
				}
			}
			// Then both disconnect and plugin shutdown revoke the file URL
			if res, err := http.Get(remote); err == nil {
				res.Body.Close()
				t.Fatalf("%s still exposes the file", operation)
			}
		}
	})
	t.Run("user can cast a signed link without forwarding browser credentials", func(t *testing.T) {
		// Given network media with query parameters, including stream playlists
		for _, pair := range []struct{ file, typ string }{{"stream.m3u8", "application/vnd.apple.mpegurl"}, {"video.mkv", "video/x-matroska"}, {"movie.m2ts", "video/mp2t"}, {"clip.mov", "video/quicktime"}, {"movie.avi", "video/x-msvideo"}, {"music.flac", "audio/flac"}, {"podcast.m4a", "audio/mp4"}, {"play", "video/mp4"}} {
			direct := "https://example.org/" + pair.file + "?video=3&token=xyz"
			// When preparing the receiver's direct stream
			got, release, err := prepare(Media{URL: direct}, netip.MustParseAddr("192.168.0.15"))
			// Then both the full media URL and the indicated content type survive
			if err != nil || got.URL != direct || got.MIME != pair.typ {
				t.Fatal(pair, got, err)
			}
			release()
		}
	})
	t.Run("user is protected from devices redirecting control commands elsewhere", func(t *testing.T) {
		// Given a legitimate-looking service description that points at an unrelated server
		tv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `<root><URLBase>http://example.org/</URLBase><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>/control</controlURL></service></serviceList></device></root>`)
		}))
		defer tv.Close()
		u, _ := url.Parse(tv.URL)
		// When checking the service for playback
		got, err := readRenderer(t.Context(), u)
		// Then it is not a selectable receiver
		if err == nil || got != nil {
			t.Fatal("unexpected receiver", got)
		}
	})
}
