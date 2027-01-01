package settings

import (
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/platform"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const unifiedAssocIconStyle = "default"

// AssociationsPageState coordinates extension selection, custom types, open-dialog
// filters, and OS default-app registration for the Associations settings page.
type AssociationsPageState struct {
	w *SettingsWindow

	filterQuery       *ui.Signal[string]
	selectedExts      *ui.Signal[[]string]
	customExts        *ui.Signal[[]config.CustomFileAssociation]
	openDialogRaw     *ui.Signal[string]
	customExtInput    *ui.Signal[string]
	customDescInput   *ui.Signal[string]
	defaultStatus     *ui.Signal[map[string]bool]
	hasPendingChanges *ui.Signal[bool]
	applying          *ui.Signal[bool]

	statusMsg           *ui.Signal[string]
	statusTone          *ui.Signal[string] // "positive", "error", "info", "registered"
	awaitingDefaultApps bool

	statusLoaded atomic.Bool
	syncing      atomic.Bool
}

func associationSelection(cfg *config.Store) config.FileAssociationConfig {
	assoc := config.ReadFileAssociations(cfg)
	// On macOS an untouched selection would request a confirmation for
	// almost the entire catalog. Keep the separate Open dialog defaults.
	if runtime.GOOS == "darwin" && !cfg.HasOverride(config.KeyAssocExtensions) {
		assoc.Extensions = nil
	}
	return assoc
}

func newAssociationsPageState(w *SettingsWindow) *AssociationsPageState {
	assoc := associationSelection(w.deps.Config)
	as := &AssociationsPageState{
		w:                 w,
		filterQuery:       ui.NewSignal(""),
		selectedExts:      ui.NewSignalFunc(slices.Clone(assoc.Extensions), slices.Equal[[]string]),
		customExts:        ui.NewSignalFunc(slices.Clone(assoc.CustomExtensions), slices.Equal[[]config.CustomFileAssociation]),
		openDialogRaw:     ui.NewSignal(strings.Join(assoc.OpenDialogExtensions, ", ")),
		customExtInput:    ui.NewSignal(""),
		customDescInput:   ui.NewSignal(""),
		defaultStatus:     ui.NewSignalFunc(map[string]bool{}, maps.Equal[map[string]bool, map[string]bool]),
		hasPendingChanges: ui.NewSignal(false),
		applying:          ui.NewSignal(false),
		statusMsg:         ui.NewSignal(""),
		statusTone:        ui.NewSignal("info"),
	}
	if w.deps.Config != nil {
		for _, k := range []config.Key{
			config.KeyAssocExtensions,
			config.KeyAssocCustomExtensions,
			config.KeyAssocOpenDialogExtensions,
		} {
			_ = w.deps.Config.Subscribe(k, func(config.Key, any) {
				if as.syncing.Load() {
					return
				}
				as.reloadFromConfig()
			})
		}
	}
	return as
}

func (as *AssociationsPageState) reloadFromConfig() {
	assoc := associationSelection(as.w.deps.Config)
	as.selectedExts.Set(slices.Clone(assoc.Extensions))
	as.customExts.Set(slices.Clone(assoc.CustomExtensions))
	as.openDialogRaw.Set(strings.Join(assoc.OpenDialogExtensions, ", "))
}

func (as *AssociationsPageState) setStatus(msg, tone string) {
	as.statusTone.Set(tone)
	as.statusMsg.Set(msg)
	if strings.TrimSpace(msg) == "" {
		return
	}
	opts := studio.ToastOptions{
		ID:    "settings.associations.status",
		Title: msg,
	}
	switch tone {
	case "positive":
		opts.Tone = studio.ToastSuccess
	case "error":
		opts.Tone = studio.ToastError
	case "registered":
		opts.Tone = studio.ToastInfo
		opts.ActionLabel = i18n.T("welcome.defaultPlayer.windowsAction")
		opts.OnAction = func() { _ = as.OpenDefaultApps() }
	default:
		opts.Tone = studio.ToastInfo
	}
	as.w.showToast(opts)
}

// HasPendingChanges reports whether the user has modified extension selections
// since the last ApplyAssociations call.
func (as *AssociationsPageState) HasPendingChanges() bool {
	return as.hasPendingChanges.Peek()
}

// SelectedExtensions returns a sorted snapshot of the currently checked extensions.
func (as *AssociationsPageState) SelectedExtensions() []string {
	return slices.Clone(as.selectedExts.Peek())
}

// CustomExtensions returns a snapshot of user-defined custom file associations.
func (as *AssociationsPageState) CustomExtensions() []config.CustomFileAssociation {
	return slices.Clone(as.customExts.Peek())
}

// DefaultStatus returns a snapshot of the last queried OS default-handler map.
func (as *AssociationsPageState) DefaultStatus() map[string]bool {
	return maps.Clone(as.defaultStatus.Peek())
}

func (as *AssociationsPageState) allKnownExtensions(custom []config.CustomFileAssociation) []config.AssociationEntry {
	return config.AllKnownAssociationExtensions(custom)
}

func (as *AssociationsPageState) currentConfigSnapshot(selected []string, custom []config.CustomFileAssociation, openDialog []string) config.FileAssociationConfig {
	assoc := config.ReadFileAssociations(as.w.deps.Config)
	assoc.Extensions = slices.Clone(selected)
	assoc.CustomExtensions = slices.Clone(custom)
	assoc.OpenDialogExtensions = slices.Clone(openDialog)
	assoc.IconStyle = unifiedAssocIconStyle
	return assoc
}

func (as *AssociationsPageState) persist(selected []string, custom []config.CustomFileAssociation, openDialog []string) error {
	assoc := as.currentConfigSnapshot(selected, custom, openDialog)
	as.syncing.Store(true)
	err := config.WriteFileAssociations(as.w.deps.Config, assoc)
	as.syncing.Store(false)
	return err
}

func parseOpenDialogExtensions(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	})
	exts := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		norm, err := config.NormalizeExtension(p)
		if err != nil {
			return nil, err
		}
		exts = append(exts, norm)
	}
	slices.Sort(exts)
	return slices.Compact(exts), nil
}

