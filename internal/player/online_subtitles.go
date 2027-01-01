package player

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

var (
	ErrOnlineSubtitleMediaChanged     = errors.New("subtitle search belongs to different playback")
	ErrOnlineSubtitleCandidateExpired = errors.New("subtitle result is no longer available")
	ErrOnlineSubtitleTrackChanged     = errors.New("the subtitle track changed during download")
	ErrOnlineSubtitleOtherSlot        = errors.New("this subtitle is already in the other slot")
)

type onlineSubtitleMedia struct {
	generation, revision uint64
	url, key, version    string
}

func onlineSubtitleMediaIn(s *Snapshot) onlineSubtitleMedia {
	if s.CurrentURL == "" || (s.State != model.StatePlaying && s.State != model.StatePaused) {
		return onlineSubtitleMedia{}
	}
	return onlineSubtitleMedia{s.PlaybackGeneration, s.SourceRevision, s.CurrentURL, s.MediaKey, s.fileVersion}
}

func (media onlineSubtitleMedia) remoteVersion() string {
	if media.version != "" && media.key != "" {
		return "vfs\x00" + media.key + "\x00" + media.version
	}
	return media.key + "\x00" + media.url
}

type onlineSubtitleState struct {
	mu         sync.Mutex
	media      onlineSubtitleMedia
	jobs       map[string]*onlineSubtitleJob
	candidates map[string]onlineSubtitleCandidate
	next       uint64
}

type onlineSubtitleJob struct {
	cancel   context.CancelFunc
	ids      []string
	users    int
	finished bool
	changed  chan struct{}
	result   subtitle.SearchResult
	err      error
	handles  map[[2]string]string
}

type onlineSubtitleCandidate struct {
	candidate subtitle.Candidate
	query     subtitle.SearchRequest
	media     onlineSubtitleMedia
	expires   time.Time
}

type onlineSubtitleUse uint8

const (
	onlineSubtitleManual onlineSubtitleUse = iota
	onlineSubtitleAutoSelect
	onlineSubtitlePrepare
)

