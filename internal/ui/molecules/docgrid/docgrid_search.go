// docgrid_search.go 实现数据网格的表内搜索匹配、定位滚动与选中单元格详情/一键复制栏。
package docgrid

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const maxSearchMatches = 2000

// CellPos 标识数据网格中的单个单元格位置（0-based 行索引与列索引，-1 表示未选中）。
type CellPos struct {
	Row int
	Col int
}

// Valid 报告当前坐标是否指向有效单元格。
func (p CellPos) Valid() bool {
	return p.Row >= 0 && p.Col >= 0
}

type searchSnapshot struct {
	tabIdx  int
	query   string
	matches []CellPos
	hitSet  map[CellPos]bool
}

var (
	dgSearchWrapStyle    = s.Of(s.NoShrink(true), s.Padding(0, 8, 0, 4), s.Align(s.Center), s.Gap(4))
	dgSearchBoxBaseStyle = s.Of(s.Height(24), s.Padding(0, 6), s.Gap(4), s.Align(s.Center), s.BorderWidth(1), s.NoShrink(true))
	dgSearchInputStyle   = s.Of(s.Width(116), s.Height(20), s.FontSize(11.5), s.SingleLine(true), s.Padding(0))
	dgSearchCountStyle   = s.Of(s.FontSize(11), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true), s.Padding(0, 2))
	dgSearchIconStyle    = s.Of(s.Width(12), s.Height(12), s.NoShrink(true))
	dgDetailBarBaseStyle = s.Of(s.NoShrink(true), s.Width(s.Fill), s.Height(28), s.Padding(0, 12), s.Gap(8), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0))
	dgDetailAddrStyle    = s.Of(s.FontSize(11.5), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true), s.Padding(2, 6))
	dgDetailTextStyle    = s.Of(s.FontSize(12), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
	dgCopyBtnRowStyle    = s.Of(s.Align(s.Center), s.Gap(4))
	dgCopyBtnIconStyle   = s.Of(s.Width(11), s.Height(11), s.NoShrink(true))
	dgCopyBtnTextStyle   = s.Of(s.FontSize(11), s.SingleLine(true))
)

func computeSearchSnapshot(tabIdx int, tbl TableData, rawQuery string) searchSnapshot {
	q := strings.ToLower(strings.TrimSpace(rawQuery))
	if q == "" || len(tbl.Rows) == 0 {
		return searchSnapshot{tabIdx: tabIdx}
	}
	var matches []CellPos
	hitSet := map[CellPos]bool{}
	for rIdx, row := range tbl.Rows {
		for cIdx, cell := range row {
			if cell.MergeCovered || cell.Text == "" {
				continue
			}
			if strings.Contains(strings.ToLower(cell.Text), q) {
				pos := CellPos{Row: rIdx, Col: cIdx}
				matches = append(matches, pos)
				hitSet[pos] = true
				if len(matches) >= maxSearchMatches {
					return searchSnapshot{tabIdx: tabIdx, query: q, matches: matches, hitSet: hitSet}
				}
			}
		}
	}
	return searchSnapshot{tabIdx: tabIdx, query: q, matches: matches, hitSet: hitSet}
}

func resolveSearchTarget(snap searchSnapshot, idx int) (CellPos, int) {
	n := len(snap.matches)
	if n == 0 {
		return CellPos{Row: -1, Col: -1}, -1
	}
	norm := ((idx % n) + n) % n
	return snap.matches[norm], norm
}

func scrollToCellPos(st *State, tbl TableData, colWidths []float32, pos CellPos) {
	if st == nil || !pos.Valid() {
		return
	}
	targetY := float32(pos.Row) * RowHeight
	if targetY > RowHeight*2 {
		targetY -= RowHeight * 2
	} else {
		targetY = 0
	}
	var targetX float32
	for c := 0; c < pos.Col && c < len(colWidths); c++ {
		targetX += colWidths[c]
	}
	if targetX > 48 {
		targetX -= 48
	} else {
		targetX = 0
	}
	st.VScroll.ScrollTo(0, targetY)
	st.HScroll.ScrollTo(targetX, 0)
	if pos.Row < len(tbl.Rows) && pos.Col < len(tbl.Rows[pos.Row]) {
		st.SelectedCell.Set(pos)
	}
}

