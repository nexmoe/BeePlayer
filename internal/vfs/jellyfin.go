package vfs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type JellyfinConfig struct {
	ID, URL, Token, UserID, DeviceID string
	Client                           *http.Client
}

type Jellyfin struct {
	id, userID string
	kind       SourceKind
	http       mediaHTTP
	items      mediaCache[jellyItem]
	versions   mediaCache[[]jellySource]
}

func NewJellyfin(cfg JellyfinConfig) (*Jellyfin, error) { return newJellyfin(cfg, SourceJellyfin) }
func NewEmby(cfg JellyfinConfig) (*Jellyfin, error)     { return newJellyfin(cfg, SourceEmby) }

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
	auth := fmt.Sprintf("MediaBrowser Client=%q, Device=%q, DeviceId=%q, Version=%q", "BeePlayer", "BeePlayer", cfg.DeviceID, "0.2")
	headers := http.Header{"X-Emby-Authorization": {auth}, "X-Emby-Token": {cfg.Token}}
	return &Jellyfin{id: cfg.ID, userID: cfg.UserID, kind: kind, http: newMediaHTTP(base, cfg.Client, headers)}, nil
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
	MediaSources                                           []jellySource
}

type jellySource struct {
	ID                                               string `json:"Id"`
	Name, Path, Container, DirectStreamUrl, Protocol string
	IsRemote                                         bool
	RunTimeTicks, Size                               int64
	MediaStreams                                     []struct {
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
	if err := j.http.json(ctx, http.MethodGet, "Users/"+j.userID+"/Views", nil, nil, &rows); err != nil {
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
			e := entry(j.ID(), lib.ID, true, 0, time.Time{}, "")
			e.Name = lib.Name
			out = append(out, e)
		}
		return out, nil
	}
	if !validServerID(name) {
		return nil, fs.ErrInvalid
	}
	q := url.Values{"ParentId": {name}, "Fields": {"Path,MediaSources,DateModified"}, "Limit": {"200"}, "EnableTotalRecordCount": {"true"}}
	var out []Entry
	seen := make(map[string]bool)
	for start := 0; ; {
		q.Set("StartIndex", strconv.Itoa(start))
		var page jellyItems
		if err := j.http.json(ctx, http.MethodGet, "Users/"+j.userID+"/Items", q, nil, &page); err != nil {
			return nil, err
		}
		added := 0
		for _, item := range page.Items {
			if !validServerID(item.ID) || seen[item.ID] {
				continue
			}
			seen[item.ID] = true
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
	var item jellyItem
	err := j.http.json(ctx, http.MethodGet, "Users/"+j.userID+"/Items/"+id, nil, nil, &item)
	if err == nil {
		if item.ID == "" {
			item.ID = id
		}
		j.items.set(id, item)
	}
	return item, err
}

func (j *Jellyfin) getSources(ctx context.Context, id string) ([]jellySource, error) {
	if !validServerID(id) {
		return nil, fs.ErrInvalid
	}
	if sources, ok := j.versions.get(id); ok {
		return sources, nil
	}
	var info struct{ MediaSources []jellySource }
	q := url.Values{"UserId": {j.userID}}
	err := j.http.json(ctx, http.MethodGet, "Items/"+id+"/PlaybackInfo", q, nil, &info)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if len(info.MediaSources) == 0 {
		item, err := j.item(ctx, id)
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
	return info.MediaSources, nil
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
				u := appendURL(j.http.base, "Videos/"+id+"/"+source.ID+"/Subtitles/"+parts[3]+"/Stream."+codec)
				return u, -1, nil
			}
		}
		return nil, 0, fs.ErrNotExist
	}
	if len(parts) > 1 && (len(parts) != 4 || parts[1] != "version") {
		return nil, 0, fs.ErrInvalid
	}
	// HTTP media sources are what Jellyfin/Emby expose after resolving .strm.
	// The target may carry its own signed query, but it is never given to callers.
	if external, err := url.Parse(source.Path); err == nil && external.User == nil && external.Host != "" &&
		(external.Scheme == "http" || external.Scheme == "https") {
		return external, -1, nil
	}
	container := jellyContainer(source)
	route := "Videos/" + id + "/stream"
	if container != "" {
		route += "." + container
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
	u := appendURL(j.http.base, route)
	u.RawQuery = url.Values{"Static": {"true"}, "MediaSourceId": {source.ID}}.Encode()
	return u, source.Size, nil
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
		e.Meta = map[string]string{"item_id": item.ID}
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
	parts, err := splitMediaPath(id)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) {
		return fs.ErrInvalid
	}
	ticks, err := mediaTime(pos, 10_000_000)
	if err != nil {
		return err
	}
	total, err := mediaTime(duration, 10_000_000)
	if err != nil {
		return err
	}
	body := map[string]any{"ItemId": parts[0], "PositionTicks": ticks, "RunTimeTicks": total, "IsPaused": paused, "CanSeek": true, "PlayMethod": "DirectPlay"}
	if len(parts) == 4 && parts[1] == "version" && validServerID(parts[2]) {
		body["MediaSourceId"] = parts[2]
	}
	return j.http.json(ctx, http.MethodPost, "Sessions/Playing/Progress", nil, body, nil)
}

func (j *Jellyfin) MarkWatched(ctx context.Context, id string, watched bool) error {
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

var _ MediaServerProvider = (*Jellyfin)(nil)