// OnlineSubtitleQuery returns a freshly prepared query for the current video.
// File paths are chosen by the player, never by callers or assistant text.
func (c *Core) OnlineSubtitleQuery(request subtitle.SearchRequest) subtitle.SearchRequest {
	s := c.Info.published()
	request.MediaPath = s.CurrentURL
	request.Prepared = true
	names := []string{onlineSubtitleName(s.CurrentURL)}
	var originalTitle string
	var releaseYear int
	c.history.mu.Lock()
	if current := c.history.tracked; current != nil && current.URL == s.CurrentURL {
		names = append([]string{onlineSubtitleName(current.HistoryURL), current.HistoryName}, names...)
		originalTitle = current.SubtitleTitleAlias
		releaseYear = current.ReleaseYear
	}
	c.history.mu.Unlock()
	var inferred subtitle.SearchRequest
	for _, name := range names {
		if info := subtitle.DescribeOnlineMedia(name); info.Title != "" {
			inferred = info
			break
		}
	}
	for _, name := range []string{s.catalogTitle, s.MediaTitle, s.Title} {
		info := subtitle.DescribeOnlineMedia(name)
		if !inferred.HasEpisode && info.HasEpisode {
			inferred.Episode, inferred.HasEpisode = info.Episode, true
		}
		if !inferred.HasSeason && info.HasSeason {
			inferred.Season, inferred.HasSeason = info.Season, true
		}
		inferred.Title = cmp.Or(inferred.Title, info.Title)
		inferred.Year = cmp.Or(inferred.Year, info.Year)
	}
	if info := subtitle.DescribeOnlineMedia(s.catalogShow); info.Title != "" {
		if inferred.Title != "" && !strings.EqualFold(info.Title, inferred.Title) && inferred.HasEpisode {
			inferred.Aliases = append(inferred.Aliases, inferred.Title)
		}
		inferred.Title = info.Title
		inferred.Year = cmp.Or(info.Year, inferred.Year)
	}
	request.Query = strings.TrimSpace(request.Query)
	override := subtitle.DescribeOnlineMedia(request.Query)
	request.Title = cmp.Or(strings.TrimSpace(request.Title), override.Title, inferred.Title)
	request.Aliases = nil
	if request.Query == "" && strings.EqualFold(request.Title, inferred.Title) {
		for _, alias := range append([]string{originalTitle}, inferred.Aliases...) {
			alias = strings.TrimSpace(alias)
			if alias != "" && !strings.EqualFold(alias, request.Title) && !slices.ContainsFunc(request.Aliases, func(existing string) bool {
				return strings.EqualFold(alias, existing)
			}) {
				request.Aliases = append(request.Aliases, alias)
			}
		}
	}
	request.Year = max(0, cmp.Or(request.Year, override.Year, releaseYear, inferred.Year))
	switch {
	case request.Season < 0:
		request.Season, request.HasSeason = 0, false
	case request.HasSeason || request.Season > 0:
		request.HasSeason = true
	case override.HasSeason:
		request.Season, request.HasSeason = override.Season, true
	default:
		request.Season, request.HasSeason = inferred.Season, inferred.HasSeason
	}
	switch {
	case request.Episode < 0:
		request.Episode, request.HasEpisode = 0, false
	case request.HasEpisode || request.Episode > 0:
		request.HasEpisode = true
	case override.HasEpisode:
		request.Episode, request.HasEpisode = override.Episode, true
	default:
		request.Episode, request.HasEpisode = inferred.Episode, inferred.HasEpisode
	}
	request.Release, request.Source = inferred.Release, inferred.Source
	request.Edition, request.ReleaseGroup = inferred.Edition, inferred.ReleaseGroup
	request.TMDBID = ""
	if strings.EqualFold(request.Title, inferred.Title) &&
		(request.Query == "" || strings.EqualFold(override.Title, inferred.Title)) {
		request.TMDBID = inferred.TMDBID
	}
	request.IMDbID = ""
	if cfg := c.deps.Config; cfg != nil {
		request.PreferBilingual = request.PreferBilingual || cfg.Bool(config.KeyOnlineSubBilingual)
		request.Format = cmp.Or(request.Format, cfg.String(config.KeyOnlineSubFormat))
	}
	if !math.IsNaN(s.FPS) && !math.IsInf(s.FPS, 0) {
		request.FPS = s.FPS
	}
	if !math.IsNaN(s.Duration) && !math.IsInf(s.Duration, 0) {
		request.Duration = math.Round(s.Duration)
	}
	if request.AnyLanguage {
		request.Languages = nil
	} else {
		if len(request.Languages) == 0 && c.deps.Config != nil {
			request.Languages = strings.FieldsFunc(c.deps.Config.String(config.KeySubLang), func(r rune) bool {
				return r == ',' || r == ' '
			})
		}
		if len(request.Languages) == 0 {
			request.Languages = []string{i18n.Locale()}
		}
		langs := make([]string, 0, len(request.Languages))
		for _, lang := range request.Languages {
			if code := subtitle.OnlineLanguage(lang); code != "" && !slices.Contains(langs, code) {
				langs = append(langs, code)
			}
		}
		request.Languages = langs
	}
	return request
}

func onlineSubtitleName(location string) string {
	if local := localPath(location); local != "" {
		return local
	}
	if u, err := url.Parse(location); err == nil {
		if u.Scheme == "beeplayer-vfs" {
			return u.Query().Get("path")
		}
		return u.Path
	}
	return ""
}

func (st *onlineSubtitleState) setMedia(media onlineSubtitleMedia) {
	if st.media == media {
		return
	}
	st.media = media
	for _, job := range st.jobs {
		job.cancel()
	}
	st.jobs = make(map[string]*onlineSubtitleJob)
	st.candidates = make(map[string]onlineSubtitleCandidate)
}

// ResetOnlineSubtitleSources invalidates results after credential or
// configuration changes. With no IDs it invalidates every source.
func (c *Core) ResetOnlineSubtitleSources(ids ...string) {
	st := &c.onlineSubtitles
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(ids) == 0 {
		st.setMedia(onlineSubtitleMedia{})
		return
	}
	for key, job := range st.jobs {
		if slices.ContainsFunc(job.ids, func(id string) bool { return slices.Contains(ids, id) }) {
			delete(st.jobs, key)
			job.cancel()
		}
	}
	for handle, entry := range st.candidates {
		if slices.Contains(ids, entry.candidate.ProviderID) {
			delete(st.candidates, handle)
		}
	}
}

