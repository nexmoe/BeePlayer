package windows

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// SubChooseWindow offers controls for choosing and
// downloading online subtitle candidates into player.Core.
type SubChooseWindow struct {
	core     *player.Core
	registry *subtitle.Registry
	cfg      *config.Store
	destDir  string

	// Optional test/custom hook replacing registry.Get(providerID).Download(...)
	DownloadFunc func(ctx context.Context, c subtitle.Candidate) ([]subtitle.DownloadedFile, error)
	// Optional hook invoked for each saved subtitle file path (defaults to core.LoadExternalSubtitle).
	OnSubtitleLoaded func(path string)

	mu  sync.Mutex
	win *mygo.Window

	candidates  *ui.Signal[[]subtitle.Candidate]
	selectedIDs *ui.Set[string]
	downloading *ui.Signal[bool]
	statusMsg   *ui.Signal[string]
	poster      uiPoster
}

// NewSubChooseWindow creates an online subtitle chooser window controller.
func NewSubChooseWindow(core *player.Core, registry *subtitle.Registry, cfg *config.Store, destDir string) *SubChooseWindow {
	if destDir == "" {
		destDir = filepath.Join(os.TempDir(), "beeplayer-subtitles")
	}
	return &SubChooseWindow{
		core:        core,
		registry:    registry,
		cfg:         cfg,
		destDir:     destDir,
		candidates:  ui.NewSignalFunc([]subtitle.Candidate(nil), nil),
		selectedIDs: ui.NewSet[string](),
		downloading: ui.NewSignal(false),
		statusMsg:   ui.NewSignal(""),
	}
}

func candidateKey(c subtitle.Candidate) string {
	return c.ProviderID + ":" + c.ID
}

// SetCandidates replaces the list of displayed online subtitle search results.
func (w *SubChooseWindow) SetCandidates(list []subtitle.Candidate) {
	cloned := slices.Clone(list)
	w.poster.post(func() {
		w.candidates.Set(cloned)
		w.selectedIDs.Clear()
		w.statusMsg.Set("")
	})
}

// Candidates returns the current candidate slice.
func (w *SubChooseWindow) Candidates() []subtitle.Candidate {
	return slices.Clone(w.candidates.Peek())
}

// ToggleCandidate selects or deselects a candidate by key.
func (w *SubChooseWindow) ToggleCandidate(c subtitle.Candidate) {
	key := candidateKey(c)
	if w.selectedIDs.PeekHas(key) {
		w.selectedIDs.Delete(key)
	} else {
		w.selectedIDs.Add(key)
	}
}

// SelectedCandidates returns all currently checked candidates.
func (w *SubChooseWindow) SelectedCandidates() []subtitle.Candidate {
	list := w.candidates.Peek()
	out := make([]subtitle.Candidate, 0, len(list))
	for _, c := range list {
		if w.selectedIDs.PeekHas(candidateKey(c)) {
			out = append(out, c)
		}
	}
	return out
}

// DownloadSelected downloads all selected candidates, writes them to destDir, and auto-loads into core.
func (w *SubChooseWindow) DownloadSelected(ctx context.Context) ([]string, error) {
	chosen := w.SelectedCandidates()
	if len(chosen) == 0 {
		err := fmt.Errorf("%s", i18n.T("win.subChooser.selectAtLeastOne"))
		w.poster.post(func() { w.statusMsg.Set(err.Error()) })
		return nil, err
	}
	if err := os.MkdirAll(w.destDir, 0o755); err != nil {
		w.poster.post(func() { w.statusMsg.Set(err.Error()) })
		return nil, err
	}

	w.poster.post(func() {
		w.downloading.Set(true)
		w.statusMsg.Set(i18n.Tf("win.subChooser.downloadingCount", map[string]any{"count": len(chosen)}))
	})
	defer w.poster.post(func() { w.downloading.Set(false) })

	var loadedPaths []string
	for _, cand := range chosen {
		files, err := w.downloadCandidate(ctx, cand)
		if err != nil {
			w.poster.post(func() { w.statusMsg.Set(i18n.Tf("win.subChooser.downloadFailed", map[string]any{"err": err.Error()})) })
			return loadedPaths, err
		}
		for i, f := range files {
			name := filepath.Base(strings.TrimSpace(f.Name))
			if name == "" || name == "." || name == "/" {
				name = fmt.Sprintf("subtitle-%s-%d.srt", cand.ID, i+1)
			}
			dest := filepath.Join(w.destDir, name)
			if err := os.WriteFile(dest, f.Data, 0o644); err != nil {
				w.poster.post(func() { w.statusMsg.Set(i18n.Tf("win.subChooser.writeFailed", map[string]any{"err": err.Error()})) })
				return loadedPaths, err
			}
			loadedPaths = append(loadedPaths, dest)
			if w.OnSubtitleLoaded != nil {
				w.OnSubtitleLoaded(dest)
			}
			if w.core != nil {
				_ = w.core.LoadExternalSubtitle(dest)
			}
		}
	}
	w.poster.post(func() {
		w.statusMsg.Set(i18n.Tf("win.subChooser.loadedCount", map[string]any{"count": len(loadedPaths)}))
	})
	return loadedPaths, nil
}