func (as *AssociationsPageState) currentOpenDialogExtensions() []string {
	exts, err := parseOpenDialogExtensions(as.openDialogRaw.Peek())
	if err != nil {
		return config.ReadFileAssociations(as.w.deps.Config).OpenDialogExtensions
	}
	return exts
}

// ToggleExtension toggles a single extension in the active selection and persists changes.
func (as *AssociationsPageState) ToggleExtension(ext string) {
	norm, err := config.NormalizeExtension(ext)
	if err != nil {
		return
	}
	cur := slices.Clone(as.selectedExts.Peek())
	if idx := slices.Index(cur, norm); idx >= 0 {
		cur = slices.Delete(cur, idx, idx+1)
	} else {
		cur = append(cur, norm)
		slices.Sort(cur)
		cur = slices.Compact(cur)
	}
	as.selectedExts.Set(cur)
	as.hasPendingChanges.Set(true)
	_ = as.persist(cur, as.customExts.Peek(), as.currentOpenDialogExtensions())
}

func categoryExtensions(category string) []string {
	switch category {
	case "video":
		return model.VideoExtensions
	case "audio":
		return model.AudioExtensions
	case "subtitle":
		return model.SubtitleExtensions
	case "playlist":
		return model.PlaylistExtensions
	default:
		return nil
	}
}

func countPresent(selected, subset []string) int {
	n := 0
	for _, ext := range subset {
		if slices.Contains(selected, ext) {
			n++
		}
	}
	return n
}

func allPresent(selected, subset []string) bool {
	if len(subset) == 0 {
		return false
	}
	return countPresent(selected, subset) == len(subset)
}

// ToggleCategory selects all extensions in category if any are unchecked, or unselects them if all are checked.
func (as *AssociationsPageState) ToggleCategory(category string) {
	subset := categoryExtensions(category)
	if len(subset) == 0 {
		return
	}
	cur := slices.Clone(as.selectedExts.Peek())
	if allPresent(cur, subset) {
		cur = slices.DeleteFunc(cur, func(ext string) bool {
			return slices.Contains(subset, ext)
		})
	} else {
		cur = append(cur, subset...)
		slices.Sort(cur)
		cur = slices.Compact(cur)
	}
	as.selectedExts.Set(cur)
	as.hasPendingChanges.Set(true)
	_ = as.persist(cur, as.customExts.Peek(), as.currentOpenDialogExtensions())
}

// SelectAll selects every built-in and custom extension in the catalog.
func (as *AssociationsPageState) SelectAll() {
	entries := as.allKnownExtensions(as.customExts.Peek())
	all := make([]string, len(entries))
	for i, e := range entries {
		all[i] = e.Extension
	}
	as.selectedExts.Set(all)
	as.hasPendingChanges.Set(true)
	_ = as.persist(all, as.customExts.Peek(), as.currentOpenDialogExtensions())
}

// SelectNone clears all checked extensions in the UI selection.
func (as *AssociationsPageState) SelectNone() {
	as.selectedExts.Set([]string{})
	as.hasPendingChanges.Set(true)
	_ = as.persist(nil, as.customExts.Peek(), as.currentOpenDialogExtensions())
}

// RestoreDefaults restores the default built-in video, audio, and playlist selection.
func (as *AssociationsPageState) RestoreDefaults() {
	defaults := config.DefaultAssociatedExtensions()
	as.selectedExts.Set(defaults)
	as.hasPendingChanges.Set(true)
	if err := as.persist(defaults, as.customExts.Peek(), as.currentOpenDialogExtensions()); err != nil {
		as.setStatus(err.Error(), "error")
		return
	}
	as.setStatus(i18n.Tf("settings.associations.statusRestoredDefaults", map[string]any{"count": len(defaults)}), "info")
}

