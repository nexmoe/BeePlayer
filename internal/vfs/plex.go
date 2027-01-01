package vfs

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type PlexConfig struct {
	VideoCodecs              VideoCodecs
	ID, URL, Token, ClientID string
	Client                   *http.Client
}

type Plex struct {
	codecs VideoCodecs
	id     string
	http   mediaHTTP
	items  mediaCache[plexItem]
}

func plexHeaders(clientID, token string) http.Header {
	h := http.Header{"X-Plex-Client-Identifier": {clientID}, "X-Plex-Product": {"BeePlayer"}, "X-Plex-Version": {"0.2"}}
	if token != "" {
		h.Set("X-Plex-Token", token)
	}
	return h
}

func NewPlex(cfg PlexConfig) (*Plex, error) {
	base, err := endpoint(cfg.URL)
	if err != nil {
		return nil, err
	}
	if cfg.ClientID == "" {
		cfg.ClientID = "beeplayer-" + cfg.ID
	}
	return &Plex{codecs: cfg.VideoCodecs, id: cfg.ID, http: newMediaHTTP(base, cfg.Client, plexHeaders(cfg.ClientID, cfg.Token))}, nil
}

func (p *Plex) ID() string       { return p.id }
func (p *Plex) Kind() SourceKind { return SourcePlex }
func (p *Plex) Close() error     { p.http.client.CloseIdleConnections(); return nil }

type PlexAuth struct {
	clientID string
	http     mediaHTTP
}

type PlexPIN struct {
	ID        int64
	Code      string
	AuthToken string
	ExpiresIn int64
	ExpiresAt time.Time
}

type PlexServer struct {
	Name, ClientIdentifier, AccessToken string
	Owned                               bool
	Connections                         []PlexConnection
}

type PlexConnection struct {
	Protocol, Address, URI string
	Port                   int
	Local, Relay           bool
}

// BestPlexConnectionURL prefers direct LAN connections, then direct remote
// connections, then relays. HTTPS wins among connections of the same class.
func BestPlexConnectionURL(server PlexServer) string {
	best, rank := "", 6
	for _, connection := range server.Connections {
		u, err := endpoint(connection.URI)
		if err != nil {
			continue
		}
		score := 0
		switch {
		case connection.Relay:
			score = 4
		case !connection.Local:
			score = 2
		}
		if u.Scheme == "http" {
			score++
		}
		if score < rank {
			best, rank = u.String(), score
		}
	}
	return best
}

// NewPlexAuth uses Plex's account API. An explicit base URL supports
// offline testing. clientID should be a stable installation identifier.
func NewPlexAuth(clientID, baseURL string, client *http.Client) (*PlexAuth, error) {
	if clientID == "" {
		return nil, fs.ErrInvalid
	}
	if baseURL == "" {
		baseURL = "https://plex.tv"
	}
	base, err := endpoint(baseURL)
	if err != nil {
		return nil, err
	}
	return &PlexAuth{clientID, newMediaHTTP(base, client, plexHeaders(clientID, ""))}, nil
}

func (p *PlexAuth) CreatePIN(ctx context.Context) (PlexPIN, error) {
	var pin PlexPIN
	err := p.http.json(ctx, http.MethodPost, "api/v2/pins", url.Values{"strong": {"true"}}, nil, &pin)
	if err == nil && (pin.ID <= 0 || pin.Code == "") {
		err = errors.New("invalid Plex PIN response")
	}
	return pin, err
}

func (p *PlexAuth) AuthorizationURL(pin PlexPIN, forwardURL string) (string, error) {
	if pin.Code == "" {
		return "", fs.ErrInvalid
	}
	q := url.Values{"clientID": {p.clientID}, "code": {pin.Code}, "context[device][product]": {"BeePlayer"}}
	if forwardURL != "" {
		u, err := url.Parse(forwardURL)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			return "", fs.ErrInvalid
		}
		q.Set("forwardUrl", forwardURL)
	}
	return "https://app.plex.tv/auth#?" + q.Encode(), nil
}

