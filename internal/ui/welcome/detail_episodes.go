package welcome

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/ui/emptystate"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

const (
	// Seasons with more than 24 episodes switch from a single horizontal 16:9 shelf
	// to the high-density Episode Navigator (range pagination + quick jump + view switcher).
	largeEpisodeThreshold = 24

	// Number of episodes shown per range chunk (e.g. 1–50, 51–100, ..., 1251–1286).
	episodeRangePageSize = 50

	// Progressive batch sizes within a single large-season range chunk so heavy
	// card grids and compact lists mount and fetch artwork on demand.
	detailEpisodeCardsBatchSize = 12
	detailEpisodeListBatchSize  = 20

	// Maximum episodes rendered simultaneously during live search/filtering.
	episodeSearchMaxResults = 50

	// Display a compact range dropdown alongside the pill strip when there are many ranges.
	episodeRangeDropdownThreshold = 6

	episodeViewAuto  = ""
	episodeViewGrid  = "grid"
	episodeViewList  = "list"
	episodeViewCards = "cards"
)

var (
	genericEpisodeNumPattern = regexp.MustCompile(`(?i)^(?:第\s*0*(\d+)\s*[集话話期回]|episodes?\s*0*(\d+)|ep\.?\s*0*(\d+)|s\d+\s*e0*(\d+)|e0*(\d+)|0*(\d+)\s*화|0*(\d+))$`)
	episodeRangeQueryPattern = regexp.MustCompile(`^\s*(\d+)\s*(?:-|~|–|—|\.\.)\s*(\d+)\s*$`)
	episodeNumExtractPattern = regexp.MustCompile(`(?i)^(?:s\d+\s*)?(?:ep\.?|episode|e|第)?\s*0*(\d+)\s*[集话話期回화]?$`)
)

// isGenericEpisodeTitle reports whether raw is empty or merely an episode-number
// placeholder (such as "第54集", "Episode 54", or "S01E54") without formatting a
// fallback display title.
func isGenericEpisodeTitle(raw string, episodeNum int) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	// Quick prefix/character filter before running genericEpisodeNumPattern:
	// every match starts with '第', an ASCII digit, or 'e'/'E'/'s'/'S'.
	first := trimmed[0]
	if first < 0x80 {
		if !((first >= '0' && first <= '9') || first == 'e' || first == 'E' || first == 's' || first == 'S') {
			return false
		}
	} else if !strings.HasPrefix(trimmed, "第") {
		return false
	}
	if m := genericEpisodeNumPattern.FindStringSubmatchIndex(trimmed); len(m) > 0 {
		for i := 2; i+1 < len(m); i += 2 {
			if m[i] < 0 {
				continue
			}
			if n, err := strconv.Atoi(trimmed[m[i]:m[i+1]]); err == nil && (episodeNum <= 0 || n == episodeNum) {
				return true
			}
		}
	}
	return false
}

// episodeDisplayTitle returns the normalized display title for an episode and
// reports whether the title is merely a generic episode-number placeholder
// (such as "第54集", "Episode 54", or "S01E54").
func episodeDisplayTitle(ep Episode) (title string, isGeneric bool) {
	trimmed := strings.TrimSpace(ep.Title)
	if trimmed == "" {
		if ep.EpisodeNum > 0 {
			return i18n.Tf("welcome.card.episodeNum", map[string]any{"episode": ep.EpisodeNum}), true
		}
		return fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum), true
	}
	if isGenericEpisodeTitle(trimmed, ep.EpisodeNum) {
		return trimmed, true
	}
	return trimmed, false
}

// episodeCardHeadline formats the episode headline for 16:9 cards without
// duplicating the number when the title is already generic (e.g. "第54集"
// instead of "54. 第54集").
func episodeCardHeadline(ep Episode) string {
	title, isGeneric := episodeDisplayTitle(ep)
	if isGeneric {
		return title
	}
	if ep.EpisodeNum > 0 {
		return fmt.Sprintf("%d. %s", ep.EpisodeNum, title)
	}
	return title
}

func episodeTooltipText(ep Episode) string {
	headline := episodeCardHeadline(ep)
	parts := []string{headline}
	if ep.Runtime > 0 {
		parts = append(parts, model.FormatVideoTime(ep.Runtime.Seconds(), false))
	}
	if ep.Watched {
		parts = append(parts, i18n.T("welcome.detail.watched"))
	} else if ep.Progress > 0 && ep.Runtime > 0 {
		pct := int(float64(ep.Progress) / float64(ep.Runtime) * 100)
		if pct > 0 && pct < 100 {
			parts = append(parts, i18n.Tf("welcome.card.progressPct", map[string]any{"pct": pct}))
		}
	}
	return strings.Join(parts, " · ")
}

func seasonHasMeaningfulEpisodeTitles(eps []Episode) bool {
	if len(eps) == 0 {
		return false
	}
	sample := min(len(eps), 60)
	meaningful := 0
	for i := 0; i < sample; i++ {
		if _, generic := episodeDisplayTitle(eps[i]); !generic {
			meaningful++
		}
	}
	return meaningful*10 >= sample*3
}

func resolveEpisodeViewMode(pref string, eps []Episode) string {
	switch pref {
	case episodeViewGrid, episodeViewList, episodeViewCards:
		return pref
	}
	if len(eps) <= 100 && seasonHasMeaningfulEpisodeTitles(eps) {
		return episodeViewList
	}
	return episodeViewGrid
}

func sameEpisode(a, b *Episode) bool {
	if a == nil || b == nil {
		return false
	}
	if a.unavailable || b.unavailable {
		return false
	}
	if a.ID != "" && b.ID != "" {
		return a.ID == b.ID
	}
	return a.SeasonNum == b.SeasonNum && a.EpisodeNum == b.EpisodeNum
}

func seasonHasAnyWatchActivity(season *Season) bool {
	if season == nil {
		return false
	}
	for i := range season.Episodes {
		if season.Episodes[i].Watched || season.Episodes[i].Progress > 0 {
			return true
		}
	}
	return false
}

func seasonWatchedCount(eps []Episode) int {
	n := 0
	for i := range eps {
		if eps[i].Watched {
			n++
		}
	}
	return n
}

func orderedSeasonEpisodes(eps []Episode, desc bool) []Episode {
	if !desc || len(eps) <= 1 {
		return eps
	}
	out := make([]Episode, len(eps))
	for i := range eps {
		out[i] = eps[len(eps)-1-i]
	}
	return out
}

type episodeRangeChunk struct {
	index      int
	start      int
	end        int
	label      string
	hasTarget  bool
	allWatched bool
	episodes   []Episode
}

func episodeRangeLabel(chunk []Episode, startIdx int) string {
	if len(chunk) == 0 {
		return ""
	}
	firstNum := chunk[0].EpisodeNum
	if firstNum <= 0 {
		firstNum = startIdx + 1
	}
	lastNum := chunk[len(chunk)-1].EpisodeNum
	if lastNum <= 0 {
		lastNum = startIdx + len(chunk)
	}
	if len(chunk) == 1 || firstNum == lastNum {
		return strconv.Itoa(firstNum)
	}
	return fmt.Sprintf("%d–%d", firstNum, lastNum)
}

