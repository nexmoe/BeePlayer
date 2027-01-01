package vfs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nexmoe/BeePlayer/internal/model"
)

const jellyTicksPerSecond = 10_000_000
const jellyItemFields = "Path,MediaSources,DateModified,Overview,Chapters"

func (j *Jellyfin) itemFields() string {
	if j.kind.IsNASMedia() {
		return jellyItemFields + ",ImageTags,BackdropImageTags"
	}
	return jellyItemFields
}

type JellyfinConfig struct {
	VideoCodecs                      VideoCodecs
	ID, URL, Token, UserID, DeviceID string
	Client                           *http.Client
	MaxBitrateMbps                   int
}

type Jellyfin struct {
	codecs          VideoCodecs
	id, userID      string
	deviceID, token string
	kind            SourceKind
	http            mediaHTTP
	items           mediaCache[jellyItem]
	versions        mediaCache[[]jellySource]
	maxBitrate      int64
}

func NewJellyfin(cfg JellyfinConfig) (*Jellyfin, error) { return newJellyfin(cfg, SourceJellyfin) }
func NewEmby(cfg JellyfinConfig) (*Jellyfin, error)     { return newJellyfin(cfg, SourceEmby) }

// NewFnOS uses the authenticated Jellyfin compatibility API exposed by fnOS Media.
func NewFnOS(cfg JellyfinConfig) (*Jellyfin, error) {
	cfg.MaxBitrateMbps = 0
	return newJellyfin(cfg, SourceFnOS)
}

func newJellyfin(cfg JellyfinConfig, kind SourceKind) (*Jellyfin, error) {
	base, err := endpoint(cfg.URL)
	if err != nil {
		return nil, err
	}
	if !validServerID(cfg.UserID) {
		return nil, errors.New("media server user ID is required")
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID = "beeplayer-" + cfg.ID
	}
	headers := jellyHeaders(kind, cfg.DeviceID)
	headers.Set("X-Emby-Token", cfg.Token)
	maxBitrate := max(int64(0), min(int64(cfg.MaxBitrateMbps), math.MaxInt64/1_000_000)) * 1_000_000
	return &Jellyfin{codecs: cfg.VideoCodecs, id: cfg.ID, userID: cfg.UserID, kind: kind, deviceID: cfg.DeviceID, token: cfg.Token, http: newMediaHTTP(base, cfg.Client, headers), maxBitrate: maxBitrate}, nil
}

func jellyHeaders(kind SourceKind, deviceID string) http.Header {
	auth := fmt.Sprintf("MediaBrowser Client=%q, Device=%q, DeviceId=%q, Version=%q", "BeePlayer", "BeePlayer", deviceID, "0.2")
	headers := http.Header{"X-Emby-Authorization": {auth}}
	if kind == SourceZSpace {
		headers.Set("Authorization", auth)
	}
	return headers
}

type JellyfinAuthResult struct {
	UserID, AccessToken, UserName, ServerID string
}

func AuthenticateJellyfin(ctx context.Context, kind SourceKind, serverURL, username, password, deviceID string, client *http.Client) (JellyfinAuthResult, error) {
	if !kind.IsMediaServer() || kind == SourcePlex || strings.TrimSpace(username) == "" {
		return JellyfinAuthResult{}, fs.ErrInvalid
	}
	if kind.IsNASMedia() {
		var err error
		serverURL, err = NASMediaURL(kind, serverURL)
		if err != nil {
			return JellyfinAuthResult{}, err
		}
	}
	base, err := endpoint(serverURL)
	if err != nil {
		return JellyfinAuthResult{}, err
	}
	if deviceID == "" {
		deviceID = "beeplayer"
	}
	// A redirect with a replayable request body must stay on the login server.
	loginClient := httpClient(client, func(req *http.Request, via []*http.Request) error {
		if !sameOrigin(req.URL, via[0].URL) {
			return http.ErrUseLastResponse
		}
		return nil
	})
	var result struct {
		AccessToken, ServerID string
		User                  struct {
			ID             json.RawMessage
			Name, ServerID string
		}
	}
	var credentials any = struct{ Username, Pw string }{username, password}
	if kind == SourceFnOS {
		credentials = map[string]string{"username": username, "pw": password}
	}
	remote := newMediaHTTP(base, loginClient, jellyHeaders(kind, deviceID))
	if err := remote.json(ctx, http.MethodPost, "Users/AuthenticateByName", nil, credentials, &result); err != nil {
		return JellyfinAuthResult{}, err
	}
	var userID string
	if err := json.Unmarshal(result.User.ID, &userID); err != nil && kind == SourceZSpace {
		// Some versions return an integer account ID. Keep its exact decimal representation.
		if _, err := strconv.ParseUint(string(result.User.ID), 10, 64); err == nil {
			userID = string(result.User.ID)
		}
	}
	if !validServerID(userID) || result.AccessToken == "" {
		return JellyfinAuthResult{}, errors.New("invalid media server sign-in response")
	}
	if result.ServerID == "" {
		result.ServerID = result.User.ServerID
	}
	return JellyfinAuthResult{UserID: userID, UserName: result.User.Name, AccessToken: result.AccessToken, ServerID: result.ServerID}, nil
}