// AddCustomExtension validates, persists, and auto-checks a user-defined file extension.
func (as *AssociationsPageState) AddCustomExtension(rawExt, desc string) error {
	norm, err := config.NormalizeExtension(rawExt)
	if err != nil {
		as.setStatus(i18n.Tf("settings.associations.statusInvalidExt", map[string]any{"ext": strings.TrimSpace(rawExt)}), "error")
		return err
	}
	desc = strings.TrimSpace(desc)
	custom := slices.Clone(as.customExts.Peek())
	updated := false
	for i := range custom {
		if custom[i].Extension == norm {
			custom[i].Description = desc
			updated = true
			break
		}
	}
	if !updated {
		custom = append(custom, config.CustomFileAssociation{
			Extension:   norm,
			Description: desc,
		})
	}
	slices.SortStableFunc(custom, func(a, b config.CustomFileAssociation) int {
		return strings.Compare(a.Extension, b.Extension)
	})

	sel := slices.Clone(as.selectedExts.Peek())
	if !slices.Contains(sel, norm) {
		sel = append(sel, norm)
		slices.Sort(sel)
		sel = slices.Compact(sel)
	}

	if err := as.persist(sel, custom, as.currentOpenDialogExtensions()); err != nil {
		as.setStatus(err.Error(), "error")
		return err
	}
	as.customExts.Set(custom)
	as.selectedExts.Set(sel)
	as.hasPendingChanges.Set(true)
	as.customExtInput.Set("")
	as.customDescInput.Set("")
	as.setStatus(i18n.Tf("settings.associations.statusAddedCustom", map[string]any{"ext": norm}), "positive")
	return nil
}

// RemoveCustomExtension removes a custom extension and persists changes.
func (as *AssociationsPageState) RemoveCustomExtension(ext string) error {
	norm, err := config.NormalizeExtension(ext)
	if err != nil {
		return err
	}
	custom := slices.Clone(as.customExts.Peek())
	custom = slices.DeleteFunc(custom, func(e config.CustomFileAssociation) bool {
		return e.Extension == norm
	})
	sel := slices.Clone(as.selectedExts.Peek())
	// Uncheck the extension if it is not a built-in extension.
	isBuiltIn := slices.Contains(model.VideoExtensions, norm) ||
		slices.Contains(model.AudioExtensions, norm) ||
		slices.Contains(model.SubtitleExtensions, norm) ||
		slices.Contains(model.PlaylistExtensions, norm)
	if !isBuiltIn {
		sel = slices.DeleteFunc(sel, func(e string) bool { return e == norm })
	}
	if err := as.persist(sel, custom, as.currentOpenDialogExtensions()); err != nil {
		as.setStatus(err.Error(), "error")
		return err
	}
	as.customExts.Set(custom)
	as.selectedExts.Set(sel)
	as.hasPendingChanges.Set(true)
	as.setStatus(i18n.Tf("settings.associations.statusRemovedCustom", map[string]any{"ext": norm}), "info")
	return nil
}

// SaveOpenDialogFilter validates and persists the comma-separated Open dialog filter.
func (as *AssociationsPageState) SaveOpenDialogFilter() error {
	exts, err := parseOpenDialogExtensions(as.openDialogRaw.Peek())
	if err != nil {
		as.setStatus(err.Error(), "error")
		return err
	}
	if err := as.persist(as.selectedExts.Peek(), as.customExts.Peek(), exts); err != nil {
		as.setStatus(err.Error(), "error")
		return err
	}
	as.openDialogRaw.Set(strings.Join(exts, ", "))
	if len(exts) == 0 {
		as.setStatus(i18n.T("settings.associations.statusOpenDialogCleared"), "info")
	} else {
		as.setStatus(i18n.Tf("settings.associations.statusOpenDialogSaved", map[string]any{"count": len(exts)}), "positive")
	}
	return nil
}

// ResetOpenDialogFilter clears the Open file dialog extension filter.
func (as *AssociationsPageState) ResetOpenDialogFilter() error {
	as.openDialogRaw.Set("")
	if err := as.persist(as.selectedExts.Peek(), as.customExts.Peek(), nil); err != nil {
		as.setStatus(err.Error(), "error")
		return err
	}
	as.setStatus(i18n.T("settings.associations.statusOpenDialogReset"), "info")
	return nil
}

func (as *AssociationsPageState) queryDefaults(custom []config.CustomFileAssociation) map[string]bool {
	entries := as.allKnownExtensions(custom)
	all := make([]string, len(entries))
	for i, e := range entries {
		all[i] = e.Extension
	}
	return platform.QueryDefaultExtensions(as.w.deps.Extras, all)
}

// RefreshNow re-queries the operating system for which extensions currently default to BeePlayer.
func (as *AssociationsPageState) RefreshNow() {
	as.showRefreshedDefaults(as.queryDefaults(as.customExts.Peek()))
}

func (as *AssociationsPageState) showRefreshedDefaults(status map[string]bool) {
	as.statusLoaded.Store(true)
	as.defaultStatus.Set(status)
	active := 0
	for _, isDef := range status {
		if isDef {
			active++
		}
	}
	as.setStatus(i18n.Tf("settings.associations.statusRefreshed", map[string]any{"active": active, "total": len(status)}), "info")
}

