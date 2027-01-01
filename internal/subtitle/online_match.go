package subtitle

import (
	"cmp"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	ConfidenceHigh     = "high"
	ConfidencePossible = "possible"
	ConfidenceConflict = "conflict"
)

var (
	onlineYear          = regexp.MustCompile(`(?:^|[ ._\[(\-])((?:19|20)\d{2})(?:$|[ ._\])\-])`)
	onlineSeasonFolder  = regexp.MustCompile(`(?i)^(?:s(?:eason)?[ ._-]*(\d{1,3})|第([0-9零〇一二两兩三四五六七八九十百千]+)[季部])$`)
	onlineEpisodeNumber = regexp.MustCompile(`(?i)^(\d{1,4})(?:v\d+)?(?:$|[ ._\-])`)
	onlineRelease       = regexp.MustCompile(`(?i)(?:^|[ ._\[(\-])(\d{3,4}[pi]|4k|uhd|hdr10\+?|web[ ._-]*dl|webrip|blu[ ._-]*ray|bdrip|remux|hdtv|dvdrip|x26[45]|h26[45]|hevc|av1)(?:$|[ ._\])\-])`)
	onlineSource        = regexp.MustCompile(`(?i)(?:^|[ ._\[(\-])(web[ ._-]*dl|webrip|blu[ ._-]*ray|bdrip|remux|hdtv|dvdrip)(?:$|[ ._\])\-])`)
	onlineEdition       = regexp.MustCompile(`(?i)(?:^|[ ._\[(\-])(director'?s[ ._-]*cut|extended(?:[ ._-]*cut)?|theatrical(?:[ ._-]*cut)?|uncut|unrated)(?:$|[ ._\])\-])`)
	onlineGroup         = regexp.MustCompile(`-([a-zA-Z0-9][a-zA-Z0-9_]{1,25})$`)
	onlineTMDB          = regexp.MustCompile(`(?i)(?:\{tmdb-(\d+)\}|\[tmdbid=(\d+)\])`)
	genericOnlineTitle  = regexp.MustCompile(`(?i)^(?:(?:video|movie|untitled|master|index|stream|playlist|manifest|download|file)(?:\W*\d+)?|\d+)$`)
)