func (p *PlexAuth) PollPIN(ctx context.Context, id int64) (PlexPIN, error) {
	if id <= 0 {
		return PlexPIN{}, fs.ErrInvalid
	}
	var pin PlexPIN
	err := p.http.json(ctx, http.MethodGet, "api/v2/pins/"+strconv.FormatInt(id, 10), nil, nil, &pin)
	return pin, err
}

func (p *PlexAuth) ListServers(ctx context.Context, token string) ([]PlexServer, error) {
	var resources []struct {
		PlexServer
		Provides string
	}
	client := p.http
	client.headers = plexHeaders(p.clientID, token)
	q := url.Values{"includeHttps": {"1"}, "includeRelay": {"1"}}
	if err := client.json(ctx, http.MethodGet, "api/v2/resources", q, nil, &resources); err != nil {
		return nil, err
	}
	var out []PlexServer
	for _, r := range resources {
		for entry := range strings.SplitSeq(r.Provides, ",") {
			if strings.TrimSpace(entry) == "server" {
				out = append(out, r.PlexServer)
				break
			}
		}
	}
	return out, nil
}

type plexStream struct {
	ID                                               int64
	StreamType                                       int
	Key, Codec, Language, LanguageCode, DisplayTitle string
	Forced, Default                                  bool
}

type plexPart struct {
	ID                   int64
	Key, File, Container string
	Size, Duration       int64
	Stream               []plexStream
}

type plexMedia struct {
	VideoCodec                 string
	ID                         int64
	Container, VideoResolution string
	Duration                   int64
	Part                       []plexPart
}

type plexItem struct {
	RatingKey                                             string
	Title, Type, GrandparentTitle, GrandparentRatingKey   string
	Index, ParentIndex, Year                              int
	Duration, UpdatedAt                                   int64
	Summary, Thumb, Art, GrandparentThumb, GrandparentArt string
	Rating, AudienceRating                                float64
	Media                                                 []plexMedia
	Marker                                                []plexMarker
}

type plexMarker struct {
	Type                           string
	StartTimeOffset, EndTimeOffset int64
	Final                          bool
}

type plexContainer struct {
	MediaContainer struct {
		Directory []struct{ Key, Title, Type string }
		Metadata  []plexItem
		TotalSize int
	}
}

func (p *Plex) ListLibraries(ctx context.Context) ([]RemoteLibrary, error) {
	var result plexContainer
	if err := p.http.json(ctx, http.MethodGet, "library/sections", nil, nil, &result); err != nil {
		return nil, err
	}
	out := make([]RemoteLibrary, 0, len(result.MediaContainer.Directory))
	for _, section := range result.MediaContainer.Directory {
		if validServerID(section.Key) {
			out = append(out, RemoteLibrary{"section/" + section.Key, section.Title, section.Type})
		}
	}
	return out, nil
}

func plexEntry(id string, item plexItem) Entry {
	isDir := item.Type == "show" || item.Type == "season" || item.Type == "artist" || item.Type == "album" ||
		item.Type == "collection" || item.Type == "playlist" || item.Type == "folder"
	e := entry(id, item.RatingKey, isDir, -1, time.Unix(item.UpdatedAt, 0), "")
	e.Name = item.Title
	if !isDir {
		e.MediaKind = "video"
		if item.Type == "track" {
			e.MediaKind = "audio"
		}
	}
	e.Meta = map[string]string{"item_id": item.RatingKey, "type": item.Type, "series_title": item.GrandparentTitle, "series_id": item.GrandparentRatingKey}
	if item.Summary != "" {
		e.Meta["overview"] = item.Summary
	}
	rating := item.Rating
	if item.AudienceRating > 0 {
		rating = item.AudienceRating
	}
	if rating > 0 {
		e.Meta["rating"] = strconv.FormatFloat(rating, 'f', 1, 64)
	}
	image := item.RatingKey + "/image/"
	if item.Thumb != "" {
		e.Meta["poster_path"] = image + "thumb"
	}
	if item.Art != "" {
		e.Meta["backdrop_path"] = image + "art"
	}
	if item.Type == "episode" {
		if item.Thumb != "" {
			e.Meta["still_path"] = image + "thumb"
		}
		if item.GrandparentThumb != "" {
			e.Meta["poster_path"] = image + "grandparent-thumb"
		}
		if item.GrandparentArt != "" {
			e.Meta["backdrop_path"] = image + "grandparent-art"
		}
		e.Meta["episode"] = strconv.Itoa(item.Index)
		e.Meta["season"] = strconv.Itoa(item.ParentIndex)
	}
	if item.Year != 0 {
		e.Meta["year"] = strconv.Itoa(item.Year)
	}
	for _, media := range item.Media {
		if len(media.Part) > 0 && media.Part[0].Size > 0 {
			e.Size = media.Part[0].Size
			break
		}
	}
	if item.UpdatedAt == 0 {
		e.ModTime = time.Time{}
	}
	return e
}

