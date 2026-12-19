// tasks_sources.go 渲染「后台任务」面板汇总多个会话时顶部的来源筛选（全部、各成员、各项目），并按选中的来源裁剪任务。
package diagnostics

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// JobSource 是汇总多个会话的后台任务时能筛的一个来源：一位成员，或一个项目（Project 为真）；SessionIDs 是它包含的会话。
type JobSource struct {
	Key        string
	Title      string
	Project    bool
	SessionIDs []string
}

// activeJobSource 返回此刻生效的来源筛选。来源不到两个时没得选，选中的来源不在列表里时退回全部，这两种都按全部显示。
func activeJobSource(sources []JobSource, key string) (JobSource, bool) {
	if key == "" || len(sources) < 2 {
		return JobSource{}, false
	}
	i := slices.IndexFunc(sources, func(src JobSource) bool { return src.Key == key })
	if i < 0 {
		return JobSource{}, false
	}
	return sources[i], true
}

// filterJobsBySource 只留选中来源里那些会话的任务；没有生效的来源筛选时原样返回。
func filterJobsBySource(jobs []bgjobs.JobSnapshot, sources []JobSource, key string) []bgjobs.JobSnapshot {
	src, ok := activeJobSource(sources, key)
	if !ok {
		return jobs
	}
	out := make([]bgjobs.JobSnapshot, 0, len(jobs))
	for _, job := range jobs {
		if slices.Contains(src.SessionIDs, job.SessionID) {
			out = append(out, job)
		}
	}
	return out
}

// jobSourcesKey 把来源列表压成菜单的重建键：来源增减、改名或换了分组时菜单重画。
func jobSourcesKey(sources []JobSource) string {
	var b strings.Builder
	for _, src := range sources {
		b.WriteString(src.Key)
		b.WriteByte('\x00')
		b.WriteString(src.Title)
		b.WriteByte('\x00')
		b.WriteString(strconv.FormatBool(src.Project))
		b.WriteByte('\x01')
	}
	return b.String()
}

func jobSourceIcon(src JobSource) *ui.SVG {
	if src.Project {
		return icons.Folder
	}
	return icons.Bot
}

// buildJobSourceFilter 渲染汇总时顶部的来源筛选：按钮写着选中的来源，点开列出全部、各成员与各项目；来源不到两个时不显示。
func buildJobSourceFilter(st *statediag.JobsPanelState, host TasksHost, bridge *tasksBridge, ic Icons) {
	sources := func() []JobSource {
		_ = bridge.rev.Get()
		return host.currentSources()
	}
	ui.Show(func() bool { return len(sources()) > 1 }, func() {
		pal := theme.Reader()
		muted := theme.ColorOf(pal, func(p theme.Palette) s.Color { return p.InkMuted })
		open := ui.NewSignal(false)
		var anchor ui.Element
		current := func() (JobSource, bool) { return activeJobSource(sources(), st.Source) }
		choose := func(key string) {
			open.Set(false)
			if st.Source != key {
				st.Source = key
				bridge.bump()
			}
		}
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              "diag-tasks-source",
			Label:            locales.DiagFilter,
			Tooltip:          locales.DiagFilter,
			TooltipPlacement: theme.TooltipBottom,
			Tone:             primitive.ToneGhost,
			Radius:           primitive.RadiusSM,
			Height:           theme.HeightSM,
			MaxWidth:         220,
			Padding:          s.Padding(0, 6),
			Active:           open.Get,
			Expanded:         open.Get,
			HasExpanded:      true,
			Ref:              &anchor,
			OnClick:          func() { open.Set(!open.Peek()) },
			Children: func(primitive.InteractiveState) {
				ui.Row().Style(s.Gap(5), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Icon(func() *ui.SVG {
						if src, ok := current(); ok {
							return jobSourceIcon(src)
						}
						return ic.Filter
					}).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(muted))
					ui.Text(func() string {
						if src, ok := current(); ok {
							return src.Title
						}
						return locales.DiagFilterAll()
					}).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
						s.TextColor(theme.ColorOf(pal, func(p theme.Palette) s.Color { return p.Ink })),
					)
					action.DropdownChevron("diag-tasks-source-chev", open.Get, 11, muted)
				})
			},
		})
		overlay.PopoverHost(open.Get, overlay.PopoverHostOptions{}, func() {
			overlay.Popover(overlay.PopoverSpec{
				Key:          "diag-tasks-source-menu",
				Anchor:       anchor,
				Placement:    overlay.PlacementBottom,
				Align:        overlay.AlignStart,
				Width:        overlay.PopoverWidthDefault,
				MaxHeight:    overlay.PopoverMaxHeight,
				Surface:      overlay.SurfaceMenu,
				Role:         ui.RoleMenu,
				Label:        locales.DiagFilter,
				HandleEscape: true,
				OnClose:      func() { open.Set(false) },
				Body: func(_ ui.Element) {
					ui.DynamicOn(func() string { return locales.ActiveLocale() + "\x02" + jobSourcesKey(sources()) }, func(string) {
						buildJobSourceMenu(ui.Untrack(sources), current, choose)
					})
				},
			})
		})
	})
}

// buildJobSourceMenu 渲染来源菜单：先是全部，再按成员、项目分段，段间用细线隔开。
func buildJobSourceMenu(list []JobSource, current func() (JobSource, bool), choose func(key string)) {
	item := func(elemKey, key, title string, icon *ui.SVG, tooltip string) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key:           elemKey,
			Icon:          icon,
			IconSize:      13,
			IconSlotWidth: -1,
			Title:         title,
			TitleWeight:   theme.WeightRegular,
			Tooltip:       tooltip,
			Selected: func() bool {
				src, ok := current()
				return ok && src.Key == key || !ok && key == ""
			},
			ReserveCheckSlot: true,
			OnClick:          func() { choose(key) },
		})
	}
	item("diag-tasks-source-all", "", locales.DiagFilterAll(), icons.ListFilter, "")
	for i, src := range list {
		if i == 0 || src.Project != list[i-1].Project {
			overlay.MenuSeparator()
		}
		item("diag-tasks-source-"+strconv.Itoa(i), src.Key, src.Title, jobSourceIcon(src), src.Title)
	}
}
