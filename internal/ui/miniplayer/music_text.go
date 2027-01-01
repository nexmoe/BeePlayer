package miniplayer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
	"github.com/nexmoe/BeePlayer/internal/ui/sidebar"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const maxLyricsBytes = 1 << 20

var (
	musicTextExtensions = []string{"lrc", "ttml", "srt", "vtt", "ass", "ssa", "txt"}
	errEmptyMusicText   = errors.New("text file has no readable lines")

	lyricsMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 0.1, 0.25, 1.0)},
		Colors:    true, Pose: true, Opacity: true,
	}
	lyricsScaleMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 250 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)},
		Pose:      true,
	}
)

type musicTextOverride struct {
	path    string
	trackID int
}

type musicTextRequest struct {
	media, path, embedded, encoding, languages string
	generation                                 uint64
	track                                      model.Track
	secondTrack                                model.Track
	explicitTrack                              bool
	embeddedOrdinal                            int
	secondEmbeddedOrdinal                      int
	filterCredits                              bool
}

type musicTextRow struct {
	text, translation, speaker string
	start, end                 int64
	words                      []subtitle.TimedWord
	interlude                  bool
}

type musicTextDocument struct {
	rows     []musicTextRow
	timed    bool
	captions bool
	err      error
}

func (m *MiniPlayerWindow) setTextOverride(media string, choice musicTextOverride) {
	choices := m.textOverrides.Peek()
	next := make(map[string]musicTextOverride, len(choices)+1)
	for key, old := range choices {
		if key != media {
			next[key] = old
		}
	}
	if choice != (musicTextOverride{}) {
		next[media] = choice
	}
	m.textOverrides.Set(next)
	m.lyricsPage.Set(musicLyricsVisible)
	m.SetPlaylistVisible(false)
}

func (m *MiniPlayerWindow) buildMusicTextMenu(menu *studio.MenuBuilder) {
	noMedia := func() bool { return m.snap.Get().CurrentURL == "" }
	auto := musicMenuChecked(func() bool {
		return m.textOverrides.Get()[m.snap.Get().CurrentURL] == (musicTextOverride{})
	})
	menu.CheckItem(i18n.T("mini.autoText"), auto, func() {
		m.setTextOverride(m.snap.Peek().CurrentURL, musicTextOverride{})
	}).Disabled(noMedia)
	menu.Item(i18n.T("mini.openTextFile"), false, func() {
		m.importMusicText(m.snap.Peek().CurrentURL)
	}).Disabled(noMedia)
	menu.Separator()
	menu.CheckItem(i18n.T("mini.showTranslation"), musicMenuChecked(m.showTranslation.Get), func() {
		m.showTranslation.Set(!m.showTranslation.Peek())
	})
	menu.CheckItem(i18n.T("mini.filterCredits"), musicMenuChecked(m.filterCredits.Get), func() {
		m.filterCredits.Set(!m.filterCredits.Peek())
	})
	ui.Show(func() bool { return len(m.snap.Get().SubTracks) > 0 }, func() {
		menu.Separator()
		ui.For(func() []model.Track { return m.snap.Get().SubTracks }, func(track model.Track) model.Track {
			return track
		}, func(track model.Track) {
			checked := musicMenuChecked(func() bool {
				sn := m.snap.Get()
				choice := m.textOverrides.Get()[sn.CurrentURL]
				return choice.trackID == track.ID || (choice == (musicTextOverride{}) && sn.SID == track.ID)
			})
			menu.CheckItem(track.ReadableTitle(), checked, func() {
				m.setTextOverride(m.snap.Peek().CurrentURL, musicTextOverride{trackID: track.ID})
			})
		})
	})
}

func (m *MiniPlayerWindow) musicTextRequest() musicTextRequest {
	sn := m.snap.Get()
	choice := m.textOverrides.Get()[sn.CurrentURL]
	request := musicTextRequest{
		media: sn.CurrentURL, generation: sn.PlaybackGeneration, path: choice.path,
		explicitTrack: choice.trackID > 0,
		filterCredits: m.filterCredits.Get(),
	}
	if m.cfg != nil {
		request.encoding = m.cfg.String(config.KeyDefaultEncoding)
		request.languages = m.cfg.String(config.KeySubLang)
	}
	if choice.path != "" {
		return request
	}
	if !request.explicitTrack {
		request.embedded = sn.EmbeddedLyrics
	}
	id := sn.SID
	if choice.trackID > 0 {
		id = choice.trackID
	}
	embeddedIndex := 0
	for _, track := range sn.SubTracks {
		if id > 0 && track.ID == id {
			request.track = model.Track{
				ID: track.ID, External: track.External, ExternalFilename: track.ExternalFilename,
				Codec: track.Codec, HasFFIndex: track.HasFFIndex, FFIndex: track.FFIndex,
			}
			request.embeddedOrdinal = embeddedIndex
		}
		if sn.SecondSID > 0 && sn.SecondSID != id && track.ID == sn.SecondSID {
			request.secondTrack = model.Track{
				ID: track.ID, External: track.External, ExternalFilename: track.ExternalFilename,
				Codec: track.Codec, HasFFIndex: track.HasFFIndex, FFIndex: track.FFIndex,
			}
			request.secondEmbeddedOrdinal = embeddedIndex
		}
		if !track.External {
			embeddedIndex++
		}
	}
	return request
}