func buildEpisodeRanges(ordered []Episode, pageSize int, target *Episode) []episodeRangeChunk {
	if len(ordered) == 0 {
		return nil
	}
	if pageSize <= 0 {
		pageSize = episodeRangePageSize
	}
	total := (len(ordered) + pageSize - 1) / pageSize
	chunks := make([]episodeRangeChunk, 0, total)
	for i := 0; i < len(ordered); i += pageSize {
		end := min(i+pageSize, len(ordered))
		slice := ordered[i:end]
		hasTarget := false
		allWatched := len(slice) > 0
		for j := range slice {
			ep := &slice[j]
			if !hasTarget && target != nil && sameEpisode(ep, target) {
				hasTarget = true
			}
			if !ep.Watched {
				allWatched = false
			}
		}
		chunks = append(chunks, episodeRangeChunk{
			index:      len(chunks),
			start:      i,
			end:        end,
			label:      episodeRangeLabel(slice, i),
			hasTarget:  hasTarget,
			allWatched: allWatched,
			episodes:   slice,
		})
	}
	return chunks
}

func initialEpisodePageForSeason(season *Season, desc bool) int {
	if season == nil || len(season.Episodes) <= episodeRangePageSize {
		return 0
	}
	if !seasonHasAnyWatchActivity(season) {
		return 0
	}
	target, ok := detailSmartTargetEpisodeInSeasons([]Season{*season})
	if !ok || target == nil {
		return 0
	}
	ordered := orderedSeasonEpisodes(season.Episodes, desc)
	for i := range ordered {
		if sameEpisode(&ordered[i], target) {
			return i / episodeRangePageSize
		}
	}
	return 0
}

func filterSeasonEpisodes(ordered []Episode, rawQuery string) (matches []Episode, totalMatches int) {
	return filterSeasonEpisodesWithPinyin(ordered, rawQuery, "")
}

func filterSeasonEpisodesWithPinyin(ordered []Episode, rawQuery, pinyin string) (matches []Episode, totalMatches int) {
	q := strings.TrimSpace(rawQuery)
	if q == "" || len(ordered) == 0 {
		return nil, 0
	}

	// Range query such as "50-60" or "50~60"
	if m := episodeRangeQueryPattern.FindStringSubmatch(q); len(m) == 3 {
		a, errA := strconv.Atoi(m[1])
		b, errB := strconv.Atoi(m[2])
		if errA == nil && errB == nil {
			lo, hi := min(a, b), max(a, b)
			for i := range ordered {
				ep := ordered[i]
				if ep.EpisodeNum >= lo && ep.EpisodeNum <= hi {
					totalMatches++
					if len(matches) < episodeSearchMaxResults {
						matches = append(matches, ep)
					}
				}
			}
			return matches, totalMatches
		}
	}

	// Numeric or episode-code query (e.g. "54", "E54", "第54集", "S01E54"):
	// prioritize exact episode number matches ahead of partial matches.
	if m := episodeNumExtractPattern.FindStringSubmatch(q); len(m) == 2 {
		if num, err := strconv.Atoi(m[1]); err == nil && num > 0 {
			numStr := strconv.Itoa(num)
			qLower := strings.ToLower(q)
			var exact, partial []Episode
			for i := range ordered {
				ep := ordered[i]
				if ep.EpisodeNum == num {
					exact = append(exact, ep)
					continue
				}
				epCode := strings.ToLower(fmt.Sprintf("s%02de%02d", ep.SeasonNum, ep.EpisodeNum))
				if strings.Contains(strconv.Itoa(ep.EpisodeNum), numStr) ||
					strings.Contains(epCode, qLower) ||
					strings.Contains(strings.ToLower(ep.Title), qLower) {
					partial = append(partial, ep)
				}
			}
			totalMatches = len(exact) + len(partial)
			matches = make([]Episode, 0, min(totalMatches, episodeSearchMaxResults))
			for _, ep := range exact {
				if len(matches) >= episodeSearchMaxResults {
					break
				}
				matches = append(matches, ep)
			}
			for _, ep := range partial {
				if len(matches) >= episodeSearchMaxResults {
					break
				}
				matches = append(matches, ep)
			}
			return matches, totalMatches
		}
	}

	// General text search against title, overview, episode code, or episode number.
	qLower := strings.ToLower(q)
	for i := range ordered {
		ep := ordered[i]
		epCode := strings.ToLower(fmt.Sprintf("s%02de%02d", ep.SeasonNum, ep.EpisodeNum))
		if strings.Contains(strings.ToLower(ep.Title), qLower) ||
			strings.Contains(strings.ToLower(ep.Overview), qLower) ||
			strings.Contains(epCode, qLower) ||
			strings.Contains(strconv.Itoa(ep.EpisodeNum), qLower) || tvPinyinMatch(ep.Title, pinyin) {
			totalMatches++
			if len(matches) < episodeSearchMaxResults {
				matches = append(matches, ep)
			}
		}
	}
	return matches, totalMatches
}

func episodeProgressPct(ep Episode) float32 {
	if ep.Progress <= 0 || ep.Runtime <= 0 {
		return 0
	}
	pct := float32(ep.Progress) / float32(ep.Runtime) * 100
	if pct < 3 {
		return 3
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// renderLargeSeasonEpisodes renders the high-density episode navigator for seasons
// with more than largeEpisodeThreshold episodes (e.g. 40, 120, 1286 episodes).
func (w *WelcomeWindow) renderLargeSeasonEpisodes(
	viewCtx context.Context,
	stills *episodeStillHistory,
	det *MediaDetail,
	activeSeason *Season,
	paginating bool,
	scraping bool,
	colors func() studio.Colors,
) {
	if activeSeason == nil || len(activeSeason.Episodes) == 0 {
		return
	}
	// Search the same timeline shown by the toolbar, including any newly
	// loaded catalog episodes that are absent from the local library cache.
	w.tvSearchSeason.Set(activeSeason)
	ui.OnCleanup(func() {
		if w.tvSearchSeason.Peek() == activeSeason {
			w.tvSearchSeason.Set(nil)
		}
	})

	var targetEp *Episode
	if seasonHasAnyWatchActivity(activeSeason) {
		if ep, ok := detailSmartTargetEpisodeInSeasons([]Season{*activeSeason}); ok {
			targetEp = ep
		}
	}
	watchedCount := seasonWatchedCount(activeSeason.Episodes)

	ui.Column().
		Label("Detail Large Episode Navigator").
		Style(s.Width(s.Fill), s.Gap(14)).
		Children(func() {
			// 1. Stable toolbar (Search/Jump input lives here so keystrokes never lose focus)
			w.renderLargeEpisodeToolbar(activeSeason, targetEp, watchedCount, colors)

			// 2. Reactive range bar + paged episode collection
			ui.Dynamic(func() {
				desc := w.detailEpisodeDesc.Get()
				query := strings.TrimSpace(w.detailEpisodeQuery.Get())
				viewMode := resolveEpisodeViewMode(w.detailEpisodeView.Get(), activeSeason.Episodes)
				ordered := orderedSeasonEpisodes(activeSeason.Episodes, desc)

				if query != "" {
					matches, totalMatches := filterSeasonEpisodes(ordered, query)
					if len(matches) == 0 {
						w.renderEpisodeEmptySearch(colors)
						return
					}
					ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						if totalMatches > len(matches) {
							ui.Text(i18n.Tf("welcome.detail.epMatchCount", map[string]any{
								"shown": len(matches),
								"total": totalMatches,
							})).Style(
								s.FontSize(12),
								s.FontFeatures("tnum"),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextMuted) }),
							)
						}
						w.renderEpisodeCollection(viewCtx, stills, det, activeSeason, matches, targetEp, viewMode, false, scraping, colors)
					})
					return
				}

				ranges := buildEpisodeRanges(ordered, episodeRangePageSize, targetEp)
				if len(ranges) == 0 {
					return
				}
				pageIdx := w.detailEpisodePage.Get()
				if pageIdx < 0 {
					pageIdx = 0
				} else if pageIdx >= len(ranges) {
					pageIdx = len(ranges) - 1
				}
				activeRange := ranges[pageIdx]
				showTrailing := paginating && (pageIdx == len(ranges)-1 || desc && pageIdx == 0)

				ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
					if len(ranges) > 1 {
						w.renderEpisodeRangeBar(det.ID, activeSeason.Number, ranges, pageIdx, targetEp, colors)
					}
					w.renderEpisodeCollection(viewCtx, stills, det, activeSeason, activeRange.episodes, targetEp, viewMode, showTrailing, scraping, colors)
				})
			})
		})
}

