package render

import (
	"fmt"
	"strconv"
	"time"

	"github.com/nexmoe/BeePlayer/internal/mobilebridge"
)

// An optional child of mobileOutput. All state except the stop channel and
// published engine flags is protected by mobileOutput.mu, including JNI
// destruction. Never wait for an Android UI operation while holding it.
type androidPlane struct {
	engine           *MPVRenderEngine
	view             *mobilebridge.VideoView
	stop             chan struct{}
	ffmpegDV, failed bool
	osd              mobilebridge.SurfaceEvent
	width, height    int
	started          time.Time
	mode             string
	restore          func()
	rect             *videoOutputOption
}

func (p *androidPlane) detach() {
	if p.restore != nil {
		p.engine.videoPlane.Store(false)
		p.restore()
		p.restore, p.rect = nil, nil
	}
	p.mode = ""
}

func (p *androidPlane) reset(failed bool) {
	p.detach()
	if p.width > 0 {
		p.view.SetVideoPlane(0, 0)
	}
	p.width, p.height = 0, 0
	p.osd = mobilebridge.SurfaceEvent{}
	p.failed = p.failed || failed
}

func (p *androidPlane) surface(e mobilebridge.SurfaceEvent) {
	switch e.Kind {
	case mobilebridge.OSDCreated:
		if p.osd.Handle != e.Handle {
			p.detach()
		}
		p.osd = e
	case mobilebridge.OSDChanged:
		if p.osd.Handle == e.Handle {
			p.osd = e
		}
	case mobilebridge.OSDDestroyed:
		if p.osd.Handle == e.Handle {
			p.detach()
			p.osd = mobilebridge.SurfaceEvent{}
			p.started = time.Now()
		}
	}
}

func (p *androidPlane) watch(m *mobileOutput) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-p.stop:
			return
		case now := <-tick.C:
			m.mu.Lock()
			if !m.closed && m.bound && !p.failed {
				p.refresh(m, now)
			}
			m.mu.Unlock()
		}
	}
}

func videoRect(w, h, vw, vh int) string {
	left, top := (w-vw)/2, (h-vh)/2
	return fmt.Sprintf("%d,%d,%d,%d,%d,%d", w, h, left, top, left+vw, top+vh)
}

func (p *androidPlane) refresh(m *mobileOutput, now time.Time) {
	r := p.engine.planeRequest.Load()
	next := r.mode(p.ffmpegDV)
	read := func(key string) string { value, _ := m.ctrl.GetString(key); return value }
	if next == "" || read("vid") != strconv.Itoa(r.signal.TrackID) {
		p.reset(false)
		return
	}
	// The file may have changed between the async probe and holder creation.
	dv, _ := strconv.Atoi(read("current-tracks/video/dolby-vision-profile"))
	if dv != r.signal.DVProfile || read("options/vf") != "" || read("options/glsl-shaders") != "" {
		p.reset(false)
		return
	}
	// Zoom, pan and crop need the full GPU renderer. Do not leave
	// controls active while the dedicated plane ignores their values.
	for _, option := range []string{"video-zoom", "video-pan-x", "video-pan-y", "panscan"} {
		if n, _ := strconv.ParseFloat(read("options/"+option), 64); n != 0 {
			p.reset(false)
			return
		}
	}
	switch read("options/hwdec") {
	case "auto", "auto-safe", "mediacodec":
	default:
		p.reset(false)
		return
	}
	if p.restore != nil {
		// Holder resize notifications can arrive in either order. Update
		// the OSD origin only after a usable pair of dimensions is known.
		if p.osd.Width >= m.surface.Width && p.osd.Height >= m.surface.Height {
			rect := videoRect(p.osd.Width, p.osd.Height, m.surface.Width, m.surface.Height)
			if p.rect != nil && p.rect.value != rect {
				key := "options/" + p.rect.name
				if read(key) != p.rect.value || m.ctrl.SetString(key, rect) != nil {
					p.reset(true)
					return
				}
				p.rect.value = rect
			}
		}
		switch {
		case p.mode != next:
			p.reset(false)
		case read("vo-format-rejected") == "yes":
			p.reset(true)
		case read("current-vo") == "mediacodec" && read("hwdec-current") == "mediacodec":
			p.started = now
		case now.Sub(p.started) > 2*time.Second:
			p.reset(true)
		}
		return
	}
	if p.width == 0 {
		// dwidth/dheight include the pixel aspect ratio. GL remains active
		// until the UI has supplied a separate subtitle surface.
		w, _ := strconv.Atoi(read("dwidth"))
		h, _ := strconv.Atoi(read("dheight"))
		if !validSurfaceSize(w, h) {
			return
		}
		p.width, p.height, p.started = w, h, now
		p.view.SetVideoPlane(w, h)
		return
	}
	if now.Sub(p.started) > 2*time.Second {
		p.reset(true)
		return
	}
	osd, video := p.osd, m.surface
	if osd.Handle == 0 || !validSurfaceSize(osd.Width, osd.Height) ||
		video.Width > osd.Width || video.Height > osd.Height {
		return
	}
	// Wait for the video holder's matching letterboxed layout, allowing
	// one device pixel for fractional aspect-ratio rounding.
	delta := video.Width*p.height - video.Height*p.width
	if delta > max(p.width, p.height) || delta < -max(p.width, p.height) {
		return
	}
	opts := []videoOutputOption{
		{"vo-mediacodec-osd-surface", strconv.FormatInt(int64(osd.Handle), 10)},
		{"vo-mediacodec-video-rect", videoRect(osd.Width, osd.Height, video.Width, video.Height)},
		{"hwdec", "mediacodec"},
	}
	if next != "base" {
		// Never replace a user's AVCodec option list with our own.
		if read("options/vd-lavc-o") != "" {
			p.reset(true)
			return
		}
		opts = append(opts, videoOutputOption{"vd-lavc-o", "dolby_vision=1,dv_p7_mode=" + next})
	}
	opts = append(opts, videoOutputOption{"vo", "mediacodec"})
	restore, err := switchVideoOutput(m.ctrl, opts)
	if err != nil {
		p.reset(true)
		return
	}
	p.mode, p.started, p.restore, p.rect = next, now, restore, &opts[1]
	p.engine.planeConvert.Store(next == "convert")
	p.engine.videoPlane.Store(true)
}