func (j *Jellyfin) ID() string       { return j.id }
func (j *Jellyfin) Kind() SourceKind { return j.kind }
func (j *Jellyfin) Close() error     { j.http.client.CloseIdleConnections(); return nil }

type jellyItem struct {
	ID                                                     string `json:"Id"`
	Name, Type, CollectionType, MediaType, Path, Container string
	IsFolder                                               bool
	RunTimeTicks                                           int64
	Size                                                   int64
	DateModified                                           time.Time
	IndexNumber, ParentIndexNumber                         *int
	ProductionYear                                         int
	SeriesName, SeriesID                                   string
	Overview, SeriesPrimaryImageTag, ParentBackdropItemId  string
	CommunityRating                                        float64
	ImageTags                                              map[string]string
	BackdropImageTags                                      []string
	Chapters                                               []jellyChapter
	MediaSources                                           []jellySource
}

type jellyChapter struct {
	StartPositionTicks int64
	Name, MarkerType   string
}

type jellySource struct {
	TranscodingContainer, TranscodingSubProtocol, TranscodingUrl string
	ID                                                           string `json:"Id"`
	Name, Path, Container, DirectStreamUrl, Protocol, URL        string
	IsRemote                                                     bool
	RunTimeTicks, Size                                           int64
	MediaStreams                                                 []struct {
		Type, Codec, Language, DisplayTitle, DeliveryUrl string
		Index                                            int
		IsExternal, IsForced, IsDefault                  bool
	}
}

type jellyItems struct {
	Items            []jellyItem
	TotalRecordCount int
}

func (j *Jellyfin) ListLibraries(ctx context.Context) ([]RemoteLibrary, error) {
	var rows jellyItems
	route := "Users/" + j.userID + "/Views"
	if j.kind == SourceFnOS {
		route = "UserViews"
	}
	if err := j.http.json(ctx, http.MethodGet, route, nil, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]RemoteLibrary, 0, len(rows.Items))
	for _, item := range rows.Items {
		if validServerID(item.ID) {
			j.items.set(item.ID, item)
			out = append(out, RemoteLibrary{item.ID, item.Name, item.CollectionType})
		}
	}
	return out, nil
}

func (j *Jellyfin) itemEntry(item jellyItem) Entry {
	directory := item.IsFolder || item.Type == "Series" || item.Type == "Season" || item.Type == "Folder" ||
		item.Type == "CollectionFolder" || item.Type == "MusicAlbum" || item.CollectionType != ""
	size := item.Size
	if size <= 0 && !directory {
		size = -1
	}
	e := entry(j.ID(), item.ID, directory, size, item.DateModified, "")
	e.Name = item.Name
	e.MediaKind = strings.ToLower(item.MediaType)
	e.Meta = map[string]string{"item_id": item.ID, "type": item.Type, "series_title": item.SeriesName, "series_id": item.SeriesID}
	if item.Overview != "" {
		e.Meta["overview"] = item.Overview
	}
	if item.CommunityRating > 0 {
		e.Meta["rating"] = fmt.Sprintf("%.1f", item.CommunityRating)
	}
	if item.ImageTags["Primary"] != "" {
		e.Meta["poster_path"] = item.ID + "/image/primary"
	}
	if item.Type == "Episode" {
		if poster := e.Meta["poster_path"]; poster != "" {
			e.Meta["still_path"] = poster
		}
		if item.SeriesPrimaryImageTag != "" && validServerID(item.SeriesID) {
			e.Meta["poster_path"] = item.SeriesID + "/image/primary"
		}
	}
	if len(item.BackdropImageTags) > 0 {
		e.Meta["backdrop_path"] = item.ID + "/image/backdrop"
	} else if validServerID(item.ParentBackdropItemId) {
		e.Meta["backdrop_path"] = item.ParentBackdropItemId + "/image/backdrop"
	}
	if item.CollectionType != "" || item.Type == "CollectionFolder" {
		e.Meta["library_kind"], e.Meta["collection_type"] = item.CollectionType, item.CollectionType
	}
	if item.IndexNumber != nil {
		e.Meta["episode"] = strconv.Itoa(*item.IndexNumber)
	}
	if item.ParentIndexNumber != nil {
		e.Meta["season"] = strconv.Itoa(*item.ParentIndexNumber)
	}
	if item.ProductionYear != 0 {
		e.Meta["year"] = strconv.Itoa(item.ProductionYear)
	}
	return e
}