// EnsureDefaultStatusLoaded performs a one-time background query of system default handlers when the app is ready.
func (as *AssociationsPageState) EnsureDefaultStatusLoaded() {
	if !as.statusLoaded.CompareAndSwap(false, true) {
		return
	}
	custom := as.CustomExtensions()
	go func() {
		status := as.queryDefaults(custom)
		as.w.postMain(func() {
			as.defaultStatus.Set(status)
		})
	}()
}

// ApplyAssociations persists current choices and applies file associations with the OS.
func (as *AssociationsPageState) ApplyAssociations() {
	if as.applying.Peek() {
		return
	}
	sel := slices.Clone(as.selectedExts.Peek())
	custom := slices.Clone(as.customExts.Peek())
	openExts := as.currentOpenDialogExtensions()
	if err := as.persist(sel, custom, openExts); err != nil {
		as.setStatus(err.Error(), "error")
		return
	}
	assoc := config.ReadFileAssociations(as.w.deps.Config)
	// Include only custom extension metadata for extensions currently checked so unchecked custom items are not registered.
	selectedCustom := make([]config.CustomFileAssociation, 0, len(custom))
	for _, c := range custom {
		if slices.Contains(sel, c.Extension) {
			selectedCustom = append(selectedCustom, c)
		}
	}
	req := platform.FileAssociationRequest{
		Extensions:        sel,
		CustomExtensions:  selectedCustom,
		IconStyle:         unifiedAssocIconStyle,
		FolderContextMenu: assoc.FolderContextMenu,
		ShowPlaylistMenu:  assoc.ShowPlaylistMenu,
		ShowPlayMenu:      assoc.ShowPlayMenu,
		AutoPlay:          assoc.AutoPlay,
	}
	as.applying.Set(true)
	as.setStatus(i18n.T("welcome.defaultPlayer.applying"), "info")
	go func() {
		err := platform.ApplyFileAssociations(as.w.deps.Extras, req)
		status := as.queryDefaults(custom)
		as.w.postMain(func() {
			as.applying.Set(false)
			as.statusLoaded.Store(true)
			as.defaultStatus.Set(status)
			switch {
			case errors.Is(err, platform.ErrAssociationCancelled):
				as.setStatus(i18n.T("settings.associations.statusStopped"), "info")
			case err != nil && !errors.Is(err, platform.ErrUserActionRequired):
				as.setStatus(err.Error(), "error")
			default:
				if slices.Equal(sel, as.selectedExts.Peek()) && slices.Equal(custom, as.customExts.Peek()) {
					as.hasPendingChanges.Set(false)
				}
				if runtime.GOOS == "windows" || errors.Is(err, platform.ErrUserActionRequired) {
					active := 0
					for _, ext := range sel {
						if status[ext] {
							active++
						}
					}
					if active < len(sel) {
						as.setStatus(i18n.Tf("settings.associations.statusRegistered", map[string]any{
							"active": active, "total": len(sel),
						}), "registered")
						return
					}
				}
				if len(sel) > 0 {
					_ = as.w.deps.Config.Set(config.KeyDismissDefaultPlayerPrompt, true)
				}
				as.setStatus(i18n.Tf("settings.associations.statusApplied", map[string]any{"count": len(sel)}), "positive")
			}
		})
	}()
}

// RebuildIconCache asks the OS to refresh file type icon caches.
func (as *AssociationsPageState) RebuildIconCache() error {
	if err := platform.RefreshFileIcons(as.w.deps.Extras); err != nil {
		as.setStatus(err.Error(), "error")
		return err
	}
	as.setStatus(i18n.T("settings.associations.statusIconCacheRefreshed"), "positive")
	return nil
}

// OpenDefaultApps opens the operating system's Default Apps settings pane.
func (as *AssociationsPageState) OpenDefaultApps() error {
	if err := platform.OpenDefaultAppsSettings(as.w.deps.Extras); err != nil {
		as.setStatus(err.Error(), "error")
		return err
	}
	as.awaitingDefaultApps = true
	as.setStatus(i18n.T("settings.associations.statusOpenedDefaultApps"), "info")
	return nil
}

func assocGhostActionStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Height(26),
		s.MinHeight(26),
		s.Padding(0, 8),
		s.Radius(6),
		s.BorderWidth(0),
		s.FontSize(12),
		s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(sc.textSecondary),
				s.Hover(s.Background(sc.hoverBg), s.TextColor(sc.textPrimary)),
				s.Pressed(s.Background(sc.pressedBg), s.TextColor(sc.textPrimary)),
			)
		}),
	)
}