func (w *WelcomeWindow) episodePillSize() s.Attr {
	return s.Dynamic(func() s.Attr {
		if tk := w.layoutTokens(); tk.BigScreen {
			h := tk.Chrome.TabPillHeight
			return s.Of(s.Height(h), s.MinHeight(h), s.Radius(h/2))
		}
		return s.Attr{}
	})
}

func (w *WelcomeWindow) episodeToolbarFont(size float32) s.Attr {
	return s.Dynamic(func() s.Attr {
		if tk := w.layoutTokens(); tk.BigScreen {
			return s.FontSize(tk.Type.Meta)
		}
		return s.FontSize(size)
	})
}

func (w *WelcomeWindow) renderLargeEpisodeToolbar(
	activeSeason *Season,
	targetEp *Episode,
	watchedCount int,
	colors func() studio.Colors,
) {
	ui.Row().
		Label("Detail Episode Toolbar").
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(10),
			s.Wrap(true),
		).Children(func() {
		// Left cluster: Quick Jump / Search field
		ui.Row().
			Role(ui.RoleNone).
			Style(
				s.Align(s.Center),
				s.Gap(8),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() && !isFoldableUnfoldedPortrait() {
						return s.Of(s.Width(s.Fill), s.MinWidth(0))
					}
					return s.NoShrink(true)
				}),
			).Children(func() {
			inp := ui.TextInputBase(w.detailEpisodeQuery).
				Search().
				Placeholder(i18n.T("welcome.detail.epSearchPlaceholder"))
			w.registerTVInput(w.currentFocusScope(), "episode-search", inp, w.detailEpisodeQuery, false, nil)
			w.bindTVSearchKeys(inp)
			inp.Label("Detail Episode Search")

			inp.Style(
				s.Height(32),
				s.MinHeight(32),
				s.Padding(3, 28, 3, 32),
				s.Radius(16),
				s.BorderWidth(0),
				s.FontSize(12.5),
				ui.Animate(studio.RowTransition),
				s.Dynamic(func() s.Attr {
					sc := colors()
					bg := s.RGBA(15, 23, 42, 0.055)
					hoverBg := s.RGBA(15, 23, 42, 0.09)
					focusBg := s.RGBA(15, 23, 42, 0.11)
					if sc.Dark {
						bg = s.RGBA(255, 255, 255, 0.08)
						hoverBg = s.RGBA(255, 255, 255, 0.13)
						focusBg = s.RGBA(255, 255, 255, 0.16)
					}
					if strings.TrimSpace(w.detailEpisodeQuery.Get()) != "" {
						if sc.Dark {
							bg = sc.Brand.Alpha(0.16)
						} else {
							bg = sc.Brand.Alpha(0.11)
						}
					}
					widthAttr := s.Width(204)
					if tk := w.layoutTokens(); tk.BigScreen {
						h := tk.Chrome.TabPillHeight
						widthAttr = s.Of(s.Width(tk.Chrome.SearchWidth), s.Height(h), s.MinHeight(h), s.Radius(h/2),
							s.Padding(3, 12, 3, 32), s.FontSize(tk.Type.Body), studio.BigScreenFocusPillAttr(sc, tk))
					}
					if isCompactLayout() && !isFoldableUnfoldedPortrait() {
						widthAttr = s.Width(s.Fill)
					}
					return s.Of(
						widthAttr,
						s.Background(bg),
						s.TextColor(sc.TextPrimary),
						s.Hover(s.Background(hoverBg)),
						s.Focused(s.Background(focusBg)),
					)
				}),
			)

			inp.Children(func() {
				ui.Box().
					Role(ui.RoleNone).
					PassThrough(true).
					Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Bottom(0),
						s.Left(10),
						s.Width(14),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
					welcomeLineIcon("search", 13, 1.85, func(dark bool) s.Color {
						if strings.TrimSpace(w.detailEpisodeQuery.Get()) != "" {
							return colors().Brand
						}
						return studio.SubtleIconColor(dark)
					})
				})

				ui.Show(func() bool { return !w.isBigScreen() && w.detailEpisodeQuery.Get() != "" }, func() {
					ui.Box().Style(
						s.Position(s.Absolute),
						s.Top(0),
						s.Bottom(0),
						s.Right(6),
						s.Justify(s.Center),
					).Children(func() {
						ui.ButtonBase().
							FocusRing(false).
							Label("Clear Episode Search").
							OnClick(func() {
								w.detailEpisodeQuery.Set("")
								inp.Focus()
							}).
							Style(
								s.Width(18),
								s.Height(18),
								s.Radius(9),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									sc := colors()
									if sc.Dark {
										return s.Of(
											s.Background(s.RGBA(255, 255, 255, 0.14)),
											s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24))),
										)
									}
									return s.Of(
										s.Background(s.RGBA(15, 23, 42, 0.10)),
										s.Hover(s.Background(s.RGBA(15, 23, 42, 0.18))),
									)
								}),
							).Children(func() {
							welcomeLineIcon("x", 10, 2.1, studio.PrimaryIconColor)
						})
					})
				})
			})
			// Place the TV clear action beside the input so the D-pad can
			// reach it without moving the text caret.
			ui.Show(func() bool { return w.isBigScreen() && w.detailEpisodeQuery.Get() != "" }, func() {
				w.tvButton("episode-clear", w.clearEpisodeSearch).Label("Clear Episode Search").Style(tvTactileIconBtnStyle(colors)).Children(func() {
					welcomeLineIcon("x", 18, 2.1, studio.PrimaryIconColor)
				})
			})
		})

		// Right cluster: Watched summary + Sort Order + View Mode switcher
		ui.Row().
			Role(ui.RoleNone).
			Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).
			Children(func() {
				if watchedCount > 0 {
					ui.Show(func() bool { return !isCompactLayout() }, func() {
						ui.Text(i18n.Tf("welcome.detail.epWatchedSummary", map[string]any{
							"watched": watchedCount,
							"total":   len(activeSeason.Episodes),
						})).Style(
							w.episodeToolbarFont(12),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.Dynamic(func() s.Attr { return s.TextColor(colors().TextSecondary) }),
						)
					})
				}

				// Sort order pill (Asc / Desc)
				w.tvButton("episode-sort", func() {
					next := !w.detailEpisodeDesc.Peek()
					w.detailEpisodeDesc.Set(next)
					w.detailEpisodePage.Set(0)
				}).FocusRing(false).Label("Detail Episode Sort Order").
					Style(
						s.Height(32),
						s.MinHeight(32),
						s.Padding(0, 11),
						s.Radius(16),
						w.episodePillSize(),
						s.BorderWidth(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(5),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						ui.Animate(studio.RowTransition),
						s.Dynamic(func() s.Attr {
							sc := colors()
							if sc.Dark {
								return s.Of(
									s.Background(s.RGBA(255, 255, 255, 0.08)),
									s.TextColor(sc.TextSecondary),
									s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14)), s.TextColor(sc.TextPrimary)),
								)
							}
							return s.Of(
								s.Background(s.RGBA(15, 23, 42, 0.055)),
								s.TextColor(sc.TextSecondary),
								s.Hover(s.Background(s.RGBA(15, 23, 42, 0.10)), s.TextColor(sc.TextPrimary)),
							)
						}),
					).Children(func() {
					ui.Dynamic(func() {
						desc := w.detailEpisodeDesc.Get()
						iconName := "arrow-up"
						lbl := i18n.T("welcome.detail.epSortAsc")
						if desc {
							iconName = "arrow-down"
							lbl = i18n.T("welcome.detail.epSortDesc")
						}
						ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(4)).Children(func() {
							welcomeLineIcon(iconName, 12.5, 2.0, studio.PrimaryIconColor)
							ui.Text(lbl).Role(ui.RoleNone).Style(
								w.episodeToolbarFont(12),
								s.FontWeight(s.Medium),
								s.SingleLine(true),
								s.Dynamic(func() s.Attr { return s.TextColor(colors().TextPrimary) }),
							)
						})
					})
				})

				// View mode segmented icon capsule (Number Grid / Compact List / Cards)
				w.renderEpisodeViewModeToggle(activeSeason.Episodes, colors)
			})
	})

	_ = targetEp
}