func localMusicPath(raw string) string {
	if filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" || !strings.Contains(raw, ":") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if strings.EqualFold(u.Scheme, "file") && (u.Host == "" || strings.EqualFold(u.Host, "localhost")) {
		path := filepath.FromSlash(u.Path)
		if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == filepath.Separator && path[2] == ':' {
			path = path[1:]
		}
		return path
	}
	if u.Scheme == "" {
		return raw
	}
	return ""
}

func loadMusicText(ctx context.Context, request musicTextRequest) (musicTextDocument, error) {
	if request.media == "" {
		return musicTextDocument{}, nil
	}
	languages := strings.FieldsFunc(request.languages, func(r rune) bool { return r == ',' || r == ' ' })
	readTrack := func() (musicTextDocument, error) {
		track := request.track
		if track.External && isLyricFile(track.ExternalFilename) {
			return readMusicText(ctx, track.ExternalFilename, request.encoding, languages)
		}
		cues, err := sidebar.LoadTrackTranscript(ctx, request.media, track, request.embeddedOrdinal, request.encoding, languages...)
		if err != nil {
			return musicTextDocument{}, err
		}
		var secondary []subtitle.Cue
		if request.secondTrack.ID > 0 && subtitle.IsTextSubtitleCodec(request.secondTrack.Codec) {
			secondary, _ = sidebar.LoadTrackTranscript(ctx, request.media, request.secondTrack, request.secondEmbeddedOrdinal, request.encoding, languages...)
		}
		return musicTextFromCues(cues, secondary), nil
	}

	var document musicTextDocument
	var err error
	switch {
	case request.path != "":
		document, err = readMusicText(ctx, request.path, request.encoding, languages)
	case request.explicitTrack:
		if request.track.ID > 0 {
			document, err = readTrack()
		}
	default:
		path := localMusicPath(request.media)
		stem := strings.TrimSuffix(path, filepath.Ext(path))
		for _, ext := range musicTextExtensions[:2] {
			if stem == "" || ctx.Err() != nil {
				break
			}
			document, err = readMusicText(ctx, stem+"."+ext, request.encoding, languages)
			if len(document.rows) != 0 {
				return applyMusicDisplayLayout(document, request.filterCredits), nil
			}
		}
		if request.embedded != "" {
			document = parseEmbeddedMusicText(request.embedded)
			if len(document.rows) != 0 {
				return applyMusicDisplayLayout(document, request.filterCredits), nil
			}
		}
		if request.track.ID > 0 && ctx.Err() == nil {
			document, err = readTrack()
			if len(document.rows) != 0 {
				return applyMusicDisplayLayout(document, request.filterCredits), nil
			}
		} else {
			err = nil
		}
		for _, ext := range musicTextExtensions[2:6] {
			if stem == "" || ctx.Err() != nil {
				break
			}
			if sidecar, _ := readMusicText(ctx, stem+"."+ext, request.encoding, languages); len(sidecar.rows) != 0 {
				return applyMusicDisplayLayout(sidecar, request.filterCredits), nil
			}
		}
	}
	document = applyMusicDisplayLayout(document, request.filterCredits)
	document.err = err
	return document, ctx.Err()
}

func isLyricFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".lrc" || ext == ".ttml"
}

func readMusicText(ctx context.Context, filename, encoding string, languages []string) (musicTextDocument, error) {
	if !isLyricFile(filename) && !strings.EqualFold(filepath.Ext(filename), ".txt") {
		cues, err := sidebar.LoadExternalTranscript(ctx, filename, encoding, languages...)
		if err == nil && len(cues) == 0 {
			err = errEmptyMusicText
		}
		return musicTextFromCues(cues, nil), err
	}
	filename = localMusicPath(filename)
	if filename == "" {
		return musicTextDocument{}, os.ErrNotExist
	}
	if err := ctx.Err(); err != nil {
		return musicTextDocument{}, err
	}
	info, err := os.Stat(filename)
	if err != nil {
		return musicTextDocument{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxLyricsBytes {
		return musicTextDocument{}, fmt.Errorf("lyrics must be a regular file up to %d bytes", maxLyricsBytes)
	}
	file, err := os.Open(filename)
	if err != nil {
		return musicTextDocument{}, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxLyricsBytes+1))
	if err != nil {
		return musicTextDocument{}, err
	}
	if len(raw) > maxLyricsBytes {
		return musicTextDocument{}, fmt.Errorf("lyrics exceed %d bytes", maxLyricsBytes)
	}
	decoded, err := subtitle.Decode(raw, encoding, languages...)
	if err != nil {
		return musicTextDocument{}, err
	}
	var document musicTextDocument
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".ttml":
		document, err = parseTTML(string(decoded))
	case ".lrc":
		document = parseLRC(string(decoded))
	default:
		document = parseEmbeddedMusicText(string(decoded))
	}
	if err == nil && len(document.rows) == 0 {
		err = errEmptyMusicText
	}
	return document, err
}