func labelOrDefault(fn func() string, fallback string) func() string {
	return func() string {
		if fn != nil {
			if txt := fn(); txt != "" {
				return txt
			}
		}
		return fallback
	}
}

func buildSearchBox(
	r ui.Reader[theme.Palette],
	st *State,
	spec Spec,
	activeIdx *ui.Memo[int],
	searchMemo *ui.Memo[searchSnapshot],
	inputRef *ui.Element,
) {
	stepMatch := func(delta int) {
		snap := searchMemo.Peek()
		if len(snap.matches) == 0 {
			return
		}
		tabIdx := activeIdx.Peek()
		if tabIdx < 0 || tabIdx >= len(spec.Tables) {
			return
		}
		tbl := spec.Tables[tabIdx]
		colWidths := st.resolveColWidths(tabIdx, tbl)
		nextPos, norm := resolveSearchTarget(snap, st.SearchMatchIdx.Peek()+delta)
		st.SearchMatchIdx.Set(norm)
		scrollToCellPos(st, tbl, colWidths, nextPos)
	}
	clearSearch := func() {
		st.SearchQuery.Set("")
		st.SearchMatchIdx.Set(0)
	}

	placeholderFn := labelOrDefault(spec.Labels.SearchPlaceholder, "Search cells...")
	noMatchFn := labelOrDefault(spec.Labels.SearchNoMatch, "No matches")
	prevLabelFn := labelOrDefault(spec.Labels.SearchPrevLabel, "Previous match")
	nextLabelFn := labelOrDefault(spec.Labels.SearchNextLabel, "Next match")
	clearLabelFn := labelOrDefault(spec.Labels.SearchClearLabel, "Clear search")
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.Row().Key(spec.Key + "-search-wrap").Style(dgSearchWrapStyle).Children(func() {
		ui.Row().Key(spec.Key+"-search-box").Style(
			dgSearchBoxBaseStyle,
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Icon(icons.Search).Style(dgSearchIconStyle, s.TextColor(inkFaint))
			ti := ui.TextInputBase(st.SearchQuery).Search().
				Placeholder(placeholderFn).
				OnChange(func() {
					st.SearchMatchIdx.Set(0)
					snap := searchMemo.Peek()
					if len(snap.matches) == 0 {
						return
					}
					tabIdx := activeIdx.Peek()
					if tabIdx >= 0 && tabIdx < len(spec.Tables) {
						tbl := spec.Tables[tabIdx]
						scrollToCellPos(st, tbl, st.resolveColWidths(tabIdx, tbl), snap.matches[0])
					}
				})
			inEl := ti.Key(spec.Key+"-search-input").Label(placeholderFn).Style(
				dgSearchInputStyle,
				s.TextColor(s.Palette.Text),
				s.PlaceholderColor(inkFaint),
			).OnKey(func(ev ui.KeyEvent) bool {
				switch ev.Key {
				case ui.KeyEnter:
					if ev.Mods&ui.Shift != 0 {
						stepMatch(-1)
					} else {
						stepMatch(1)
					}
					return true
				case ui.KeyEscape:
					if st.SearchQuery.Peek() != "" {
						clearSearch()
						return true
					}
				}
				return false
			})
			if inputRef != nil {
				inEl.Ref(inputRef)
			}

			ui.Show(func() bool { return strings.TrimSpace(st.SearchQuery.Get()) != "" }, func() {
				ui.Text(func() string {
					snap := searchMemo.Get()
					if len(snap.matches) == 0 {
						return noMatchFn()
					}
					_, norm := resolveSearchTarget(snap, st.SearchMatchIdx.Get())
					return fmt.Sprintf("%d/%d", norm+1, len(snap.matches))
				}).Style(dgSearchCountStyle, s.TextColor(inkFaint))

				buildSearchIconBtn(spec.Key+"-search-prev", icons.ChevronUp, prevLabelFn, func() { stepMatch(-1) })
				buildSearchIconBtn(spec.Key+"-search-next", icons.ChevronDown, nextLabelFn, func() { stepMatch(1) })
				buildSearchIconBtn(spec.Key+"-search-clear", icons.Close, clearLabelFn, clearSearch)
			})
		})
	})
}

func buildSearchIconBtn(key string, ic *ui.SVG, label func() string, onClick func()) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      label,
		Tooltip:    label,
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusXS,
		Width:      18,
		Height:     18,
		Align:      s.Center,
		Justify:    s.Center,
		ShrinkZero: true,
		OnClick:    onClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Icon(ic).Style(s.Width(11), s.Height(11), s.NoShrink(true))
		},
	})
}