func (w *WelcomeWindow) renderEpisodeViewModeToggle(eps []Episode, colors func() studio.Colors) {
	type viewChoice struct {
		mode    string
		icon    string
		tooltip string
		label   string
	}
	choices := []viewChoice{
		{mode: episodeViewGrid, icon: "layout-grid", tooltip: i18n.T("welcome.detail.epViewGrid"), label: "Episode View Number Grid"},
		{mode: episodeViewList, icon: "playlist", tooltip: i18n.T("welcome.detail.epViewList"), label: "Episode View Compact List"},
		{mode: episodeViewCards, icon: "film", tooltip: i18n.T("welcome.detail.epViewCards"), label: "Episode View Cards"},
	}

	ui.Row().
		Label("Detail Episode View Mode").
		Style(
			s.Height(32),
			s.Padding(3),
			s.Gap(2),
			s.Radius(16),
			w.episodePillSize(),
			s.Align(s.Center),
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sc := colors()
				if sc.Dark {
					return s.Background(s.RGBA(255, 255, 255, 0.08))
				}
				return s.Background(s.RGBA(15, 23, 42, 0.055))
			}),
		).Children(func() {
		for _, ch := range choices {
			choice := ch
			w.tvButton("episode-view:"+choice.mode, func() {
				w.detailEpisodeView.Set(choice.mode)
			}).FocusRing(false).Label(choice.label).Tooltip(choice.tooltip).
				Style(
					s.Width(28),
					s.Height(26),
					s.Radius(13),
					s.Dynamic(func() s.Attr {
						if tk := w.layoutTokens(); tk.BigScreen {
							h := tk.Chrome.TabPillHeight - 6
							return s.Of(s.Width(h), s.Height(h), s.Radius(h/2))
						}
						return s.Attr{}
					}),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						active := resolveEpisodeViewMode(w.detailEpisodeView.Get(), eps) == choice.mode
						if active {
							if sc.Dark {
								return s.Of(
									s.Background(s.RGBA(255, 255, 255, 0.16)),
									s.Shadow(s.BoxShadow{Y: 1, Blur: 4, Color: s.RGBA(0, 0, 0, 0.30)}),
								)
							}
							return s.Of(
								s.Background(s.Hex("#FFFFFF")),
								s.Shadow(s.BoxShadow{Y: 1, Blur: 4, Color: s.RGBA(15, 23, 42, 0.10)}),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.Hover(s.Background(sc.HoverBg)),
						)
					}),
				).Children(func() {
				welcomeLineIcon(choice.icon, 13.5, 1.85, func(dark bool) s.Color {
					if resolveEpisodeViewMode(w.detailEpisodeView.Get(), eps) == choice.mode {
						return studio.PrimaryIconColor(dark)
					}
					return studio.SubtleIconColor(dark)
				})
			})
		}
	})
}