func (j *Jellyfin) List(ctx context.Context, name string) ([]Entry, error) {
	if name == "" || name == "/" || name == "." {
		libraries, err := j.ListLibraries(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]Entry, 0, len(libraries))
		for _, lib := range libraries {
			item, ok := j.items.get(lib.ID)
			if !ok {
				item = jellyItem{ID: lib.ID, Name: lib.Name, CollectionType: lib.Kind}
			}
			e := j.itemEntry(item)
			e.IsDir = true
			e.Meta["library_kind"], e.Meta["collection_type"] = lib.Kind, lib.Kind
			out = append(out, e)
		}
		return out, nil
	}
	if !validServerID(name) {
		return nil, fs.ErrInvalid
	}
	q := url.Values{"ParentId": {name}, "Fields": {j.itemFields()}, "Limit": {"200"}, "EnableTotalRecordCount": {"true"}}
	route := "Users/" + j.userID + "/Items"
	seasonSeries, seriesName := "", ""
	if j.kind == SourceFnOS {
		route = "Items"
	}
	if j.kind == SourceZSpace {
		q.Set("UserId", j.userID)
		q.Set("EnableImages", "true")
		q.Set("EnableImageTypes", "Primary,Backdrop")
	}
	if j.kind == SourceFnOS || j.kind.IsNASMedia() {
		parent, err := j.item(ctx, name)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		switch {
		case parent.Type == "Series" && j.kind == SourceZSpace:
			// ZSpace exposes all seasons as one ordered list of episodes.
			route = "Shows/" + name + "/Episodes"
			q.Del("ParentId")
			q.Set("SortBy", "ParentIndexNumber,IndexNumber,SortName")
			seasonSeries, seriesName = name, parent.Name
		case parent.Type == "Series":
			route = "Shows/" + name + "/Seasons"
			q.Del("ParentId")
			seasonSeries = name
		case parent.Type == "Season" && validServerID(parent.SeriesID):
			route = "Shows/" + parent.SeriesID + "/Episodes"
			q.Del("ParentId")
			if j.kind.IsNASMedia() {
				q.Set("SeasonId", name)
			} else {
				q.Set("seasonId", name)
			}
		}
		if j.kind == SourceUGREEN && strings.HasPrefix(route, "Shows/") {
			q.Set("UserId", j.userID)
		}
	}
	var out []Entry
	seen := make(map[string]bool)
	for start := 0; ; {
		q.Set("StartIndex", strconv.Itoa(start))
		var page jellyItems
		if err := j.http.json(ctx, http.MethodGet, route, q, nil, &page); err != nil {
			return nil, err
		}
		added := 0
		for _, item := range page.Items {
			if !validServerID(item.ID) || seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			if item.Type == "Season" && item.SeriesID == "" {
				item.SeriesID = seasonSeries
			}
			if j.kind == SourceZSpace && item.Type == "Episode" {
				item.SeriesID = cmp.Or(item.SeriesID, seasonSeries)
				item.SeriesName = cmp.Or(item.SeriesName, seriesName)
			}
			added++
			j.items.set(item.ID, item)
			out = append(out, j.itemEntry(item))
		}
		start += len(page.Items)
		if len(page.Items) == 0 || page.TotalRecordCount > 0 && start >= page.TotalRecordCount ||
			page.TotalRecordCount == 0 && len(page.Items) < 200 {
			return out, nil
		}
		if added == 0 {
			return nil, errors.New("Jellyfin item pagination did not advance")
		}
	}
}

