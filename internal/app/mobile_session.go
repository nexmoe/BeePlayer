package app

import (
	"encoding/json"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/welcome"
)

// Only restore a known top-level tab and a checkpoint for the same history
// session. Never replay a deep link, attach to a stale loopback URL, start
// audio or resurrect a removed history entry on a background launch.
type mobileSession struct {
	Version  int           `json:"version"`
	Nav      string        `json:"nav"`
	URL      string        `json:"url,omitempty"`
	Date     time.Time     `json:"date,omitzero"`
	Position time.Duration `json:"position,omitempty"`
	Duration time.Duration `json:"duration,omitempty"`
}

func validMobileTab(nav string) bool {
	switch nav {
	case welcome.NavHome, welcome.NavAllMedia, welcome.NavSources, welcome.NavDownloads, welcome.NavSettings, welcome.NavAbout:
		return true
	}
	return false
}

func (s mobileSession) validPlayback() bool {
	if s.Date.IsZero() || s.Position < 0 || s.Duration < 0 || s.Duration > 0 && s.Position > s.Duration || len(s.URL) > 4096 || strings.ContainsRune(s.URL, 0) {
		return false
	}
	if filepath.IsAbs(s.URL) {
		return true
	}
	u, err := url.Parse(s.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	return !strings.EqualFold(u.Hostname(), "localhost") && !net.ParseIP(u.Hostname()).IsLoopback()
}

func (a *Application) keepPlayback() bool {
	return a.History != nil && a.History.Enabled() && (a.Config == nil || a.Config.Bool(config.KeyRecordPlaybackHistory))
}

func (a *Application) saveMobileSession() []byte {
	var entry model.HistoryEntry
	if a.Players != nil && a.keepPlayback() {
		if core := a.Players.LastActive(); core != nil {
			entry = core.BackgroundCheckpoint()
		}
	}
	return a.encodeMobileSession(entry)
}

func (a *Application) encodeMobileSession(entry model.HistoryEntry) []byte {
	s := mobileSession{Version: 1}
	if a.WelcomeWindow != nil {
		s.Nav = a.WelcomeWindow.CurrentNav()
	}
	if !validMobileTab(s.Nav) {
		s.Nav = welcome.NavHome
	}
	if a.keepPlayback() {
		withMedia := s
		withMedia.URL, withMedia.Date, withMedia.Position, withMedia.Duration = entry.URL, entry.Date, entry.Progress, entry.Duration
		if withMedia.validPlayback() {
			s = withMedia
		}
	}
	b, _ := json.Marshal(s)
	return b
}

func (a *Application) restoreMobileSession(data []byte) {
	var s mobileSession
	if len(data) == 0 || len(data) > 16<<10 || json.Unmarshal(data, &s) != nil || s.Version != 1 || !validMobileTab(s.Nav) {
		return
	}
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.SelectNav(s.Nav)
	}
	if a.keepPlayback() && s.validPlayback() {
		mediaWarning("restore mobile progress", a.History.UpdateProgress(model.HistoryEntry{URL: s.URL, Date: s.Date, Progress: s.Position, Duration: s.Duration}))
	}
}

func (a *Application) pruneMobileCaches() {
	if a.ThumbnailCache != nil {
		a.ThumbnailCache.ClearMemoryCache()
	}
	if a.WelcomeWindow != nil {
		a.WelcomeWindow.ClearPosterCache()
	}
	// The active review directory owns its visible cards. Only drop the
	// secondary poster cache shared across directory changes.
	if h := a.reviewHost; h != nil {
		h.mu.Lock()
		clear(h.posters)
		h.recency.Init()
		h.mu.Unlock()
	}
	a.media.mu.Lock()
	lib, gateway := a.Library, a.VFSGateway
	a.media.mu.Unlock()
	if lib != nil {
		lib.Artwork.ClearMemoryCache()
	}
	if gateway != nil {
		gateway.ClearMemoryCache()
	}
}
