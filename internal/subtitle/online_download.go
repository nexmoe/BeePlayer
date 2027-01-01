package subtitle

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxOnlineSubtitleFile    = 8 << 20
	maxOnlineSubtitleMembers = 256
)

type ValidatedSubtitle struct {
	DownloadedFile
	Language       string
	Languages      []string
	Bilingual      bool
	EpisodeMatched bool
}

var (
	ErrInvalidSubtitle         = errors.New("download did not contain a usable subtitle")
	ErrSubtitleEpisodeMismatch = errors.New("download did not contain a subtitle for the current episode")
	ErrSubtitleArchive         = errors.New("invalid or oversized subtitle archive")
)

// ValidateOnlineDownload chooses a usable file from a provider response.
// Member files are inspected in memory under shared size and count limits.
func ValidateOnlineDownload(ctx context.Context, query SearchRequest, files []DownloadedFile, codepage string) (ValidatedSubtitle, error) {
	expanded, err := expandOnlineFiles(ctx, files)
	if err != nil {
		return ValidatedSubtitle{}, err
	}
	type ranked struct {
		file                          ValidatedSubtitle
		episode, language, preference int
	}
	hasEpisode := query.HasEpisode || query.Episode > 0
	var usable []ranked
	episodeConflict := false
	for _, file := range expanded {
		if err := ctx.Err(); err != nil {
			return ValidatedSubtitle{}, err
		}
		info := DescribeOnlineMedia(file.Name)
		if !info.HasEpisode && hasEpisode && len(expanded) > 1 {
			stem := strings.TrimSuffix(file.Name, path.Ext(file.Name))
			if episode := onlineEpisodeNumber.FindStringSubmatch(stem); episode != nil {
				info.Episode, _ = strconv.Atoi(episode[1])
				info.HasEpisode = true
			}
		}
		if (hasEpisode && info.HasEpisode && query.Episode != info.Episode) ||
			((query.HasSeason || query.Season > 0) && info.HasSeason && query.Season != info.Season) ||
			(query.Edition != "" && info.Edition != "" && cleanTitle(query.Edition) != cleanTitle(info.Edition)) {
			episodeConflict = true
			continue
		}
		ext := strings.ToLower(path.Ext(file.Name))
		var candidate ValidatedSubtitle
		switch ext {
		case ".srt", ".ass", ".ssa", ".vtt":
			cues, err := ParseTranscript(file.Data, file.Name, codepage, query.Languages...)
			if err != nil || len(cues) == 0 {
				continue
			}
			candidate.Languages, candidate.Bilingual = detectDialogueLanguages(cues)
			if len(candidate.Languages) > 0 {
				candidate.Language = candidate.Languages[0]
			}
		case ".sup":
			if len(file.Data) < 13 || !bytes.HasPrefix(file.Data, []byte("PG")) {
				continue
			}
		default:
			continue
		}
		candidate.DownloadedFile = file
		r := ranked{file: candidate}
		if info.HasEpisode && hasEpisode && info.Episode == query.Episode {
			r.file.EpisodeMatched = true
			r.episode = 1
			if info.HasSeason && (query.HasSeason || query.Season > 0) {
				r.episode = 2
			}
		}
		for i, wanted := range query.Languages {
			if slices.ContainsFunc(candidate.Languages, func(actual string) bool { return OnlineLanguageMatches(wanted, actual) }) {
				r.language = len(query.Languages) - i
				break
			}
		}
		if query.PreferBilingual && candidate.Bilingual {
			r.preference += 2
		}
		if query.Format != "" && strings.EqualFold(strings.TrimPrefix(query.Format, "."), strings.TrimPrefix(ext, ".")) {
			r.preference++
		}
		usable = append(usable, r)
	}
	if len(usable) == 0 {
		if episodeConflict {
			return ValidatedSubtitle{}, ErrSubtitleEpisodeMismatch
		}
		return ValidatedSubtitle{}, ErrInvalidSubtitle
	}
	slices.SortStableFunc(usable, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(b.episode, a.episode), cmp.Compare(b.language, a.language), cmp.Compare(b.preference, a.preference))
	})
	if hasEpisode && usable[0].episode == 0 && (episodeConflict || len(usable) > 1) {
		return ValidatedSubtitle{}, ErrSubtitleEpisodeMismatch
	}
	return usable[0].file, nil
}