func (j *Jellyfin) item(ctx context.Context, id string) (jellyItem, error) {
	if !validServerID(id) {
		return jellyItem{}, fs.ErrInvalid
	}
	if item, ok := j.items.get(id); ok {
		return item, nil
	}
	return j.fetchItem(ctx, id)
}

func (j *Jellyfin) fetchItem(ctx context.Context, id string) (jellyItem, error) {
	var item jellyItem
	route := "Users/" + j.userID + "/Items/" + id
	if j.kind == SourceFnOS {
		route = "Items/" + id
	}
	err := j.http.json(ctx, http.MethodGet, route, url.Values{"Fields": {j.itemFields()}}, nil, &item)
	if err == nil {
		if item.ID == "" {
			item.ID = id
		}
		j.items.set(id, item)
	}
	return item, err
}

func optionalJellySegments(err error) bool {
	return err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, remoteHTTPStatus(http.StatusMethodNotAllowed)) ||
		errors.Is(err, io.EOF)
}

func (j *Jellyfin) GetMediaSegments(ctx context.Context, itemID string) ([]MediaSegment, error) {
	id, err := segmentItemID(itemID)
	if err != nil {
		return nil, err
	}
	var native struct {
		Items []struct {
			Type                 string
			StartTicks, EndTicks int64
		}
	}
	err = j.http.json(ctx, http.MethodGet, "MediaSegments/"+id, nil, nil, &native)
	if !optionalJellySegments(err) {
		return nil, err
	}
	var segments []MediaSegment
	for _, item := range native.Items {
		kind := SegmentKind(strings.ToLower(item.Type))
		switch kind {
		case SegmentIntro, SegmentOutro, SegmentRecap, SegmentPreview, SegmentCommercial:
			segments = append(segments, MediaSegment{Kind: kind, StartSec: jellySeconds(item.StartTicks), EndSec: jellySeconds(item.EndTicks)})
		}
	}
	if segments = normalizeSegments(segments); len(segments) != 0 {
		return segments, nil
	}

	var plugin struct {
		Introduction, Credits struct{ IntroStart, IntroEnd float64 }
	}
	err = j.http.json(ctx, http.MethodGet, "Episode/"+id+"/IntroSkipperSegments", nil, nil, &plugin)
	if !optionalJellySegments(err) {
		return nil, err
	}
	segments = normalizeSegments([]MediaSegment{
		{Kind: SegmentIntro, StartSec: plugin.Introduction.IntroStart, EndSec: plugin.Introduction.IntroEnd},
		{Kind: SegmentOutro, StartSec: plugin.Credits.IntroStart, EndSec: plugin.Credits.IntroEnd},
	})
	if len(segments) != 0 {
		return segments, nil
	}

	item, ok := j.items.get(id)
	if !ok || item.Chapters == nil {
		item, err = j.fetchItem(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	return jellyChapterSegments(item), nil
}

func jellySeconds(ticks int64) float64 { return float64(ticks) / jellyTicksPerSecond }

func jellyChapterSegments(item jellyItem) []MediaSegment {
	duration := jellySeconds(item.RunTimeTicks)
	chapters := slices.Clone(item.Chapters)
	slices.SortStableFunc(chapters, func(a, b jellyChapter) int {
		return cmp.Compare(a.StartPositionTicks, b.StartPositionTicks)
	})
	var segments []MediaSegment
	var named []model.Chapter
	introStart := -1.0
	for _, chapter := range chapters {
		start := jellySeconds(chapter.StartPositionTicks)
		switch chapter.MarkerType {
		case "IntroStart":
			introStart = start
		case "IntroEnd":
			segments = append(segments, MediaSegment{Kind: SegmentIntro, StartSec: introStart, EndSec: start})
			introStart = -1
		case "CreditsStart":
			segments = append(segments, MediaSegment{Kind: SegmentOutro, StartSec: start, EndSec: duration})
		}
		named = append(named, model.Chapter{Title: chapter.Name, Time: start})
	}
	segments = normalizeSegments(segments)
	if len(segments) == 0 {
		for _, segment := range model.ParseChapterSegments(named, duration) {
			segments = append(segments, MediaSegment{Kind: SegmentKind(segment.Kind), StartSec: segment.Start, EndSec: segment.End, Label: segment.Label})
		}
	}
	return segments
}

func (j *Jellyfin) getSources(ctx context.Context, id string) ([]jellySource, error) {
	if !validServerID(id) {
		return nil, fs.ErrInvalid
	}
	if sources, ok := j.versions.get(id); ok {
		return j.ranked(sources), nil
	}
	var info struct{ MediaSources []jellySource }
	useItemSources := j.kind == SourceFnOS || j.kind == SourceUGREEN
	if !useItemSources {
		q := url.Values{"UserId": {j.userID}}
		method := http.MethodGet
		var body any
		if j.kind == SourceZSpace {
			method = http.MethodPost
			body = map[string]any{"UserId": j.userID, "IsPlayback": true, "EnableDirectPlay": true, "EnableDirectStream": false, "EnableTranscoding": false, "AutoOpenLiveStream": false}
		}
		err := j.http.json(ctx, method, "Items/"+id+"/PlaybackInfo", q, body, &info)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !(j.kind == SourceZSpace && errors.Is(err, remoteHTTPStatus(http.StatusMethodNotAllowed))) {
			return nil, err
		}
	}
	if len(info.MediaSources) == 0 {
		item, cached := j.items.get(id)
		var err error
		if !cached || (useItemSources || j.kind == SourceZSpace) && len(item.MediaSources) == 0 {
			item, err = j.fetchItem(ctx, id)
		}
		if err != nil {
			return nil, err
		}
		info.MediaSources = item.MediaSources
		if len(info.MediaSources) == 0 {
			info.MediaSources = []jellySource{{ID: id, Name: item.Name, Path: item.Path, Container: item.Container, Size: item.Size, RunTimeTicks: item.RunTimeTicks}}
		}
	}
	for i := range info.MediaSources {
		if info.MediaSources[i].ID == "" && len(info.MediaSources) == 1 {
			info.MediaSources[i].ID = id
		}
	}
	j.versions.set(id, info.MediaSources)
	return j.ranked(info.MediaSources), nil
}

func jellyContainer(source jellySource) string {
	container, _, _ := strings.Cut(source.Container, ",")
	switch container {
	case "matroska":
		return "mkv"
	case "mpegts":
		return "ts"
	case "strm", "":
		location, err := url.Parse(source.Path)
		if err == nil {
			ext := strings.TrimPrefix(path.Ext(location.Path), ".")
			if ext != "" && ext != "strm" {
				return ext
			}
		}
		return ""
	default:
		return container
	}
}

func jellyVersionPath(id string, source jellySource) string {
	return id + "/version/" + source.ID + "/" + mediaFilename(source.Name, jellyContainer(source))
}

func (j *Jellyfin) GetVersions(ctx context.Context, id string) ([]MediaVersion, error) {
	sources, err := j.getSources(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]MediaVersion, 0, len(sources))
	for _, source := range sources {
		if !validServerID(source.ID) {
			continue
		}
		out = append(out, MediaVersion{ID: source.ID, Name: source.Name, Path: jellyVersionPath(id, source), Container: jellyContainer(source), Size: source.Size, Duration: time.Duration(source.RunTimeTicks) * 100})
	}
	return out, nil
}

func (j *Jellyfin) source(ctx context.Context, id, version string) (jellySource, error) {
	sources, err := j.getSources(ctx, id)
	if err != nil {
		return jellySource{}, err
	}
	for _, source := range sources {
		if validServerID(source.ID) && (version == "" || source.ID == version) {
			return source, nil
		}
	}
	return jellySource{}, fs.ErrNotExist
}

func jellySubtitleCodec(codec string) string {
	switch strings.ToLower(codec) {
	case "subrip", "srt":
		return "srt"
	case "webvtt", "vtt":
		return "vtt"
	case "ass", "ssa", "sup", "sub":
		return strings.ToLower(codec)
	case "pgssub", "hdmv_pgs_subtitle":
		return "sup"
	case "dvdsub", "dvd_subtitle":
		return "sub"
	default:
		return ""
	}
}

func (j *Jellyfin) GetRemoteSubtitles(ctx context.Context, id, version string) ([]RemoteSubtitle, error) {
	source, err := j.source(ctx, id, version)
	if err != nil {
		return nil, err
	}
	var out []RemoteSubtitle
	for _, stream := range source.MediaStreams {
		codec := jellySubtitleCodec(stream.Codec)
		if stream.Type != "Subtitle" || !stream.IsExternal || codec == "" || stream.Index < 0 {
			continue
		}
		sid := strconv.Itoa(stream.Index)
		name := mediaFilename(stream.DisplayTitle, codec)
		out = append(out, RemoteSubtitle{ID: sid, Name: name, Path: id + "/subtitle/" + source.ID + "/" + sid + "/" + name, Language: stream.Language, Codec: codec, Forced: stream.IsForced, Default: stream.IsDefault})
	}
	return out, nil
}

func (j *Jellyfin) target(ctx context.Context, name string) (*url.URL, int64, error) {
	parts, err := splitMediaPath(name)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) {
		return nil, 0, fs.ErrInvalid
	}
	id := parts[0]
	if len(parts) == 3 && parts[1] == "image" {
		return j.imageTarget(id, parts[2])
	}
	version := ""
	switch len(parts) {
	case 1:
	case 4, 5:
		version = parts[2]
		if !validServerID(version) {
			return nil, 0, fs.ErrInvalid
		}
	default:
		return nil, 0, fs.ErrInvalid
	}
	source, err := j.source(ctx, id, version)
	if err != nil {
		return nil, 0, err
	}
	if len(parts) == 5 && parts[1] == "subtitle" {
		for _, stream := range source.MediaStreams {
			codec := jellySubtitleCodec(stream.Codec)
			if stream.Type == "Subtitle" && stream.IsExternal && codec != "" && strconv.Itoa(stream.Index) == parts[3] {
				if j.kind.IsNASMedia() && stream.DeliveryUrl != "" {
					u, err := j.nasDirectStream(jellySource{DirectStreamUrl: stream.DeliveryUrl})
					if u != nil || err != nil {
						return u, -1, err
					}
				}
				route := "Videos/" + id + "/" + source.ID + "/Subtitles/" + parts[3]
				if j.kind == SourceZSpace {
					route += "/0"
				}
				u := appendURL(j.resourceBase(), route+"/Stream."+codec)
				if j.kind == SourceFnOS {
					u.RawQuery = url.Values{"ApiKey": {j.token}}.Encode()
				}
				return u, -1, nil
			}
		}
		return nil, 0, fs.ErrNotExist
	}
	if len(parts) > 1 && (len(parts) != 4 || parts[1] != "version") {
		return nil, 0, fs.ErrInvalid
	}
	if j.kind == SourceFnOS {
		u := appendURL(j.http.base, "Videos/"+id+"/stream")
		u.RawQuery = url.Values{"Static": {"true"}, "MediaSourceId": {source.ID}, "DeviceId": {j.deviceID}, "ApiKey": {j.token}}.Encode()
		return u, source.Size, nil
	}
	if j.kind.IsNASMedia() {
		if u, err := j.nasDirectStream(source); u != nil || err != nil {
			return u, source.Size, err
		}
	}
	// HTTP media sources are what Jellyfin/Emby expose after resolving .strm.
	// The target may carry its own signed query, but it is never given to callers.
	if external, err := url.Parse(source.Path); j.maxBitrate == 0 && err == nil && external.User == nil && external.Host != "" &&
		(external.Scheme == "http" || external.Scheme == "https") {
		return external, -1, nil
	}
	container := jellyContainer(source)
	route := "Videos/" + id + "/stream"
	if container != "" && !j.kind.IsNASMedia() {
		route += "." + container
	}
	u := appendURL(j.resourceBase(), route)
	query := url.Values{"Static": {"true"}, "MediaSourceId": {source.ID}}
	if j.maxBitrate > 0 {
		query.Set("Static", "false")
		query.Set("MaxStreamingBitrate", strconv.FormatInt(j.maxBitrate, 10))
		query.Set("VideoCodec", j.codecs.transcode(source))
		query.Set("AudioCodec", "aac,ac3,opus")
		u.RawQuery = query.Encode()
		return u, -1, nil
	}
	if source.DirectStreamUrl != "" && (source.IsRemote || strings.EqualFold(path.Ext(source.Path), ".strm")) {
		if direct, err := url.Parse(source.DirectStreamUrl); err == nil && direct.User == nil {
			if direct.Host == "" && direct.Scheme == "" {
				if name, err := CleanPath(direct.Path); err == nil && name != "" {
					target := appendURL(j.http.base, name)
					target.RawQuery = direct.RawQuery
					return target, -1, nil
				}
			} else if direct.Host != "" && (direct.Scheme == "http" || direct.Scheme == "https") {
				return direct, -1, nil
			}
		}
	}
	u.RawQuery = query.Encode()
	return u, source.Size, nil
}

