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

func initRailIcons() {
	railIconOnce.Do(func() {
		railIconPairs = map[string]railIconPair{
			NavHome:      makeKubaiLineRailPair(line.Home()),
			NavRecents:   makeKubaiLineRailPair(line.Clock()),
			NavAllMedia:  makeKubaiLineRailPair(line.LayoutGrid()),
			NavSources:   makeKubaiLineRailPair(line.Folder()),
			NavDownloads: makeKubaiLineRailPair(line.Download()),
			"search":     makeKubaiLineRailPair(line.Search()),
			"studio":     makeKubaiLineRailPair(line.Film()),
			"bigscreen":  makeKubaiLineRailPair(line.Monitor()),
			"settings":   makeKubaiLineRailPair(line.Settings()),
			"about":      makeKubaiLineRailPair(line.Info()),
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