func (w *SettingsWindow) buildPageAssociations() *Page {
	cfg := w.deps.Config
	as := w.assocState
	formatsDesc := i18n.T("settings.associations.formatsDesc")
	if runtime.GOOS == "darwin" {
		formatsDesc = i18n.T("settings.associations.macFormatsDesc")
	}

	return &Page{
		ID:              PageAssociations,
		Title:           i18n.T("settings.associations.title"),
		Icon:            "associations",
		Group:           i18n.T("settings.group.systemFiles"),
		ShowSubSections: false,
		Sections: []*Section{
			{
				ID:          sectionID(PageAssociations, "File Extensions"),
				Title:       i18n.T("settings.associations.sec.fileExtensions"),
				DesktopOnly: true,
				Items: []*Item{
					// Card 1: Self-contained Associated formats picker + anchored Apply footer
					CustomRow(i18n.T("settings.associations.formatsTitle"),
						formatsDesc,
						func(rc *renderCtx) { w.renderAssocFormatSelector(rc, as) },
						"file associations", "extensions", "formats", "video", "audio", "subtitles", "playlists", "default app", "apply",
					).WithIcon("file-code").WithFullWidth(),

					CardBreak(),

					// Card 2: Custom Extensions & Open Dialog Filter
					CustomRow(i18n.T("settings.associations.customTitle"),
						i18n.T("settings.associations.customDesc"),
						func(rc *renderCtx) { w.renderAssocCustomExtensions(rc, as) },
						"custom", "extension", "add", "remove", "rmvb",
					).WithIcon("plus").WithFullWidth(),
					ExpandableSection(i18n.T("settings.associations.openDialogTitle"),
						i18n.T("settings.associations.openDialogDesc"),
						false,
						[]*Item{
							CustomRow("", "", func(rc *renderCtx) {
								w.renderAssocOpenDialogFilter(rc, as)
							}, "open dialog", "filter", "extensions").WithFullWidth(),
						},
						"open dialog", "filter", "extensions",
					).WithIcon("folder-open"),

					CardBreak(),

					// Card 3: System & Maintenance
					ActionRow(i18n.T("settings.associations.defaultAppsTitle"),
						i18n.T("settings.associations.defaultAppsDesc"),
						i18n.T("settings.associations.openDefaultAppsBtn"),
						false,
						func() { _ = as.OpenDefaultApps() },
						"default apps", "system", "os", "handlers",
					).WithIcon("external-link"),
					InlineRow(i18n.T("settings.associations.iconCacheTitle"),
						i18n.T("settings.associations.iconCacheDesc"),
						func(rc *renderCtx) {
							ui.Button(i18n.T("settings.associations.refreshNow")).
								Style(kubaiSecondaryBtnStyle(rc.sc)).
								OnClick(func() { as.RefreshNow() })
							ui.Button(i18n.T("settings.associations.rebuildIconCache")).
								Style(kubaiSecondaryBtnStyle(rc.sc)).
								OnClick(func() { _ = as.RebuildIconCache() })
						},
						"refresh", "icon cache", "rebuild", "finder", "explorer",
					).WithIcon("layers"),
				},
			},
			{
				ID:          sectionID(PageAssociations, "Explorer & Context Menu"),
				Title:       i18n.T("settings.associations.sec.contextMenu"),
				DesktopOnly: true,
				Items: []*Item{
					SwitchRow(cfg, config.KeyAssocFolderContextMenu,
						i18n.T("settings.associations.folderContextMenu"),
						i18n.T("settings.associations.folderContextMenuDesc"),
						"context menu", "folder", "explorer", "finder",
					).WithIcon("folder-open"),
					SwitchRow(cfg, config.KeyAssocShowPlaylistMenu,
						i18n.T("settings.associations.showPlaylistMenu"),
						i18n.T("settings.associations.showPlaylistMenuDesc"),
						"context menu", "playlist", "add to playlist",
					).WithIcon("playlist"),
					SwitchRow(cfg, config.KeyAssocShowPlayMenu,
						i18n.T("settings.associations.showPlayMenu"),
						i18n.T("settings.associations.showPlayMenuDesc"),
						"context menu", "play", "play with beeplayer",
					).WithIcon("doc-play"),
				},
			},
			{
				ID:    sectionID(PageAssociations, "AutoPlay"),
				Title: i18n.T("settings.associations.sec.autoPlay"),
				Items: []*Item{
					SwitchRow(cfg, config.KeyAssocAutoPlayVideo,
						i18n.T("settings.associations.autoPlayVideo"), "",
						"autoplay", "video",
					).WithIcon("video"),
					SwitchRow(cfg, config.KeyAssocAutoPlayAudio,
						i18n.T("settings.associations.autoPlayAudio"), "",
						"autoplay", "audio",
					).WithIcon("audio"),
					SwitchRow(cfg, config.KeyAssocAutoPlayAudioCD,
						i18n.T("settings.associations.autoPlayAudioCD"), "",
						"autoplay", "cd", "disc",
					).WithIcon("music"),
					SwitchRow(cfg, config.KeyAssocAutoPlayVCD,
						i18n.T("settings.associations.autoPlayVCD"), "",
						"autoplay", "vcd", "disc",
					).WithIcon("layers"),
					SwitchRow(cfg, config.KeyAssocAutoPlaySVCD,
						i18n.T("settings.associations.autoPlaySVCD"), "",
						"autoplay", "svcd", "disc",
					).WithIcon("layers"),
					SwitchRow(cfg, config.KeyAssocAutoPlayDVD,
						i18n.T("settings.associations.autoPlayDVD"), "",
						"autoplay", "dvd", "disc",
					).WithIcon("video"),
					SwitchRow(cfg, config.KeyAssocAutoPlayBluRay,
						i18n.T("settings.associations.autoPlayBluRay"), "",
						"autoplay", "bluray", "blu-ray", "disc",
					).WithIcon("sparkles"),
				},
			},
		},
	}
}