func expandOnlineFiles(ctx context.Context, files []DownloadedFile) ([]DownloadedFile, error) {
	if len(files) > maxOnlineSubtitleMembers {
		return nil, ErrSubtitleArchive
	}
	var out []DownloadedFile
	var total int64
	members := len(files)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(file.Data) == 0 {
			continue
		}
		file.Name = safeFileName(file.Name)
		if !strings.EqualFold(path.Ext(file.Name), ".zip") && !bytes.HasPrefix(file.Data, []byte("PK\x03\x04")) {
			if len(file.Data) <= maxOnlineSubtitleFile {
				total += int64(len(file.Data))
				if total > maxSubtitleResponse {
					return nil, ErrSubtitleArchive
				}
				out = append(out, file)
			}
			continue
		}
		if len(file.Data) > maxSubtitleResponse {
			return nil, ErrSubtitleArchive
		}
		pack, err := zip.NewReader(bytes.NewReader(file.Data), int64(len(file.Data)))
		if err != nil || len(pack.File) > maxOnlineSubtitleMembers-members {
			return nil, ErrSubtitleArchive
		}
		members += len(pack.File)
		for _, entry := range pack.File {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			name := strings.ReplaceAll(entry.Name, "\\", "/")
			if !safeOnlineArchivePath(name) {
				return nil, ErrSubtitleArchive
			}
			if !entry.Mode().IsRegular() || !isSubtitleFile(name) {
				continue
			}
			if entry.UncompressedSize64 > maxOnlineSubtitleFile || entry.UncompressedSize64 > uint64(maxSubtitleResponse-total) {
				return nil, ErrSubtitleArchive
			}
			body, err := entry.Open()
			if err != nil {
				return nil, fmt.Errorf("%w: open subtitle member", ErrSubtitleArchive)
			}
			payload, err := io.ReadAll(io.LimitReader(body, maxOnlineSubtitleFile+1))
			_ = body.Close()
			if err != nil || len(payload) > maxOnlineSubtitleFile {
				return nil, fmt.Errorf("%w: read subtitle member", ErrSubtitleArchive)
			}
			total += int64(len(payload))
			if total > maxSubtitleResponse {
				return nil, ErrSubtitleArchive
			}
			out = append(out, DownloadedFile{Name: safeFileName(name), Data: payload, Delay: file.Delay})
		}
	}
	return out, nil
}

func safeOnlineArchivePath(name string) bool {
	if name == "" || path.IsAbs(name) || strings.ContainsAny(name, ":\x00") {
		return false
	}
	for component := range strings.SplitSeq(name, "/") {
		if component == ".." {
			return false
		}
	}
	return true
}

// Common contrasting glyphs deliberately exclude forms shared by both scripts.
// If the evidence is sparse or mixed, it remains language zh with unknown script.
const simplifiedDialogueGlyphs = "体这们说个为来时对开过样么实还发与国东书见话马车门气长爱学习现声认识问题请让别听语简术无点应变给虽转满声从亲缩进连经边亲远乡区觉将总间场较难带钱岁鱼鸟动战关头龙猫欢边结绝级线乐"
const traditionalDialogueGlyphs = "體這們說個為來時對開過樣麼實還發與國東書見話馬車門氣長愛學習現聲認識問題請讓別聽語簡術無點應變給雖轉滿聲從親縮進連經邊親遠鄉區覺將總間場較難帶錢歲魚鳥動戰關頭龍貓歡邊結絕級線樂"

func detectDialogueLanguages(cues []Cue) ([]string, bool) {
	var han, kana, hangul, latin, dual int
	simplified, traditional := make(map[rune]bool), make(map[rune]bool)
	englishWords := make(map[string]bool)
	for _, cue := range cues[:min(len(cues), 120)] {
		var latinText, hanText bool
		for _, r := range cue.Text {
			switch {
			case unicode.Is(unicode.Han, r):
				han++
				hanText = true
				s, t := strings.ContainsRune(simplifiedDialogueGlyphs, r), strings.ContainsRune(traditionalDialogueGlyphs, r)
				if s && !t {
					simplified[r] = true
				}
				if t && !s {
					traditional[r] = true
				}
			case unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r):
				kana++
			case unicode.Is(unicode.Hangul, r):
				hangul++
			case unicode.Is(unicode.Latin, r):
				latin++
				latinText = true
			}
		}
		if hanText && latinText && strings.Contains(cue.Text, "\n") {
			dual++
		}
		if latinText {
			for _, word := range strings.FieldsFunc(strings.ToLower(cue.Text), func(r rune) bool {
				return r < 'a' || r > 'z'
			}) {
				switch word {
				case "the", "you", "and", "is", "are", "we", "with", "have", "will", "that", "what", "who", "can", "should":
					englishWords[word] = true
				}
			}
		}
	}
	bilingual := false
	switch {
	case kana >= 6 && kana*3 >= han:
		return []string{"ja"}, false
	case hangul >= 6 && hangul >= han:
		return []string{"ko"}, false
	case han >= 4:
		chinese := "zh"
		if len(simplified) >= 2 && len(simplified) >= 3*len(traditional) {
			chinese = "zh-Hans"
		}
		if len(traditional) >= 2 && len(traditional) >= 3*len(simplified) {
			chinese = "zh-Hant"
		}
		result := []string{chinese}
		if dual >= min(len(cues), 3) && latin >= 15 {
			bilingual = true
			if len(englishWords) >= 3 {
				result = append(result, "en")
			}
		}
		return result, bilingual
	case len(englishWords) >= 3 && latin >= 15:
		return []string{"en"}, false
	default:
		return nil, false
	}
}
