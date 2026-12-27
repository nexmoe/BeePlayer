package vfs

import (
	"context"
	"path"
	"regexp"
	"strings"
)

var downloaderFormatSuffix = regexp.MustCompile(`(?i)\.f[0-9]{2,}$`)

// StripDownloaderFormatSuffix removes yt-dlp's trailing format-id stem suffix
// (for example ".f100027") when a non-empty base stem remains.
func StripDownloaderFormatSuffix(stem string) string {
	if stripped := downloaderFormatSuffix.ReplaceAllString(stem, ""); stripped != "" {
		return stripped
	}
	return stem
}

func sidecarStems(stem string) []string {
	if stripped := StripDownloaderFormatSuffix(stem); stripped != stem {
		return []string{stem, stripped}
	}
	return []string{stem}
}

func normalizeSidecarLanguage(raw string) string {
	cleaned := strings.TrimSpace(raw)
	lower := strings.ToLower(cleaned)
	if lower == "asr" {
		return ""
	}
	for _, prefix := range []string{"ai-", "asr-", "auto-", "automatic-"} {
		if strings.HasPrefix(lower, prefix) {
			if rest := strings.TrimSpace(cleaned[len(prefix):]); rest != "" {
				return rest
			}
		}
	}
	return cleaned
}

type Sidecar struct {
	Entry           Entry
	Language        string
	Forced, Default bool
}

type MountedSidecar struct {
	Sidecar
	*StreamSession
}

func FindSidecars(ctx context.Context, p Provider, mediaPath string) ([]Sidecar, error) {
	if plugin, ok := p.(*PluginSource); ok && plugin.opts.GetSubtitles != nil {
		remote, err := plugin.GetSubtitles(ctx, mediaPath)
		if err != nil {
			return nil, err
		}
		return remoteSidecars(p.ID(), remote), nil
	}
	if server, ok := p.(MediaServerProvider); ok {
		parts, err := splitMediaPath(mediaPath)
		if err != nil || len(parts) == 0 {
			return nil, err
		}
		itemID, versionID := parts[0], ""
		if len(parts) == 4 && parts[1] == "version" {
			versionID = parts[2]
		}
		remote, err := server.GetRemoteSubtitles(ctx, itemID, versionID)
		if err != nil {
			return nil, err
		}
		return remoteSidecars(p.ID(), remote), nil
	}
	clean, err := CleanPath(mediaPath)
	if err != nil {
		return nil, err
	}
	filename := path.Base(clean)
	stem := strings.ToLower(strings.TrimSuffix(filename, path.Ext(filename)))
	stems := sidecarStems(stem)
	dir := path.Dir(clean)
	if dir == "." {
		dir = ""
	}
	entries, err := p.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	var out []Sidecar
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		switch strings.ToLower(path.Ext(e.Name)) {
		case ".ass", ".srt", ".vtt", ".ssa", ".sup", ".sub":
		default:
			continue
		}
		candidate := strings.ToLower(strings.TrimSuffix(e.Name, path.Ext(e.Name)))
		for _, matchStem := range stems {
			if candidate == matchStem {
				out = append(out, Sidecar{Entry: e})
				break
			}
			suffix, ok := strings.CutPrefix(candidate, matchStem+".")
			if !ok || suffix == "" {
				continue
			}
			modifiers := strings.Split(suffix, ".")
			out = append(out, Sidecar{
				Entry:    e,
				Language: normalizeSidecarLanguage(modifiers[0]),
				Forced:   strings.Contains("."+suffix+".", ".forced."),
			})
			break
		}
	}
	return out, nil
}

// OpenSidecars mounts matching external subtitle streams on the same gateway.
func (g *Gateway) OpenSidecars(ctx context.Context, p Provider, name string) ([]MountedSidecar, error) {
	rows, err := FindSidecars(ctx, p, name)
	if err != nil {
		return nil, err
	}
	out := make([]MountedSidecar, 0, len(rows))
	for _, row := range rows {
		info := row.Entry
		if info.Size < 0 {
			info, err = p.Stat(ctx, row.Entry.Path)
			if err != nil {
				for _, existing := range out {
					existing.Close()
				}
				return nil, err
			}
		}
		info.Name = row.Entry.Name
		s, err := g.register(p, row.Entry.Path, info)
		if err != nil {
			for _, existing := range out {
				existing.Close()
			}
			return nil, err
		}
		out = append(out, MountedSidecar{row, s})
	}
	return out, nil
}

func remoteSidecars(source string, remote []RemoteSubtitle) []Sidecar {
	out := make([]Sidecar, 0, len(remote))
	for _, sub := range remote {
		out = append(out, Sidecar{Entry: Entry{SourceID: source, Path: sub.Path, Name: sub.Name, Size: -1, MediaKind: "subtitle"},
			Language: sub.Language, Forced: sub.Forced, Default: sub.Default})
	}
	return out
}
