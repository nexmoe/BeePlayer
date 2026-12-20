package sidebar

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const (
	maxTranscriptFileBytes = 16 << 20
	maxTranscriptCacheSize = 32
)

type transcriptCacheKey struct {
	mediaURL         string
	trackID          int
	external         bool
	externalFilename string
	codec            string
	codepage         string
}

type transcriptCacheEntry struct {
	cues []subtitle.Cue
	err  error
}

type transcriptLoader struct {
	mu      sync.Mutex
	ff      *ffmpeg.Controller
	cache   map[transcriptCacheKey]transcriptCacheEntry
	order   []transcriptCacheKey
	client  *http.Client
	customF func(ctx context.Context, mediaURL string, track model.Track, subTracks []model.Track, codepage string, preferredLangs []string) ([]subtitle.Cue, error)
}

func newTranscriptLoader(ff *ffmpeg.Controller) *transcriptLoader {
	return &transcriptLoader{
		ff:     ff,
		cache:  make(map[transcriptCacheKey]transcriptCacheEntry),
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

func (l *transcriptLoader) setFFmpeg(ff *ffmpeg.Controller) {
	l.mu.Lock()
	l.ff = ff
	l.mu.Unlock()
}

func (l *transcriptLoader) peekCache(mediaURL string, track model.Track, codepage string) ([]subtitle.Cue, error, bool) {
	key := transcriptCacheKey{
		mediaURL:         mediaURL,
		trackID:          track.ID,
		external:         track.External,
		externalFilename: track.ExternalFilename,
		codec:            track.Codec,
		codepage:         codepage,
	}
	l.mu.Lock()
	entry, ok := l.cache[key]
	l.mu.Unlock()
	if !ok {
		return nil, nil, false
	}
	return entry.cues, entry.err, true
}

func (l *transcriptLoader) load(
	ctx context.Context,
	mediaURL string,
	track model.Track,
	subTracks []model.Track,
	codepage string,
	preferredLangs []string,
	bypassCache bool,
) ([]subtitle.Cue, error) {
	key := transcriptCacheKey{
		mediaURL:         mediaURL,
		trackID:          track.ID,
		external:         track.External,
		externalFilename: track.ExternalFilename,
		codec:            track.Codec,
		codepage:         codepage,
	}

	l.mu.Lock()
	custom := l.customF
	ff := l.ff
	if !bypassCache {
		if entry, ok := l.cache[key]; ok {
			l.mu.Unlock()
			return entry.cues, entry.err
		}
	}
	l.mu.Unlock()

	var cues []subtitle.Cue
	var err error
	if custom != nil {
		cues, err = custom(ctx, mediaURL, track, subTracks, codepage, preferredLangs)
	} else {
		cues, err = l.loadUncached(ctx, ff, mediaURL, track, subTracks, codepage, preferredLangs)
	}

	if ctx.Err() == nil && (err == nil || err == subtitle.ErrBitmapSubtitle) {
		l.mu.Lock()
		if _, exists := l.cache[key]; !exists {
			if len(l.order) >= maxTranscriptCacheSize {
				evict := l.order[0]
				l.order = l.order[1:]
				delete(l.cache, evict)
			}
			l.order = append(l.order, key)
		}
		l.cache[key] = transcriptCacheEntry{cues: cues, err: err}
		l.mu.Unlock()
	}
	return cues, err
}

func (l *transcriptLoader) loadUncached(
	ctx context.Context,
	ff *ffmpeg.Controller,
	mediaURL string,
	track model.Track,
	subTracks []model.Track,
	codepage string,
	preferredLangs []string,
) ([]subtitle.Cue, error) {
	if !subtitle.IsTextSubtitleCodec(track.Codec) {
		return nil, subtitle.ErrBitmapSubtitle
	}

	if track.External && strings.TrimSpace(track.ExternalFilename) != "" {
		return l.loadExternalFile(ctx, track.ExternalFilename, codepage, preferredLangs)
	}

	if strings.TrimSpace(mediaURL) == "" {
		return nil, nil
	}
	if ff == nil {
		ff = ffmpeg.NewController()
	}
	selector := embeddedSubtitleSelector(track, subTracks)
	data, err := ff.ExtractSubtitleWebVTT(ctx, mediaURL, selector)
	if err != nil {
		return nil, err
	}
	return subtitle.ParseTranscript(data, ".vtt", "utf-8", preferredLangs...)
}

func (l *transcriptLoader) loadExternalFile(
	ctx context.Context,
	rawPath string,
	codepage string,
	preferredLangs []string,
) ([]subtitle.Cue, error) {
	if strings.HasPrefix(strings.ToLower(rawPath), "http://") || strings.HasPrefix(strings.ToLower(rawPath), "https://") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawPath, nil)
		if err != nil {
			return nil, err
		}
		resp, err := l.client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("fetch subtitle: HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxTranscriptFileBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxTranscriptFileBytes {
			return nil, fmt.Errorf("subtitle file exceeds size limit")
		}
		name := rawPath
		if u, parseErr := url.Parse(rawPath); parseErr == nil {
			name = u.Path
		}
		return subtitle.ParseTranscript(data, name, codepage, preferredLangs...)
	}

	local := rawPath
	if strings.HasPrefix(strings.ToLower(rawPath), "file://") {
		if u, err := url.Parse(rawPath); err == nil && u.Path != "" {
			local = u.Path
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stat(local)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxTranscriptFileBytes {
		return nil, fmt.Errorf("subtitle file exceeds size limit")
	}
	data, err := os.ReadFile(local)
	if err != nil {
		return nil, err
	}
	return subtitle.ParseTranscript(data, filepath.Base(local), codepage, preferredLangs...)
}

func embeddedSubtitleSelector(track model.Track, subTracks []model.Track) string {
	if track.HasFFIndex && track.FFIndex >= 0 {
		return fmt.Sprintf("0:%d", track.FFIndex)
	}
	embeddedIdx := 0
	for _, tr := range subTracks {
		if tr.External {
			continue
		}
		if tr.ID == track.ID {
			return fmt.Sprintf("0:s:%d", embeddedIdx)
		}
		embeddedIdx++
	}
	return "0:s:0"
}