func (c *Core) onlineSubtitleSourceIDs(request subtitle.SearchRequest) []string {
	ids := config.OnlineSubtitleProviderIDs(c.deps.Config)
	return slices.DeleteFunc(ids, func(id string) bool {
		// Uninstalling a provider preserves the user's choice for reinstall,
		// but unavailable plugins must not participate in playback searches.
		_, available := c.manager.Deps.Subtitles.Get(id)
		return !available || len(request.SourceIDs) != 0 && !slices.Contains(request.SourceIDs, id)
	})
}

func (c *Core) FindOnlineSubtitles(ctx context.Context, request subtitle.SearchRequest,
	onUpdate func(subtitle.SearchResult),
) (subtitle.SearchResult, error) {
	if c.manager == nil || c.manager.Deps.Subtitles == nil {
		return subtitle.SearchResult{}, errors.New("subtitle source registry unavailable")
	}
	if err := ctx.Err(); err != nil {
		return subtitle.SearchResult{}, err
	}
	media := onlineSubtitleMediaIn(c.Info.published())
	if media.url == "" {
		return subtitle.SearchResult{}, ErrOnlineSubtitleMediaChanged
	}
	request = c.OnlineSubtitleQuery(request)
	ids := c.onlineSubtitleSourceIDs(request)
	// The job belongs to a generation, so temporary stream URLs do not need
	// to enter the search key. Kind, language and overrides remain distinct.
	data, err := json.Marshal(request)
	if err != nil {
		return subtitle.SearchResult{}, err
	}
	key := string(data) + "\x00" + strings.Join(ids, "\x00")
	st := &c.onlineSubtitles
	st.mu.Lock()
	if current := onlineSubtitleMediaIn(c.Info.published()); current != media {
		st.mu.Unlock()
		return subtitle.SearchResult{}, ErrOnlineSubtitleMediaChanged
	}
	st.setMedia(media)
	job := st.jobs[key]
	if job == nil {
		searchCtx, cancel := context.WithCancel(context.Background())
		job = &onlineSubtitleJob{cancel: cancel, ids: slices.Clone(ids), changed: make(chan struct{}), handles: make(map[[2]string]string),
			result: subtitle.SearchResult{Query: request, PlaybackGeneration: media.generation, SourceRevision: media.revision}}
		st.jobs[key] = job
		go c.runOnlineSubtitleSearch(searchCtx, media, request, ids, key, job)
	}
	job.users++
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		job.users--
		if job.users == 0 && st.jobs[key] == job {
			delete(st.jobs, key)
			job.cancel()
		}
		st.mu.Unlock()
	}()
	for {
		st.mu.Lock()
		result, finished, err, changed := job.result.Clone(), job.finished, job.err, job.changed
		st.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if onlineSubtitleMediaIn(c.Info.published()) != media {
			return result, ErrOnlineSubtitleMediaChanged
		}
		if onUpdate != nil {
			onUpdate(result.Clone())
		}
		if finished {
			return result, err
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-changed:
		}
	}
}

func (c *Core) runOnlineSubtitleSearch(ctx context.Context, media onlineSubtitleMedia, request subtitle.SearchRequest,
	ids []string, key string, job *onlineSubtitleJob,
) {
	defer job.cancel()
	off := c.Info.OnChange(func() {
		if onlineSubtitleMediaIn(c.Info.published()) != media {
			job.cancel()
		}
	})
	defer off()
	for _, key := range []config.Key{config.KeyOnlineSubProvider, config.KeyOnlineSubProviders} {
		defer c.deps.Config.Subscribe(key, func(config.Key, any) {
			if !slices.Equal(ids, c.onlineSubtitleSourceIDs(request)) {
				job.cancel()
			}
		})()
	}
	if onlineSubtitleMediaIn(c.Info.published()) != media || !slices.Equal(ids, c.onlineSubtitleSourceIDs(request)) {
		job.cancel()
	}
	_, err := c.manager.Deps.Subtitles.SearchOnline(ctx, request, ids, c.manager.Deps.PrepareOnlineSubtitleProvider,
		func(result subtitle.SearchResult) {
			c.publishOnlineSubtitleSearch(key, job, media, request, result, ctx)
		})
	st := &c.onlineSubtitles
	st.mu.Lock()
	job.finished, job.err = true, err
	close(job.changed)
	st.mu.Unlock()
}

