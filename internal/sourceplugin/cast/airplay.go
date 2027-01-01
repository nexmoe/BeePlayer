package cast

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
)

// The classic AirPlay video protocol is supported only on receivers that
// accept HTTP playback. A pairing challenge is a failure, never a success.
type airplay struct {
	screen
	session string
}

func (a *airplay) Load(ctx context.Context, m Media) error {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6] = id[6]&15 | 64
	id[8] = id[8]&63 | 128
	a.session = fmt.Sprintf("%X-%X-%X-%X-%X", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	start := 0.0
	if m.Duration > 0 {
		start = float64(min(max(m.Position, 0), m.Duration)) / float64(m.Duration)
	}
	_, err := a.send(ctx, "POST", "/play", fmt.Sprintf("Content-Location: %s\r\nStart-Position: %.6f\r\n", m.URL, start))
	return err
}

func (a *airplay) Control(ctx context.Context, action string, seconds int) (Status, error) {
	var path string
	switch action {
	case "pause":
		path = "/rate?value=0.000000"
	case "resume":
		path = "/rate?value=1.000000"
	case "seek":
		path = "/scrub?position=" + strconv.Itoa(seconds)
	case "stop":
		path = "/stop"
	case "status":
		return a.send(ctx, "GET", "/playback-info", "")
	default:
		return Status{}, fs.ErrInvalid
	}
	return a.send(ctx, "POST", path, "")
}

func (a *airplay) send(ctx context.Context, method, path, body string) (Status, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+a.addr.String()+path, strings.NewReader(body))
	if err != nil {
		return Status{}, err
	}
	req.Header.Set("X-Apple-Session-ID", a.session)
	req.Header.Set("User-Agent", "MediaControl/1.0")
	if body != "" {
		req.Header.Set("Content-Type", "text/parameters")
	}
	response, err := lanHTTP.Do(req)
	if err != nil {
		return Status{}, err
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		return Status{}, fs.ErrInvalid
	}
	if method == "POST" {
		return Status{}, nil
	}
	// A finished movie has no position in the playback-info property list.
	var plist struct {
		Values []struct {
			Elements []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if err := xml.NewDecoder(io.LimitReader(response.Body, 128<<10)).Decode(&plist); err != nil {
		return Status{}, err
	}
	if len(plist.Values) != 1 {
		return Status{}, fs.ErrInvalid
	}
	status := Status{State: "stopped"}
	entries := plist.Values[0].Elements
	paused := false
	for i := 0; i+1 < len(entries); i += 2 {
		if entries[i].XMLName.Local != "key" {
			return Status{}, fs.ErrInvalid
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(entries[i+1].Value), 64)
		switch entries[i].Value {
		case "position", "duration", "rate":
			if err != nil || !(n >= 0 && n <= 1e9) {
				return Status{}, fs.ErrInvalid
			}
		default:
			continue
		}
		switch entries[i].Value {
		case "position":
			status.Position = int(n)
			status.State = "playing"
		case "duration":
			status.Duration = int(n)
		case "rate":
			paused = n == 0
		}
	}
	if paused && status.State == "playing" {
		status.State = "paused"
	}
	return status, nil
}