func (j *Jellyfin) imageTarget(id, image string) (*url.URL, int64, error) {
	var kind, width string
	switch image {
	case "primary":
		kind, width = "Primary", "960"
	case "backdrop":
		kind, width = "Backdrop/0", "1280"
	case "thumb":
		kind, width = "Thumb", "960"
	default:
		return nil, 0, fs.ErrInvalid
	}
	u := appendURL(j.resourceBase(), "Items/"+id+"/Images/"+kind)
	u.RawQuery = url.Values{"maxWidth": {width}, "quality": {"90"}}.Encode()
	return u, -1, nil
}

func (j *Jellyfin) Stat(ctx context.Context, name string) (Entry, error) {
	if name == "" || name == "/" || name == "." {
		return entry(j.ID(), "", true, 0, time.Time{}, ""), nil
	}
	var item *jellyItem
	if validServerID(name) {
		i, err := j.item(ctx, name)
		if err != nil {
			return Entry{}, err
		}
		item = &i
		e := j.itemEntry(i)
		if e.IsDir {
			return e, nil
		}
	}
	target, size, err := j.target(ctx, name)
	if err != nil {
		return Entry{}, err
	}
	e, err := mediaStat(ctx, j.http.request, target, j.ID(), name, size)
	if err == nil && item != nil {
		e.Name = mediaFilename(item.Name, strings.TrimPrefix(path.Ext(target.Path), "."))
		e.MediaKind = strings.ToLower(item.MediaType)
		e.Meta = j.itemEntry(*item).Meta
	}
	if err == nil {
		parts, _ := splitMediaPath(name)
		if len(parts) == 3 && parts[1] == "image" {
			e.MediaKind = "image"
		}
	}
	return e, err
}

