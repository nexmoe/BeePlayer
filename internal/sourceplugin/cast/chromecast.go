package cast

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"time"
)

const (
	rootReceiver    = "receiver-0"
	defaultReceiver = "CC1AD845"
	nsCast          = "urn:x-cast:com.google.cast."
	nsConnect       = nsCast + "tp.connection"
	nsHeartbeat     = nsCast + "tp.heartbeat"
	nsMedia         = nsCast + "media"
	nsReceiver      = nsCast + "receiver"
)

type chromecast struct {
	screen
	conn                       net.Conn
	sender, transport          string
	request, session, duration int
}

func (d *chromecast) Close() error {
	if d.conn == nil {
		return nil
	}
	err := d.conn.Close()
	d.conn = nil
	return err
}

func (d *chromecast) connect(to string) error {
	return writeCast(d.conn, d.sender, to, nsConnect, map[string]any{"type": "CONNECT", "origin": map[string]string{}})
}

func (d *chromecast) Load(ctx context.Context, m Media) error {
	// Cast devices use self-signed certificates, with no Web PKI hostname.
	// Dial only the selected mDNS peer. No cookies or host headers are forwarded.
	dialer := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}}
	c, err := dialer.DialContext(ctx, "tcp4", d.addr.String())
	if err != nil {
		return err
	}
	d.conn = c
	d.sender = "sender-" + rand.Text()
	d.duration = m.Duration
	d.session = 0
	d.transport = ""
	if err = d.deadline(ctx); err != nil {
		return err
	}
	if err = d.connect(rootReceiver); err != nil {
		return err
	}
	data, err := d.exchange(ctx, rootReceiver, nsReceiver, map[string]any{"type": "LAUNCH", "appId": defaultReceiver})
	if err != nil {
		return err
	}
	var state struct {
		Applications []struct{ AppID, TransportID string }
	}
	if err = json.Unmarshal(data, &state); err != nil {
		return err
	}
	for _, app := range state.Applications {
		if app.AppID == defaultReceiver {
			d.transport = app.TransportID
			break
		}
	}
	if d.transport == "" || len(d.transport) > 256 {
		return fs.ErrInvalid
	}
	if err = d.connect(d.transport); err != nil {
		return err
	}
	media := map[string]any{"contentId": m.URL, "contentType": m.MIME, "streamType": "BUFFERED", "metadata": map[string]any{"metadataType": 0, "title": m.Title}}
	status, err := d.media(ctx, map[string]any{"type": "LOAD", "media": media, "autoplay": true, "currentTime": m.Position})
	if err == nil && (d.session == 0 || status.State == "stopped") {
		return errors.New("receiver rejected video")
	}
	return err
}

func (d *chromecast) deadline(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	end, ok := ctx.Deadline()
	if !ok {
		end = time.Now().Add(10 * time.Second)
	}
	return d.conn.SetDeadline(end)
}

// Session serializes calls and polls every 2.5 s. Dispatch heartbeats and
// ignore notifications unrelated to the current request on the same channel.
func (d *chromecast) exchange(ctx context.Context, to, ns string, body map[string]any) (json.RawMessage, error) {
	if err := d.deadline(ctx); err != nil {
		return nil, err
	}
	d.request++
	body["requestId"] = d.request
	if err := writeCast(d.conn, d.sender, to, ns, body); err != nil {
		return nil, err
	}
	for {
		frame, err := readCast(d.conn)
		if err != nil {
			return nil, err
		}
		var answer struct {
			Type      string
			RequestID int
			Status    json.RawMessage
		}
		if json.Unmarshal(frame.payload, &answer) != nil {
			continue
		}
		if frame.namespace == nsHeartbeat && answer.Type == "PING" {
			if err := writeCast(d.conn, d.sender, rootReceiver, nsHeartbeat, map[string]string{"type": "PONG"}); err != nil {
				return nil, err
			}
			continue
		}
		if frame.source != to || frame.destination != d.sender && frame.destination != "*" {
			continue
		}
		if frame.namespace == nsConnect && answer.Type == "CLOSE" {
			return nil, net.ErrClosed
		}
		if frame.namespace != ns || answer.RequestID != d.request {
			continue
		}
		if answer.Type != "MEDIA_STATUS" && answer.Type != "RECEIVER_STATUS" {
			return nil, errors.New("cast request declined")
		}
		return answer.Status, nil
	}
}

func (d *chromecast) Control(ctx context.Context, action string, seconds int) (Status, error) {
	if d.conn == nil || d.session == 0 {
		return Status{}, net.ErrClosed
	}
	op := map[string]string{"pause": "PAUSE", "resume": "PLAY", "stop": "STOP", "seek": "SEEK", "status": "GET_STATUS"}[action]
	if op == "" {
		return Status{}, fs.ErrInvalid
	}
	body := map[string]any{"type": op, "mediaSessionId": d.session}
	if op == "SEEK" {
		body["currentTime"] = seconds
	}
	if op == "GET_STATUS" {
		if err := d.deadline(ctx); err != nil {
			return Status{}, err
		}
		if err := writeCast(d.conn, d.sender, rootReceiver, nsHeartbeat, map[string]string{"type": "PING"}); err != nil {
			return Status{}, err
		}
	}
	return d.media(ctx, body)
}

func (d *chromecast) media(ctx context.Context, body map[string]any) (Status, error) {
	data, err := d.exchange(ctx, d.transport, nsMedia, body)
	if err != nil {
		return Status{}, err
	}
	var sessions []struct {
		MediaSessionID int
		PlayerState    string
		CurrentTime    *float64
		Media          struct{ Duration float64 }
	}
	if err = json.Unmarshal(data, &sessions); err != nil {
		return Status{}, err
	}
	for _, s := range sessions {
		if d.session != 0 && s.MediaSessionID != d.session {
			continue
		}
		d.session = s.MediaSessionID
		if s.Media.Duration > 0 {
			d.duration = int(s.Media.Duration)
		}
		status := Status{State: "playing", Position: -1, Duration: d.duration}
		if s.CurrentTime != nil && *s.CurrentTime >= 0 && *s.CurrentTime <= 1e9 {
			status.Position = int(*s.CurrentTime)
		}
		switch s.PlayerState {
		case "PLAYING", "BUFFERING", "LOADING":
		case "PAUSED":
			status.State = "paused"
		case "IDLE":
			status.State = "stopped"
		default:
			return Status{}, fs.ErrInvalid
		}
		return status, nil
	}
	return Status{State: "stopped"}, nil
}