func (w *SettingsWindow) renderAssocFormatSelector(rc *renderCtx, as *AssociationsPageState) {
	active := ui.Current().WindowActive()
	ui.Effect(func() {
		if active.Get() && as.awaitingDefaultApps {
			as.awaitingDefaultApps = false
			custom := as.CustomExtensions()
			go func() {
				status := as.queryDefaults(custom)
				as.w.postMain(func() { as.showRefreshedDefaults(status) })
			}()
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		// Top toolbar: Home-style borderless capsule filter input + quiet ghost actions
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			studio.PillSearchField(as.filterQuery, func() studio.Colors { return toStudioColors(rc.sc()) }, studio.PillSearchFieldOptions{
				Label:       i18n.T("settings.associations.filterLabel"),
				Placeholder: i18n.T("settings.associations.filterPlaceholder"),
				ClearLabel:  i18n.T("settings.clearSearch"),
				ExtraStyle:  s.Of(s.Grow(1), s.MinWidth(0)),
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
				ui.Button(i18n.T("settings.associations.selectAll")).
					Style(assocGhostActionStyle(rc.sc)).
					OnClick(func() { as.SelectAll() })
				ui.Button(i18n.T("common.clear")).
					Style(assocGhostActionStyle(rc.sc)).
					OnClick(func() { as.SelectNone() })
				ui.Button(i18n.T("settings.associations.defaultsBtn")).
					Style(assocGhostActionStyle(rc.sc)).
					OnClick(func() { as.RestoreDefaults() })
			})
		})

		// Category toggle strip with live counts and clear active / partial / off states
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
			categoryButtons := []struct {
				label    string
				category string
			}{
				{i18n.T("settings.associations.cat.video"), "video"},
				{i18n.T("settings.associations.cat.audio"), "audio"},
				{i18n.T("settings.associations.cat.subtitles"), "subtitle"},
				{i18n.T("settings.associations.cat.playlists"), "playlist"},
			}
			for _, cb := range categoryButtons {
				cat := cb.category
				lbl := cb.label
				subset := categoryExtensions(cat)
				total := len(subset)
				ui.ButtonBase().
					Label(i18n.Tf("common.selectNamed", map[string]any{"name": lbl})).
					OnClick(func() { as.ToggleCategory(cat) }).
					Style(
						s.Height(26),
						s.Padding(0, 9),
						s.Radius(999),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Gap(6),
						s.Cursor(s.CursorPointer),
						ui.Animate(settingsRowTransition),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							n := countPresent(as.selectedExts.Get(), subset)
							switch {
							case n == total && total > 0:
								return s.Of(
									s.Background(sc.brand.Alpha(0.11)),
									s.BorderColor(sc.brand.Alpha(0.32)),
									s.Hover(s.Background(sc.brand.Alpha(0.16))),
								)
							case n > 0:
								return s.Of(
									s.Background(sc.mutedBg),
									s.BorderColor(sc.raisedBorder),
									s.Hover(s.Background(sc.hoverBg)),
								)
							default:
								return s.Of(
									s.Background(s.Transparent),
									s.BorderColor(sc.cardBorder),
									s.Hover(s.Background(sc.hoverBg)),
								)
							}
						}),
					).Children(func() {
					// State indicator dot (full / partial / empty)
					ui.Box().Role(ui.RoleNone).Style(
						s.Width(6),
						s.Height(6),
						s.Radius(3),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							n := countPresent(as.selectedExts.Get(), subset)
							switch {
							case n == total && total > 0:
								return s.Background(sc.brand)
							case n > 0:
								return s.Background(sc.textSecondary)
							default:
								return s.Of(
									s.Background(s.Transparent),
									s.BorderWidth(1),
									s.BorderColor(sc.textMuted),
								)
							}
						}),
					)
					ui.Text(func() string {
						n := countPresent(as.selectedExts.Get(), subset)
						return fmt.Sprintf("%s (%d/%d)", lbl, n, total)
					}).Role(ui.RoleNone).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							n := countPresent(as.selectedExts.Get(), subset)
							switch {
							case n > 0:
								return s.TextColor(sc.textPrimary)
							default:
								return s.TextColor(sc.textSecondary)
							}
						}),
					)
				})
			}
		})

		// Calm recessed surface well (no heavy outer border, no screaming blue chip borders)
		ui.Box().Style(
			s.Width(s.Fill),
			s.Radius(10),
			s.Padding(8),
			s.Dynamic(func() s.Attr {
				return s.Background(rc.sc().wellBg)
			}),
		).Children(func() {
			ui.ScrollView().Label(i18n.T("settings.associations.extensionListLabel")).Style(
				s.Width(s.Fill),
				s.MinHeight(0),
				s.MaxHeight(248),
			).Children(func() {
				ui.Dynamic(func() {
					query := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(as.filterQuery.Get(), ".")))
					entries := as.allKnownExtensions(as.customExts.Get())
					var filtered []config.AssociationEntry
					for _, e := range entries {
						if query == "" ||
							strings.Contains(e.Extension, query) ||
							strings.Contains(strings.ToLower(e.Category), query) ||
							strings.Contains(strings.ToLower(e.Description), query) {
							filtered = append(filtered, e)
						}
					}
					if len(filtered) == 0 {
						emptystate.Render(emptystate.Config{
							Illustration: emptystate.SearchIllustration(),
							Title:        i18n.T("settings.associations.noMatching"),
							Colors:       settingsEmptyStatePalette(rc.sc),
							Compact:      true,
						})
						return
					}

					const cols = 4
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						for rowStart := 0; rowStart < len(filtered); rowStart += cols {
							rowEnd := min(rowStart+cols, len(filtered))
							ui.Row().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
								for i := rowStart; i < rowStart+cols; i++ {
									if i >= rowEnd {
										ui.Box().Role(ui.RoleNone).Style(s.Grow(1), s.MinWidth(0), s.Height(30))
										continue
									}
									ext := filtered[i].Extension
									ui.ButtonBase().
										Role(ui.RoleCheckBox).
										Label("."+ext).
										OnClick(func() { as.ToggleExtension(ext) }).
										Style(
											s.Grow(1),
											s.MinWidth(0),
											s.Height(30),
											s.Padding(0, 8),
											s.Radius(7),
											s.Align(s.Center),
											s.Gap(7),
											s.Cursor(s.CursorPointer),
											ui.Animate(settingsRowTransition),
											s.Dynamic(func() s.Attr {
												sc := rc.sc()
												if slices.Contains(as.selectedExts.Get(), ext) {
													return s.Of(
														s.Background(sc.cardBg),
														s.Hover(s.Background(sc.raisedHover)),
													)
												}
												return s.Of(
													s.Background(s.Transparent),
													s.Hover(s.Background(sc.hoverBg)),
												)
											}),
										).Children(func() {
										// Crisp checkbox
										ui.Box().
											Role(ui.RoleNone).
											Style(
												s.Width(14),
												s.Height(14),
												s.Radius(4),
												s.BorderWidth(1),
												s.Align(s.Center),
												s.Justify(s.Center),
												s.NoShrink(true),
												s.Dynamic(func() s.Attr {
													sc := rc.sc()
													if slices.Contains(as.selectedExts.Get(), ext) {
														return s.Of(
															s.Background(sc.primaryBg),
															s.BorderColor(sc.primaryBg),
														)
													}
													return s.Of(
														s.Background(sc.cardBg),
														s.BorderColor(sc.raisedBorder),
													)
												}),
											).Children(func() {
											ui.Show(func() bool {
												return slices.Contains(as.selectedExts.Get(), ext)
											}, func() {
												kubaiLineIconView("check", 9.5, 2.4, func(dark bool) s.Color {
													if dark {
														return kubaiDarkColors.primaryText
													}
													return kubaiLightColors.primaryText
												})
											})
										})

										// Extension label
										ui.Text("."+ext).Role(ui.RoleNone).Style(
											s.Grow(1),
											s.MinWidth(0),
											s.FontSize(12),
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.SingleLine(true),
											s.Dynamic(func() s.Attr {
												sc := rc.sc()
												if slices.Contains(as.selectedExts.Get(), ext) {
													return s.TextColor(sc.textPrimary)
												}
												return s.TextColor(sc.textSecondary)
											}),
										)

										// Subtle green dot when currently OS-default
										ui.Show(func() bool {
											return as.defaultStatus.Get()[ext]
										}, func() {
											ui.Box().
												Role(ui.RoleNone).
												Label("Default indicator ."+ext).
												Tooltip(i18n.T("settings.associations.currentlySystemDefault")).
												Style(
													s.Width(6),
													s.Height(6),
													s.Radius(3),
													s.NoShrink(true),
													s.Dynamic(func() s.Attr {
														return s.Background(rc.sc().positive)
													}),
												)
										})
									})
								}
							})
						}
					})
				})
			})
		})

		// Anchored Action Footer right inside Card 1 (always visible without scrolling)
		ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
			return s.Background(rc.sc().hairline)
		}))

		ui.Row().
			Label("Associations Action Footer").
			Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(10),
				s.Padding(2, 0, 0, 0),
			).Children(func() {
			// Left status + self-documenting System default legend
			ui.Row().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Wrap(true),
				s.Gap(10),
			).Children(func() {
				ui.Show(func() bool { return as.hasPendingChanges.Get() }, func() {
					ui.Badge(func() string {
						return i18n.Tf("settings.associations.unsavedChanges", map[string]any{"count": len(as.selectedExts.Get())})
					}).Label("Pending Associations Changes").Style(
						s.Height(22),
						s.Padding(0, 8),
						s.Radius(999),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.FontSize(11.5),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(
								s.Background(sc.warning.Alpha(0.14)),
								s.TextColor(sc.warning),
							)
						}),
					)
				})

				ui.Show(func() bool { return !as.hasPendingChanges.Get() }, func() {
					ui.Text(func() string {
						all := as.allKnownExtensions(as.customExts.Get())
						sel := as.selectedExts.Get()
						return i18n.Tf("settings.associations.selectedCount", map[string]any{"selected": len(sel), "total": len(all)})
					}).Label("Selected Extensions Count").Style(
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
					)
				})

				// Legend: green dot = System default
				ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
					ui.Box().Role(ui.RoleNone).Style(
						s.Width(6),
						s.Height(6),
						s.Radius(3),
						s.NoShrink(true),
						s.Dynamic(func() s.Attr { return s.Background(rc.sc().positive) }),
					)
					ui.Text(i18n.T("settings.associations.systemDefault")).Style(
						s.FontSize(11.5),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
					)
				})
			})

			// Right primary CTA
			ui.PrimaryButton(i18n.T("settings.associations.applyBtn")).
				Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
				Disabled(func() bool {
					return as.applying.Get() || (runtime.GOOS == "darwin" && len(as.selectedExts.Get()) == 0)
				}).
				OnClick(as.ApplyAssociations)
		})
	})
}