func (m *MiniPlayerWindow) renderMusicText(wide ui.Reader[bool]) {
	source := ui.NewMemo(m.musicTextRequest)
	ui.Dynamic(func() {
		request := source.Get()
		if request.media == "" {
			m.musicTextMessage("mini.noLyrics", "mini.noLyricsHint")
			return
		}
		m.lyricsCacheMu.Lock()
		cached := m.hasLyricsCached && m.lyricsCacheReq == request
		cachedDoc := m.lyricsCacheDoc
		m.lyricsCacheMu.Unlock()
		if cached {
			m.renderMusicTextDocument(cachedDoc, wide, request)
			return
		}
		loaded := ui.NewAsync[musicTextRequest](nil, func(ctx context.Context, _ musicTextRequest) (musicTextDocument, error) {
			doc, err := loadMusicText(ctx, request)
			if err == nil && ctx.Err() == nil {
				m.lyricsCacheMu.Lock()
				m.lyricsCacheReq = request
				m.lyricsCacheDoc = doc
				m.hasLyricsCached = true
				m.lyricsCacheMu.Unlock()
			}
			return doc, err
		})
		ui.Errored(func(error, func()) {
			m.musicTextMessage("mini.textLoadError", "")
		}, func() {
			ui.Loading(func() {
				m.musicTextMessage("sidebar.transcript.loading", "")
			}, func() {
				ui.Dynamic(func() {
					m.renderMusicTextDocument(loaded.Get(), wide, request)
				})
			})
		})
	})
}

func (m *MiniPlayerWindow) renderMusicTextDocument(document musicTextDocument, wide ui.Reader[bool], request musicTextRequest) {
	switch {
	case errors.Is(document.err, subtitle.ErrBitmapSubtitle):
		m.musicTextMessage("sidebar.transcript.bitmapTitle", "sidebar.transcript.bitmapDescription")
	case document.err != nil:
		m.musicTextMessage("mini.textLoadError", "")
	case len(document.rows) == 0:
		m.musicTextMessage("mini.noLyrics", "mini.noLyricsHint")
	default:
		m.renderMusicTextList(document, wide, request)
	}
}

func (m *MiniPlayerWindow) musicTextMessage(title, detail string) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Scroll),
		s.Padding(20), s.Align(s.Center), s.Justify(s.Center), s.Gap(8),
	).Children(func() {
		ui.Text(i18n.T(title)).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextAlign(s.Center), s.TextColor(s.RGBA(255, 255, 255, .86)))
		if detail != "" {
			ui.Text(i18n.T(detail)).Style(s.MaxWidth(360), s.TextAlign(s.Center), s.FontSize(13.5), s.TextColor(s.RGBA(255, 255, 255, .56)))
		}
	})
}