// DescribeOnlineMedia extracts only explicit release metadata. Unknown season
// stays unknown, including for absolute episode numbers in anime filenames.
func DescribeOnlineMedia(filename string) SearchRequest {
	if strings.TrimSpace(filename) == "" {
		return SearchRequest{}
	}
	filename = strings.ReplaceAll(filename, "\\", "/")
	base := path.Base(filename)
	stem := base
	if ext := path.Ext(base); isMediaFile(base) || isSubtitleFile(base) || strings.EqualFold(ext, ".m3u8") || strings.EqualFold(ext, ".mpd") || strings.EqualFold(ext, ".zip") {
		stem = base[:len(base)-len(ext)]
	}
	stem = StripDownloaderFormatSuffix(stem)
	info := SearchRequest{Release: stem}
	if tagged := onlineTMDB.FindStringSubmatch(filename); tagged != nil {
		info.TMDBID = cmp.Or(tagged[1], tagged[2])
	}
	stem = onlineTMDB.ReplaceAllString(stem, "")
	for _, release := range onlineSource.FindAllStringSubmatch(stem, -1) {
		switch cleanTitle(release[1]) {
		case "web dl", "webdl":
			info.Source = "WEB-DL"
		case "webrip":
			info.Source = "WEBRip"
		case "blu ray", "bluray", "bdrip":
			info.Source = "BluRay"
		case "remux":
			info.Source = "Remux"
		case "hdtv":
			info.Source = "HDTV"
		case "dvdrip":
			info.Source = "DVDRip"
		}
	}
	if edition := onlineEdition.FindStringSubmatch(stem); edition != nil {
		info.Edition = cleanTitle(edition[1])
	}
	if info.Source != "" && onlineGroup.MatchString(stem) {
		group := onlineGroup.FindStringSubmatch(stem)[1]
		if info.Source != "WEB-DL" || !strings.EqualFold(group, "DL") {
			info.ReleaseGroup = group
		}
	}
	dir := path.Dir(filename)
	if season := onlineSeasonFolder.FindStringSubmatch(path.Base(dir)); season != nil {
		info.Season, info.HasSeason = ChineseNumber(cmp.Or(season[1], season[2])), true
		dir = path.Dir(dir)
	}
	title := stem
	for _, re := range []*regexp.Regexp{seasonEpisode, crossEpisode, explicitEpisode, chineseEpisode} {
		location := re.FindStringSubmatchIndex(stem)
		if location == nil {
			continue
		}
		parsed, _ := ExplicitEpisode(stem + ".mkv")
		if parsed.HasSeason {
			info.Season, info.HasSeason = parsed.Season, true
		}
		info.Episode, info.HasEpisode = parsed.Episode, parsed.Numbered
		title = stem[:location[0]]
		break
	}
	if !info.HasEpisode && info.HasSeason {
		if episode := onlineEpisodeNumber.FindStringSubmatch(stem); episode != nil {
			info.Episode, _ = strconv.Atoi(episode[1])
			info.HasEpisode = true
			title = ""
		}
	}
	if title == "" && info.HasEpisode && dir != "." && dir != "/" {
		title = path.Base(dir)
	}
	if year := onlineYear.FindStringSubmatchIndex(title); year != nil && year[0] > 0 {
		info.Year, _ = strconv.Atoi(title[year[2]:year[3]])
		title = title[:year[0]]
	}
	if release := onlineRelease.FindStringIndex(title); release != nil && release[0] > 0 {
		title = title[:release[0]]
	}
	if edition := onlineEdition.FindStringIndex(title); edition != nil && edition[0] > 0 {
		title = title[:edition[0]]
	}
	title = releaseTag.ReplaceAllString(title, " ")
	title = strings.Join(strings.Fields(strings.NewReplacer(".", " ", "_", " ").Replace(title)), " ")
	title = strings.Trim(title, "-–— ()")
	if !genericOnlineTitle.MatchString(title) {
		info.Title = title
	}
	return info
}

// OnlineLanguage normalizes supported Chinese-script labels and ISO variants.
func OnlineLanguage(raw string) string {
	value := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "_", "-"))
	switch value {
	case "zh-cn", "zh-sg", "chs", "zhs", "zh-hans", "简体", "简中", "简体中文", "chinese simplified", "simplified chinese":
		return "zh-Hans"
	case "zh-tw", "zh-hk", "zh-mo", "cht", "zht", "zh-hant", "繁体", "繁體", "繁中", "繁體中文", "繁体中文", "chinese traditional", "traditional chinese":
		return "zh-Hant"
	}
	return LanguageCode(value)
}

// OnlineLanguageMatches treats unspecified Chinese script as unknown when a
// particular script was requested, but a general Chinese preference accepts both.
func OnlineLanguageMatches(preferred, actual string) bool {
	wanted, have := OnlineLanguage(preferred), OnlineLanguage(actual)
	return wanted != "" && (wanted == have || wanted == "zh" && strings.HasPrefix(have, "zh-"))
}

func normalizedCandidate(c Candidate) Candidate {
	info := DescribeOnlineMedia(cmp.Or(c.Release, c.Name))
	c.Title = cmp.Or(c.Title, info.Title)
	c.Year = cmp.Or(c.Year, info.Year)
	if !c.HasSeason && c.Season <= 0 {
		c.Season, c.HasSeason = info.Season, info.HasSeason
	}
	c.HasSeason = c.HasSeason || c.Season > 0
	if !c.SeasonPack && !c.HasEpisode && c.Episode <= 0 {
		c.Episode, c.HasEpisode = info.Episode, info.HasEpisode
	}
	c.HasEpisode = c.HasEpisode || c.Episode > 0
	c.Release = cmp.Or(c.Release, info.Release)
	c.Source = cmp.Or(c.Source, info.Source)
	c.Edition = cmp.Or(c.Edition, info.Edition)
	c.ReleaseGroup = cmp.Or(c.ReleaseGroup, info.ReleaseGroup)
	if c.Format == "" && isSubtitleFile(c.Name) {
		c.Format = strings.TrimPrefix(strings.ToLower(path.Ext(c.Name)), ".")
	}
	c.Format = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.Format)), ".")
	if language := OnlineLanguage(c.Language); language != "" {
		c.Language = language
	}
	c.Languages = slices.Clone(c.Languages)
	if len(c.Languages) == 0 && c.Language != "" {
		c.Languages = []string{c.Language}
	}
	return c
}