func (w *WelcomeWindow) renderEpisodeRangeBar(
	detID string,
	seasonNum int,
	ranges []episodeRangeChunk,
	activePage int,
	targetEp *Episode,
	colors func() studio.Colors,
) {
	scroll := w.scrollFor(fmt.Sprintf("ep-ranges:%s:s%d", detID, seasonNum))
	step := func(delta float32) {
		maxX := scroll.MaxX()
		if maxX <= 0 {
			return
		}
		base := scroll.X()
		if tx, _, ok := scroll.Target(); ok {
			base = tx
		}
		next := base + delta
		if next < 0 {
			next = 0
		} else if next > maxX {
			next = maxX
		}
		scroll.ScrollTo(next, 0, shelfScrollAnimation)
	}

	targetPage := -1
	for _, r := range ranges {
		if r.hasTarget {
			targetPage = r.index
			break
		}
	}

	ui.Row().
		Label("Detail Episode Range Bar").
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(8),
		).Children(func() {
		// Left: Horizontally scrollable range pills with optional compact step buttons
		ui.Box().
			Style(s.Position(s.Relative), s.Grow(1), s.MinWidth(0)).
			Children(func() {
				ui.Box().
					Label("Detail Episode Range Strip").
					Scrollbars(false).
					TrackScroll(scroll).
					OnScroll(w.shelfScrollHandler(scroll, w.scrollFor("detail"))).
					Style(s.Width(s.Fill), s.Overflow(s.ScrollX)).
					Children(func() {
						ui.Row().
							Style(s.Align(s.Center), s.Gap(6), s.Padding(1, 30, 1, 0)).
							Children(func() {
								for _, r := range ranges {
									chunk := r
									isActive := chunk.index == activePage
									choose := func() { w.detailEpisodePage.Set(chunk.index) }
									btn := ui.ButtonBase().FocusRing(false).Label("Episode Range " + chunk.label).OnClick(choose)
									btn.Style(
										s.Dynamic(func() s.Attr {
											if tk := w.layoutTokens(); tk.BigScreen {
												return s.Height(tk.Chrome.TabPillHeight)
											}
											return s.Of(s.Height(28), s.MinHeight(28))
										}),
										s.Padding(0, 11),
										s.Radius(14),
										s.BorderWidth(0),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.Gap(5),
										s.NoShrink(true),
										s.Cursor(s.CursorPointer),
										ui.Animate(studio.RowTransition),
										s.Dynamic(func() s.Attr {
											sc := colors()
											if isActive {
												return s.Of(
													s.Background(sc.PrimaryBg),
													s.TextColor(sc.PrimaryText),
												)
											}
											if sc.Dark {
												return s.Of(
													s.Background(s.RGBA(255, 255, 255, 0.07)),
													s.TextColor(sc.TextSecondary),
													s.Hover(s.Background(s.RGBA(255, 255, 255, 0.13)), s.TextColor(sc.TextPrimary)),
												)
											}
											return s.Of(
												s.Background(s.RGBA(15, 23, 42, 0.045)),
												s.TextColor(sc.TextSecondary),
												s.Hover(s.Background(s.RGBA(15, 23, 42, 0.09)), s.TextColor(sc.TextPrimary)),
											)
										}),
									)
									w.bindTVTab(btn, "episode-range:"+strconv.Itoa(chunk.index), func() bool { return isActive }, choose, colors)
									btn.Children(func() {
										if chunk.hasTarget {
											ui.Box().Role(ui.RoleNone).Style(
												s.Width(5),
												s.Height(5),
												s.Radius(2.5),
												s.NoShrink(true),
												s.Dynamic(func() s.Attr {
													return s.Background(colors().Brand)
												}),
											)
										}
										ui.Text(chunk.label).Role(ui.RoleNone).Style(
											s.Dynamic(func() s.Attr {
												if tk := w.layoutTokens(); tk.BigScreen {
													return s.FontSize(tk.Type.Meta)
												}
												return s.FontSize(12)
											}),
											s.FontFeatures("tnum"),
											s.SingleLine(true),
											s.FontWeight(func() s.Weight {
												if isActive {
													return s.Semibold
												}
												return s.Medium
											}()),
										)
										if chunk.allWatched && !chunk.hasTarget {
											welcomeLineIcon("check", 10, 2.2, func(dark bool) s.Color {
												if isActive {
													return colors().PrimaryText
												}
												return colors().Positive.Alpha(0.85)
											})
										}
									})
								}
							})
					})

				// Compact left/right stepper buttons for long range strips (desktop only)
				ui.Show(func() bool { return !w.isBigScreen() && !isCompactLayout() && scroll.X() > shelfEdgeEpsilon }, func() {
					w.renderCompactRangeArrow("Scroll Left Episode Ranges", "chevron-left", s.Left(0), func() { step(-260) }, colors)
				})
				ui.Show(func() bool {
					if w.isBigScreen() || isCompactLayout() {
						return false
					}
					maxX := scroll.MaxX()
					return maxX > shelfEdgeEpsilon && scroll.X() < maxX-shelfEdgeEpsilon
				}, func() {
					w.renderCompactRangeArrow("Scroll Right Episode Ranges", "chevron-right", s.Right(0), func() { step(260) }, colors)
				})
			})

		// Locate current/next-up episode pill when it lives on another page
		if targetEp != nil && targetPage >= 0 && targetPage != activePage {
			w.tvButton("episode-locate", func() {
				if w.isBigScreenPeek() {
					w.rememberFocus(w.currentFocusScope(), fmt.Sprintf("episode:S%02dE%02d", targetEp.SeasonNum, targetEp.EpisodeNum))
				}
				w.detailEpisodePage.Set(targetPage)
				if maxX := scroll.MaxX(); maxX > 0 {
					scroll.ScrollTo(min(maxX, max(float32(0), float32(targetPage)*82-120)), 0, shelfScrollAnimation)
				}
			}).FocusRing(false).Label("Locate Current Episode").
				Style(
					s.Height(28),
					s.MinHeight(28),
					s.Padding(0, 10),
					s.Radius(14),
					w.episodePillSize(),
					s.BorderWidth(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Gap(5),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					ui.Animate(studio.RowTransition),
					s.Dynamic(func() s.Attr {
						sc := colors()
						if sc.Dark {
							return s.Of(
								s.Background(sc.Brand.Alpha(0.18)),
								s.TextColor(sc.Brand),
								s.Hover(s.Background(sc.Brand.Alpha(0.28))),
							)
						}
						return s.Of(
							s.Background(sc.Brand.Alpha(0.11)),
							s.TextColor(sc.Brand),
							s.Hover(s.Background(sc.Brand.Alpha(0.18))),
						)
					}),
				).Children(func() {
				welcomeFilledPlayIcon(8.5, detailBrandIconColor)
				ui.Text(i18n.Tf("welcome.detail.epLocateCurrent", map[string]any{
					"episode": targetEp.EpisodeNum,
				})).Role(ui.RoleNone).Style(
					w.episodeToolbarFont(11.5),
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
				)
			})
		}

		// Quick range jump dropdown when there are many ranges (e.g. 26 ranges for 1286 eps)
		if len(ranges) > episodeRangeDropdownThreshold {
			vals := make([]string, len(ranges))
			labels := make(map[string]string, len(ranges))
			for _, r := range ranges {
				k := strconv.Itoa(r.index)
				vals[r.index] = k
				labels[k] = r.label
			}
			selSig := ui.NewSignal(strconv.Itoa(activePage))
			open := ui.NewSignal(false)
			picker := studio.SelectNamed(selSig, vals, func(k string) string {
				if lbl, ok := labels[k]; ok {
					return lbl
				}
				return k
			}, colors, studio.WithSelectMenuMinWidth(136), studio.WithSelectOpen(open),
				studio.WithSelectTV(studio.TVControls{Popup: w.bindTVMenu})).
				Label("Detail Episode Range Select").
				Tooltip(i18n.T("welcome.detail.epRangeSelect")).
				Style(s.Height(28), s.MinHeight(28), s.NoShrink(true), w.episodePillSize(), s.Dynamic(func() s.Attr {
					return studio.BigScreenFocusPillAttr(colors(), w.layoutTokens())
				})).
				OnChange(func() {
					if idx, err := strconv.Atoi(selSig.Peek()); err == nil && idx >= 0 && idx < len(ranges) {
						w.detailEpisodePage.Set(idx)
						if maxX := scroll.MaxX(); maxX > 0 {
							scroll.ScrollTo(min(maxX, max(float32(0), float32(idx)*82-120)), 0, shelfScrollAnimation)
						}
					}
				})
			picker.Element().OnKey(w.tvKey)
			w.registerFocusElement(w.currentFocusScope(), "episode-picker", picker.Element(), false, func() { open.Set(true) })
		}
	})
}