func (m *MiniPlayerWindow) renderMusicTextList(document musicTextDocument, wide ui.Reader[bool], request musicTextRequest) {
	rows := document.rows
	position := ui.NewMemo(func() int64 {
		sn := m.snap.Get()
		t := sn.Position
		if document.captions {
			t -= sn.SubDelay
		}
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return -1
		}
		// Match Apple Music iOS 26.6 100ms animation headstart while playing.
		if sn.State == model.StatePlaying && !document.captions {
			t += 0.10
		}
		return int64(t * 1000)
	})
	follow := ui.NewSignal(true)
	lastStarted := ui.NewMemo(func() int {
		if !document.timed {
			return -1
		}
		at := position.Get()
		idx := sort.Search(len(rows), func(i int) bool { return rows[i].start > at })
		return idx - 1
	})
	active := ui.NewMemo(func() int {
		at := position.Get()
		idx := lastStarted.Get()
		if idx < 0 || rows[idx].end <= at {
			return -1
		}
		return idx
	})
	playing := ui.NewSelector(active)

	panel := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0))
	panelSize := panel.Size()
	primaryFontSize := ui.NewMemo(func() float32 {
		ps := panelSize.Get()
		if wide.Get() {
			if ps.Width <= 0 {
				return 34
			}
			target := min(ps.Height*0.052, ps.Width*0.072)
			return min(max(float32(math.Round(float64(target))), 30), 42)
		}
		return 23
	})
	translationFontSize := ui.NewMemo(func() float32 {
		return primaryFontSize.Get() * (20.0 / 34.0)
	})

	fadeBlack := s.RGB(0, 0, 0)
	edgeFade := ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: s.Transparent, At: 0},
			{Color: fadeBlack, At: 0.08},
			{Color: fadeBlack, At: 0.87},
			{Color: s.Transparent, At: 1},
		},
	}

	cascadeRev := ui.NewSignal[uint64](0)
	cascadeAnchor := 0
	var cascadeStepPx float32

	panel.Children(func() {
		inset := 0
		if document.timed {
			inset = 1
		}
		indices := make([]int, len(rows)+2*inset)
		for i := range indices {
			indices[i] = i - inset
		}
		list := ui.List(indices, func(i int) int { return i },
			func(index int, listRow ui.ListRow) {
				if index < 0 || index >= len(rows) {
					listRow.Element().AccessHidden(true).Style(s.Height(func() float32 {
						h := panelSize.Get().Height
						if index < 0 {
							if wide.Get() {
								return max(0, h*0.16-12)
							}
							return max(0, h*0.08-8)
						}
						return max(0, h*0.58-16)
					}))
					return
				}
				row := rows[index]
				if row.interlude {
					m.renderInterludeRow(row, primaryFontSize, func() bool { return playing.Is(index) }, position)
					return
				}
				m.renderMusicTextRow(
					index,
					row,
					document.timed,
					wide,
					primaryFontSize,
					translationFontSize,
					func() bool { return playing.Is(index) },
					func() bool { return !follow.Get() },
					func() int {
						if !follow.Get() {
							return 0
						}
						anchor := max(0, lastStarted.Get())
						return index - anchor
					},
					cascadeRev,
					func() (int, float32) { return cascadeAnchor, cascadeStepPx },
					position,
					func() {
						if m.core == nil || !document.timed {
							return
						}
						current := m.core.Info.Snapshot()
						if current.CurrentURL != request.media || current.PlaybackGeneration != request.generation || !current.CanSeek() {
							return
						}
						target := float64(row.start) / 1000
						if document.captions {
							target += current.SubDelay
						}
						if m.core.SeekTo(max(0, target)) == nil {
							follow.Set(true)
						}
					},
				)
			}).EstimatedRowHeight(72).Overscan(6).Label(i18n.T("mini.lyricsTitle"))
		list.Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(0, 6)).Mask(ui.Mask{Image: edgeFade})

		if document.timed {
			ui.Show(func() bool { return !follow.Get() }, func() {
				ui.ButtonBase().Label(i18n.T("sidebar.transcript.followResume")).Tooltip(i18n.T("sidebar.transcript.followResume")).
					OnClick(func() { follow.Set(true) }).Style(
					s.Position(s.Absolute), s.Bottom(12), s.Right(12),
					s.Radius(18), s.Padding(8, 14),
					s.Background(s.RGBA(255, 255, 255, .18)), s.TextColor(s.RGB(255, 255, 255)),
					s.BorderWidth(0.5), s.BorderColor(s.RGBA(255, 255, 255, .28)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, .28))),
					s.Pressed(s.Scale(0.95)), ui.Animate(lyricsMotion),
				).Children(func() {
					ui.Text(i18n.T("mini.resumeLyrics")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
				})
			})
			list.OnScroll(func(ev ui.ScrollEvent) bool {
				_, dy := ev.Distance()
				if dy != 0 {
					follow.Set(false)
				}
				return false
			})
			type followTarget struct {
				row      int
				viewport ui.Size
			}
			ui.Watch(func() followTarget {
				if !follow.Get() {
					return followTarget{row: -1}
				}
				return followTarget{row: max(0, lastStarted.Get()) + inset, viewport: panelSize.Get()}
			}, func(next, before followTarget) {
				if next.row < 0 {
					return
				}
				scrollIdx := 0
				if next.row >= 2 {
					scrollIdx = next.row - 1
				}
				diff := next.row - before.row
				if before.row >= 0 && next.viewport == before.viewport && diff != 0 && diff >= -3 && diff <= 3 {
					list.ScrollTo(scrollIdx, s.Start)
					cascadeAnchor = max(0, next.row-inset)
					cascadeStepPx = float32(diff) * (primaryFontSize.Peek()*1.18 + 24)
					cascadeRev.Update(func(v uint64) uint64 { return v + 1 })
					return
				}
				if before.row < 0 || next.viewport != before.viewport {
					list.ScrollTo(scrollIdx, s.Start)
					return
				}
				list.ScrollTo(scrollIdx, s.Start, ui.Animation{
					Duration: 520 * time.Millisecond,
					Ease:     ui.CubicBezier(0.22, 1, 0.36, 1),
				})
			})
		}
	})
}