func formatCellAddress(tbl TableData, pos CellPos) string {
	if !pos.Valid() || pos.Row >= len(tbl.Rows) {
		return ""
	}
	if pos.Col < len(tbl.Rows[pos.Row]) {
		if mr := strings.TrimSpace(tbl.Rows[pos.Row][pos.Col].MergeRange); mr != "" {
			return mr
		}
	}
	colLabel := strconv.Itoa(pos.Col + 1)
	if pos.Col < len(tbl.Headers) && tbl.Headers[pos.Col] != "" {
		colLabel = tbl.Headers[pos.Col]
	}
	rowNum := pos.Row + 1
	if pos.Row < len(tbl.RowNumbers) && tbl.RowNumbers[pos.Row] > 0 {
		rowNum = tbl.RowNumbers[pos.Row]
	}
	if tbl.Kind == "sheet" {
		return fmt.Sprintf("%s%d", colLabel, rowNum)
	}
	return fmt.Sprintf("%s · #%d", colLabel, rowNum)
}

func selectedCellValue(tbl TableData, pos CellPos) (string, bool) {
	if !pos.Valid() || pos.Row >= len(tbl.Rows) || pos.Col >= len(tbl.Rows[pos.Row]) {
		return "", false
	}
	return tbl.Rows[pos.Row][pos.Col].Text, true
}

func copyCellText(c *ui.Context, spec Spec, text string) {
	if spec.OnCopy != nil {
		spec.OnCopy(text)
		return
	}
	if c != nil {
		c.WriteClipboard(text)
	}
}

func buildSelectedCellBar(r ui.Reader[theme.Palette], st *State, spec Spec, tbl TableData) {
	c := ui.Current()
	copiedSig := ui.NewSignal(false)
	var cancelCopied func()
	ui.OnCleanup(func() {
		if cancelCopied != nil {
			cancelCopied()
			cancelCopied = nil
		}
	})

	doCopy := func() {
		txt, ok := selectedCellValue(tbl, st.SelectedCell.Peek())
		if !ok {
			return
		}
		copyCellText(c, spec, txt)
		copiedSig.Set(true)
		if cancelCopied != nil {
			cancelCopied()
		}
		if c != nil {
			cancelCopied = c.After(1400*time.Millisecond, func() {
				copiedSig.Set(false)
			})
		}
	}

	copyLabelFn := labelOrDefault(spec.Labels.CopyCellLabel, "Copy")
	copiedLabelFn := labelOrDefault(spec.Labels.CopiedCellLabel, "Copied")

	ui.Show(func() bool {
		_, ok := selectedCellValue(tbl, st.SelectedCell.Get())
		return ok
	}, func() {
		ui.Row().Key(spec.Key+"-cell-detail").Style(
			dgDetailBarBaseStyle,
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Text(func() string {
				return formatCellAddress(tbl, st.SelectedCell.Get())
			}).Style(
				dgDetailAddrStyle,
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RXS), s.Background(cur.Sidebar), s.TextColor(cur.InkMuted))
				}),
			)

			valReader := func() string {
				txt, _ := selectedCellValue(tbl, st.SelectedCell.Get())
				return txt
			}
			ui.Text(valReader).Style(dgDetailTextStyle, s.TextColor(s.Palette.Text)).Tooltip(valReader)

			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        spec.Key + "-cell-copy",
				Label:      copyLabelFn,
				Tone:       primitive.ToneSubtle,
				Radius:     primitive.RadiusXS,
				Height:     20,
				Padding:    s.Padding(0, 7),
				ShrinkZero: true,
				OnClick:    doCopy,
				Children: func(_ primitive.InteractiveState) {
					ui.Row().Style(dgCopyBtnRowStyle).Children(func() {
						ui.Icon(func() *ui.SVG {
							if copiedSig.Get() {
								return icons.Check
							}
							return icons.Copy
						}).Style(dgCopyBtnIconStyle)
						ui.Text(func() string {
							if copiedSig.Get() {
								return copiedLabelFn()
							}
							return copyLabelFn()
						}).Style(dgCopyBtnTextStyle)
					})
				},
			})
		})
	})
}