func (w *WelcomeWindow) renderCompactRangeArrow(label, iconName string, sideAttr s.Attr, onClick func(), colors func() studio.Colors) {
	ui.ButtonBase().
		FocusRing(false).
		Label(label).
		OnClick(onClick).
		MaterialFunc(func() ui.Material {
			return shelfNavGlassMaterial(w.isReducedGlass())
		}).
		Style(
			s.Position(s.Absolute),
			s.Top(0),
			sideAttr,
			s.ZIndex(4),
			s.Width(28),
			s.Height(28),
			s.Radius(14),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Enter(s.Opacity(0), s.Scale(0.9)),
			s.Exit(s.Opacity(0), s.Scale(0.9)),
			s.Dynamic(func() s.Attr {
				return shelfNavGlassStyle(colors(), w.isReducedGlass())
			}),
		).Children(func() {
		welcomeLineIcon(iconName, 14, 2.0, studio.PrimaryIconColor)
	})
}

func (w *WelcomeWindow) renderEpisodeCollection(
	viewCtx context.Context,
	stills *episodeStillHistory,
	det *MediaDetail,
	activeSeason *Season,
	episodes []Episode,
	targetEp *Episode,
	viewMode string,
	showTrailing bool,
	scraping bool,
	colors func() studio.Colors,
) {
	detailScroll := w.scrollFor("detail")
	switch viewMode {
	case episodeViewCards:
		batchSize := detailEpisodeCardsBatchSize
		if viewportSizePeek().Height > 1100 {
			batchSize = 16
		}
		initLimit := min(len(episodes), batchSize)
		if targetEp != nil {
			for i := range episodes {
				if sameEpisode(&episodes[i], targetEp) {
					if i+4 > initLimit {
						initLimit = min(len(episodes), i+4)
					}
					break
				}
			}
		}
		limit := ui.NewSignal(initLimit)
		if len(episodes) > initLimit {
			ui.Watch(func() bool {
				if limit.Get() >= len(episodes) {
					return false
				}
				maxY := detailScroll.MaxY()
				return maxY > 0 && detailScroll.Y() >= maxY-420
			}, func(nearEnd, _ bool) {
				if nearEnd {
					if cur := limit.Peek(); cur < len(episodes) {
						limit.Set(min(cur+batchSize, len(episodes)))
					}
				}
			})
		}
		type indexedCardEp struct {
			idx int
			ep  Episode
		}
		visibleCards := func() []indexedCardEp {
			n := min(limit.Get(), len(episodes))
			out := make([]indexedCardEp, n)
			for i := range n {
				out[i] = indexedCardEp{idx: i, ep: episodes[i]}
			}
			return out
		}
		ui.Box().
			Label("Detail Episodes Card Grid").
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(220))),
							s.GapX(14),
							s.GapY(18),
						)
					}
					return s.Of(
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(228))),
						s.GapX(16),
						s.GapY(20),
					)
				}),
			).Children(func() {
			seasonBackdrop, seasonPoster := "", ""
			if activeSeason != nil {
				seasonBackdrop = activeSeason.BackdropKey
				seasonPoster = activeSeason.PosterKey
			}
			ui.For(visibleCards, func(ic indexedCardEp) int { return ic.idx }, func(ic indexedCardEp) {
				art := w.episodeArtwork(viewCtx, stills, ic.ep, nil, seasonBackdrop, det.BackdropKey, seasonPoster, det.PosterKey)
				w.renderEpisodeCardSized(det, ic.ep, art, true, scraping, colors)
			})
			ui.Show(func() bool { return limit.Get() < len(episodes) || showTrailing }, func() {
				trailingCount := 2
				if rem := len(episodes) - limit.Peek(); rem > 0 {
					trailingCount = min(rem, 4)
				}
				renderDetailEpisodesTrailingSkeleton(trailingCount, true, colors)
			})
		})

	case episodeViewList:
		initLimit := min(len(episodes), detailEpisodeListBatchSize)
		if targetEp != nil {
			for i := range episodes {
				if sameEpisode(&episodes[i], targetEp) {
					if i+4 > initLimit {
						initLimit = min(len(episodes), i+4)
					}
					break
				}
			}
		}
		limit := ui.NewSignal(initLimit)
		if len(episodes) > initLimit {
			ui.Watch(func() bool {
				if limit.Get() >= len(episodes) {
					return false
				}
				maxY := detailScroll.MaxY()
				return maxY > 0 && detailScroll.Y() >= maxY-420
			}, func(nearEnd, _ bool) {
				if nearEnd {
					if cur := limit.Peek(); cur < len(episodes) {
						limit.Set(min(cur+detailEpisodeListBatchSize, len(episodes)))
					}
				}
			})
		}
		type indexedListEp struct {
			idx int
			ep  Episode
		}
		visibleRows := func() []indexedListEp {
			n := min(limit.Get(), len(episodes))
			out := make([]indexedListEp, n)
			for i := range n {
				out[i] = indexedListEp{idx: i, ep: episodes[i]}
			}
			return out
		}
		ui.Box().
			Label("Detail Episodes Compact List").
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(240))),
							s.GapX(10),
							s.GapY(8),
						)
					}
					return s.Of(
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(248))),
						s.GapX(10),
						s.GapY(8),
					)
				}),
			).Children(func() {
			ui.For(visibleRows, func(ir indexedListEp) int { return ir.idx }, func(ir indexedListEp) {
				w.renderEpisodeCompactRow(det, ir.ep, sameEpisode(&ir.ep, targetEp), colors)
			})
			ui.Show(func() bool { return limit.Get() < len(episodes) || showTrailing }, func() {
				for range 2 {
					detailShimmerBox("", 10, false, true, colors,
						s.Width(s.Fill),
						s.BorderWidth(1),
						s.Dynamic(func() s.Attr {
							h := float32(56)
							if w.isBigScreen() {
								h = 74
							}
							return s.Of(s.Height(h), s.BorderColor(colors().CardBorder))
						}),
					)
				}
			})
		})

	default: // episodeViewGrid (ultra-compact numbered matrix)
		ui.Box().
			Label("Detail Episodes Number Grid").
			Style(
				s.Width(s.Fill),
				s.Align(s.Start),
				s.Dynamic(func() s.Attr {
					if isCompactLayout() {
						return s.Of(
							s.Columns(s.RepeatAutoFill(s.Fr(1).Min(62))),
							s.GapX(7),
							s.GapY(7),
						)
					}
					return s.Of(
						s.Columns(s.RepeatAutoFill(s.Fr(1).Min(74))),
						s.GapX(8),
						s.GapY(8),
					)
				}),
			).Children(func() {
			for _, ep := range episodes {
				w.renderEpisodeNumberTile(det, ep, sameEpisode(&ep, targetEp), colors)
			}
			if showTrailing {
				for range 6 {
					detailShimmerBox("", 10, false, true, colors,
						s.Width(s.Fill),
						s.Height(44),
						s.BorderWidth(1),
						s.Dynamic(func() s.Attr { return s.BorderColor(colors().CardBorder) }),
					)
				}
			}
		})
	}
}

