package cast

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
)

type transportResponse struct {
	State    string `xml:"CurrentTransportState"`
	Time     string `xml:"RelTime"`
	Duration string `xml:"TrackDuration"`
}

func escape(text string) string {
	var out strings.Builder
	_ = xml.EscapeText(&out, []byte(text))
	return out.String()
}

func (d *dlna) soap(ctx context.Context, action, params string) (transportResponse, error) {
	var envelope struct {
		Body struct {
			Response transportResponse `xml:",any"`
		}
	}
	body := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%[1]s xmlns:u="%[2]s"><InstanceID>0</InstanceID>%[3]s</u:%[1]s></s:Body></s:Envelope>`, action, d.service, params)
	req, err := http.NewRequestWithContext(ctx, "POST", d.control, strings.NewReader(body))
	if err != nil {
		return transportResponse{}, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", strconv.Quote(d.service+"#"+action))
	res, err := lanHTTP.Do(req)
	if err != nil {
		return transportResponse{}, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return transportResponse{}, fs.ErrInvalid
	}
	if strings.HasPrefix(action, "Get") {
		err = xml.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&envelope)
	}
	return envelope.Body.Response, err
}

func (d *dlna) Load(ctx context.Context, m Media) error {
	class := "object.item.videoItem"
	if strings.HasPrefix(m.MIME, "audio/") {
		class = "object.item.audioItem.musicTrack"
	}
	meta := fmt.Sprintf(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"><item id="0" parentID="-1" restricted="1"><dc:title>%s</dc:title><upnp:class>%s</upnp:class><res protocolInfo="http-get:*:%s:*">%s</res></item></DIDL-Lite>`, escape(m.Title), class, escape(m.MIME), escape(m.URL))
	_, err := d.soap(ctx, "SetAVTransportURI", "<CurrentURI>"+escape(m.URL)+"</CurrentURI><CurrentURIMetaData>"+escape(meta)+"</CurrentURIMetaData>")
	if err != nil {
		return err
	}
	if _, err = d.Control(ctx, "resume", 0); err != nil {
		return err
	}
	if m.Position > 0 {
		// Seeking is optional on DLNA renderers and live streams.
		_, _ = d.Control(ctx, "seek", m.Position)
	}
	return nil
}

func (d *dlna) Control(ctx context.Context, action string, pos int) (Status, error) {
	var method, args string
	var status Status
	switch action {
	case "pause":
		method = "Pause"
	case "resume":
		method = "Play"
		args = "<Speed>1</Speed>"
	case "stop":
		method = "Stop"
	case "seek":
		method = "Seek"
		args = fmt.Sprintf("<Unit>REL_TIME</Unit><Target>%02d:%02d:%02d</Target>", pos/3600, pos/60%60, pos%60)
	case "status":
		info, err := d.soap(ctx, "GetTransportInfo", "")
		if err != nil {
			return status, err
		}
		switch info.State {
		case "STOPPED", "NO_MEDIA_PRESENT":
			return Status{State: "stopped"}, nil
		case "PAUSED_PLAYBACK":
			status.State = "paused"
		default:
			status.State = "playing"
		}
		status.Position = -1
		position, err := d.soap(ctx, "GetPositionInfo", "")
		if err == nil {
			status.Position = clockSeconds(position.Time)
			status.Duration = clockSeconds(position.Duration)
		}
		return status, nil
	default:
		return status, fs.ErrInvalid
	}
	_, err := d.soap(ctx, method, args)
	return status, err
}

func clockSeconds(raw string) int {
	var h, m, s int
	if n, _ := fmt.Sscanf(raw, "%d:%d:%d", &h, &m, &s); n != 3 || h < 0 || h > 99999 || m < 0 || m >= 60 || s < 0 || s >= 60 {
		return -1
	}
	return h*3600 + m*60 + s
}