func (w *SettingsWindow) renderAssocCustomExtensions(rc *renderCtx, as *AssociationsPageState) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		customRowStyle := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Gap(8)}
		descMinW := float32(0)
		if rc.isCompact() {
			customRowStyle = append(customRowStyle, s.Wrap(true))
			descMinW = 120
		}
		ui.Row().Style(customRowStyle...).Children(func() {
			ui.TextInput(as.customExtInput).
				Placeholder(".rmvb").
				Label(i18n.T("settings.associations.customExtLabel")).
				Style(s.Width(116), s.NoShrink(true), kubaiInputStyle(rc.sc))
			ui.TextInput(as.customDescInput).
				Placeholder(i18n.T("settings.associations.customDescPlaceholder")).
				Label(i18n.T("settings.associations.customDescLabel")).
				Style(s.Grow(1), s.MinWidth(descMinW), kubaiInputStyle(rc.sc))
			ui.Button(i18n.T("common.add")).
				Label(i18n.T("settings.associations.addCustomLabel")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				OnClick(func() {
					_ = as.AddCustomExtension(as.customExtInput.Peek(), as.customDescInput.Peek())
				})
		})

		ui.Dynamic(func() {
			custom := as.customExts.Get()
			if len(custom) == 0 {
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				for _, entry := range custom {
					ext := entry.Extension
					desc := entry.Description
					ui.Row().Style(
						s.Height(28),
						s.Padding(0, 6, 0, 10),
						s.Radius(999),
						s.BorderWidth(1),
						s.Align(s.Center),
						s.Gap(6),
						s.Dynamic(func() s.Attr {
							sc := rc.sc()
							return s.Of(
								s.Background(sc.tileSurface),
								s.BorderColor(sc.cardBorder),
							)
						}),
					).Children(func() {
						ui.Text("."+ext).Style(
							s.FontSize(12),
							s.FontWeight(s.Semibold),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
						)
						if desc != "" {
							ui.Text(desc).Style(
								s.FontSize(11.5),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
						}
						removeLabel := i18n.Tf("settings.associations.removeExt", map[string]any{"ext": ext})
						ui.ButtonBase().
							Label(removeLabel).
							Tooltip(removeLabel).
							OnClick(func() {
								_ = as.RemoveCustomExtension(ext)
							}).
							Style(
								s.Width(18),
								s.Height(18),
								s.Radius(9),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									return s.Hover(s.Background(rc.sc().hoverBg))
								}),
							).Children(func() {
							kubaiLineIconView("x", 11, 1.9, kubaiMutedIconColor)
						})
					})
				}
			})
		})
	})
}

func (w *SettingsWindow) renderAssocOpenDialogFilter(rc *renderCtx, as *AssociationsPageState) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(8),
		s.Padding(0, 0, 0, settingsCardIconBoxSize+settingsCardIconGap),
	).Children(func() {
		ui.TextInput(as.openDialogRaw).
			Placeholder(i18n.T("settings.associations.openDialogPlaceholder")).
			Label(i18n.T("settings.associations.openDialogLabel")).
			Style(s.Grow(1), s.MinWidth(0), kubaiInputStyle(rc.sc))
		ui.Button(i18n.T("common.save")).
			Label(i18n.T("settings.associations.saveOpenDialogLabel")).
			Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
			OnClick(func() { _ = as.SaveOpenDialogFilter() })
		ui.Button(i18n.T("common.reset")).
			Label(i18n.T("settings.associations.resetOpenDialogLabel")).
			Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
			OnClick(func() { _ = as.ResetOpenDialogFilter() })
	})
}