type rankedCandidate struct {
	candidate  Candidate
	match      int
	language   int
	preference int
}

func compatibleOnlineCandidate(query SearchRequest, c Candidate) (candidate rankedCandidate, compatible bool) {
	c = normalizedCandidate(c)
	c.Confidence, c.Evidence, c.AutoEligible = ConfidencePossible, nil, false
	candidateTitle := cleanTitle(c.Title)
	titleMatches := candidateTitle != "" && (cleanTitle(query.Title) == candidateTitle ||
		slices.ContainsFunc(query.Aliases, func(alias string) bool { return cleanTitle(alias) == candidateTitle }))
	idMatches := false
	for _, pair := range [][2]string{{query.IMDbID, c.IMDbID}, {query.TMDBID, c.TMDBID}} {
		if pair[0] != "" && pair[1] != "" {
			if !strings.EqualFold(pair[0], pair[1]) {
				return rankedCandidate{}, false
			}
			idMatches = true
		}
	}
	if ((query.HasEpisode || query.Episode > 0) && c.HasEpisode && query.Episode != c.Episode) ||
		((query.HasSeason || query.Season > 0) && c.HasSeason && query.Season != c.Season) ||
		(query.Year > 0 && c.Year > 0 && query.Year != c.Year && !idMatches && !c.HashMatch) {
		return rankedCandidate{}, false
	}
	if titleMatches || idMatches {
		c.Evidence = append(c.Evidence, "title")
		candidate.match += 4
	}
	if idMatches {
		c.Evidence = append(c.Evidence, "work_id")
	}
	episodeMatches := (query.HasEpisode || query.Episode > 0) && c.HasEpisode && query.Episode == c.Episode
	seasonMatches := (query.HasSeason || query.Season > 0) && c.HasSeason && query.Season == c.Season
	if episodeMatches {
		c.Evidence = append(c.Evidence, "episode")
		candidate.match += 3
	}
	if seasonMatches {
		c.Evidence = append(c.Evidence, "season")
		candidate.match += 2
	}
	if query.Year > 0 && query.Year == c.Year {
		c.Evidence = append(c.Evidence, "year")
		candidate.match++
	}
	if query.Edition != "" && c.Edition != "" && cleanTitle(query.Edition) != cleanTitle(c.Edition) {
		c.Confidence = ConfidenceConflict
		c.Evidence = append(c.Evidence, "edition_conflict")
	} else {
		groupMatches := query.ReleaseGroup != "" && strings.EqualFold(query.ReleaseGroup, c.ReleaseGroup)
		sourceMatches := query.Source != "" && cleanTitle(query.Source) == cleanTitle(c.Source)
		releaseMatches := query.Release != "" && cleanTitle(query.Release) == cleanTitle(c.Release) && sourceMatches
		if releaseMatches {
			c.Evidence = append(c.Evidence, "release")
			candidate.match += 4
		}
		if sourceMatches {
			c.Evidence = append(c.Evidence, "source")
			candidate.match++
		}
		if groupMatches {
			c.Evidence = append(c.Evidence, "release_group")
			candidate.match++
		}
		if query.FPS > 0 && c.FPS > 0 && math.Abs(query.FPS-c.FPS) < 0.1 {
			c.Evidence = append(c.Evidence, "fps")
			candidate.match++
		}
		sameEpisode := episodeMatches && seasonMatches
		episodic := query.HasEpisode || query.Episode > 0 || query.HasSeason || query.Season > 0 || c.HasEpisode || c.HasSeason || c.SeasonPack
		sameMovie := !episodic && (query.Year > 0 && c.Year == query.Year || idMatches)
		unverifiedEdit := (query.Edition != "" || c.Edition != "") && cleanTitle(query.Edition) != cleanTitle(c.Edition)
		if c.HashMatch {
			c.Evidence = append(c.Evidence, "fingerprint")
			candidate.match += 20
		}
		if c.HashMatch || (!unverifiedEdit && (titleMatches || idMatches) && (sameEpisode || sameMovie) && (releaseMatches || sourceMatches && groupMatches)) {
			c.Confidence = ConfidenceHigh
		}
	}
	for index, language := range query.Languages {
		if slices.ContainsFunc(c.Languages, func(actual string) bool { return OnlineLanguageMatches(language, actual) }) {
			candidate.language = len(query.Languages) - index
			break
		}
	}
	if query.PreferBilingual && c.Bilingual {
		candidate.preference += 2
	}
	if query.Format != "" && strings.EqualFold(strings.TrimPrefix(query.Format, "."), c.Format) {
		candidate.preference++
	}
	candidate.candidate = c
	return candidate, true
}

