package windows

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
	"github.com/nexmoe/BeePlayer/internal/ui/theme"
)

// uiPoster safely dispatches callbacks onto the mounted MyGo view's UI thread,
// or runs them inline when running outside a mounted view (e.g., headless unit tests).
type uiPoster struct {
	mu sync.RWMutex
	fn func(func())
}

func (p *uiPoster) bind() {
	ctx := ui.Current()
	if ctx == nil {
		return
	}
	p.mu.Lock()
	p.fn = ctx.Post
	p.mu.Unlock()
	ui.OnCleanup(func() {
		p.mu.Lock()
		p.fn = nil
		p.mu.Unlock()
	})
}

func (p *uiPoster) post(fn func()) {
	p.mu.RLock()
	post := p.fn
	p.mu.RUnlock()
	if post != nil {
		post(fn)
		return
	}
	fn()
}

func readThemePref(cfg *config.Store) config.Theme {
	if cfg == nil {
		return config.ThemeDark
	}
	return config.Theme(cfg.Int(config.KeyThemeMaterial))
}

func resolveDarkMode(pref config.Theme, systemDark bool) bool {
	switch pref {
	case config.ThemeLight:
		return false
	case config.ThemeSystem:
		return systemDark
	default:
		return true
	}
}

func windowButtonsTheme(pref config.Theme) mygo.ThemeSource {
	switch pref {
	case config.ThemeLight:
		return mygo.ThemeLight
	case config.ThemeSystem:
		return mygo.ThemeSystem
	default:
		return mygo.ThemeDark
	}
}

// watchThemePref mirrors config.KeyThemeMaterial into a reactive signal for a mounted window view.
func watchThemePref(cfg *config.Store, poster *uiPoster) *ui.Signal[config.Theme] {
	sig := ui.NewSignal(readThemePref(cfg))
	if cfg == nil {
		return sig
	}
	var disposed atomic.Bool
	unsub := cfg.Subscribe(config.KeyThemeMaterial, func(config.Key, any) {
		next := readThemePref(cfg)
		poster.post(func() {
			if !disposed.Load() {
				sig.Set(next)
			}
		})
	})
	ui.OnCleanup(func() {
		disposed.Store(true)
		unsub()
	})
	return sig
}

func resolvePalette(cfg *config.Store) theme.Palette {
	pref := config.ThemeDark
	if cfg != nil {
		pref = config.Theme(cfg.Int(config.KeyThemeMaterial))
	}
	systemDark := true
	if ctx := ui.Current(); ctx != nil {
		systemDark = ui.Untrack(func() bool { return ctx.Theme().Dark })
	}
	return theme.ResolvePalette(pref, systemDark)
}

func windowStudioColors(cfg *config.Store) func() studio.Colors {
	return func() studio.Colors {
		pref := config.ThemeDark
		if cfg != nil {
			pref = config.Theme(cfg.Int(config.KeyThemeMaterial))
		}
		systemDark := true
		if ctx := ui.Current(); ctx != nil {
			systemDark = ctx.Theme().Dark
		}
		return studio.ResolveColors(pref, systemDark)
	}
}

func windowSelect[V ui.ListValue[string]](cfg *config.Store, selected *ui.Signal[string], options V) *studio.SelectElement {
	return studio.Select(selected, options, windowStudioColors(cfg))
}

func windowSelectNamed[V ui.ListValue[string]](cfg *config.Store, selected *ui.Signal[string], options V, name func(string) string) *studio.SelectElement {
	return studio.SelectNamed(selected, options, name, windowStudioColors(cfg))
}

func windowCheckbox(cfg *config.Store, checked *ui.Signal[bool], label string) ui.Element {
	return studio.Checkbox(checked, label, windowStudioColors(cfg))
}

func windowSegmented(cfg *config.Store, selected *ui.Signal[int], labels ...string) *studio.SegmentedElement {
	return studio.Segmented(selected, labels, windowStudioColors(cfg))
}

func windowSearchInput(cfg *config.Store, value *ui.Signal[string]) *ui.TextInputElement {
	return studio.SearchInput(value, windowStudioColors(cfg))
}

func windowRootStyle(cfg *config.Store) s.Attr {
	return s.Dynamic(func() s.Attr {
		pref := config.ThemeDark
		if cfg != nil {
			pref = config.Theme(cfg.Int(config.KeyThemeMaterial))
		}
		systemDark := true
		if ctx := ui.Current(); ctx != nil {
			systemDark = ctx.Theme().Dark
		}
		p := theme.ResolvePalette(pref, systemDark)
		return s.Of(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(p.WindowBg),
			s.TextColor(p.TextPrimary),
			s.Align(s.Stretch),
		)
	})
}

func cardStyle(p theme.Palette) s.Attr {
	return s.Of(
		s.Padding(12),
		s.Gap(8),
		s.Radius(10),
		s.Background(p.SurfaceBg),
		s.BorderWidth(1),
		s.BorderColor(p.BorderSubtle),
		s.Align(s.Stretch),
	)
}

func kvRow(label string, value any) {
	ui.Row().Style(s.Align(s.Center), s.Gap(12), s.Padding(3, 0)).Children(func() {
		ui.Text(label).Style(s.Width(130), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		switch v := value.(type) {
		case string:
			ui.Text(v).Style(s.Grow(1), s.FontSize(12.5), s.SingleLine(true))
		case func() string:
			ui.Text(v).Style(s.Grow(1), s.FontSize(12.5), s.SingleLine(true))
		default:
			ui.Text(fmt.Sprint(v)).Style(s.Grow(1), s.FontSize(12.5), s.SingleLine(true))
		}
	})
}

func formatBytes(b int64) string {
	if b <= 0 {
		return "—"
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func formatBitrate(bps int64) string {
	if bps <= 0 {
		return "—"
	}
	if bps >= 1_000_000 {
		return fmt.Sprintf("%.2f Mbps", float64(bps)/1_000_000)
	}
	return fmt.Sprintf("%.0f kbps", float64(bps)/1_000)
}