func (j *Jellyfin) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	u, _, err := j.target(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	return httpRange(ctx, j.http.request, u, offset, length)
}

func (j *Jellyfin) ReportProgress(ctx context.Context, id string, pos, duration float64, paused bool) error {
	if j.kind.LocalProgressOnly() {
		return errors.ErrUnsupported
	}
	parts, err := splitMediaPath(id)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) {
		return fs.ErrInvalid
	}
	ticks, err := mediaTime(pos, jellyTicksPerSecond)
	if err != nil {
		return err
	}
	total, err := mediaTime(duration, jellyTicksPerSecond)
	if err != nil {
		return err
	}
	body := map[string]any{"ItemId": parts[0], "PositionTicks": ticks, "RunTimeTicks": total, "IsPaused": paused, "CanSeek": true, "PlayMethod": "DirectPlay"}
	if j.maxBitrate > 0 {
		body["PlayMethod"] = "Transcode"
	}
	if len(parts) == 4 && parts[1] == "version" && validServerID(parts[2]) {
		body["MediaSourceId"] = parts[2]
	}
	return j.http.json(ctx, http.MethodPost, "Sessions/Playing/Progress", nil, body, nil)
}

func (j *Jellyfin) MarkWatched(ctx context.Context, id string, watched bool) error {
	if j.kind.LocalProgressOnly() {
		return errors.ErrUnsupported
	}
	parts, err := splitMediaPath(id)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) {
		return fs.ErrInvalid
	}
	method := http.MethodDelete
	if watched {
		method = http.MethodPost
	}
	return j.http.json(ctx, method, "Users/"+j.userID+"/PlayedItems/"+parts[0], nil, nil, nil)
}

var (
	_ MediaServerProvider = (*Jellyfin)(nil)
	_ SegmentProvider     = (*Jellyfin)(nil)
)
