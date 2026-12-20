package settings

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

const (
	secretKeyOpenSubPassword = "opensubtitles.password"
	secretKeyAssrtToken      = "assrt.token"
)

func (w *SettingsWindow) buildPageSubtitles() *Page {
	cfg := w.deps.Config

	encOptions := make([]SelectOption, 0, len(subtitle.Encodings()))
	for _, enc := range subtitle.Encodings() {
		encOptions = append(encOptions, StrOpt(enc.Code, enc.Name))
	}

	return &Page{
		ID:              PageSubtitles,
		Title:           "Subtitles",
		Icon:            "subtitles",
		ShowSubSections: true,
		Sections: []*Section{
			{
				ID:    sectionID(PageSubtitles, "Auto Load"),
				Title: "Auto Load",
				Items: []*Item{
					SelectRow(cfg, config.KeySubAutoLoadIINA,
						"Auto-load local subtitles",
						"Control how BeePlayer matches external subtitle files automatically.",
						[]SelectOption{
							IntOpt(config.IINAAutoLoadActionDisabled, config.IINAAutoLoadActionDisabled.Label()),
							IntOpt(config.IINAAutoLoadActionMpvFuzzy, config.IINAAutoLoadActionMpvFuzzy.Label()),
							IntOpt(config.IINAAutoLoadActionIina, config.IINAAutoLoadActionIina.Label()),
						},
						"autoload", "local", "match",
					).WithIcon("subtitles"),
					ExpandableSection("Advanced auto-load rules", "Customize priority strings and search paths.", false, []*Item{
						StringRow(cfg, config.KeySubAutoLoadPriorityString,
							"Preferred filename keywords",
							"Comma-separated keywords prioritized when matching subtitles.",
							"chs,eng",
							"priority",
						),
						StringRow(cfg, config.KeySubAutoLoadSearchPath,
							"Subtitle search paths",
							"Colon-separated relative paths searched for subtitles (default ./*).",
							"./*",
							"search path",
						),
					}, "auto-load", "search path").WithIcon("sliders"),
					StringRow(cfg, config.KeySubLang,
						"Preferred subtitle languages",
						"Comma-separated ISO-639 language codes (for example eng,zho,jpn).",
						"eng,zho,jpn",
						"language", "iso639",
					).WithIcon("languages"),
					SelectRow(cfg, config.KeyDefaultEncoding,
						"Default text encoding",
						"Fallback character encoding for non-UTF-8 subtitle files.",
						encOptions,
						"encoding", "charset", "utf-8", "gbk", "shift-jis",
					),
				},
			},
			{
				ID:    sectionID(PageSubtitles, "Online Subtitles"),
				Title: "Online Subtitles",
				Items: []*Item{
					CustomRow("Online subtitle provider",
						"Choose built-in or plugin-provided online subtitle search service.",
						func(rc *renderCtx) { w.renderOnlineSubtitleProvider(rc) },
						"opensubtitles", "shooter", "assrt", "online", "provider",
					).WithIcon("network"),
					SwitchRow(cfg, config.KeyAutoSearchOnlineSub,
						"Auto-search online subtitles",
						"Automatically query the selected provider when no local subtitle is loaded.",
						"online", "auto search",
					),
					IntRow(cfg, config.KeyAutoSearchThreshold,
						"Auto-search duration threshold",
						"Only auto-search for videos at least this long.",
						0, 360, "min",
						"online", "threshold",
					),
					CustomRow("Online provider credentials",
						"Credentials are stored securely in the system Secrets store.",
						func(rc *renderCtx) { w.renderSubtitleCredentials(rc) },
						"opensubtitles", "password", "assrt", "token", "account", "secrets",
					).WithIcon("save"),
				},
			},
			{
				ID:    sectionID(PageSubtitles, "Text Styling"),
				Title: "Text Styling",
				Items: []*Item{
					StringRow(cfg, config.KeySubTextFont,
						"Font family",
						"Font used to render plain-text subtitles (SRT, WebVTT).",
						"sans-serif",
						"font", "typography",
					).WithIcon("text"),
					FloatRow(cfg, config.KeySubTextSize,
						"Font size",
						"",
						8, 200, 1, "pt",
						"font", "size",
					),
					SwitchRow(cfg, config.KeySubBold, "Bold text", "", "bold", "font"),
					SwitchRow(cfg, config.KeySubItalic, "Italic text", "", "italic", "font"),
					StringRow(cfg, config.KeySubTextColorString,
						"Text color (RGBA)",
						"Normalized RGBA color string (e.g. 1.0/1.0/1.0/1.0).",
						"1.0/1.0/1.0/1.0",
						"color",
					),
					SelectRow(cfg, config.KeySubBorderStyle,
						"Border style",
						"",
						[]SelectOption{
							IntOpt(config.SubBorderStyleOutlineAndShadow, config.SubBorderStyleOutlineAndShadow.Label()),
							IntOpt(config.SubBorderStyleOpaqueBox, config.SubBorderStyleOpaqueBox.Label()),
							IntOpt(config.SubBorderStyleBackgroundBox, config.SubBorderStyleBackgroundBox.Label()),
						},
						"border", "background", "box", "outline",
					),
					FloatRow(cfg, config.KeySubBorderSize,
						"Border width",
						"",
						0, 20, 0.5, "px",
						"border", "outline",
					),
					StringRow(cfg, config.KeySubBorderColorString,
						"Border / Background color (RGBA)",
						"",
						"0.0/0.0/0.0/1.0",
						"border", "background", "color",
					),
					FloatRow(cfg, config.KeySubShadowSize,
						"Shadow offset",
						"",
						0, 20, 0.5, "px",
						"shadow",
					),
					StringRow(cfg, config.KeySubShadowColorString,
						"Shadow color (RGBA)",
						"",
						"0.0/0.0/0.0/0.5",
						"shadow", "color",
					),
					ExpandableSection("Blur & letter spacing", "Fine-tune subtitle text blur and character spacing.", false, []*Item{
						FloatRow(cfg, config.KeySubBlur, "Blur", "", 0, 20, 0.5, "", "blur"),
						FloatRow(cfg, config.KeySubSpacing, "Spacing", "", -10, 10, 0.5, "", "spacing"),
					}, "blur", "spacing"),
				},
			},
			{
				ID:    sectionID(PageSubtitles, "Position & ASS"),
				Title: "Position & ASS",
				Items: []*Item{
					SelectRow(cfg, config.KeySubAlignX,
						"Horizontal alignment",
						"",
						[]SelectOption{
							IntOpt(config.SubAlignXLeft, config.SubAlignXLeft.Label()),
							IntOpt(config.SubAlignXCenter, config.SubAlignXCenter.Label()),
							IntOpt(config.SubAlignXRight, config.SubAlignXRight.Label()),
						},
						"align", "horizontal",
					),
					SelectRow(cfg, config.KeySubAlignY,
						"Vertical alignment",
						"",
						[]SelectOption{
							IntOpt(config.SubAlignYTop, config.SubAlignYTop.Label()),
							IntOpt(config.SubAlignYCenter, config.SubAlignYCenter.Label()),
							IntOpt(config.SubAlignYBottom, config.SubAlignYBottom.Label()),
						},
						"align", "vertical",
					),
					FloatRow(cfg, config.KeySubMarginX, "Horizontal margin", "", 0, 300, 1, "px", "margin"),
					FloatRow(cfg, config.KeySubMarginY, "Vertical margin", "", 0, 300, 1, "px", "margin"),
					FloatRow(cfg, config.KeySubPos, "Vertical position", "", 0, 150, 1, "%", "position"),
					SwitchRow(cfg, config.KeySubScaleWithWindow, "Scale subtitles with window size", "", "scale"),
					SwitchRow(cfg, config.KeyDisplayInLetterBox, "Display subtitles in black bars (letterbox)", "", "letterbox"),
					SelectRow(cfg, config.KeySubOverrideLevel,
						"ASS subtitle override level",
						"Control how user styles override embedded ASS/SSA styles.",
						[]SelectOption{
							IntOpt(config.SubOverrideLevelNo, config.SubOverrideLevelNo.Label()),
							IntOpt(config.SubOverrideLevelYes, config.SubOverrideLevelYes.Label()),
							IntOpt(config.SubOverrideLevelScale, config.SubOverrideLevelScale.Label()),
							IntOpt(config.SubOverrideLevelForce, config.SubOverrideLevelForce.Label()),
							IntOpt(config.SubOverrideLevelStrip, config.SubOverrideLevelStrip.Label()),
						},
						"ass", "ssa", "override",
					),
					SelectRow(cfg, config.KeySecondarySubOverrideLevel,
						"Secondary ASS subtitle override level",
						"",
						[]SelectOption{
							IntOpt(config.SubOverrideLevelNo, config.SubOverrideLevelNo.Label()),
							IntOpt(config.SubOverrideLevelYes, config.SubOverrideLevelYes.Label()),
							IntOpt(config.SubOverrideLevelScale, config.SubOverrideLevelScale.Label()),
							IntOpt(config.SubOverrideLevelForce, config.SubOverrideLevelForce.Label()),
							IntOpt(config.SubOverrideLevelStrip, config.SubOverrideLevelStrip.Label()),
						},
						"ass", "secondary", "override",
					),
					SwitchRow(cfg, config.KeyIgnoreAssStyles,
						"Ignore ASS styles",
						"Render ASS subtitles using plain-text style settings.",
						"ass", "ignore",
					),
				},
			},
		},
	}
}