func (c *Core) publishOnlineSubtitleSearch(key string, job *onlineSubtitleJob, media onlineSubtitleMedia, request subtitle.SearchRequest,
	result subtitle.SearchResult, ctx context.Context,
) {
	st := &c.onlineSubtitles
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.jobs[key] != job || st.media != media || ctx.Err() != nil {
		return
	}
	result.PlaybackGeneration, result.SourceRevision = media.generation, media.revision
	result.Query.MediaPath = ""
	now := time.Now()
	for key, value := range st.candidates {
		if now.After(value.expires) {
			delete(st.candidates, key)
		}
	}
	for i := range result.Candidates {
		candidate := &result.Candidates[i]
		identity := [2]string{candidate.ProviderID, candidate.ID}
		handle := job.handles[identity]
		if handle == "" {
			st.next++
			handle = fmt.Sprintf("%x-%x", c.ID, st.next)
			job.handles[identity] = handle
		}
		candidate.Handle = handle
		st.candidates[handle] = onlineSubtitleCandidate{*candidate, request, media, now.Add(15 * time.Minute)}
		candidate.Files = nil
	}
	job.result = result
	close(job.changed)
	job.changed = make(chan struct{})
}

func (c *Core) onlineSubtitleCandidate(handle string) (onlineSubtitleCandidate, subtitle.Provider, error) {
	st := &c.onlineSubtitles
	st.mu.Lock()
	entry := st.candidates[handle]
	st.mu.Unlock()
	if entry.candidate.ID == "" || time.Now().After(entry.expires) || c.manager == nil {
		return entry, nil, ErrOnlineSubtitleCandidateExpired
	}
	if onlineSubtitleMediaIn(c.Info.published()) != entry.media {
		return entry, nil, ErrOnlineSubtitleMediaChanged
	}
	provider, revision := c.manager.Deps.Subtitles.Versioned(entry.candidate.ProviderID)
	if provider == nil || revision != entry.candidate.Registration ||
		!slices.Contains(config.OnlineSubtitleProviderIDs(c.deps.Config), entry.candidate.ProviderID) {
		return entry, nil, ErrOnlineSubtitleCandidateExpired
	}
	return entry, provider, nil
}

// OnlineSubtitleCandidate validates a current result without exposing file URLs.
func (c *Core) OnlineSubtitleCandidate(handle string) (subtitle.Candidate, bool) {
	entry, _, err := c.onlineSubtitleCandidate(handle)
	entry.candidate.Files = nil
	entry.candidate.Evidence = slices.Clone(entry.candidate.Evidence)
	entry.candidate.Languages = slices.Clone(entry.candidate.Languages)
	return entry.candidate, err == nil
}

func (c *Core) ApplyOnlineSubtitle(ctx context.Context, handle string, slot model.TrackType) (subtitle.AppliedSubtitle, error) {
	return c.applyOnlineSubtitle(ctx, handle, slot, nil, onlineSubtitleManual)
}

func (c *Core) ApplyOnlineSubtitleIfUnchanged(ctx context.Context, handle string, slot model.TrackType,
	expectedTrackID int,
) (subtitle.AppliedSubtitle, error) {
	return c.applyOnlineSubtitle(ctx, handle, slot, &expectedTrackID, onlineSubtitleManual)
}

