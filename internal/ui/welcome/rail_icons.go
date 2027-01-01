package welcome

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// railIconPair holds the inactive (Outline) and active/hover (Fill) Kubai Line SVGs
// for a Welcome sidebar icon-rail item.
type railIconPair struct {
	inactive *ui.SVG
	active   *ui.SVG
}

var (
	railIconOnce  sync.Once
	railIconPairs map[string]railIconPair

	pluginRailMu    sync.RWMutex
	pluginRailCache = map[string]railIconPair{}
)

func makeKubaiLineRailPair(ic *line.Icon) railIconPair {
	return railIconPair{
		inactive: ic.SVG(line.Options{Variant: line.Outline, StrokeWidth: theme.LineStrokeWidth}, false),
		active:   ic.SVG(line.Options{Variant: line.Fill, StrokeWidth: theme.LineStrokeWidth}, false),
	}
}

func makeUserRailPair() railIconPair {
	const headPath = "M8 7.5A4 4 0 1 1 16 7.5A4 4 0 1 1 8 7.5Z"
	const bodyPath = "M4.5 19.2C4.5 16.3 7.5 14.5 12 14.5C16.5 14.5 19.5 16.3 19.5 19.2C19.5 20.1 18.8 20.75 17.8 20.75L6.2 20.75C5.2 20.75 4.5 20.1 4.5 19.2Z"
	return railIconPair{
		inactive: ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><path d="` + headPath + `"/><path d="` + bodyPath + `"/></svg>`)),
		active:   ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"><path d="` + headPath + `"/><path d="` + bodyPath + `"/></svg>`)),
	}
}

func initRailIcons() {
	railIconOnce.Do(func() {
		railIconPairs = map[string]railIconPair{
			NavHome:      makeKubaiLineRailPair(line.Home()),
			NavRecents:   makeKubaiLineRailPair(line.Clock()),
			NavAllMedia:  makeKubaiLineRailPair(line.LayoutGrid()),
			NavSources:   makeKubaiLineRailPair(line.Folder()),
			NavMe:        makeUserRailPair(),
			NavDownloads: makeKubaiLineRailPair(line.Download()),
			"search":     makeKubaiLineRailPair(line.Search()),
			"agent":      makeKubaiLineRailPair(line.Sparkles()),
			"studio":     makeKubaiLineRailPair(line.Film()),
			"bigscreen":  makeKubaiLineRailPair(line.Monitor()),
			"settings":   makeKubaiLineRailPair(line.Settings()),
			"about":      makeKubaiLineRailPair(line.Info()),
			"more":       makeKubaiLineRailPair(line.MoreHorizontal()),
		}
	})
}

func builtinRailIconPair(id string) railIconPair {
	initRailIcons()
	if pair, ok := railIconPairs[id]; ok {
		return pair
	}
	return railIconPairs[NavHome]
}

// pluginRailIconPair caches Outline + Fill kubai-line SVGs for plugin-contributed sidebar items.
func pluginRailIconPair(iconName string) railIconPair {
	if iconName == "" {
		iconName = "puzzle"
	}
	pluginRailMu.RLock()
	if pair, ok := pluginRailCache[iconName]; ok {
		pluginRailMu.RUnlock()
		return pair
	}
	pluginRailMu.RUnlock()

	pair := makeKubaiLineRailPair(welcomeKubaiLineIcon(iconName))

	pluginRailMu.Lock()
	pluginRailCache[iconName] = pair
	pluginRailMu.Unlock()
	return pair
}

func welcomeKubaiLineIcon(name string) *line.Icon {
	switch name {
	case "folder":
		return line.Folder()
	case "folder-open":
		return line.FolderOpen()
	case "globe":
		return line.Globe()
	case "link":
		return line.Link()
	case "settings":
		return line.Settings()
	case "plus":
		return line.Plus()
	case "play":
		return line.Play()
	case "pause":
		return line.Pause()
	case "download":
		return line.Download()
	case "star":
		return line.Star()
	case "sparkles", "compass", "discover":
		return line.Sparkles()
	case "film":
		return line.Film()
	case "tv":
		return line.Monitor()
	case "video":
		return line.Video()
	case "music":
		return line.Music()
	case "server":
		return line.Server()
	case "hard-drive":
		return line.HardDrive()
	case "grid", "layout-grid":
		return line.LayoutGrid()
	case "layers":
		return line.Layers()
	case "heart", "bookmark":
		return line.Bookmark()
	case "book", "book-open":
		return line.BookOpen()
	case "plug":
		return line.Plug()
	case "home":
		return line.Home()
	case "history":
		return line.History()
	case "clock":
		return line.Clock()
	case "message-square", "chat":
		return line.MessageSquare()
	case "search":
		return line.Search()
	case "wrench":
		return line.Wrench()
	case "puzzle":
		return line.Puzzle()
	default:
		return line.Puzzle()
	}
}