func (m *MiniPlayerWindow) renderInterludeRow(row musicTextRow, fontSize ui.Reader[float32], playing func() bool, position ui.Reader[int64]) {
	ui.Box().AccessHidden(true).Style(
		s.Width(s.Fill),
		s.Padding(0, 12),
		s.Height(func() float32 {
			if playing() {
				return fontSize.Get()*1.25 + 22
			}
			return 0
		}),
		s.Overflow(s.Clip),
		ui.Animate(lyricsMotion),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		if !playing() || r.H < 4 {
			return
		}
		fs := fontSize.Get()
		atMs := position.Get()
		scale, groupOpacity, dots := evaluateInterludeDots(atMs, row.start, row.end, p.ReduceMotion())
		if groupOpacity <= 0.01 || scale <= 0.01 {
			return
		}
		dotSize := max(float32(9), fs*(12.5/34.0)) * float32(scale)
		dotGap := max(float32(6), fs*(8.0/34.0)) * float32(scale)
		cy := r.Y + r.H*0.44
		startX := r.X + 12 + dotSize/2
		for i := range 3 {
			cx := startX + float32(i)*(dotSize+dotGap)
			alpha := float32(dots[i] * groupOpacity)
			p.Fill(ui.Rect{X: cx - dotSize/2, Y: cy - dotSize/2, W: dotSize, H: dotSize},
				s.RGBA(255, 255, 255, alpha), dotSize/2)
		}
		if m.snap.Get().State == model.StatePlaying && !p.ReduceMotion() {
			p.AnimationFrameRate(30)
		}
	})
}