func (c *Core) applyOnlineSubtitle(ctx context.Context, handle string, slot model.TrackType, previous *int, use onlineSubtitleUse) (subtitle.AppliedSubtitle, error) {
	if slot != model.TrackSub && slot != model.TrackSecondSub {
		return subtitle.AppliedSubtitle{}, errors.New("invalid subtitle slot")
	}
	if err := ctx.Err(); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	entry, provider, err := c.onlineSubtitleCandidate(handle)
	if err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if use == onlineSubtitleAutoSelect && !entry.candidate.AutoEligible ||
		use == onlineSubtitlePrepare && !subtitle.CanPrepareOnlineCandidate(entry.query, entry.candidate) {
		return subtitle.AppliedSubtitle{}, errors.New("subtitle release needs confirmation")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	off := c.Info.OnChange(func() {
		if onlineSubtitleMediaIn(c.Info.published()) != entry.media {
			cancel()
		}
	})
	defer off()
	codepage := c.deps.Config.String(config.KeyDefaultEncoding)
	binding := c.onlineSubtitleBinding(entry)
	file, err := c.fetchOnlineSubtitle(ctx, entry, provider, binding, codepage)
	if err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	languages := file.Languages
	if use == onlineSubtitlePrepare && len(languages) == 0 {
		// Text is already parseable, but the detector covers fewer languages
		// than the providers. A declared tag may label an inactive track.
		switch strings.ToLower(filepath.Ext(file.Name)) {
		case ".srt", ".ass", ".ssa", ".vtt":
			languages = entry.candidate.Languages
			file.Language = entry.candidate.Language
		}
	}
	if use != onlineSubtitleManual && (len(languages) == 0 ||
		(len(entry.query.Languages) > 0 && !slices.ContainsFunc(entry.query.Languages, func(wanted string) bool {
			return slices.ContainsFunc(languages, func(observed string) bool { return subtitle.OnlineLanguageMatches(wanted, observed) })
		}))) {
		return subtitle.AppliedSubtitle{}, errors.New("subtitle language needs confirmation")
	}
	if use == onlineSubtitlePrepare && entry.candidate.SeasonPack && !file.EpisodeMatched {
		return subtitle.AppliedSubtitle{}, subtitle.ErrSubtitleEpisodeMismatch
	}
	location, err := cacheOnlineSubtitle(binding, file)
	if err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if use == onlineSubtitlePrepare {
		return c.offerPreparedOnlineSubtitle(ctx, entry, file, location)
	}
	return c.selectDownloadedOnlineSubtitle(ctx, entry, file, location, slot, previous, use == onlineSubtitleAutoSelect)
}

func (c *Core) onlineSubtitleCacheDir() string {
	if c.manager != nil && c.manager.Deps.OnlineSubtitleCacheDir != nil {
		if dir := c.manager.Deps.OnlineSubtitleCacheDir(); dir != "" {
			return dir
		}
	}
	return filepath.Join(os.TempDir(), "beeplayer-subtitles")
}

func (c *Core) onlineSubtitleBinding(entry onlineSubtitleCandidate) string {
	mediaVersion := cmp.Or(entry.media.key, entry.media.url)
	if location := localPath(entry.media.url); location != "" {
		if stat, err := os.Stat(location); err == nil {
			mediaVersion += fmt.Sprintf(":%d:%d", stat.Size(), stat.ModTime().UnixNano())
		}
	} else if entry.media.version != "" && entry.media.key != "" {
		mediaVersion = entry.media.remoteVersion()
	} else {
		// Preserve the full address in the binding when a source does not identify its version.
		mediaVersion += "\x00" + entry.media.url
	}
	mediaVersion += "\x00" + entry.candidate.ProviderID + "\x00" + entry.candidate.ID
	// An archive may yield different members for another episode override or
	// language preference even when the site returns the same candidate ID.
	mediaVersion += fmt.Sprintf("\x00%t:%d:%t:%d:%t:%s:%s", entry.query.HasSeason, entry.query.Season,
		entry.query.HasEpisode, entry.query.Episode, entry.query.PreferBilingual, entry.query.Format,
		strings.Join(entry.query.Languages, ","))
	binding := sha256.Sum256([]byte(mediaVersion))
	return filepath.Join(c.onlineSubtitleCacheDir(), fmt.Sprintf("%x", binding[:16]))
}

func (c *Core) fetchOnlineSubtitle(ctx context.Context, entry onlineSubtitleCandidate, provider subtitle.Provider,
	binding, codepage string,
) (subtitle.ValidatedSubtitle, error) {
	var cached []subtitle.DownloadedFile
	if dirs, err := os.ReadDir(binding); err == nil {
		for _, dir := range dirs[:min(len(dirs), 16)] {
			if !dir.IsDir() {
				continue
			}
			if err := ctx.Err(); err != nil {
				return subtitle.ValidatedSubtitle{}, err
			}
			folder := filepath.Join(binding, dir.Name())
			files, err := os.ReadDir(folder)
			if err != nil {
				continue
			}
			for _, file := range files[:min(len(files), 16)] {
				info, err := file.Info()
				if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 || strings.HasPrefix(file.Name(), ".") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(folder, file.Name()))
				if err != nil {
					continue
				}
				content := sha256.Sum256(data)
				if fmt.Sprintf("%x", content[:16]) == dir.Name() {
					cached = append(cached, subtitle.DownloadedFile{Name: file.Name(), Data: data})
					break
				}
			}
		}
	}
	if len(cached) > 0 {
		if file, err := subtitle.ValidateOnlineDownload(ctx, entry.query, cached, codepage); err == nil {
			return file, nil
		}
	}
	if prepare := c.manager.Deps.PrepareOnlineSubtitleProvider; prepare != nil {
		if err := prepare(ctx, provider); err != nil {
			return subtitle.ValidatedSubtitle{}, safeOnlineSubtitleError(err)
		}
	}
	files, err := provider.Download(ctx, entry.candidate)
	if err != nil {
		return subtitle.ValidatedSubtitle{}, safeOnlineSubtitleError(err)
	}
	return subtitle.ValidateOnlineDownload(ctx, entry.query, files, codepage)
}