func (w *WelcomeWindow) renderEpisodeNumberTile(
	det *MediaDetail,
	ep Episode,
	isTarget bool,
	colors func() studio.Colors,
) {
	if ep.unavailable {
		renderUnavailableSpecial(ep, false, colors, s.Width(s.Fill))
		return
	}
	epCode := fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum)
	epTitle, _ := episodeDisplayTitle(ep)
	numText := strconv.Itoa(ep.EpisodeNum)
	if ep.Special {
		numText = "SP"
	} else if ep.EpisodeNum <= 0 {
		numText = epCode
	}
	progressPct := episodeProgressPct(ep)

	var tileBtn ui.Element
	tileBtn = w.tvButton("episode:"+epCode, func() {
		w.capturePlayerLaunchOrigin(tileBtn, 10)
		w.playEpisode(&ep)
	}).
		FocusRing(false).
		Label(epCode+" "+epTitle).
		Tooltip(episodeTooltipText(ep)).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Height(44),
			s.Radius(10),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(4),
			s.Cursor(s.CursorPointer),
			ui.Animate(studio.RowTransition),
			s.Pressed(s.Scale(0.96)),
			s.Dynamic(func() s.Attr {
				sc := colors()
				switch {
				case isTarget:
					bg := sc.Brand.Alpha(0.11)
					hoverBg := sc.Brand.Alpha(0.18)
					border := sc.Brand.Alpha(0.45)
					if sc.Dark {
						bg = sc.Brand.Alpha(0.18)
						hoverBg = sc.Brand.Alpha(0.26)
						border = sc.Brand.Alpha(0.58)
					}
					return s.Of(
						s.Background(bg),
						s.BorderColor(border),
						s.TextColor(sc.Brand),
						s.Hover(s.Background(hoverBg), s.BorderColor(sc.Brand), s.Y(-1)),
					)
				case ep.Watched:
					bg := s.RGBA(15, 23, 42, 0.025)
					if sc.Dark {
						bg = s.RGBA(255, 255, 255, 0.03)
					}
					return s.Of(
						s.Background(bg),
						s.BorderColor(sc.Hairline),
						s.TextColor(sc.TextMuted),
						s.Hover(s.Background(sc.HoverBg), s.BorderColor(sc.WellHoverBorder), s.TextColor(sc.TextPrimary)),
					)
				default:
					return s.Of(
						s.Background(sc.TileSurface),
						s.BorderColor(sc.CardBorder),
						s.TextColor(sc.TextPrimary),
						s.Hover(
							s.Background(sc.CardBg),
							s.BorderColor(sc.WellHoverBorder),
							s.Y(-1),
							s.Shadow(s.BoxShadow{Y: 4, Blur: 10, Color: sc.Shadow}),
						),
					)
				}
			}),
		).Children(func() {
		if isTarget {
			welcomeFilledPlayIcon(8.5, detailBrandIconColor)
		}
		ui.Text(numText).
			Role(ui.RoleNone).
			Label("Episode Tile "+epCode).
			Style(
				s.FontWeight(func() s.Weight {
					if isTarget || !ep.Watched {
						return s.Semibold
					}
					return s.Medium
				}()),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					fs := float32(13.5)
					if tk := w.layoutTokens(); tk.BigScreen {
						fs = tk.Type.Control
					}
					return s.FontSize(fs)
				}),
			)

		// Top-left offline / downloading micro-dot
		if ep.IsOffline || ep.IsDownloading {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(5),
					s.Left(5),
					s.Width(5),
					s.Height(5),
					s.Radius(2.5),
					s.Dynamic(func() s.Attr {
						if ep.IsOffline {
							return s.Background(colors().Positive)
						}
						return s.Background(colors().Brand)
					}),
				)
		}

		// Top-right subtle watched checkmark
		if ep.Watched {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Top(4),
					s.Right(5),
				).Children(func() {
				welcomeLineIcon("check", 9.5, 2.3, detailPositiveIconColor)
			})
		}

		// Bottom 3px progress bar when partially watched
		if progressPct > 0 {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Height(3),
					s.Dynamic(func() s.Attr {
						if colors().Dark {
							return s.Background(s.RGBA(255, 255, 255, 0.14))
						}
						return s.Background(s.RGBA(15, 23, 42, 0.08))
					}),
				).Children(func() {
				ui.Box().Style(
					s.Width(s.Percent(progressPct)),
					s.Height(3),
					s.Background(studio.AccentBlue),
				)
			})
		}
	})

	_ = det
}

func (w *WelcomeWindow) episodeContextMenu(det *MediaDetail, ep Episode, epCode string, play func()) func(*ui.Menu) {
	return func(m *ui.Menu) {
		m.Item(i18n.T("welcome.spotlight.playNow")).OnClick(play)
		if det == nil {
			return
		}
		if det.ID != "" && ep.ID != "" && w.deps.Library != nil {
			watchLabel := i18n.T("welcome.detail.markWatched")
			if ep.Watched {
				watchLabel = i18n.T("welcome.detail.markUnwatched")
			}
			m.Item(watchLabel).OnClick(func() {
				_ = w.deps.Library.MarkWatched(det.ID, ep.ID, !ep.Watched)
				w.Refresh()
			})
		}
		if req, available := w.selectedDownload(det, &ep, epCode); available {
			m.Item(i18n.T("welcome.detail.download")).OnClick(func() {
				w.enqueueDetailDownload(req)
			})
		}
	}
}

