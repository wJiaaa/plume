// page.go 渲染「设置 › 钩子」主页面壳层：标题栏与运行记录入口、顶部全局/项目作用域切换与项目下拉、
// 待审核指纹计数提示条、错误横幅与空态卡片，并组合 9 大生命周期事件分组列表。
package hooks

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	corehooks "plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// BuildPage 渲染「设置 › 钩子」管理页主体内容（浮层与模态弹窗由 BuildOverlays 挂载）。
func BuildPage(c *ui.Context, p theme.Palette, st *State, host Host) {
	if st == nil {
		return
	}
	ensureLoaded(st, host)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	proj := selectedProject(st, host.Projects)
	if st.Scope == ScopeProject && proj != nil && st.SelectedProjectID == "" {
		st.SelectedProjectID = proj.ID
	}

	grouped := entriesByEvent(st)
	totalCount := 0
	for _, items := range grouped {
		totalCount += len(items)
	}
	reduced := host.Reduced || p.Reduced

	ui.Column(c.Key("hooks-settings-page")).FillWidth().Gap(theme.Space16).Children(func() {
		buildHeader(c, p, st, host, lbl, ic)
		buildScopeBar(c, p, st, host, proj, lbl, ic, reduced)

		// 项目作用域待审核指纹数提示条
		if st.Scope == ScopeProject && len(st.Inspection.Pending) > 0 {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "hooks-pending-banner",
				Tone:   feedback.BannerWarning,
				Icon:   ic.Shield,
				Title:  lbl.PendingBannerTitle(len(st.Inspection.Pending)),
				Detail: lbl.PendingBannerDetail,
			})
		}

		if st.LoadError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "hooks-load-error-banner",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Title:  lbl.LoadErrorTitle,
				Detail: st.LoadError,
			})
		}

		if st.ActionError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "hooks-action-error-banner",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Detail: st.ActionError,
			})
		}

		if totalCount == 0 {
			buildEmptyCard(c, p, st, lbl, ic)
		}

		buildEventGroups(c, p, st, host, grouped, lbl, ic)
	})
}

func buildHeader(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	ui.Row(c.Key("hooks-header")).FillWidth().AlignItems(ui.Start).Gap(theme.Space12).Wrap().Children(func() {
		ui.Column(c).Grow(1).MinWidth(220).Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Icon(c, ic.Hook).Size(17, 17).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, lbl.Title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			})
			ui.Text(c, lbl.Subtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
			recordsLabel := lbl.ViewRecords
			if host.RecentRecordsCount > 0 {
				recordsLabel = fmt.Sprintf("%s · %d", lbl.ViewRecords, host.RecentRecordsCount)
			}
			action.Button(c, p, action.ButtonSpec{
				Key:      "hooks-view-records-btn",
				Label:    recordsLabel,
				Icon:     ic.History,
				Tone:     action.ToneOutline,
				Size:     action.SizeMD,
				Disabled: host.OnViewRecords == nil,
				OnClick: func() {
					if host.OnViewRecords != nil {
						host.OnViewRecords()
					}
				},
			})
		})
	})
	_ = st
}

func buildScopeBar(
	c *ui.Context,
	p theme.Palette,
	st *State,
	host Host,
	proj *ProjectChoice,
	lbl Labels,
	ic Icons,
	reduced bool,
) {
	scopeIdx := 0
	if st.Scope == ScopeProject {
		scopeIdx = 1
	}

	ui.Row(c.Key("hooks-scope-bar")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
		if form.Segmented(c, p, "hooks-scope-seg", &scopeIdx, []string{lbl.ScopeGlobal, lbl.ScopeProject}, false, reduced) {
			if scopeIdx == 1 {
				if proj != nil {
					st.SelectProject(proj.ID)
				} else {
					st.ActionError = lbl.NoProjectsHint
				}
			} else {
				st.SelectGlobal()
			}
		}

		if st.Scope == ScopeProject && proj != nil {
			form.Select(c, p, form.SelectSpec{
				Key:    "hooks-project-select",
				Label:  lbl.ProjectsGroup,
				Value:  proj.Name,
				Width:  220,
				Open:   st.ProjectMenuOpen,
				Anchor: &st.ProjectAnchor,
				OnClick: func() {
					st.ProjectMenuOpen = !st.ProjectMenuOpen
				},
			})
		}

		ui.Spacer(c)

		filterLabel := lbl.ShowConfiguredOnly
		if !st.ShowAllEvents {
			filterLabel = lbl.ShowAllEvents
		}
		action.Button(c, p, action.ButtonSpec{
			Key:   "hooks-filter-events-btn",
			Label: filterLabel,
			Tone:  action.ToneGhost,
			Size:  action.SizeSM,
			OnClick: func() {
				st.ShowAllEvents = !st.ShowAllEvents
			},
		})
		action.IconButton(c, p, action.IconSpec{
			Key:      "hooks-refresh-btn",
			Icon:     ic.Refresh,
			Label:    lbl.Refresh,
			Tooltip:  lbl.Refresh,
			Size:     theme.HeightMD,
			IconSize: 13.5,
			Tone:     action.IconToneMuted,
			OnClick: func() {
				st.ActionError = ""
				Reload(st, host)
			},
		})
		action.Button(c, p, action.ButtonSpec{
			Key:   "hooks-add-btn",
			Label: lbl.AddHook,
			Icon:  ic.Add,
			Tone:  action.TonePrimary,
			Size:  action.SizeSM,
			OnClick: func() {
				st.Editor.OpenCreate(corehooks.EventPreToolUse)
			},
		})
	})
}

func buildEmptyCard(c *ui.Context, p theme.Palette, st *State, lbl Labels, ic Icons) {
	title, detail := lbl.EmptyGlobalTitle, lbl.EmptyGlobalDetail
	if st.Scope == ScopeProject {
		title, detail = lbl.EmptyProjectTitle, lbl.EmptyProjectDetail
	}
	ui.Column(c.Key("hooks-empty-card")).FillWidth().Padding(theme.Space20, theme.Space16).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		ui.Text(c, detail).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkFaint).TextAlign(ui.Center)
		action.Button(c, p, action.ButtonSpec{
			Key:   "hooks-empty-add-btn",
			Label: lbl.AddHook,
			Icon:  ic.Add,
			Tone:  action.TonePrimary,
			Size:  action.SizeMD,
			OnClick: func() {
				st.Editor.OpenCreate(corehooks.EventPreToolUse)
			},
		})
	})
}