func (w *SettingsWindow) renderOnlineSubtitleProvider(rc *renderCtx) {
	cfg := w.deps.Config
	provSig := bindPref(cfg, config.KeyOnlineSubProvider,
		func() string {
			v := cfg.String(config.KeyOnlineSubProvider)
			if v == "" {
				return subtitle.OpenSubID
			}
			return v
		},
		func(v string) { _ = cfg.Set(config.KeyOnlineSubProvider, v) },
	)

	ids := []string{subtitle.OpenSubID, subtitle.ShooterID, subtitle.AssrtID}
	names := map[string]string{
		subtitle.OpenSubID: "OpenSubtitles",
		subtitle.ShooterID: "Shooter",
		subtitle.AssrtID:   "Assrt",
	}
	if w.deps.Subtitles != nil {
		for _, p := range w.deps.Subtitles.Providers() {
			if _, ok := names[p.ID()]; !ok {
				ids = append(ids, p.ID())
			}
			names[p.ID()] = p.Name()
		}
	}

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.SelectNamed(provSig, ids, func(id string) string {
			if n, ok := names[id]; ok {
				return n
			}
			return id
		}).Label("Online subtitle provider").Style(s.MinWidth(220), kubaiSelectStyle(rc.sc))
	})
}

func (w *SettingsWindow) renderSubtitleCredentials(rc *renderCtx) {
	cfg := w.deps.Config
	secrets := w.deps.Secrets

	userSig := bindPref(cfg, config.KeyOpenSubUsername,
		func() string { return cfg.String(config.KeyOpenSubUsername) },
		func(v string) { _ = cfg.Set(config.KeyOpenSubUsername, v) },
	)

	initPass := ""
	if b, err := secrets.Get(secretKeyOpenSubPassword); err == nil {
		initPass = string(b)
	}
	initToken := ""
	if b, err := secrets.Get(secretKeyAssrtToken); err == nil {
		initToken = string(b)
	}

	passSig := ui.NewSignal(initPass)
	tokenSig := ui.NewSignal(initToken)
	statusSig := ui.NewSignal("")

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("OpenSubtitles Account").Style(s.Width(148), s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textSecondary)
			}))
			ui.TextInput(userSig).Placeholder("Username").Label("OpenSubtitles Username").Style(s.Grow(1), kubaiInputStyle(rc.sc))
			ui.TextInput(passSig).Password(true).Placeholder("Password").Label("OpenSubtitles Password").Style(s.Grow(1), kubaiInputStyle(rc.sc))
			ui.Button("Save").Label("Save OpenSubtitles Credentials").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				if err := secrets.Set(secretKeyOpenSubPassword, []byte(passSig.Peek())); err != nil {
					statusSig.Set("Error saving password: " + err.Error())
					return
				}
				statusSig.Set("OpenSubtitles credentials saved to Secrets.")
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Assrt API Token").Style(s.Width(148), s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().textSecondary)
			}))
			ui.TextInput(tokenSig).Password(true).Placeholder("API Token").Label("Assrt API Token").Style(s.Grow(1), kubaiInputStyle(rc.sc))
			ui.Button("Save").Label("Save Assrt Token").Style(kubaiSecondaryBtnStyle(rc.sc)).OnClick(func() {
				tok := tokenSig.Peek()
				if err := secrets.Set(secretKeyAssrtToken, []byte(tok)); err != nil {
					statusSig.Set("Error saving token: " + err.Error())
					return
				}
				statusSig.Set("Assrt token saved to Secrets.")
			})
		})
		ui.Show(func() bool { return statusSig.Get() != "" }, func() {
			ui.Text(statusSig).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
				return s.TextColor(rc.sc().positive)
			}))
		})
	})
}