func evaluateInterludeDots(atMs, startMs, endMs int64, reduceMotion bool) (scale, groupOpacity float64, dots [3]float64) {
	total := float64(endMs-startMs) / 1000.0
	if total <= 0.01 {
		return 1, 1, [3]float64{0.30, 0.30, 0.30}
	}
	clearance := min(0.04, total*0.05)
	eff := max(0.01, total-clearance)
	elapsed := float64(atMs-startMs) / 1000.0
	if elapsed <= 0 {
		if reduceMotion {
			return 1, 0, [3]float64{0.30, 0.30, 0.30}
		}
		return 0, 0, [3]float64{0.30, 0.30, 0.30}
	}
	if elapsed >= eff {
		if reduceMotion {
			return 1, 0, [3]float64{1, 1, 1}
		}
		return 0, 0, [3]float64{1, 1, 1}
	}
	entDur := min(1.20, eff*0.22)
	maxExit := 1.00
	exitBudget := min(maxExit, eff*0.28)
	shrinkDur := exitBudget * 0.45
	anticDur := exitBudget - shrinkDur
	exitStart := max(entDur, eff-exitBudget)
	shrinkStart := eff - shrinkDur

	span := max(exitStart-entDur, 0.001)
	prog := clamp01((elapsed - entDur) / span)
	for i := range 3 {
		dots[i] = 0.30 + 0.70*clamp01(prog*3.0-float64(i))
	}
	entFrac := 1.0
	if entDur > 0 {
		entFrac = clamp01(elapsed / entDur)
	}
	entOp := entFrac * entFrac * (3 - 2*entFrac)
	if reduceMotion {
		groupOpacity = 1
		if elapsed < entDur {
			groupOpacity = entOp
		} else if elapsed >= shrinkStart {
			p := 1.0
			if shrinkDur > 0 {
				p = clamp01((elapsed - shrinkStart) / shrinkDur)
			}
			groupOpacity = 1 - p*p*(3-2*p)
		}
		return 1, groupOpacity, dots
	}

	breath := func(t float64) float64 { return 1.0 + 0.09*math.Sin(2*math.Pi*t/4.50) }
	if elapsed < exitStart {
		es := 1.0
		if elapsed < entDur {
			es = 1.0 - math.Pow(1.0-entFrac, 3.0)
		}
		scale = es * breath(elapsed)
		if elapsed < entDur {
			groupOpacity = entOp
		} else {
			groupOpacity = 1
		}
	} else if elapsed < shrinkStart {
		q := 1.0
		if anticDur > 0 {
			q = clamp01((elapsed - exitStart) / anticDur)
		}
		p0 := breath(exitStart)
		m0 := 0.09 * (2 * math.Pi / 4.50) * math.Cos(2*math.Pi*exitStart/4.50) * anticDur
		t2, t3 := q*q, q*q*q
		scale = (2*t3-3*t2+1)*p0 + (t3-2*t2+q)*m0 + (-2*t3+3*t2)*1.25
		groupOpacity = 1
	} else {
		p := 1.0
		if shrinkDur > 0 {
			p = clamp01((elapsed - shrinkStart) / shrinkDur)
		}
		scale = 1.25 * (1 - p*p)
		fp := clamp01((p - 0.25) / 0.75)
		groupOpacity = 1 - fp*fp*(3-2*fp)
	}
	return max(0, scale), clamp01(groupOpacity), dots
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func blurRadiusForOffset(offset int) float32 {
	if offset == 0 {
		return 0
	}
	var step float64
	if offset < 0 {
		step = float64(-offset)
	} else {
		step = float64(offset - 1)
	}
	far := clamp01(step / 2.0)
	farCurve := far * far * (3 - 2*far)
	return float32(2.0 + (4.25-2.0)*farCurve)
}

func (m *MiniPlayerWindow) renderMusicTextRow(
	index int,
	row musicTextRow,
	timed bool,
	wide ui.Reader[bool],
	primarySize, transSize ui.Reader[float32],
	playing func() bool,
	browsing func() bool,
	rowOffset func() int,
	cascadeRev *ui.Signal[uint64],
	cascadeInfo func() (int, float32),
	position ui.Reader[int64],
	seek func(),
) {
	element := ui.Column()
	if timed {
		element = ui.ButtonBase().Label(row.text).OnClick(seek).Disabled(func() bool { return !m.snap.Get().CanSeek() })
	}

	focusCurve := ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 0.1, 0.25, 1.0)}
	scaleCurve := ui.Animation{Duration: 250 * time.Millisecond, Ease: ui.CubicBezier(0.22, 1, 0.36, 1)}
	cascadeSpring := ui.Animation{Spring: ui.SpringOptions{Mass: 1, Stiffness: 100, Damping: 18}}

	cascadeY := ui.NewAnimated(0, cascadeSpring)
	ui.Watch(cascadeRev.Get, func(rev, prev uint64) {
		if prev == 0 || rev == prev {
			return
		}
		anchor, stepPx := cascadeInfo()
		if stepPx == 0 {
			return
		}
		var delay time.Duration
		if stepPx > 0 {
			rank := max(0, index-anchor)
			delay = min(time.Duration(rank)*50*time.Millisecond, 300*time.Millisecond)
		} else {
			rank := max(0, anchor-index)
			delay = min(time.Duration(rank)*35*time.Millisecond, 140*time.Millisecond)
		}
		cascadeY.Jump(stepPx)
		cascadeY.Animate(0, ui.Animation{
			Spring: cascadeSpring.Spring,
			Delay:  delay,
		})
	})

	rowOpacityTarget := func() float32 {
		if !timed || playing() {
			return 1
		}
		if browsing() {
			return 0.56
		}
		return 0.36
	}
	opacityAnim := ui.AnimateTo(rowOpacityTarget, ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 0.1, 0.25, 1.0), NonMotion: true})
	scaleAnim := ui.AnimateTo(func() float32 {
		if !timed || playing() {
			return 1
		}
		return 0.96
	}, scaleCurve)
	blurAnim := ui.AnimateTo(func() float32 {
		if !timed || playing() || browsing() {
			return 0
		}
		return blurRadiusForOffset(rowOffset())
	}, focusCurve)

	element.Style(
		s.Width(s.Fill),
		s.Align(s.Start),
		s.Justify(s.Center),
		s.MinHeight(40),
		s.Origin(0, .5),
		s.Padding(11, 14),
		s.Radius(14),
		s.Hover(s.Background(s.RGBA(255, 255, 255, .08))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, .14)), s.Scale(0.96)),
		ui.Animate(lyricsMotion),
		ui.LivePose(ui.AnimatedPose{Y: cascadeY}),
	).Children(func() {
		inner := ui.Column().Style(
			s.Width(s.Fill),
			s.Gap(func() float32 {
				if wide.Get() {
					return 6
				}
				return 4
			}),
			s.Origin(0, .5),
			ui.LivePose(ui.AnimatedPose{Scale: scaleAnim}),
			ui.LiveOpacity(opacityAnim),
		).Blur(func() float64 { return float64(blurAnim.Get()) })
		inner.Children(func() {
			if row.speaker != "" {
				ui.Text(row.speaker).Style(
					s.FontSize(11.5), s.FontWeight(s.Semibold),
					s.TextColor(s.RGBA(255, 255, 255, .68)),
				)
			}
			if len(row.words) > 0 && timed {
				m.renderTimedLyricCanvas(row, primarySize, playing, rowOpacityTarget, position)
			} else {
				ui.Text(row.text).Style(
					s.Width(s.Fill),
					s.FontWeight(s.Bold),
					s.LineHeight(1.16),
					s.TextColor(s.RGB(255, 255, 255)),
					s.FontSize(primarySize.Get),
				)
			}
			ui.Show(func() bool {
				return m.showTranslation.Get() && strings.TrimSpace(row.translation) != ""
			}, func() {
				ui.Text(row.translation).Style(
					s.Width(s.Fill),
					s.FontWeight(s.Medium),
					s.LineHeight(1.25),
					s.FontSize(transSize.Get),
					s.TextColor(func() s.Color {
						if !timed || playing() {
							return s.RGBA(255, 255, 255, .62)
						}
						return s.RGBA(255, 255, 255, .74)
					}),
				)
			})
		})
	})
}

type timedLyricCanvasState struct {
	runeToWord   []int
	wordLatin    []bool
	wordEmphasis []float64
	layout       *ui.TextLayout
	lineGlyphs   [][]ui.Glyph
	layoutWidth  float32
	layoutSize   float32
	wasPlaying   bool
	exitStart    time.Time
	exitFromMs   int64
	exiting      bool
}

