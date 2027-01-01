package library

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

const maxNFOSize = 2 << 20

type NFO struct {
	XMLName       xml.Name
	Title         string  `xml:"title"`
	OriginalTitle string  `xml:"originaltitle"`
	Creator       string  `xml:"creator"`
	SortTitle     string  `xml:"sorttitle"`
	Year          int     `xml:"year"`
	Plot          string  `xml:"plot"`
	Rating        float64 `xml:"rating"`
	Ratings       []struct {
		Value   float64 `xml:"value"`
		Default bool    `xml:"default,attr"`
	} `xml:"ratings>rating"`
	ID        string `xml:"id"`
	TMDBID    string `xml:"tmdbid"`
	IMDbID    string `xml:"imdbid"`
	TVDBID    string `xml:"tvdbid"`
	UniqueIDs []struct {
		Type string `xml:"type,attr"`
		ID   string `xml:",chardata"`
	} `xml:"uniqueid"`
	Season    *int     `xml:"season"`
	Episode   *int     `xml:"episode"`
	Runtime   float64  `xml:"runtime"`
	Aired     string   `xml:"aired"`
	Premiered string   `xml:"premiered"`
	Status    string   `xml:"status"`
	Tagline   string   `xml:"tagline"`
	Genres    []string `xml:"genre"`
	Countries []string `xml:"country"`
	Directors []string `xml:"director"`
	Actors    []struct {
		Name string `xml:"name"`
	} `xml:"actor"`
}

func ParseNFO(r io.Reader) (NFO, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxNFOSize+1))
	if err != nil {
		return NFO{}, err
	}
	if len(data) > maxNFOSize {
		return NFO{}, errors.New("NFO exceeds size limit")
	}
	var nfo NFO
	if err := xml.Unmarshal(data, &nfo); err != nil {
		return NFO{}, err
	}
	switch nfo.XMLName.Local {
	case "movie", "tvshow", "episodedetails":
	default:
		return NFO{}, errors.New("unsupported NFO root element")
	}
	if nfo.Rating == 0 {
		for _, rating := range nfo.Ratings {
			if nfo.Rating == 0 || rating.Default {
				nfo.Rating = rating.Value
			}
		}
	}
	return nfo, nil
}

func (n NFO) externalIDs() map[string]string {
	ids := make(map[string]string)
	for k, v := range map[string]string{"tmdb": n.TMDBID, "imdb": n.IMDbID, "tvdb": n.TVDBID} {
		if v != "" {
			ids[k] = strings.TrimSpace(v)
		}
	}
	if strings.HasPrefix(n.ID, "tt") {
		ids["imdb"] = strings.TrimSpace(n.ID)
	} else if n.ID != "" && n.XMLName.Local == "tvshow" && ids["tvdb"] == "" {
		ids["tvdb"] = strings.TrimSpace(n.ID)
	}
	for _, id := range n.UniqueIDs {
		if id := strings.TrimSpace(id.ID); id == "" {
			continue
		}
		if provider := strings.ToLower(strings.TrimSpace(id.Type)); provider != "" {
			ids[provider] = strings.TrimSpace(id.ID)
		}
	}
	return ids
}

type SidecarArtwork struct{ Poster, Backdrop, Still, Logo string }

func DiscoverArtwork(mediaPath string, siblings []vfs.Entry) SidecarArtwork {
	stem := strings.TrimSuffix(path.Base(mediaPath), path.Ext(mediaPath))
	return discoverArtwork(stem, siblings)
}

func discoverArtwork(stem string, siblings []vfs.Entry) SidecarArtwork {
	type artworkMatch struct {
		name     string
		priority int
	}
	var exact artworkMatch
	ranked := make(map[string]artworkMatch)
	stems := downloaderStems(strings.ToLower(stem))
	better := func(name string, priority int, old artworkMatch) bool {
		return priority > old.priority || priority == old.priority && name < old.name
	}
	for _, sibling := range siblings {
		if sibling.IsDir {
			continue
		}
		base := path.Base(sibling.Path)
		ext := path.Ext(base)
		switch strings.ToLower(ext) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		default:
			continue
		}
		label := strings.ToLower(strings.TrimSuffix(base, ext))
		priority := 1
		if stem != "" {
			for i, candidate := range stems {
				if label == candidate {
					if score := 2 - i; better(sibling.Path, score, exact) {
						exact = artworkMatch{sibling.Path, score}
					}
					label = ""
					break
				}
				for _, separator := range []string{"-", "."} {
					if short, ok := strings.CutPrefix(label, candidate+separator); ok {
						label, priority = short, 3-i
						break
					}
				}
				if priority > 1 {
					break
				}
			}
		}
		switch label {
		case "fanart", "backdrop":
			label = "backdrop"
		case "clearlogo":
			if !strings.EqualFold(ext, ".png") && !strings.EqualFold(ext, ".webp") {
				continue
			}
		case "poster", "thumb":
		default:
			continue
		}
		if better(sibling.Path, priority, ranked[label]) {
			ranked[label] = artworkMatch{sibling.Path, priority}
		}
	}
	poster, thumb := ranked["poster"], ranked["thumb"]
	if exact.name != "" && poster.priority < 2 {
		if thumb.priority >= 2 {
			poster.name = thumb.name
		} else {
			poster.name = exact.name
		}
	}
	return SidecarArtwork{Poster: poster.name, Backdrop: firstText(ranked["backdrop"].name, exact.name), Still: thumb.name, Logo: ranked["clearlogo"].name}
}

