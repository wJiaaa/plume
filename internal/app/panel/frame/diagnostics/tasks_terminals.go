// tasks_terminals.go 渲染「后台任务」面板汇总多个会话时的「终端」一组：列出各会话开着的终端摘要与运行状态，
// 标出来源并按来源筛；点击跳转聚焦既有终端标签，绝不重复挂载活 terminal.View。
package diagnostics

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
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
func buildTerminalGroup(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, terms terminalList, ic Icons, reduced func() bool) {
	ui.Show(func() bool { return len(terms.ids.Get()) > 0 }, func() {
		buildTaskGroup(taskGroupSpec{
			Kind:    "terminals",
			Title:   locales.PanelTerminalTitle,
			Count:   func() int { return len(terms.ids.Get()) },
			Reduced: reduced,
		}, ic, func() {
			ui.For(terms.ids, func(id int) int { return id }, func(id int) {
				first := func() bool {
					ids := terms.ids.Get()
					return len(ids) > 0 && ids[0] == id
				}
				buildTerminalRow(st, host, bridge, id, terms.lookup, ic, first, reduced)
			})
		})
	})
}

// buildTerminalRow 画一个终端摘要行：展示运行/空闲状态与来源，点击整行或跳转按钮聚焦既有终端标签。
// 因为 MyGo 约束单个 live terminal.View 仅允许挂载在唯一 UI 节点，所以此处绝不内嵌二次挂载终端视图。
func buildTerminalRow(
	_ *statediag.JobsPanelState,
	host TasksHost,
	_ *tasksBridge,
	tabID int,
	lookup func(int) (TerminalItem, bool),
	ic Icons,
	first func() bool,
	reduced func() bool,
) {
	key := strconv.Itoa(tabID)
	item := func() TerminalItem {
		it, _ := lookup(tabID)
		return it
	}
	focus := func() {
		if host.OnFocusTerminal == nil {
			return
		}
		it := item()
		host.OnFocusTerminal(it.SessionID, tabID)
	}
	pal := theme.Reader()
	buildTaskRow(taskRowSpec{
		Key:   "diag-term-card-" + key,
		First: first,
		Glyph: func() string {
			if item().Running {
				return glyphRun
			}
			return glyphTerm
		},
		Title:   func() string { return item().Title },
		Tooltip: locales.DiagOpenTerminal,
		Ended:   func() bool { return !item().Running },
		Label:   func() string { return host.sessionLabel(item().SessionID) },
		Meta: func() {
			ui.Text(func() string {
				if item().Running {
					return locales.DiagJobRunning()
				}
				return locales.DiagTerminalIdle()
			}).Style(
				s.FontSize(theme.FontCaption), s.SingleLine(true), s.NoShrink(true),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		},
		Actions: func() {
			if host.OnFocusTerminal == nil {
				return
			}
			ui.Box().Style(s.NoShrink(true), revealOnRowHover(host.Reduced)).Children(func() {
				action.IconButton(action.IconSpec{
					Key:      "diag-term-open-" + key,
					Icon:     ic.OpenSystem,
					Label:    locales.DiagOpenTerminal,
					Tooltip:  locales.DiagOpenTerminal,
					Size:     theme.HeightSM,
					IconSize: 12,
					OnClick:  focus,
				})
			})
		},
		OnToggle: focus,
		Reduced:  reduced,
	}, host, ic)
}