func safeOnlineSubtitleError(err error) error {
	// HTTP clients may embed token-bearing URLs and upstream response bodies.
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, subtitle.ErrSourceNotConfigured):
		return err
	default:
		return errors.New("subtitle source could not complete the download")
	}
}

func cacheOnlineSubtitle(binding string, file subtitle.ValidatedSubtitle) (string, error) {
	content := sha256.Sum256(file.Data)
	dir := filepath.Join(binding, fmt.Sprintf("%x", content[:16]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	target := filepath.Join(dir, file.Name)
	if data, err := os.ReadFile(target); err == nil && sha256.Sum256(data) == content {
		return target, nil
	}
	if err := writeOnlineSubtitleCacheFile(target, file.Data); err != nil {
		if data, readErr := os.ReadFile(target); readErr != nil || sha256.Sum256(data) != content {
			return "", err
		}
	}
	return target, nil
}

func writeOnlineSubtitleCacheFile(target string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(target), ".download-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), target)
}

func (c *Core) selectDownloadedOnlineSubtitle(ctx context.Context, entry onlineSubtitleCandidate, file subtitle.ValidatedSubtitle,
	location string, slot model.TrackType, previous *int, automatic bool,
) (subtitle.AppliedSubtitle, error) {
	if err := c.requireMPV(); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	c.subtitleMu.Lock()
	defer c.subtitleMu.Unlock()
	c.behavior.openMu.Lock()
	defer c.behavior.openMu.Unlock()
	if _, _, err := c.onlineSubtitleCandidate(entry.candidate.Handle); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if err := ctx.Err(); err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	if !c.onlineSubtitleMPVMatches(entry.media) {
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleMediaChanged
	}
	name, other, visibility, label := "sid", "secondary-sid", "sub-visibility", "primary"
	if slot == model.TrackSecondSub {
		name, other, visibility, label = other, name, "secondary-sub-visibility", "secondary"
	}
	selected, _ := c.MPV.GetInt(name)
	if previous != nil && int(selected) != *previous {
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleTrackChanged
	}
	if automatic && (selected > 0 || !c.deps.Config.Bool(config.KeyAutoLoadOnlineSub) ||
		!c.deps.Config.Bool(config.KeyAutoSearchOnlineSub) || !c.deps.Config.Bool(config.KeySubVisible) ||
		c.isPrimarySubtitleExplicitlyDisabledLocked(entry.media.generation)) {
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleTrackChanged
	}
	if automatic {
		tracks, err := c.onlineSubtitleTracks()
		if err != nil || len(tracks) > 0 {
			return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleTrackChanged
		}
	}
	language := cmp.Or(file.Language, entry.candidate.Language)
	id, added, err := c.ensureOnlineSubtitleTrack(location, file.Name, language)
	if err != nil {
		return subtitle.AppliedSubtitle{}, err
	}
	otherID, _ := c.MPV.GetInt(other)
	if otherID == int64(id) {
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleOtherSlot
	}
	if !c.onlineSubtitleMPVMatches(entry.media) {
		c.removeUncommittedOnlineSubtitle(location, id, added)
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleMediaChanged
	}
	if _, _, err := c.onlineSubtitleCandidate(entry.candidate.Handle); err != nil {
		c.removeUncommittedOnlineSubtitle(location, id, added)
		return subtitle.AppliedSubtitle{}, err
	}
	if err = c.MPV.SetString(name, formatTrackID(id)); err == nil {
		err = c.MPV.SetFlag(visibility, true)
	}
	actual, _ := c.MPV.GetInt(name)
	if err != nil || int(actual) != id {
		if added {
			_ = c.MPV.Command("sub-remove", formatTrackID(id))
		}
		_ = c.MPV.SetString(name, formatTrackID(int(selected)))
		if err == nil {
			err = errors.New("player could not select the subtitle")
		}
		return subtitle.AppliedSubtitle{}, err
	}
	if !c.onlineSubtitleMPVMatches(entry.media) {
		c.removeUncommittedOnlineSubtitle(location, id, added)
		return subtitle.AppliedSubtitle{}, ErrOnlineSubtitleMediaChanged
	}
	if !automatic {
		c.rememberSubtitleTrackLocked(slot, id)
	}
	c.propertyChanged("track-list", nil)
	c.syncTrackSelection()
	return subtitle.AppliedSubtitle{Handle: entry.candidate.Handle, Path: location, Language: language, TrackID: id, Slot: label}, nil
}

func (c *Core) onlineSubtitleMPVMatches(media onlineSubtitleMedia) bool {
	if onlineSubtitleMediaIn(c.Info.published()) != media {
		return false
	}
	path, _ := c.MPV.GetString("path")
	stream, _ := c.MPV.GetString("stream-open-filename")
	expected := mediaIdentity(media.url)
	return mediaIdentity(path) == expected || mediaIdentity(stream) == expected || c.hls.matches(media.url, stream)
}

func (c *Core) removeUncommittedOnlineSubtitle(location string, id int, added bool) {
	if !added {
		return
	}
	if node, err := c.MPV.GetNode("track-list"); err == nil {
		if tracks, err := mpv.DecodeTracks(node); err == nil && c.onlineSubtitleTrackID(tracks, location) == id {
			_ = c.MPV.Command("sub-remove", formatTrackID(id))
		}
	}
}

func (c *Core) ensureOnlineSubtitleTrack(location, title, language string) (id int, added bool, err error) {
	findTrack := func() (int, error) {
		tracks, err := c.onlineSubtitleTracks()
		if err != nil {
			return 0, err
		}
		return c.onlineSubtitleTrackID(tracks, location), nil
	}
	if id, err = findTrack(); err != nil || id != 0 {
		return id, false, err
	}
	if err = c.loadExternalSubtitle(location, "auto", title, language); err != nil {
		return 0, false, err
	}
	id, err = findTrack()
	if err == nil && id == 0 {
		err = errors.New("player did not load the subtitle")
	}
	return id, true, err
}

func (c *Core) onlineSubtitleTracks() ([]model.Track, error) {
	node, err := c.MPV.GetNode("track-list")
	if err != nil {
		return nil, err
	}
	tracks, err := mpv.DecodeTracks(node)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tracks, func(track model.Track) bool { return track.Type != model.TrackSub }), nil
}

func (c *Core) onlineSubtitleTrackID(tracks []model.Track, location string) int {
	expected := mediaIdentity(location)
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	for _, tr := range tracks {
		if tr.Type != model.TrackSub || !tr.External || tr.ExternalFilename == "" {
			continue
		}
		actual := mediaIdentity(tr.ExternalFilename)
		if actual == expected || c.convertedSubtitles[filepath.Dir(actual)] == expected {
			return tr.ID
		}
	}
	return 0
}