func (p *Plex) List(ctx context.Context, name string) ([]Entry, error) {
	parts, err := splitMediaPath(name)
	if err != nil {
		return nil, err
	}
	var route string
	switch {
	case len(parts) == 0:
		libraries, err := p.ListLibraries(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]Entry, 0, len(libraries))
		for _, lib := range libraries {
			e := entry(p.ID(), lib.ID, true, 0, time.Time{}, "")
			e.Name = lib.Name
			e.Meta = map[string]string{"library_kind": lib.Kind}
			out = append(out, e)
		}
		return out, nil
	case len(parts) == 2 && parts[0] == "section" && validServerID(parts[1]):
		route = "library/sections/" + parts[1] + "/all"
	case len(parts) == 1 && validServerID(parts[0]):
		route = "library/metadata/" + parts[0] + "/children"
	default:
		return nil, fs.ErrInvalid
	}
	q := url.Values{"X-Plex-Container-Size": {"200"}}
	var out []Entry
	seen := make(map[string]bool)
	for start := 0; ; {
		q.Set("X-Plex-Container-Start", strconv.Itoa(start))
		var page plexContainer
		if err := p.http.json(ctx, http.MethodGet, route, q, nil, &page); err != nil {
			return nil, err
		}
		count := 0
		for _, item := range page.MediaContainer.Metadata {
			if !validServerID(item.RatingKey) || seen[item.RatingKey] {
				continue
			}
			seen[item.RatingKey] = true
			count++
			out = append(out, plexEntry(p.ID(), item))
		}
		n := len(page.MediaContainer.Metadata)
		start += n
		total := page.MediaContainer.TotalSize
		if n == 0 || total > 0 && start >= total || total == 0 && n < 200 {
			return out, nil
		}
		if count == 0 {
			return nil, errors.New("Plex item pagination did not advance")
		}
	}
}

func (p *Plex) item(ctx context.Context, id string) (plexItem, error) {
	if !validServerID(id) {
		return plexItem{}, fs.ErrInvalid
	}
	item, ok := p.items.get(id)
	if !ok {
		var err error
		item, err = p.fetchItem(ctx, id, nil)
		if err != nil {
			return plexItem{}, err
		}
	}
	item.Media = preferDirect(p.codecs, item.Media, func(m plexMedia) string { return m.VideoCodec })
	return item, nil
}

func (p *Plex) fetchItem(ctx context.Context, id string, query url.Values) (plexItem, error) {
	var result plexContainer
	if err := p.http.json(ctx, http.MethodGet, "library/metadata/"+id, query, nil, &result); err != nil {
		return plexItem{}, err
	}
	for _, item := range result.MediaContainer.Metadata {
		if item.RatingKey == id {
			if query == nil {
				p.items.set(id, item)
			}
			return item, nil
		}
	}
	return plexItem{}, fs.ErrNotExist
}

func (p *Plex) GetMediaSegments(ctx context.Context, itemID string) ([]MediaSegment, error) {
	id, err := segmentItemID(itemID)
	if err != nil {
		return nil, err
	}
	item, err := p.fetchItem(ctx, id, url.Values{"includeMarkers": {"1"}})
	if err != nil {
		return nil, err
	}
	var segments []MediaSegment
	for _, marker := range item.Marker {
		var kind SegmentKind
		switch marker.Type {
		case "intro":
			kind = SegmentIntro
		case "credits":
			kind = SegmentOutro
		case "commercial":
			kind = SegmentCommercial
		default:
			continue
		}
		segments = append(segments, MediaSegment{Kind: kind, StartSec: float64(marker.StartTimeOffset) / 1000, EndSec: float64(marker.EndTimeOffset) / 1000})
	}
	return normalizeSegments(segments), nil
}

