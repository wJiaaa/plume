// tasks_terminals.go 渲染「后台任务」面板汇总多个会话时的「终端」一组：列出各会话开着的终端并标出来源（例如「拍档 · 项目」），
// 和任务一样按来源筛；前台有进程在跑的排在前面、默认展开直接内嵌这个终端，空闲的收起，点开才显示。
package diagnostics

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// TerminalItem 是汇总时一个会话开着的终端：TabID 是它的面板标签，SessionID 是它所属的会话，Title 是标签标题，
// Running 为真表示前台有进程在跑。
type TerminalItem struct {
	TabID     int
	SessionID string
	Title     string
	Running   bool
}

// terminalPaneHeight 是展开后内嵌终端的高度：和任务输出的尾窗相当，够看最近几十行，又不把别的卡片挤出视野。
const terminalPaneHeight = 280

// terminalList 是「终端」一组的响应式读源：ids 是筛选、排序后的面板标签 ID，lookup 按 ID 取此刻的终端。
type terminalList struct {
	ids    *ui.Memo[[]int]
	lookup func(tabID int) (TerminalItem, bool)
}

func newTerminalList(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge) terminalList {
	return terminalList{
		ids: ui.NewMemoFunc(func() []int {
			_ = bridge.rev.Get()
			return terminalIDsOf(filterTerminalsBySource(host.currentTerminals(), host.currentSources(), st.Source))
		}, slices.Equal),
		lookup: func(tabID int) (TerminalItem, bool) {
			_ = bridge.rev.Get()
			items := host.currentTerminals()
			if i := slices.IndexFunc(items, func(it TerminalItem) bool { return it.TabID == tabID }); i >= 0 {
				return items[i], true
			}
			return TerminalItem{}, false
		},
	}
}

// filterTerminalsBySource 只留选中来源里那些会话的终端（没有生效的来源筛选时不裁剪），再把前台有进程在跑的排到前面。
func filterTerminalsBySource(items []TerminalItem, sources []JobSource, key string) []TerminalItem {
	src, filtered := activeJobSource(sources, key)
	out := make([]TerminalItem, 0, len(items))
	for _, it := range items {
		if !filtered || slices.Contains(src.SessionIDs, it.SessionID) {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b TerminalItem) int {
		switch {
		case a.Running == b.Running:
			return 0
		case a.Running:
			return -1
		default:
			return 1
		}
	})
	return out
}

func terminalIDsOf(items []TerminalItem) []int {
	ids := make([]int, len(items))
	for i, it := range items {
		ids[i] = it.TabID
	}
	return ids
}

// buildTerminalGroup 渲染「终端」一组；筛完没有终端时整组不出现。
func buildTerminalGroup(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, terms terminalList, ic Icons) {
	ui.Show(func() bool { return len(terms.ids.Get()) > 0 }, func() {
		buildTaskGroup("terminals", locales.PanelTerminalTitle, func() int { return len(terms.ids.Get()) }, nil, nil, nil, ic, func() {
			ui.For(terms.ids, func(id int) int { return id }, func(id int) {
				buildTerminalCard(st, host, bridge, id, terms.lookup, ic)
			})
		})
	})
}

// buildTerminalCard 渲染一个终端卡片：头部是折叠箭头、标题与来源，前台有进程在跑时右侧标「运行中」；展开后内嵌这个终端。
func buildTerminalCard(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, tabID int, lookup func(int) (TerminalItem, bool), ic Icons) {
	key := strconv.Itoa(tabID)
	item := func() TerminalItem {
		it, _ := lookup(tabID)
		return it
	}
	expanded := func() bool {
		_ = bridge.rev.Get()
		return st.TerminalExpanded(tabID, item().Running)
	}
	pal := theme.Reader()
	ui.Column().Key("diag-term-card-"+key).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Radius(cur.RCard) }),
		s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Card })),
		s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		ui.Row().Key("diag-term-head-"+key).Style(
			s.Width(s.Fill), s.Padding(theme.Space4, theme.Space10, theme.Space4, theme.Space4),
			s.Gap(theme.Space6), s.Align(s.Center),
		).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        "diag-term-toggle-" + key,
				Label:      func() string { return item().Title },
				Tone:       primitive.ToneGhost,
				Radius:     primitive.RadiusBtn,
				MinHeight:  theme.HeightForm,
				Padding:    s.Padding(theme.Space4, theme.Space8),
				Expanded:   expanded,
				ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
				OnClick: func() {
					st.ToggleTerminal(tabID, item().Running)
					bridge.bump()
				},
				Children: func(primitive.InteractiveState) {
					buildTerminalCardTitle(host, item, expanded, ic)
				},
			})
			ui.Show(func() bool { return item().Running }, func() {
				display.Badge(display.BadgeSpec{Key: "diag-term-running-" + key, Text: locales.DiagJobRunning, Tone: display.BadgeInfo, Dot: true})
			})
		})
		ui.Show(expanded, func() {
			ui.Box().Key("diag-term-body-"+key).Style(
				s.Width(s.Fill), s.Height(terminalPaneHeight), s.Padding(0, theme.Space10, theme.Space10, theme.Space10),
			).Children(func() {
				if host.BuildTerminal != nil {
					host.BuildTerminal(tabID)
				}
			})
		})
	})
}

func buildTerminalCardTitle(host TasksHost, item func() TerminalItem, expanded func() bool, ic Icons) {
	pal := theme.Reader()
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
		ui.Icon(ic.Chevron).Style(
			s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true),
			s.Rotate(func() float32 {
				if expanded() {
					return 90
				}
				return 0
			}),
		)
		ui.Icon(ic.Terminal).Style(s.Width(12), s.Height(12), s.TextColor(inkFaint), s.NoShrink(true))
		ui.Text(func() string { return item().Title }).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
			s.TextColor(func() s.Color {
				cur := pal.Get()
				if item().Running {
					return cur.Ink
				}
				return cur.InkMuted
			}),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		ui.Text(func() string { return host.sessionLabel(item().SessionID) }).Style(
			s.FontSize(theme.FontCaption), s.TextColor(inkFaint),
			s.MaxWidth(s.Percent(40)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(0),
		)
	})
}
