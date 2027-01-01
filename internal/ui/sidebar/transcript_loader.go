package sidebar

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/nexmoe/BeePlayer/internal/ffmpeg"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const (
	maxTranscriptFileBytes  = 16 << 20
	maxTranscriptCacheSize  = 32
	maxTranscriptCacheBytes = 8 << 20
)

var transcriptHTTPClient = &http.Client{
	Timeout:       8 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 5 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type transcriptCacheKey struct {
	mediaURL         string
	trackID          int
	external         bool
	externalFilename string
	codec            string
	codepage         string
}

type transcriptCacheEntry struct {
	cues  []subtitle.Cue
	err   error
	bytes int
}

type transcriptLoader struct {
	mu         sync.Mutex
	ff         *ffmpeg.Controller
	cache      map[transcriptCacheKey]transcriptCacheEntry
	order      []transcriptCacheKey
	cacheBytes int
	client     *http.Client
	customF    func(ctx context.Context, mediaURL string, track model.Track, subTracks []model.Track, codepage string, preferredLangs []string) ([]subtitle.Cue, error)
}

func newTranscriptLoader(ff *ffmpeg.Controller) *transcriptLoader {
	return &transcriptLoader{
		ff:     ff,
		cache:  make(map[transcriptCacheKey]transcriptCacheEntry),
		client: transcriptHTTPClient,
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
		size := cap(cues)*int(unsafe.Sizeof(subtitle.Cue{})) + len(key.mediaURL) + len(key.externalFilename)
		for _, cue := range cues {
			size += len(cue.ID) + len(cue.Speaker) + len(cue.Text)
		}
		l.mu.Lock()
		if previous, exists := l.cache[key]; exists {
			l.cacheBytes -= previous.bytes
			for i, cached := range l.order {
				if cached == key {
					copy(l.order[i:], l.order[i+1:])
					l.order[len(l.order)-1] = transcriptCacheKey{}
					l.order = l.order[:len(l.order)-1]
					break
				}
			}
			delete(l.cache, key)
		}
		if size <= maxTranscriptCacheBytes {
			for len(l.order) >= maxTranscriptCacheSize || l.cacheBytes+size > maxTranscriptCacheBytes {
				evict := l.order[0]
				l.order[0] = transcriptCacheKey{}
				l.order = l.order[1:]
				l.cacheBytes -= l.cache[evict].bytes
				delete(l.cache, evict)
			}
			l.order = append(l.order, key)
			l.cache[key] = transcriptCacheEntry{cues: cues, err: err, bytes: size}
			l.cacheBytes += size
		}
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
	return loadTranscriptTrack(ctx, l.client, ff, mediaURL, track, embeddedSubtitleSelector(track, subTracks), codepage, preferredLangs)
}

func loadTranscriptTrack(ctx context.Context, client *http.Client, ff *ffmpeg.Controller, mediaURL string, track model.Track, selector, codepage string, preferredLangs []string) ([]subtitle.Cue, error) {
	if !subtitle.IsTextSubtitleCodec(track.Codec) {
		return nil, subtitle.ErrBitmapSubtitle
	}

	if track.External && strings.TrimSpace(track.ExternalFilename) != "" {
		return loadExternalTranscript(ctx, client, track.ExternalFilename, codepage, preferredLangs)
	}

	if strings.TrimSpace(mediaURL) == "" {
		return nil, nil
	}
	if ff == nil {
		ff = ffmpeg.NewController()
	}
	data, err := ff.ExtractSubtitleWebVTT(ctx, mediaURL, selector)
	if err != nil {
		return nil, err
	}
	return subtitle.ParseTranscript(data, ".vtt", "utf-8", preferredLangs...)
}

// LoadTrackTranscript reads a text track through the same path as the Transcript sidebar.
func LoadTrackTranscript(ctx context.Context, mediaURL string, track model.Track, embeddedOrdinal int, codepage string, languages ...string) ([]subtitle.Cue, error) {
	return loadTranscriptTrack(ctx, transcriptHTTPClient, nil, mediaURL, track, subtitleStreamSelector(track, embeddedOrdinal), codepage, languages)
}

// LoadExternalTranscript parses a local text subtitle or a VFS loopback
// subtitle using the same loader as the Transcript sidebar.
func LoadExternalTranscript(ctx context.Context, filename, codepage string, languages ...string) ([]subtitle.Cue, error) {
	return loadExternalTranscript(ctx, transcriptHTTPClient, filename, codepage, languages)
}

func loadExternalTranscript(ctx context.Context, client *http.Client, rawPath string, codepage string, preferredLangs []string) ([]subtitle.Cue, error) {
	lower := strings.ToLower(rawPath)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		u, err := url.Parse(rawPath)
		if err != nil {
			return nil, fmt.Errorf("invalid subtitle URL")
		}
		port, portErr := strconv.ParseUint(u.Port(), 10, 16)
		if u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
			u.Fragment != "" || portErr != nil || port == 0 {
			return nil, fmt.Errorf("subtitle URL must use an IPv4 loopback HTTP port")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("fetch subtitle: HTTP %d", resp.StatusCode)
		}
		if resp.ContentLength > maxTranscriptFileBytes {
			return nil, fmt.Errorf("subtitle file exceeds size limit")
		}
		return parseExternalTranscript(resp.Body, u.Path, codepage, preferredLangs)
	}

	local := rawPath
	if strings.HasPrefix(lower, "file://") {
		if u, err := url.Parse(rawPath); err == nil && u.Path != "" {
			local = filepath.FromSlash(u.Path)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stat(local)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxTranscriptFileBytes {
		return nil, fmt.Errorf("subtitle must be a regular file within the size limit")
	}
	file, err := os.Open(local)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return parseExternalTranscript(file, filepath.Base(local), codepage, preferredLangs)
}

func parseExternalTranscript(reader io.Reader, filename string, codepage string, preferredLangs []string) ([]subtitle.Cue, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxTranscriptFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTranscriptFileBytes {
		return nil, fmt.Errorf("subtitle file exceeds size limit")
	}
	return subtitle.ParseTranscript(data, filename, codepage, preferredLangs...)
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
			return subtitleStreamSelector(track, embeddedIdx)
		}
		embeddedIdx++
	}
	return "0:s:0"
}

func subtitleStreamSelector(track model.Track, embeddedOrdinal int) string {
	if track.HasFFIndex && track.FFIndex >= 0 {
		return fmt.Sprintf("0:%d", track.FFIndex)
	}
	return fmt.Sprintf("0:s:%d", embeddedOrdinal)
}