func newTimedLyricCanvasState(row musicTextRow) *timedLyricCanvasState {
	st := &timedLyricCanvasState{
		wordLatin:    make([]bool, len(row.words)),
		wordEmphasis: make([]float64, len(row.words)),
	}
	for i, w := range row.words {
		hasASCII := false
		hasLetterOrDigit := false
		for _, r := range w.Text {
			if r < 128 && unicode.IsLetter(r) {
				hasASCII = true
			}
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				hasLetterOrDigit = true
			}
		}
		st.wordLatin[i] = hasASCII
		dur := float64(w.EndMs-w.StartMs) / 1000.0
		if hasLetterOrDigit && dur >= 0.85 {
			t := clamp01((dur - 0.85) / (1.60 - 0.85))
			st.wordEmphasis[i] = t * t * (3 - 2*t)
		}
		for range []rune(w.Text) {
			st.runeToWord = append(st.runeToWord, i)
		}
	}
	return st
}

func (st *timedLyricCanvasState) ensureLayout(text string, fontSize, width float32) *ui.TextLayout {
	if width <= 1 {
		width = 300
	}
	if st.layout != nil && math.Abs(float64(st.layoutWidth-width)) < 0.5 && math.Abs(float64(st.layoutSize-fontSize)) < 0.25 {
		return st.layout
	}
	st.layoutWidth = width
	st.layoutSize = fontSize
	st.layout = ui.ShapeText(text, s.Of(s.FontWeight(s.Bold), s.LineHeight(1.16), s.FontSize(fontSize)), width)
	st.lineGlyphs = make([][]ui.Glyph, len(st.layout.Lines))
	font := ui.Font{Size: fontSize, Weight: 700}
	for i, line := range st.layout.Lines {
		if line.End > line.Start && line.End <= len(st.layout.Runes) {
			st.lineGlyphs[i] = ui.Shape(string(st.layout.Runes[line.Start:line.End]), font)
		}
	}
	return st.layout
}