func plexPartID(media plexMedia, part plexPart) string {
	id := strconv.FormatInt(media.ID, 10)
	if len(media.Part) > 1 {
		id += "-" + strconv.FormatInt(part.ID, 10)
	}
	return id
}

func (p *Plex) GetVersions(ctx context.Context, id string) ([]MediaVersion, error) {
	item, err := p.item(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []MediaVersion
	for _, media := range item.Media {
		for _, part := range media.Part {
			if part.Key == "" {
				continue
			}
			vid := plexPartID(media, part)
			container := part.Container
			if container == "" {
				container = media.Container
			}
			name := mediaFilename(strings.TrimSuffix(path.Base(strings.ReplaceAll(part.File, "\\", "/")), path.Ext(part.File)), container)
			if part.File == "" {
				name = mediaFilename(item.Title, container)
			}
			duration := part.Duration
			if duration == 0 {
				duration = media.Duration
			}
			out = append(out, MediaVersion{ID: vid, Name: name, Path: id + "/version/" + vid + "/" + name, Container: container, Size: part.Size, Duration: time.Duration(duration) * time.Millisecond})
		}
	}
	return out, nil
}

func (p *Plex) part(ctx context.Context, id, version string) (plexPart, string, error) {
	item, err := p.item(ctx, id)
	if err != nil {
		return plexPart{}, "", err
	}
	for _, media := range item.Media {
		for _, part := range media.Part {
			vid := plexPartID(media, part)
			if part.Key != "" && (version == "" || version == vid) {
				return part, vid, nil
			}
		}
	}
	return plexPart{}, "", fs.ErrNotExist
}

func (p *Plex) GetRemoteSubtitles(ctx context.Context, id, version string) ([]RemoteSubtitle, error) {
	part, vid, err := p.part(ctx, id, version)
	if err != nil {
		return nil, err
	}
	var out []RemoteSubtitle
	for _, stream := range part.Stream {
		codec := jellySubtitleCodec(stream.Codec)
		if stream.StreamType != 3 || stream.Key == "" || codec == "" {
			continue
		}
		sid := strconv.FormatInt(stream.ID, 10)
		name := mediaFilename(stream.DisplayTitle, codec)
		language := stream.LanguageCode
		if language == "" {
			language = stream.Language
		}
		out = append(out, RemoteSubtitle{ID: sid, Name: name, Path: id + "/subtitle/" + vid + "/" + sid + "/" + name, Language: language, Codec: codec, Forced: stream.Forced, Default: stream.Default})
	}
	return out, nil
}

func (p *Plex) target(ctx context.Context, name string) (*url.URL, int64, error) {
	parts, err := splitMediaPath(name)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) {
		return nil, 0, fs.ErrInvalid
	}
	if len(parts) == 3 && parts[1] == "image" {
		return p.imageTarget(ctx, parts[0], parts[2])
	}
	version := ""
	switch {
	case len(parts) == 1:
	case len(parts) == 4 && parts[1] == "version", len(parts) == 5 && parts[1] == "subtitle":
		version = parts[2]
		if !validServerID(version) {
			return nil, 0, fs.ErrInvalid
		}
	default:
		return nil, 0, fs.ErrInvalid
	}
	part, _, err := p.part(ctx, parts[0], version)
	if err != nil {
		return nil, 0, err
	}
	key, size := part.Key, part.Size
	if len(parts) == 5 {
		key, size = "", -1
		for _, stream := range part.Stream {
			if stream.StreamType == 3 && strconv.FormatInt(stream.ID, 10) == parts[3] {
				key = stream.Key
				break
			}
		}
	}
	if key == "" {
		return nil, 0, fs.ErrNotExist
	}
	u, err := url.Parse(key)
	if err != nil || u.Host != "" || u.User != nil || u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
		return nil, 0, fs.ErrInvalid
	}
	clean, err := CleanPath(u.Path)
	if err != nil {
		return nil, 0, err
	}
	target := appendURL(p.http.base, clean)
	q := u.Query()
	q.Del("X-Plex-Token")
	target.RawQuery = q.Encode()
	return target, size, nil
}

