package welcome

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kubai087/kubai-icons/packages/mygo/kubai"
	"github.com/kubai087/kubai-icons/packages/mygo/line"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

type navIconSpec struct {
	icon  func() *kubai.Icon
	color s.Color
}

var navIconSpecs = map[string]navIconSpec{
	NavHome:      {icon: kubai.AppWindow, color: studio.AccentBlue},
	NavRecents:   {icon: kubai.History, color: studio.AccentViolet},
	NavAllMedia:  {icon: kubai.Layers, color: studio.AccentBlue},
	NavMovies:    {icon: kubai.Film, color: studio.AccentPink},
	NavSeries:    {icon: kubai.Clapperboard, color: studio.AccentOrange},
	NavVideos:    {icon: kubai.Play, color: studio.AccentCyan},
	NavFavorites: {icon: kubai.Sparkles, color: studio.AccentAmber},
	NavDownloads: {icon: kubai.Download, color: studio.AccentGreen},
}

var sourceIconSpecs = map[SourceKind]navIconSpec{
	SourceLocal:    {icon: kubai.Folder, color: studio.AccentOrange},
	SourceS3:       {icon: kubai.CloudUpload, color: studio.AccentAmber},
	SourceSMB:      {icon: kubai.Server, color: studio.AccentBlue},
	SourceWebDAV:   {icon: kubai.Globe, color: studio.AccentCyan},
	SourceNFS:      {icon: kubai.HardDrive, color: studio.AccentSlate},
	SourceSFTP:     {icon: kubai.Shield, color: studio.AccentGreen},
	SourceFTP:      {icon: kubai.Network, color: studio.AccentViolet},
	SourceJellyfin: {icon: kubai.Play, color: studio.AccentViolet},
	SourceEmby:     {icon: kubai.Play, color: studio.AccentGreen},
	SourcePlex:     {icon: kubai.Play, color: studio.AccentAmber},
	SourcePlugin:   {icon: kubai.Puzzle, color: studio.AccentPink},
}

func navLayeredIcon(navID string, size float32, hovered func() bool) ui.Element {
	spec, ok := navIconSpecs[navID]
	if !ok {
		spec = navIconSpecs[NavHome]
	}
	return studio.LayeredIconView(spec.icon(), spec.color, size, hovered)
}

func sourceLayeredIcon(kind SourceKind, size float32, hovered func() bool) ui.Element {
	spec, ok := sourceIconSpecs[kind]
	if !ok {
		spec = sourceIconSpecs[SourceLocal]
	}
	return studio.LayeredIconView(spec.icon(), spec.color, size, hovered)
}

func welcomeLineIcon(name string, size float32, stroke float64, colorFn func(dark bool) s.Color) ui.Element {
	var ic *line.Icon
	switch name {
	case "folder":
		ic = line.Folder()
	case "folder-open":
		ic = line.FolderOpen()
	case "globe":
		ic = line.Globe()
	case "link":
		ic = line.Link()
	case "settings":
		ic = line.Settings()
	case "plus":
		ic = line.Plus()
	case "play":
		ic = line.Play()
	case "pause":
		ic = line.Pause()
	case "download":
		ic = line.Download()
	case "trash":
		ic = line.Trash()
	case "x":
		ic = line.X()
	case "check":
		ic = line.Check()
	case "star":
		ic = line.Star()
	case "sparkles":
		ic = line.Sparkles()
	case "lock":
		ic = line.Pin()
	case "unlock":
		ic = line.PinOff()
	case "refresh":
		ic = line.RotateCw()
	case "search":
		ic = line.Search()
	case "chevron-left":
		ic = line.ChevronLeft()
	case "chevron-right":
		ic = line.ChevronRight()
	case "film":
		ic = line.Film()
	case "tv":
		ic = line.Monitor()
	case "video":
		ic = line.Video()
	case "music":
		ic = line.Music()
	case "subtitles":
		ic = line.Subtitles()
	case "server":
		ic = line.Server()
	case "hard-drive":
		ic = line.HardDrive()
	case "grid":
		ic = line.Layers()
	case "list":
		ic = line.AlignJustify()
	case "sliders":
		ic = line.Sliders()
	case "external":
		ic = line.ExternalLink()
	case "eye":
		ic = line.Eye()
	case "clock":
		ic = line.Clock()
	case "puzzle":
		ic = line.Puzzle()
	case "compass", "discover":
		ic = line.Sparkles()
	case "heart", "bookmark":
		ic = line.Bookmark()
	case "book", "book-open":
		ic = line.BookOpen()
	case "layers":
		ic = line.Layers()
	case "plug":
		ic = line.Plug()
	case "home":
		ic = line.AppWindow()
	case "history":
		ic = line.History()
	case "code", "file-code":
		ic = line.FileCode()
	case "share":
		ic = line.Share2()
	case "copy":
		ic = line.Copy()
	case "moon":
		ic = line.Moon()
	case "sun":
		ic = line.Sun()
	case "wifi":
		ic = line.Wifi()
	case "terminal":
		ic = line.Terminal()
	case "wrench":
		ic = line.Wrench()
	case "gauge":
		ic = line.Gauge()
	case "languages", "translate":
		ic = line.Languages()
	case "sync":
		ic = line.Sync()
	case "save":
		ic = line.Save()
	case "message-square", "chat":
		ic = line.MessageSquare()
	default:
		ic = line.Info()
	}
	return studio.LineIconView(ic, size, stroke, colorFn)
}