// CanPrepareOnlineCandidate allows downloads that are suitable for offering as
// an inactive track. Automatic selection still requires AutoEligible.
func CanPrepareOnlineCandidate(query SearchRequest, candidate Candidate) bool {
	if candidate.Confidence == ConfidenceConflict {
		return false
	}
	if slices.Contains(candidate.Evidence, "fingerprint") {
		return true
	}
	if !slices.Contains(candidate.Evidence, "title") ||
		(query.Source != "" && candidate.Source != "" && cleanTitle(query.Source) != cleanTitle(candidate.Source)) ||
		(query.Edition != "" && cleanTitle(query.Edition) != cleanTitle(candidate.Edition)) {
		return false
	}
	if query.HasEpisode || query.Episode > 0 || query.HasSeason || query.Season > 0 {
		return (query.HasEpisode || query.Episode > 0) && slices.Contains(candidate.Evidence, "season") &&
			(slices.Contains(candidate.Evidence, "episode") || candidate.SeasonPack)
	}
	return !candidate.HasSeason && !candidate.HasEpisode && !candidate.SeasonPack &&
		(slices.Contains(candidate.Evidence, "year") || slices.Contains(candidate.Evidence, "work_id") || slices.Contains(candidate.Evidence, "release"))
}

func confidenceRank(confidence string) int {
	switch confidence {
	case ConfidenceHigh:
		return 2
	case ConfidencePossible:
		return 1
	default:
		return 0
	}
}

// RankOnlineCandidates filters conflicting titles/episodes and sorts the
// eligible candidates using direct evidence, then viewing preferences.
func RankOnlineCandidates(query SearchRequest, candidates []Candidate, complete bool) []Candidate {
	ranked := make([]rankedCandidate, 0, len(candidates))
	seen := make(map[[2]string]bool, len(candidates))
	for _, c := range candidates {
		key := [2]string{c.ProviderID, c.ID}
		if c.ID == "" || seen[key] {
			continue
		}
		seen[key] = true
		if match, compatible := compatibleOnlineCandidate(query, c); compatible {
			ranked = append(ranked, match)
		}
	}
	compareMatch := func(a, b rankedCandidate) int {
		return cmp.Or(
			cmp.Compare(confidenceRank(b.candidate.Confidence), confidenceRank(a.candidate.Confidence)),
			cmp.Compare(b.language, a.language),
			cmp.Compare(b.match, a.match),
			cmp.Compare(b.preference, a.preference),
		)
	}
	slices.SortStableFunc(ranked, func(a, b rankedCandidate) int {
		return cmp.Or(compareMatch(a, b), cmp.Compare(b.candidate.Downloads, a.candidate.Downloads),
			cmp.Compare(a.candidate.ProviderID, b.candidate.ProviderID), cmp.Compare(a.candidate.ID, b.candidate.ID))
	})
	if complete && len(ranked) > 0 && ranked[0].candidate.Confidence == ConfidenceHigh &&
		(len(query.Languages) == 0 || ranked[0].language > 0) &&
		(len(ranked) == 1 || compareMatch(ranked[0], ranked[1]) != 0) {
		ranked[0].candidate.AutoEligible = true
	}
	out := make([]Candidate, 0, len(ranked))
	for _, item := range ranked {
		out = append(out, item.candidate)
	}
	return out
}