func (p *Plex) imageTarget(ctx context.Context, id, image string) (*url.URL, int64, error) {
	item, err := p.item(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	var key string
	switch image {
	case "thumb":
		key = item.Thumb
	case "art":
		key = item.Art
	case "grandparent-thumb":
		key = item.GrandparentThumb
	case "grandparent-art":
		key = item.GrandparentArt
	default:
		return nil, 0, fs.ErrInvalid
	}
	if key == "" {
		return nil, 0, fs.ErrNotExist
	}
	u, err := url.Parse(key)
	if err != nil || u.Host != "" || u.User != nil || u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
		return nil, 0, fs.ErrInvalid
	}
	clean, err := CleanPath(u.Path)
	if err != nil || clean == "" {
		return nil, 0, fs.ErrInvalid
	}
	// Plex artwork keys can carry server credentials in the query string.
	return appendURL(p.http.base, clean), -1, nil
}

func (p *Plex) Stat(ctx context.Context, name string) (Entry, error) {
	parts, err := splitMediaPath(name)
	if err != nil {
		return Entry{}, err
	}
	if len(parts) == 0 || len(parts) == 2 && parts[0] == "section" && validServerID(parts[1]) {
		return entry(p.ID(), name, true, 0, time.Time{}, ""), nil
	}
	var item *plexItem
	if len(parts) == 1 {
		i, err := p.item(ctx, parts[0])
		if err != nil {
			return Entry{}, err
		}
		item = &i
		e := plexEntry(p.ID(), i)
		if e.IsDir {
			return e, nil
		}
	}
	target, size, err := p.target(ctx, name)
	if err != nil {
		return Entry{}, err
	}
	e, err := mediaStat(ctx, p.http.request, target, p.ID(), name, size)
	if err == nil && item != nil {
		versions, versionErr := p.GetVersions(ctx, item.RatingKey)
		if versionErr == nil && len(versions) > 0 {
			e.Name = versions[0].Name
		}
		metadata := plexEntry(p.ID(), *item)
		e.Meta, e.MediaKind = metadata.Meta, metadata.MediaKind
		if metadata.Size > 0 {
			e.Size = metadata.Size
		}
		if metadata.ModTime.IsZero() {
			e.ModTime = metadata.ModTime
		}
	}
	if err == nil && len(parts) == 3 && parts[1] == "image" {
		e.MediaKind = "image"
	}
	return e, err
}

func (p *Plex) OpenRange(ctx context.Context, name string, offset, length int64) (ReadSeekCloser, int64, error) {
	u, _, err := p.target(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	return httpRange(ctx, p.http.request, u, offset, length)
}

func (p *Plex) ReportProgress(ctx context.Context, id string, pos, duration float64, paused bool) error {
	parts, err := splitMediaPath(id)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) {
		return fs.ErrInvalid
	}
	offset, err := mediaTime(pos, 1000)
	if err != nil {
		return err
	}
	total, err := mediaTime(duration, 1000)
	if err != nil {
		return err
	}
	state := "playing"
	if paused {
		state = "paused"
	}
	q := url.Values{"ratingKey": {parts[0]}, "key": {"/library/metadata/" + parts[0]}, "state": {state},
		"time": {strconv.FormatInt(offset, 10)}, "duration": {strconv.FormatInt(total, 10)}}
	return p.http.json(ctx, http.MethodGet, ":/timeline", q, nil, nil)
}

func (p *Plex) MarkWatched(ctx context.Context, id string, watched bool) error {
	parts, err := splitMediaPath(id)
	if err != nil || len(parts) == 0 || !validServerID(parts[0]) {
		return fs.ErrInvalid
	}
	route := ":/unscrobble"
	if watched {
		route = ":/scrobble"
	}
	return p.http.json(ctx, http.MethodGet, route, url.Values{"key": {parts[0]}, "identifier": {"com.plexapp.plugins.library"}}, nil, nil)
}

var (
	_ MediaServerProvider = (*Plex)(nil)
	_ SegmentProvider     = (*Plex)(nil)
)