func (m *MiniPlayerWindow) renderTimedLyricCanvas(
	row musicTextRow,
	fontSize ui.Reader[float32],
	playing func() bool,
	inactiveOpacity func() float32,
	position ui.Reader[int64],
) {
	st := newTimedLyricCanvasState(row)
	var el ui.Element
	el = ui.Box().Style(s.Width(s.Fill)).Measure(func(maxW, _ float32) (float32, float32) {
		fs := fontSize.Get()
		layout := st.ensureLayout(row.text, fs, maxW)
		return layout.Width, layout.Height
	}).Draw(func(p *ui.Painter, r ui.Rect) {
		fs := fontSize.Get()
		layout := st.ensureLayout(row.text, fs, r.W)
		isFocused := playing()
		now := p.Now()

		if st.wasPlaying && !isFocused && !p.ReduceMotion() && len(row.words) > 0 {
			atMs := position.Get()
			if atMs >= row.words[0].StartMs {
				st.exiting = true
				st.exitStart = now
				st.exitFromMs = atMs
			}
		} else if isFocused {
			st.exiting = false
		}
		st.wasPlaying = isFocused

		var exitProg float64
		if st.exiting {
			exitProg = now.Sub(st.exitStart).Seconds() / 0.25
			if exitProg >= 1 {
				st.exiting = false
				exitProg = 1
			}
		}

		if !isFocused && !st.exiting {
			p.Text(layout, r.X, r.Y, s.RGB(255, 255, 255))
			return
		}

		atMs := position.Get()
		if st.exiting && len(row.words) > 0 {
			toMs := max(st.exitFromMs, row.words[len(row.words)-1].EndMs+80)
			e := exitProg * exitProg * (3 - 2*exitProg)
			atMs = st.exitFromMs + int64(float64(toMs-st.exitFromMs)*e)
		}
		atSec := float64(atMs) / 1000.0
		settle := 1.0 - exitProg

		// Compute word widths from shaped glyphs.
		wordWidths := make([]float32, len(row.words))
		for li, line := range layout.Lines {
			for _, g := range st.lineGlyphs[li] {
				cluster := line.Start + g.Cluster
				if cluster >= 0 && cluster < len(st.runeToWord) {
					wordWidths[st.runeToWord[cluster]] += g.Advance
				}
			}
		}

		feather := fs * 0.82
		var edge float32
		for i, w := range row.words {
			dur := max(0.001, float64(w.EndMs-w.StartMs)/1000.0)
			frac := float32(clamp01((atSec - float64(w.StartMs)/1000.0) / dur))
			edge += wordWidths[i] * frac
			if i == 0 {
				edge -= feather * 0.35 * (1 - frac)
			}
			if i == len(row.words)-1 {
				edge += feather * 0.65 * frac
			}
		}
		edge -= feather * 0.15

		// When row opacity is multiplied by the parent container, draw unlit glyphs at 0.36 relative
		// alpha (or transitioning to 1.0 during exit settle) and lit glyphs at 1.0.
		baseUnlit := float32(0.36)
		litAlpha := float32(1.0)
		unlitAlpha := baseUnlit + (1.0-baseUnlit)*float32(exitProg)
		_ = inactiveOpacity

		wordAdv := make([]float32, len(row.words))
		glowRadius := fs * (5.0 / 34.0)

		for li, line := range layout.Lines {
			lx := r.X + line.X
			ly := r.Y + line.Baseline
			lineEdgeX := lx + edge
			glyphs := st.lineGlyphs[li]

			type liftedGlyph struct {
				g        ui.Glyph
				liftY    float32
				emphasis float64
			}
			lifted := make([]liftedGlyph, 0, len(glyphs))
			for _, g := range glyphs {
				cluster := line.Start + g.Cluster
				if cluster < 0 || cluster >= len(st.runeToWord) {
					lifted = append(lifted, liftedGlyph{g: g})
					continue
				}
				wi := st.runeToWord[cluster]
				w := row.words[wi]
				adv := wordAdv[wi]
				wordAdv[wi] += g.Advance

				wStart := float64(w.StartMs) / 1000.0
				wEnd := float64(w.EndMs) / 1000.0
				wDur := max(0.001, wEnd-wStart)
				gStart := wStart
				gDur := wDur
				if st.wordLatin[wi] && wordWidths[wi] > 0 {
					spp := wDur / float64(wordWidths[wi])
					gStart += float64(adv) * spp
					gDur = float64(g.Advance) * spp
				}

				var liftY float32
				if !p.ReduceMotion() {
					delay := min(0.23, gDur*0.35)
					t := clamp01((atSec - gStart - delay) / 1.1)
					norm := (1 - (1+5*t)*math.Exp(-5*t)) / (1 - 6*math.Exp(-5))
					liftY = fs / 16.0 * float32(norm) * float32(settle)
				}

				var emph float64
				if !p.ReduceMotion() && st.wordEmphasis[wi] > 0 {
					span := wEnd - gStart
					if span > 0.01 {
						rel := min(0.32, wDur*0.25)
						elSec := atSec - gStart
						if elSec > 0 && elSec < span+rel {
							peak := span * 0.50
							var pulse float64
							if elSec <= peak {
								u := clamp01(elSec / max(0.001, peak))
								pulse = u * u * (3 - 2*u)
							} else {
								u := clamp01((elSec - peak) / max(0.001, (span-peak)+rel))
								pulse = 1 - u*u*(3-2*u)
							}
							emph = st.wordEmphasis[wi] * pulse * settle
							liftY += fs * 0.032 * float32(emph)
						}
					}
				}
				lifted = append(lifted, liftedGlyph{g: g, liftY: liftY, emphasis: emph})
			}

			drawPass := func(color s.Color, withGlow bool) {
				for _, lg := range lifted {
					single := []ui.Glyph{lg.g}
					drawGlyph := func() {
						if withGlow && lg.emphasis > 0.02 {
							gr := glowRadius * float32(0.65+0.35*lg.emphasis)
							p.GlyphShadow(single, lx, ly-lg.liftY, s.Transparent, 0, 0, gr, s.RGBA(255, 255, 255, float32(0.52*lg.emphasis)))
						}
						p.Glyphs(single, lx, ly-lg.liftY, color)
					}
					if lg.emphasis > 0.005 {
						sc := float32(1.0 + 0.055*lg.emphasis)
						cx := lx + lg.g.X + lg.g.Advance*0.5
						cy := ly - lg.liftY - fs*0.32
						p.Transform(ui.Scaling(sc, sc).Around(cx, cy), drawGlyph)
					} else {
						drawGlyph()
					}
				}
			}

			top := r.Y + line.Y - fs*0.4
			h := line.Height + fs*0.8
			leftEdge := lineEdgeX - feather/2
			rightEdge := lineEdgeX + feather/2

			if leftEdge > r.X-fs {
				p.Clip(ui.Rect{X: r.X - fs, Y: top, W: leftEdge - (r.X - fs), H: h}, 0, func() {
					drawPass(s.RGBA(255, 255, 255, litAlpha), true)
				})
			}
			const bands = 12
			bandW := feather / bands
			for b := range bands {
				bx := leftEdge + float32(b)*bandW
				frac := (float32(b) + 0.5) / bands
				e := frac * frac * (3 - 2*frac)
				alpha := litAlpha*(1-e) + unlitAlpha*e
				p.Clip(ui.Rect{X: bx, Y: top, W: bandW, H: h}, 0, func() {
					drawPass(s.RGBA(255, 255, 255, alpha), frac < 0.5)
				})
			}
			if rightEdge < r.X+r.W+fs {
				p.Clip(ui.Rect{X: rightEdge, Y: top, W: (r.X + r.W + fs) - rightEdge, H: h}, 0, func() {
					drawPass(s.RGBA(255, 255, 255, unlitAlpha), false)
				})
			}

			var lineAdvance float32
			for _, g := range glyphs {
				lineAdvance += g.Advance
			}
			edge -= lineAdvance
		}

		if (isFocused && m.snap.Get().State == model.StatePlaying && !p.ReduceMotion()) || st.exiting {
			p.AnimationFrameRate(60)
		}
	})
	_ = el
}

func tokenizeWordsApprox(text string) string {
	return strings.TrimSpace(text)
}

var _ = utf8.RuneCountInString
