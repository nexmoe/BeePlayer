package settings

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

const (
	defaultMaxCollectionItems = 55

	collectionPresentationRanking = "ranking"
	collectionPresentationShelf   = "shelf"
)

var defaultCollectionIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][\w-]{0,59}$`)

type pluginCollectionItem struct {
	Collection   string `json:"collection"`
	Label        string `json:"label"`
	ID           string `json:"id,omitempty"`
	Presentation string `json:"presentation,omitempty"`
	Default      bool   `json:"default,omitempty"`
}

type collectionListSpec struct {
	presets         []pluginCollectionItem
	defaultKey      string
	defaultText     string
	localizedLabels map[string]string
	presentations   []string
	maxItems        int
	idPattern       *regexp.Regexp
	linkPattern     *regexp.Regexp
	allowCustom     bool
	addLabel        string
	customLabel     string
	linkPlaceholder string
	namePlaceholder string
	linkError       string
}

func resolveCollectionListSpec(plug *plugin.ManagedPlugin, item plugin.SettingsItem, loc string) collectionListSpec {
	tr := func(key string, args ...map[string]any) string {
		return i18n.In(loc, "settings.collection."+key, args...)
	}
	text := func(raw, fallback string) string {
		if plug != nil && strings.TrimSpace(raw) != "" {
			if out := strings.TrimSpace(plug.Text(loc, raw)); out != "" {
				return out
			}
		}
		return fallback
	}

	spec := collectionListSpec{
		presentations:   []string{collectionPresentationRanking, collectionPresentationShelf},
		maxItems:        defaultMaxCollectionItems,
		idPattern:       defaultCollectionIDPattern,
		addLabel:        tr("add"),
		customLabel:     tr("custom"),
		linkPlaceholder: tr("link"),
		namePlaceholder: tr("name"),
		linkError:       tr("linkError"),
	}

	cfg := item.CollectionList
	if cfg == nil {
		return spec
	}
	if key, ok := item.Default.(string); ok && strings.HasPrefix(key, "$t:") && plug != nil {
		spec.defaultKey, spec.defaultText = key, plug.Text(loc, key)
	}
	if cfg.MaxItems > 0 {
		spec.maxItems = cfg.MaxItems
	}
	if len(cfg.Presentations) > 0 {
		var valid []string
		for _, p := range cfg.Presentations {
			p = strings.TrimSpace(p)
			if p != "" && !slices.Contains(valid, p) {
				valid = append(valid, p)
			}
		}
		if len(valid) > 0 {
			spec.presentations = valid
		}
	}
	if cfg.IDPattern != "" {
		if re, err := regexp.Compile(cfg.IDPattern); err == nil {
			spec.idPattern = re
		}
	}
	if cfg.LinkPattern != "" {
		if re, err := regexp.Compile(cfg.LinkPattern); err == nil && re.NumSubexp() >= 1 {
			spec.linkPattern = re
		}
	}
	spec.allowCustom = cfg.AllowCustom || spec.linkPattern != nil
	spec.addLabel = text(cfg.AddLabel, spec.addLabel)
	spec.customLabel = text(cfg.CustomLabel, spec.customLabel)
	spec.linkPlaceholder = text(cfg.LinkPlaceholder, spec.linkPlaceholder)
	spec.namePlaceholder = text(cfg.NamePlaceholder, spec.namePlaceholder)
	spec.linkError = text(cfg.LinkError, spec.linkError)

	var presets []pluginCollectionItem
	if len(cfg.Presets) > 0 {
		presets = make([]pluginCollectionItem, 0, len(cfg.Presets))
		for _, p := range cfg.Presets {
			presets = append(presets, pluginCollectionItem{
				Collection:   p.Collection,
				Label:        p.Label,
				ID:           p.ID,
				Presentation: p.Presentation,
				Default:      p.Default,
			})
		}
	} else if plug != nil && cfg.PresetsKey != "" && plug.Manifest.PreferenceDefaults != nil {
		if rawVal := plug.Manifest.PreferenceDefaults[cfg.PresetsKey]; rawVal != nil {
			if raw, err := json.Marshal(rawVal); err == nil {
				var loaded []pluginCollectionItem
				if json.Unmarshal(raw, &loaded) == nil {
					presets = loaded
				}
			}
		}
	}
	spec.localizedLabels = make(map[string]string)
	for i, p := range presets {
		presets[i].Label = text(p.Label, p.Collection)
		if strings.HasPrefix(p.Label, "$t:") {
			spec.localizedLabels[p.Collection] = presets[i].Label
		}
	}
	spec.presets = presets
	return spec
}

func (sp collectionListSpec) defaultPresentation() string {
	if len(sp.presentations) > 0 {
		return sp.presentations[0]
	}
	return collectionPresentationRanking
}

func (sp collectionListSpec) validPresentation(v string) bool {
	return slices.Contains(sp.presentations, v)
}

func (sp collectionListSpec) effectivePresentation(c pluginCollectionItem) string {
	if sp.validPresentation(c.Presentation) {
		return c.Presentation
	}
	return sp.defaultPresentation()
}

func (sp collectionListSpec) parseSource(input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	if sp.linkPattern != nil {
		if match := sp.linkPattern.FindStringSubmatch(input); len(match) >= 2 {
			input = match[1]
		}
	}
	if sp.idPattern != nil && sp.idPattern.MatchString(input) {
		return input
	}
	return ""
}

func validCollectionLabel(label string) bool {
	return label != "" && utf8.RuneCountInString(label) <= 64 && strings.IndexFunc(label, unicode.IsControl) == -1
}

func parseCollectionList(text string, spec collectionListSpec) []pluginCollectionItem {
	rows := make([]pluginCollectionItem, 0)
	seen := make(map[string]bool)
	for rawLine := range strings.SplitSeq(text, "\n") {
		if len(rows) >= spec.maxItems {
			break
		}
		line := strings.TrimSuffix(rawLine, "\r")
		parts := strings.Split(line, "|")
		source := spec.parseSource(parts[0])
		if source == "" || seen[source] {
			continue
		}

		var (
			preset    pluginCollectionItem
			hasPreset bool
		)
		if idx := slices.IndexFunc(spec.presets, func(row pluginCollectionItem) bool {
			return row.Collection == source
		}); idx >= 0 {
			preset = spec.presets[idx]
			hasPreset = true
		}

		id := "col-" + source
		if hasPreset && preset.ID != "" {
			id = preset.ID
		}
		presentation := spec.defaultPresentation()
		if hasPreset {
			presentation = spec.effectivePresentation(preset)
		}

		rest := parts[1:]
		labelParts := rest
		if len(rest) >= 2 {
			candidate := strings.TrimSpace(rest[len(rest)-1])
			if spec.validPresentation(candidate) {
				presentation = candidate
				labelParts = rest[:len(rest)-1]
			}
		}
		label := strings.TrimSpace(strings.Join(labelParts, "|"))
		if label == "" {
			if hasPreset && preset.Label != "" {
				label = preset.Label
			} else {
				label = source
			}
		}
		if !validCollectionLabel(label) {
			continue
		}
		rows = append(rows, pluginCollectionItem{
			Collection:   source,
			Label:        label,
			ID:           id,
			Presentation: presentation,
		})
		seen[source] = true
	}
	return rows
}

func serializeCollectionList(rows []pluginCollectionItem, spec collectionListSpec) string {
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		// An empty name inherits the preset in the current locale. Do not
		// freeze translated labels just because the user changed the order.
		label := row.Label
		if spec.localizedLabels[row.Collection] == label {
			label = ""
		}
		lines = append(lines, row.Collection+" | "+label+" | "+spec.effectivePresentation(row))
	}
	return strings.Join(lines, "\n")
}

func normalizeCollectionRow(row pluginCollectionItem, spec collectionListSpec) pluginCollectionItem {
	row.Presentation = spec.effectivePresentation(row)
	if row.ID == "" {
		row.ID = "col-" + row.Collection
	}
	return row
}

func initialCollectionList(prefs map[string]any, key string, spec collectionListSpec) []pluginCollectionItem {
	if text, ok := prefs[key].(string); ok {
		if spec.defaultKey != "" && text == spec.defaultKey {
			text = spec.defaultText
		}
		return parseCollectionList(text, spec)
	}
	if spec.defaultKey != "" {
		return parseCollectionList(spec.defaultText, spec)
	}
	rows := make([]pluginCollectionItem, 0, len(spec.presets))
	for _, row := range spec.presets {
		if row.Default {
			rows = append(rows, normalizeCollectionRow(row, spec))
		}
	}
	if len(rows) > 0 {
		return rows
	}
	limit := min(5, len(spec.presets))
	for _, row := range spec.presets[:limit] {
		rows = append(rows, normalizeCollectionRow(row, spec))
	}
	return rows
}

func collectionPresentationLabel(pres, loc string) string {
	switch pres {
	case collectionPresentationRanking:
		return i18n.In(loc, "settings.collection.ranking")
	case collectionPresentationShelf:
		return i18n.In(loc, "settings.collection.shelf")
	default:
		return pres
	}
}

func collectionStylePlatterStyle(colors func() kubaiColors) s.Attr {
	return s.Of(
		s.Padding(2),
		s.Gap(2),
		s.Radius(9999),
		s.NoShrink(true),
		s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if colors().dark {
				return s.Background(s.RGBA(255, 255, 255, 0.08))
			}
			return s.Background(s.RGBA(15, 23, 42, 0.06))
		}),
	)
}

func collectionStyleSegmentStyle(colors func() kubaiColors, active bool) s.Attr {
	return s.Of(
		s.Height(24),
		s.MinHeight(24),
		s.Padding(0, 10),
		s.Radius(9999),
		s.BorderWidth(0),
		s.FontSize(11.5),
		s.Cursor(s.CursorPointer),
		ui.Animate(settingsRowTransition),
		s.Dynamic(func() s.Attr {
			sc := colors()
			if active {
				return s.Of(
					s.Background(sc.primaryBg),
					s.TextColor(sc.primaryText),
					s.FontWeight(s.Semibold),
				)
			}
			hovBg := s.RGBA(0, 0, 0, 0.05)
			if sc.dark {
				hovBg = s.RGBA(255, 255, 255, 0.07)
			}
			return s.Of(
				s.Background(s.Transparent),
				s.TextColor(sc.textSecondary),
				s.FontWeight(s.Medium),
				s.Hover(s.TextColor(sc.textPrimary), s.Background(hovBg)),
			)
		}),
	)
}

func (w *SettingsWindow) renderPluginCollectionList(rc *renderCtx, plug *plugin.ManagedPlugin, item plugin.SettingsItem, loc string) {
	tr := func(key string, args ...map[string]any) string {
		return i18n.In(loc, "settings.collection."+key, args...)
	}
	spec := resolveCollectionListSpec(plug, item, loc)

	// The plugin may initialize preferences after the settings cache has loaded.
	prefs := w.pluginPrefs.Snapshot(plug)
	if raw, err := os.ReadFile(w.pluginPrefs.prefsPath(plug)); err == nil {
		_ = json.Unmarshal(raw, &prefs)
	}
	initial := initialCollectionList(prefs, item.Key, spec)
	rows := ui.NewSignal(&initial)
	dispatch := uiDispatcher()
	ui.OnCleanup(w.pluginPrefs.Subscribe(plug.Manifest.Identifier, item.Key, func() {
		dispatch(func() {
			updated := initialCollectionList(w.pluginPrefs.Snapshot(plug), item.Key, spec)
			rows.Set(&updated)
		})
	}))
	addOpen := ui.NewSignal(false)
	renaming := ui.NewSignal("")
	commit := func(value string, next []pluginCollectionItem) bool {
		if err := w.savePluginSetting(plug, item.Key, value); err != nil {
			w.toastError(tr("saveError") + " " + err.Error())
			return false
		}
		rows.Set(&next)
		return true
	}
	save := func(next []pluginCollectionItem) bool {
		return commit(serializeCollectionList(next, spec), next)
	}
	add := func(entry pluginCollectionItem) bool {
		entry = normalizeCollectionRow(entry, spec)
		current := *rows.Peek()
		if len(current) >= spec.maxItems {
			w.toastError(tr("limit", map[string]any{"count": spec.maxItems}))
			return false
		}
		if slices.ContainsFunc(current, func(row pluginCollectionItem) bool { return row.Collection == entry.Collection }) {
			w.toastError(tr("duplicate"))
			return false
		}
		return save(append(slices.Clone(current), entry))
	}
	smallButton := func(text, label string, action func()) ui.Element {
		return ui.Button(text).Label(label).Style(kubaiCompactSecondaryBtnStyle(rc.sc)).OnClick(action)
	}

	heading := strings.TrimSpace(item.Title)
	if heading == "" {
		heading = tr("title")
	}
	description := strings.TrimSpace(item.Description)
	if description == "" {
		description = tr("help")
	}

	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.MaxWidth(900), s.Padding(14, rc.cardPadX()), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(heading).Style(s.FontSize(14), s.FontWeight(s.Semibold),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }))
			if len(spec.presets) > 0 || spec.allowCustom {
				ui.Row().Style(s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
					if spec.defaultKey != "" {
						reset := i18n.In(loc, "common.reset")
						smallButton(reset, reset+" "+heading, func() {
							if commit(spec.defaultKey, initialCollectionList(nil, item.Key, spec)) {
								addOpen.Set(false)
								renaming.Set("")
							}
						})
					}
					ui.Button(spec.addLabel).Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
						OnClick(func() { addOpen.Set(!addOpen.Peek()) })
				})
			}
		})
		ui.Text(description).Style(s.FontSize(12), s.LineHeight(1.45), s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }))

		ui.Show(addOpen.Get, func() {
			customOpen := ui.NewSignal(len(spec.presets) == 0)
			ui.Column().Style(
				s.Width(s.Fill),
				s.MinWidth(0),
				s.Gap(10),
				s.Padding(12),
				s.Radius(12),
				s.BorderWidth(1),
				s.Dynamic(func() s.Attr {
					sc := rc.sc()
					return s.Of(s.Background(sc.mutedBg), s.BorderColor(sc.cardBorder))
				}),
			).Children(func() {
				if len(spec.presets) > 0 {
					ui.Dynamic(func() {
						current := *rows.Get()
						var available []pluginCollectionItem
						for _, preset := range spec.presets {
							if !slices.ContainsFunc(current, func(row pluginCollectionItem) bool { return row.Collection == preset.Collection }) {
								available = append(available, preset)
							}
						}
						if len(available) == 0 {
							ui.Text(tr("allAdded")).Style(
								s.FontSize(12),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
							)
							return
						}
						ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Wrap(true)).Children(func() {
							for _, preset := range available {
								p := preset
								smallButton("+ "+p.Label, tr("addItem", map[string]any{"name": p.Label}), func() { add(p) })
							}
						})
					})
				}

				if spec.allowCustom {
					if len(spec.presets) > 0 {
						ui.Divider().Role(ui.RoleNone).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
							return s.Background(pluginHairlineBg(rc))
						}))
						ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Wrap(true)).Children(func() {
							smallButton(spec.customLabel, spec.customLabel,
								func() { customOpen.Set(!customOpen.Peek()) })
						})
					}
					ui.Show(customOpen.Get, func() {
						link, name := ui.NewSignal(""), ui.NewSignal("")
						ui.TextInput(link).Label(spec.linkPlaceholder).Placeholder(spec.linkPlaceholder).Style(kubaiInputStyle(rc.sc), s.Width(s.Fill))
						ui.TextInput(name).Label(spec.namePlaceholder).Placeholder(spec.namePlaceholder).Style(kubaiInputStyle(rc.sc), s.Width(s.Fill))
						ui.Row().Style(s.Gap(6)).Children(func() {
							ui.Button(tr("addToList")).
								Label(tr("addToList")).
								Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
								OnClick(func() {
									id, title := spec.parseSource(link.Peek()), strings.TrimSpace(name.Peek())
									switch {
									case id == "":
										w.toastError(spec.linkError)
									case !validCollectionLabel(title):
										w.toastError(tr("nameError"))
									case add(pluginCollectionItem{
										Collection:   id,
										Label:        title,
										Presentation: spec.defaultPresentation(),
									}):
										link.Set("")
										name.Set("")
										if len(spec.presets) > 0 {
											customOpen.Set(false)
										}
									}
								})
						})
					})
				}
			})
		})

		ui.Dynamic(func() {
			current := *rows.Get()
			if len(current) == 0 {
				ui.Text(tr("empty")).
					Style(s.FontSize(12.5), s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }))
				return
			}
			for i, row := range current {
				move := func(to int) {
					next := slices.Clone(current)
					next[i], next[to] = next[to], next[i]
					save(next)
				}
				setPresentation := func(style string) {
					if spec.effectivePresentation(row) == style {
						return
					}
					next := slices.Clone(current)
					next[i].Presentation = style
					save(next)
				}
				pres := spec.effectivePresentation(row)

				ui.Column().Style(
					s.Width(s.Fill),
					s.MinWidth(0),
					s.Gap(8),
					s.Padding(10, 12),
					s.Radius(10),
					s.BorderWidth(1),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						return s.Of(s.Background(sc.mutedBg), s.BorderColor(sc.cardBorder))
					}),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(row.Label).Style(s.MinWidth(0), s.FontSize(13), s.FontWeight(s.Medium),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }))
						ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
							if len(spec.presentations) >= 2 {
								ui.Row().Style(collectionStylePlatterStyle(rc.sc)).Children(func() {
									for _, opt := range spec.presentations {
										styleOpt := opt
										styleLabel := collectionPresentationLabel(styleOpt, loc)
										ui.Button(styleLabel).
											Label(tr("styleItem", map[string]any{"name": row.Label, "style": styleLabel})).
											Style(collectionStyleSegmentStyle(rc.sc, pres == styleOpt)).
											OnClick(func() { setPresentation(styleOpt) })
									}
								})
							}
							ui.Row().Style(s.Gap(4), s.Wrap(true)).Children(func() {
								smallButton(tr("up"), tr("upItem", map[string]any{"name": row.Label}), func() { move(i - 1) }).Disabled(i == 0)
								smallButton(tr("down"), tr("downItem", map[string]any{"name": row.Label}), func() { move(i + 1) }).Disabled(i == len(current)-1)
								smallButton(tr("rename"), tr("renameItem", map[string]any{"name": row.Label}), func() { renaming.Set(row.Collection) })
								smallButton(i18n.In(loc, "common.remove"), tr("removeItem", map[string]any{"name": row.Label}), func() {
									save(slices.Delete(slices.Clone(current), i, i+1))
								})
							})
						})
					})
					ui.Show(func() bool { return renaming.Get() == row.Collection }, func() {
						name := ui.NewSignal(row.Label)
						apply := func() {
							label := strings.TrimSpace(name.Peek())
							if !validCollectionLabel(label) {
								w.toastError(tr("nameError"))
								return
							}
							next := slices.Clone(current)
							next[i].Label = label
							if save(next) {
								renaming.Set("")
							}
						}
						ui.TextInput(name).OnSubmit(apply).Label(tr("newName")).
							Style(kubaiInputStyle(rc.sc), s.Width(s.Fill))
						ui.Row().Style(s.Gap(6)).Children(func() {
							ui.Button(tr("saveName")).
								Label(tr("saveName")).
								Style(kubaiCompactPrimaryBtnStyle(rc.sc)).
								OnClick(apply)
							smallButton(i18n.In(loc, "common.cancel"), i18n.In(loc, "common.cancel"), func() { renaming.Set("") })
						})
					})
				})
			}
		})
	})
}
