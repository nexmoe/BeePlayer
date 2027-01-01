package app

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/nexmoe/BeePlayer/internal/compat"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/ui/mainwin"
)

func normalizeLocalFilePath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if u, err := url.Parse(p); err == nil && strings.EqualFold(u.Scheme, "file") {
		if u.Host == "" || strings.EqualFold(u.Host, "localhost") {
			decoded := u.Path
			if unescaped, err := url.PathUnescape(decoded); err == nil && unescaped != "" {
				decoded = unescaped
			}
			if decoded != "" {
				local := filepath.FromSlash(decoded)
				if runtime.GOOS == "windows" && len(local) > 2 && local[0] == '\\' && local[2] == ':' {
					local = local[1:]
				}
				return local
			}
		}
	}
	return p
}

func isPlayableLocalMediaFile(path string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if ext == "" {
		return false
	}
	return slices.Contains(model.VideoExtensions, ext) ||
		slices.Contains(model.AudioExtensions, ext) ||
		slices.Contains(model.PlaylistExtensions, ext)
}

func isDroppedSubtitleFile(path string) bool {
	if mainwin.IsSubtitleFile(path) {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(path)), "."))
	return ext == "mks"
}

func isPluginDirPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	return ext == ".beeplugin" || ext == compat.LegacyBundleExtension
}

func expandLocalMediaDir(dir string) []string {
	var files []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path != dir {
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if isPluginDirPath(path) {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if !d.IsDir() && isPlayableLocalMediaFile(path) {
			files = append(files, path)
		}
		return nil
	})
	slices.SortFunc(files, compareNaturalPaths)
	return files
}

func compareNaturalPaths(a, b string) int {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(la) && ib < len(lb) {
		ca, cb := la[ia], lb[ib]
		da := ca >= '0' && ca <= '9'
		db := cb >= '0' && cb <= '9'
		if da && db {
			ja := ia
			for ja < len(la) && la[ja] >= '0' && la[ja] <= '9' {
				ja++
			}
			jb := ib
			for jb < len(lb) && lb[jb] >= '0' && lb[jb] <= '9' {
				jb++
			}
			na := strings.TrimLeft(la[ia:ja], "0")
			nb := strings.TrimLeft(lb[ib:jb], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			if ja-ia != jb-ib {
				if ja-ia < jb-ib {
					return -1
				}
				return 1
			}
			ia, ib = ja, jb
			continue
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if len(la) != len(lb) {
		if len(la) < len(lb) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func prepareOpenedPaths(paths []string) (media []string, subtitles []string, expandedDir bool) {
	seenMedia := make(map[string]struct{}, len(paths))
	seenSub := make(map[string]struct{})
	addMedia := func(p string) {
		if _, dup := seenMedia[p]; dup {
			return
		}
		seenMedia[p] = struct{}{}
		media = append(media, p)
	}
	addSub := func(p string) {
		if _, dup := seenSub[p]; dup {
			return
		}
		seenSub[p] = struct{}{}
		subtitles = append(subtitles, p)
	}

	for _, raw := range paths {
		p := normalizeLocalFilePath(raw)
		if p == "" {
			continue
		}
		if _, ok := pluginPackagePath(p); ok {
			addMedia(p)
			continue
		}
		if isDroppedSubtitleFile(p) {
			addSub(p)
			continue
		}
		if !isPluginDirPath(p) {
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				if expanded := expandLocalMediaDir(p); len(expanded) > 0 {
					expandedDir = true
					for _, f := range expanded {
						addMedia(f)
					}
					continue
				}
			}
		}
		addMedia(p)
	}
	return media, subtitles, expandedDir
}

func attachSubtitlesOnLoad(core *player.Core, subtitles []string) {
	if core == nil || len(subtitles) == 0 {
		return
	}
	subs := slices.Clone(subtitles)
	var once sync.Once
	var mu sync.Mutex
	var off func()
	load := func() {
		for _, sub := range subs {
			_ = core.LoadExternalSubtitle(sub)
		}
	}
	tryLoad := func() {
		st := core.Info.Snapshot().State
		switch st {
		case model.StatePlaying, model.StatePaused:
			once.Do(func() {
				mu.Lock()
				unsubscribe := off
				off = nil
				mu.Unlock()
				if unsubscribe != nil {
					unsubscribe()
				}
				go load()
			})
		case model.StateShutDown:
			once.Do(func() {
				mu.Lock()
				unsubscribe := off
				off = nil
				mu.Unlock()
				if unsubscribe != nil {
					unsubscribe()
				}
			})
		}
	}
	mu.Lock()
	off = core.Info.OnChange(tryLoad)
	mu.Unlock()
	tryLoad()
}

func (a *Application) presentOpenSession(core *player.Core) {
	if core == nil || !a.uiReady || !mygo.App.IsReady() {
		return
	}
	session := a.session(core)
	if session == nil {
		return
	}
	if platform.IsSingleWindow() {
		a.presentPlayer(session)
		return
	}
	if core.Info.Snapshot().InMiniPlayer {
		session.Mini.Show()
		if win := session.Mini.Window(); win != nil && !win.IsDestroyed() {
			win.Focus()
		}
		return
	}
	session.Main.Show()
	if win := session.Main.Window(); win != nil && !win.IsDestroyed() {
		win.Focus()
	}
}