func (w *WelcomeWindow) renderEpisodeCompactRow(
	det *MediaDetail,
	ep Episode,
	isTarget bool,
	colors func() studio.Colors,
) {
	hovered := ui.NewSignal(false)
	if ep.unavailable {
		renderUnavailableSpecial(ep, false, colors, s.Width(s.Fill))
		return
	}
	epCode := fmt.Sprintf("S%02dE%02d", ep.SeasonNum, ep.EpisodeNum)
	epTitle, _ := episodeDisplayTitle(ep)
	numText := strconv.Itoa(ep.EpisodeNum)
	if ep.Special {
		numText = "SP"
	} else if ep.EpisodeNum <= 0 {
		numText = epCode
	}
	progressPct := episodeProgressPct(ep)

	metaParts := make([]string, 0, 2)
	if ep.Runtime > 0 {
		metaParts = append(metaParts, model.FormatVideoTime(ep.Runtime.Seconds(), false))
	}
	if ov := strings.TrimSpace(ep.Overview); ov != "" {
		metaParts = append(metaParts, ov)
	} else if d := strings.TrimSpace(ep.AirDate); d != "" {
		metaParts = append(metaParts, d)
	}
	metaLine := strings.Join(metaParts, " · ")

	ui.Box().
		OnHover(hovered.Set).
		Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Radius(10),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			ui.Animate(studio.RowTransition),
			s.Dynamic(func() s.Attr {
				sc := colors()
				tk := w.layoutTokens()
				h := float32(56)
				if tk.BigScreen {
					h = 74
				}
				dim := s.Of(s.Height(h), s.Radius(tk.Card.Radius))
				switch {
				case isTarget:
					bg := sc.Brand.Alpha(0.10)
					border := sc.Brand.Alpha(0.45)
					if sc.Dark {
						bg = sc.Brand.Alpha(0.16)
						border = sc.Brand.Alpha(0.55)
					}
					if hovered.Get() {
						return s.Of(dim, s.Background(sc.Brand.Alpha(0.18)), s.BorderColor(sc.Brand))
					}
					return s.Of(dim, s.Background(bg), s.BorderColor(border))
				case ep.Watched:
					bg := s.RGBA(15, 23, 42, 0.025)
					if sc.Dark {
						bg = s.RGBA(255, 255, 255, 0.03)
					}
					if hovered.Get() {
						return s.Of(dim, s.Background(sc.HoverBg), s.BorderColor(sc.WellHoverBorder))
					}
					return s.Of(dim, s.Background(bg), s.BorderColor(sc.Hairline))
				default:
					if hovered.Get() {
						return s.Of(
							dim,
							s.Background(sc.CardBg),
							s.BorderColor(sc.WellHoverBorder),
							s.Shadow(s.BoxShadow{Y: 4, Blur: 12, Color: sc.Shadow}),
						)
					}
					return s.Of(dim, s.Background(sc.TileSurface), s.BorderColor(sc.CardBorder))
				}
			}),
		).Children(func() {
		var rowBtn ui.Element
		play := func() {
			w.capturePlayerLaunchOrigin(rowBtn, 10)
			w.playEpisode(&ep)
		}
		rowBtn = w.tvButton("episode:"+epCode, play).
			FocusRing(false).
			Label(epCode+" "+epTitle).
			Tooltip(episodeTooltipText(ep)).
			ContextMenu(w.episodeContextMenu(det, ep, epCode, play)).
			Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Padding(0, 14),
				s.Align(s.Center),
				s.Justify(s.Start),
				s.Gap(12),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					return studio.BigScreenFocusCardAttr(colors(), w.layoutTokens())
				}),
			).Children(func() {
			// Episode number badge
			ui.Box().
				Role(ui.RoleNone).
				Style(
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						sc := colors()
						dim := s.Of(s.MinWidth(34), s.Height(28), s.Padding(0, 7), s.Radius(7))
						if w.isBigScreen() {
							dim = s.Of(s.MinWidth(44), s.Height(36), s.Padding(0, 10), s.Radius(9))
						}
						if isTarget {
							return s.Of(dim, s.Background(sc.Brand), s.TextColor(s.Hex("#FFFFFF")))
						}
						if sc.Dark {
							return s.Of(dim, s.Background(s.RGBA(255, 255, 255, 0.07)), s.TextColor(sc.TextSecondary))
						}
						return s.Of(dim, s.Background(s.RGBA(15, 23, 42, 0.055)), s.TextColor(sc.TextSecondary))
					}),
				).Children(func() {
				ui.Text(numText).Role(ui.RoleNone).Style(
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						fs := float32(12)
						if tk := w.layoutTokens(); tk.BigScreen {
							fs = tk.Type.Badge
						}
						return s.FontSize(fs)
					}),
				)
			})

			// Title + meta column
			ui.Column().
				Role(ui.RoleNone).
				Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Justify(s.Center), s.Gap(3)).
				Children(func() {
					ui.Text(epTitle).
						Role(ui.RoleNone).
						Label("Episode Row Title "+epCode).
						Style(
							s.Width(s.Fill),
							s.FontWeight(func() s.Weight {
								if ep.Watched && !isTarget {
									return s.Medium
								}
								return s.Semibold
							}()),
							s.SingleLine(true),
							s.Ellipsis("…"),
							s.TextAlign(s.Start),
							s.Dynamic(func() s.Attr {
								sc := colors()
								fs := float32(13)
								if tk := w.layoutTokens(); tk.BigScreen {
									fs = tk.Type.CardTitle
								}
								if ep.Watched && !isTarget {
									return s.Of(s.FontSize(fs), s.TextColor(sc.TextSecondary))
								}
								return s.Of(s.FontSize(fs), s.TextColor(sc.TextPrimary))
							}),
						)
					if metaLine != "" {
						ui.Text(metaLine).
							Role(ui.RoleNone).
							Style(
								s.Width(s.Fill),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.TextAlign(s.Start),
								s.Dynamic(func() s.Attr {
									fs := float32(11)
									if tk := w.layoutTokens(); tk.BigScreen {
										fs = tk.Type.Meta
									}
									return s.Of(s.FontSize(fs), s.TextColor(colors().TextMuted))
								}),
							)
					}
				})

			if ep.Watched || ep.IsOffline || ep.IsDownloading {
				ui.Row().Role(ui.RoleNone).Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
					if ep.IsOffline || ep.IsDownloading {
						ui.Box().Role(ui.RoleNone).Style(
							s.Width(6),
							s.Height(6),
							s.Radius(3),
							s.Dynamic(func() s.Attr {
								if ep.IsOffline {
									return s.Background(colors().Positive)
								}
								return s.Background(colors().Brand)
							}),
						)
					}
					if ep.Watched {
						welcomeLineIcon("check", 12, 2.2, detailPositiveIconColor)
					}
				})
			}
		})

		// Bottom 2.5px progress bar
		if progressPct > 0 {
			ui.Box().
				Role(ui.RoleNone).
				PassThrough(true).
				Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Height(2.5),
					s.Dynamic(func() s.Attr {
						if colors().Dark {
							return s.Background(s.RGBA(255, 255, 255, 0.14))
						}
						return s.Background(s.RGBA(15, 23, 42, 0.08))
					}),
				).Children(func() {
				ui.Box().Style(
					s.Width(s.Percent(progressPct)),
					s.Height(2.5),
					s.Background(studio.AccentBlue),
				)
			})
		}
	})
}

func (w *WelcomeWindow) clearEpisodeSearch() {
	w.detailEpisodeQuery.Set("")
	if w.isBigScreenPeek() {
		w.focusTVControl("episode-search")
	}
}

func (w *WelcomeWindow) renderEpisodeEmptySearch(colors func() studio.Colors) {
	w.renderEmptyState(emptystate.Config{
		Label:        "Detail Episode Search Empty",
		Illustration: emptystate.SearchIllustration(),
		Title:        i18n.T("welcome.detail.epNoMatch"),
		Colors:       studio.EmptyStatePalette(colors),
		Compact:      true,
		Actions: []emptystate.Action{{
			Label:     i18n.T("welcome.detail.epClearSearch"),
			AriaLabel: "Clear Episode Search Empty",
			OnClick:   w.clearEpisodeSearch,
		}},
	})
}