func readNFO(ctx context.Context, p vfs.Provider, entries []vfs.Entry, names ...string) (NFO, error) {
	for _, name := range names {
		for _, entry := range entries {
			if entry.IsDir || !strings.EqualFold(path.Base(entry.Path), name) {
				continue
			}
			reader, _, err := p.OpenRange(ctx, entry.Path, 0, -1)
			if err != nil {
				return NFO{}, err
			}
			nfo, err := ParseNFO(reader)
			return nfo, errors.Join(err, reader.Close())
		}
	}
	return NFO{}, fs.ErrNotExist
}

func sidecarSignature(stem string, siblings, series []vfs.Entry) string {
	paths := map[string]bool{}
	for _, art := range []SidecarArtwork{discoverArtwork(stem, siblings), discoverArtwork("", series)} {
		for _, name := range []string{art.Poster, art.Backdrop, art.Still, art.Logo} {
			if name != "" {
				paths[name] = true
			}
		}
	}
	var b strings.Builder
	metadataNames := []string{"movie.nfo", "tvshow.nfo"}
	for _, stem := range downloaderStems(strings.ToLower(stem)) {
		metadataNames = append(metadataNames, stem+".info.json", stem+".nfo")
	}
	for _, entries := range [][]vfs.Entry{siblings, series} {
		for _, entry := range entries {
			base := strings.ToLower(path.Base(entry.Path))
			if entry.IsDir || !paths[entry.Path] && !slices.Contains(metadataNames, base) {
				continue
			}
			fmt.Fprintf(&b, "%q:%d:%d:%q\n", entry.Path, entry.Size, mtimeValue(entry.ModTime), entry.ETag)
		}
	}
	return fmt.Sprintf("v2:%x", sha256.Sum256([]byte(b.String())))
}

// Index once per directory so unchanged files can be checked without walking
// the full directory listing again for each media file.
type sidecarIndex map[string][]vfs.Entry

func isSidecarExt(name string) (int, bool) {
	ext := path.Ext(name)
	if len(ext) < 4 || len(ext) > 5 {
		return 0, false
	}
	var buf [5]byte
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	switch string(buf[:len(ext)]) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".nfo", ".json":
		return len(ext), true
	}
	return 0, false
}

func indexSidecars(entries []vfs.Entry) sidecarIndex {
	var out sidecarIndex
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		rawBase := path.Base(entry.Path)
		extLen, ok := isSidecarExt(rawBase)
		if !ok {
			continue
		}
		base := strings.ToLower(rawBase)
		if strings.HasSuffix(base, ".json") {
			if stem, ok := strings.CutSuffix(base, ".info.json"); ok {
				if out == nil {
					out = make(sidecarIndex)
				}
				out[stem] = append(out[stem], entry)
			}
			continue
		}
		if out == nil {
			out = make(sidecarIndex)
		}
		stem := base[:len(base)-extLen]
		out[stem] = append(out[stem], entry)
	}
	return out
}

func (index sidecarIndex) forFile(stem string) []vfs.Entry {
	var entries []vfs.Entry
	keys := []string{"movie", "tvshow", "poster", "fanart", "backdrop", "thumb", "clearlogo"}
	if stem != "" {
		for _, stem := range downloaderStems(strings.ToLower(stem)) {
			keys = append(keys, stem)
			for _, role := range []string{"poster", "fanart", "backdrop", "thumb", "clearlogo"} {
				keys = append(keys, stem+"-"+role, stem+"."+role)
			}
		}
	}
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		entries = append(entries, index[key]...)
	}
	return entries
}