func (w *SubChooseWindow) downloadCandidate(ctx context.Context, cand subtitle.Candidate) ([]subtitle.DownloadedFile, error) {
	if w.DownloadFunc != nil {
		return w.DownloadFunc(ctx, cand)
	}
	if w.registry == nil {
		return nil, fmt.Errorf("%s", i18n.T("win.subChooser.providerUnavailable"))
	}
	prov, ok := w.registry.Get(cand.ProviderID)
	if !ok {
		return nil, fmt.Errorf("%s", i18n.Tf("win.subChooser.providerMissing", map[string]any{"id": cand.ProviderID}))
	}
	return prov.Download(ctx, cand)
}

// Show creates (if needed) and focuses SubChooseWindow.
func (w *SubChooseWindow) Show() *mygo.Window {
	w.mu.Lock()
	if w.win != nil && !w.win.IsDestroyed() {
		win := w.win
		w.mu.Unlock()
		win.Show()
		win.Focus()
		return win
	}
	w.mu.Unlock()

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     i18n.T("win.subChooser.title"),
		Width:     620,
		Height:    420,
		MinWidth:  500,
		MinHeight: 320,
		StateKey:  "beeplayer.subchoose",
		Content:   ui.View(w.View),
	})
	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
	})
	return win
}

// Close closes the subtitle chooser window.
func (w *SubChooseWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

// IsOpen reports whether SubChooseWindow is open.
func (w *SubChooseWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil && !w.win.IsDestroyed()
}

// UpdateTitle updates the native Subtitle Chooser window title to match the active locale.
func (w *SubChooseWindow) UpdateTitle() {
	w.mu.Lock()
	win := w.win
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetTitle(i18n.T("win.subChooser.title"))
	}
}

// EmbeddedView returns a view closure suitable for mounting inside WelcomeWindow's
// single-window auxiliary sheet without creating a separate OS window.
func (w *SubChooseWindow) EmbeddedView(onClose func()) func() {
	return func() {
		w.renderView(onClose)
	}
}

// View builds the online subtitle results chooser UI.
func (w *SubChooseWindow) View() {
	w.renderView(nil)
}

func (w *SubChooseWindow) renderView(onClose func()) {
	w.poster.bind()
	p := resolvePalette(w.cfg)
	closeAction := w.Close
	if onClose != nil {
		closeAction = onClose
	}

	ui.Column().
		Style(s.Of(windowRootStyle(w.cfg), s.Padding(14), s.Gap(10))).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(i18n.T("win.subChooser.heading")).Style(s.Grow(1), s.FontSize(14), s.FontWeight(s.Semibold))
				ui.Button(i18n.T("win.subChooser.selectAll")).OnClick(func() {
					for _, c := range w.candidates.Peek() {
						w.selectedIDs.Add(candidateKey(c))
					}
				})
				ui.Button(i18n.T("win.subChooser.clearSelection")).OnClick(func() { w.selectedIDs.Clear() })
			})

			ui.Show(func() bool { return len(w.candidates.Get()) == 0 }, func() {
				emptystate.Render(emptystate.Config{
					Illustration: emptystate.SearchIllustration(),
					Title:        i18n.T("win.subChooser.empty"),
					Colors:       studio.EmptyStatePalette(windowStudioColors(w.cfg)),
					Compact:      true,
					FillHeight:   true,
				})
			}, func() {
				ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					ui.Dynamic(func() {
						list := w.candidates.Get()
						ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
							for _, item := range list {
								cand := item
								key := candidateKey(cand)
								checked := ui.NewSignal(w.selectedIDs.PeekHas(key))
								ui.Watch(func() bool { return w.selectedIDs.Has(key) }, func(v, _ bool) {
									checked.Set(v)
								})

								lang := subtitle.LanguageName(cand.Language)
								if lang == "" {
									lang = cand.Language
								}
								if lang == "" {
									lang = i18n.T("common.unknown")
								}
								meta := fmt.Sprintf("%s • %s • %s", lang, cand.ProviderID, i18n.Tf("win.subChooser.downloads", map[string]any{"count": cand.Downloads}))
								if cand.FPS > 0 {
									meta += fmt.Sprintf(" • %.2f fps", cand.FPS)
								}
								if cand.UploadDate != "" {
									meta += " • " + cand.UploadDate
								}

								ui.Row().
									Style(s.Of(
										s.Padding(8, 10),
										s.Radius(8),
										s.Background(p.SurfaceBg),
										s.BorderWidth(1),
										s.BorderColor(p.BorderSubtle),
										s.Align(s.Center),
										s.Gap(10),
									)).
									Children(func() {
										windowCheckbox(w.cfg, checked, "").Label(i18n.Tf("common.selectNamed", map[string]any{"name": cand.Name})).OnChange(func() {
											if checked.Peek() {
												w.selectedIDs.Add(key)
											} else {
												w.selectedIDs.Delete(key)
											}
										})
										ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
											ui.Text(cand.Name).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.SingleLine(true))
											ui.Text(meta).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.SingleLine(true))
										})
									})
							}
						})
					})
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(w.statusMsg.Get).Style(s.Grow(1), s.FontSize(11.5), s.TextColor(p.TextMuted), s.SingleLine(true))
				ui.Button(i18n.T("common.cancel")).OnClick(closeAction)
				ui.PrimaryButton(func() string {
					if w.downloading.Get() {
						return i18n.T("win.subChooser.downloading")
					}
					return i18n.Tf("win.subChooser.downloadBtn", map[string]any{"count": w.selectedIDs.Len()})
				}).Disabled(func() bool {
					return w.downloading.Get() || w.selectedIDs.Len() == 0
				}).OnClick(func() {
					go func() {
						_, _ = w.DownloadSelected(context.Background())
					}()
				})
			})
		})
}