// welcomeFilledStarIcon renders a crisp vector-filled 5-point star using MyGo's Path painter.
func welcomeFilledStarIcon(size float32, colorFn func(dark bool) s.Color) ui.Element {
	return ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
		).
		Draw(func(p *ui.Painter, r ui.Rect) {
			dark := false
			if th := p.Theme(); th != nil {
				dark = th.Dark
			}
			c := s.Hex("#F59E0B")
			if colorFn != nil {
				c = colorFn(dark)
			}
			cx := r.X + r.W/2
			cy := r.Y + r.H/2
			outerR := float64(min(r.W, r.H)) * 0.46
			innerR := outerR * 0.42
			var star ui.Path
			for i := 0; i < 10; i++ {
				angle := -math.Pi/2 + float64(i)*math.Pi/5
				rad := outerR
				if i%2 == 1 {
					rad = innerR
				}
				x := cx + float32(math.Cos(angle)*rad)
				y := cy + float32(math.Sin(angle)*rad)
				if i == 0 {
					star.MoveTo(x, y)
				} else {
					star.LineTo(x, y)
				}
			}
			star.Close()
			p.FillPath(&star, c)
		})
}

// welcomeFilledPlayIcon renders a crisp vector-filled right-pointing play triangle.
func welcomeFilledPlayIcon(size float32, colorFn func(dark bool) s.Color) ui.Element {
	return ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
		).
		Draw(func(p *ui.Painter, r ui.Rect) {
			dark := false
			if th := p.Theme(); th != nil {
				dark = th.Dark
			}
			c := s.Hex("#FFFFFF")
			if colorFn != nil {
				c = colorFn(dark)
			}
			x0 := r.X + r.W*0.22
			x1 := r.X + r.W*0.86
			y0 := r.Y + r.H*0.14
			yMid := r.Y + r.H*0.50
			y1 := r.Y + r.H*0.86
			var tri ui.Path
			tri.MoveTo(x0, y0)
			tri.LineTo(x1, yMid)
			tri.LineTo(x0, y1)
			tri.Close()
			p.FillPath(&tri, c)
		})
}

// welcomeMoreDotsIcon renders three crisp horizontal dots (⋯) for overflow menus.
func welcomeMoreDotsIcon(size float32, colorFn func(dark bool) s.Color) ui.Element {
	return ui.Box().
		Role(ui.RoleNone).
		Style(
			s.Width(size),
			s.Height(size),
			s.NoShrink(true),
		).
		Draw(func(p *ui.Painter, r ui.Rect) {
			dark := false
			if th := p.Theme(); th != nil {
				dark = th.Dark
			}
			c := studio.MutedIconColor(dark)
			if colorFn != nil {
				c = colorFn(dark)
			}
			cx := r.X + r.W/2
			cy := r.Y + r.H/2
			dotR := r.W * 0.09
			gap := r.W * 0.29
			for _, x := range []float32{cx - gap, cx, cx + gap} {
				p.Fill(ui.Rect{X: x - dotR, Y: cy - dotR, W: dotR * 2, H: dotR * 2}, c, dotR)
			}
		})
}

func sourceKindBadgeLabel(kind SourceKind) string {
	switch kind {
	case SourceLocal:
		return "Local"
	case SourceS3:
		return "R2 / S3"
	case SourceSMB:
		return "SMB"
	case SourceWebDAV:
		return "WebDAV"
	case SourceNFS:
		return "NFS"
	case SourceSFTP:
		return "SFTP"
	case SourceFTP:
		return "FTP"
	case SourceJellyfin:
		return "Jellyfin"
	case SourceEmby:
		return "Emby"
	case SourcePlex:
		return "Plex"
	case SourcePlugin:
		return "Plugin"
	default:
		return string(kind)
	}
}

func platformDisplayName(platform string) string {
	p := strings.TrimSpace(platform)
	if p == "" {
		return ""
	}
	switch strings.ToLower(p) {
	case "youtube":
		return "YouTube"
	case "bilibili":
		return "Bilibili"
	case "xiaoyuzhou":
		return "Xiaoyuzhou"
	case "vimeo":
		return "Vimeo"
	case "twitch":
		return "Twitch"
	case "tiktok":
		return "TikTok"
	case "douyin":
		return "Douyin"
	case "web":
		return "Web"
	default:
		return strings.ToUpper(p[:1]) + p[1:]
	}
}
