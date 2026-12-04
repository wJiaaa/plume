// page.go 渲染「设置 › 代码与版本控制 › 项目脚本」管理页主体：作用域切换、继承说明与重置入口、.plume/scripts.json 导入反馈与脚本列表。
package scripts

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// BuildPage 渲染「设置 › 代码与版本控制 › 项目脚本」管理页主体内容（子浮层与弹窗由 BuildOverlays 挂载）。
func BuildPage(c *ui.Context, p theme.Palette, st *statediag.ScriptsSettingsState, host Host) {
	if st == nil {
		return
	}
	st.EnsureInit()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	proj := selectedProject(st, host.Projects)
	if st.Scope == statediag.ScopeProject && proj == nil {
		st.SelectGlobal()
	}

	list, overridden := currentScriptsForScope(host, proj)
	var importable []corescripts.ProjectScript
	if proj != nil && st.Import.Status == corescripts.RepoScriptsOK && len(st.Import.Candidates) > 0 {
		importable = corescripts.FilterImportableScripts(list, st.Import.Candidates)
	}

	ui.Column(c.Key("scripts-settings-page")).FillWidth().Gap(theme.Space16).Children(func() {
		// 标题与说明
		ui.Column(c).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Text(c, lbl.Title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, lbl.Subtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

		// 顶部作用域切换栏（全局默认 / 当前项目覆写）+ 重置为全局默认按钮
		buildScopeBar(c, p, st, host, proj, overridden, lbl, ic)

		// 项目作用域继承/覆写说明条
		if proj != nil {
			note := lbl.InheritingGlobal
			if overridden {
				note = lbl.ProjectOverride
			}
			ui.Text(c, note).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkFaint)
		}

		// .plume/scripts.json 解析失败红框错误横幅
		if proj != nil && st.Import.Error != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "scripts-repo-error-banner",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Title:  lbl.RepoInvalidTitle,
				Detail: st.Import.Error,
			})
		}

		// 导入结果反馈横幅
		if proj != nil && st.Import.Error == "" && st.Import.LastNotice != "" {
			tone := feedback.BannerInfo
			if st.Import.LastImportedCount > 0 {
				tone = feedback.BannerSuccess
			}
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "scripts-repo-notice-banner",
				Tone:   tone,
				Icon:   ic.Import,
				Detail: st.Import.LastNotice,
			})
		}

		if st.ActionError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "scripts-action-error-banner",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Detail: st.ActionError,
			})
		}

		// 列表操作头：计数 + 从 .plume/scripts.json 导入 + 添加脚本
		buildScriptsListHeader(c, p, st, host, proj, len(list), lbl, ic)

		// 脚本列表或空态卡片
		if len(list) == 0 {
			buildEmptyScriptsCard(c, p, st, proj != nil, lbl, ic)
		} else {
			buildScriptsListCard(c, p, st, host, list, lbl, ic)
		}

		// 若已扫描出未导入的仓库脚本候选，提供单条导入列表（绝不自动运行）
		if proj != nil && len(importable) > 0 {
			buildRepoCandidatesSection(c, p, st, host, importable, lbl, ic)
		}
	})
}

func buildScopeBar(
	c *ui.Context,
	p theme.Palette,
	st *statediag.ScriptsSettingsState,
	host Host,
	proj *statediag.ProjectChoice,
	overridden bool,
	lbl Labels,
	ic Icons,
) {
	scopeVal := lbl.GlobalDefaults
	if proj != nil {
		scopeVal = proj.Name
	}

	ui.Row(c.Key("scripts-scope-bar")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
		form.Select(c, p, form.SelectSpec{
			Key:    "scripts-scope-select",
			Label:  lbl.ScopeLabel,
			Value:  scopeVal,
			Width:  220,
			Open:   st.ScopeMenuOpen,
			Anchor: &st.ScopeAnchor,
			OnClick: func() {
				st.ScopeMenuOpen = !st.ScopeMenuOpen
			},
		})
		if proj != nil && overridden {
			action.Button(c, p, action.ButtonSpec{
				Key:   "scripts-reset-global-btn",
				Label: lbl.ResetToGlobal,
				Icon:  ic.Reset,
				Tone:  action.ToneOutline,
				Size:  action.SizeMD,
				OnClick: func() {
					st.ConfirmReset = true
				},
			})
		}
	})
}

func buildScriptsListHeader(
	c *ui.Context,
	p theme.Palette,
	st *statediag.ScriptsSettingsState,
	host Host,
	proj *statediag.ProjectChoice,
	count int,
	lbl Labels,
	ic Icons,
) {
	ui.Row(c.Key("scripts-list-head")).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.Title).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, strconv.Itoa(count)).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint)
		})
		ui.Spacer(c)
		if proj != nil {
			action.Button(c, p, action.ButtonSpec{
				Key:   "scripts-import-repo-btn",
				Label: lbl.ImportFromRepoBtn,
				Icon:  ic.Import,
				Tone:  action.ToneOutline,
				Size:  action.SizeSM,
				OnClick: func() {
					_, _, _ = ImportFromRepoScripts(st, host, lbl, c.Now()) // 错误已在 st.Import.Error 红框展示。
				},
			})
		}
		action.Button(c, p, action.ButtonSpec{
			Key:   "scripts-add-btn",
			Label: lbl.AddScript,
			Icon:  ic.Add,
			Tone:  action.TonePrimary,
			Size:  action.SizeSM,
			OnClick: func() {
				st.Editor.OpenCreate()
			},
		})
	})
}

func buildEmptyScriptsCard(c *ui.Context, p theme.Palette, st *statediag.ScriptsSettingsState, isProject bool, lbl Labels, ic Icons) {
	title, detail := lbl.EmptyGlobalTitle, lbl.EmptyGlobalDetail
	if isProject {
		title, detail = lbl.EmptyProjectTitle, lbl.EmptyProjectDetail
	}
	ui.Column(c.Key("scripts-empty-card")).FillWidth().Padding(theme.Space24, theme.Space16).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		ui.Text(c, detail).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkFaint).TextAlign(ui.Center)
		action.Button(c, p, action.ButtonSpec{
			Key:   "scripts-empty-add-btn",
			Label: lbl.AddScript,
			Icon:  ic.Add,
			Tone:  action.TonePrimary,
			Size:  action.SizeMD,
			OnClick: func() {
				st.Editor.OpenCreate()
			},
		})
	})
}

func buildScriptsListCard(
	c *ui.Context,
	p theme.Palette,
	st *statediag.ScriptsSettingsState,
	host Host,
	list []corescripts.ProjectScript,
	lbl Labels,
	ic Icons,
) {
	ui.Column(c.Key("scripts-list-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		for idx, raw := range list {
			sc := raw
			buildScriptRow(c, p, st, host, sc, idx, len(list), lbl, ic)
		}
	})
}

func buildScriptRow(
	c *ui.Context,
	p theme.Palette,
	st *statediag.ScriptsSettingsState,
	host Host,
	sc corescripts.ProjectScript,
	idx, total int,
	lbl Labels,
	ic Icons,
) {
	row := ui.Row(c.Key("scripts-row-"+sc.ID)).FillWidth().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Center).Gap(theme.Space12)
	if idx > 0 {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.CardHover.Alpha(0.6)
	}
	p.Hover(row.Background(bg))

	row.Children(func() {
		ui.Box(c).Size(28, 28).Radius(p.RSM).Background(p.Elevated).Center().Shrink(0).Children(func() {
			ui.Icon(c, ic.ForScript(sc.Icon)).Size(15, 15).TextColor(p.InkMuted)
		})

		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
				ui.Text(c, sc.Name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				if sc.RunOnWorktreeCreate {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.BadgeInit, Tone: display.BadgeInfo})
				}
				if sc.RunOnWorktreeCreate && sc.WaitForSetup {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.BadgeWait, Tone: display.BadgeWarning})
				}
				if sc.StopOnArchive {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.BadgeStopOnArchive, Tone: display.BadgeNeutral})
				}
				if sc.PreviewURL != "" && sc.AutoOpenPreview {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.BadgePreview, Tone: display.BadgeSuccess})
				} else if isDevLikeScript(sc) {
					display.Badge(c, p, display.BadgeSpec{Text: lbl.BadgeDev, Tone: display.BadgeNeutral})
				}
			})
			ui.Text(c, sc.Command).Font("monospace").FontSize(theme.FontCaption).
				TextColor(p.InkMuted).SingleLine().Ellipsis("…")
		})

		ui.Row(c.Key("scripts-row-acts-" + sc.ID)).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
			action.IconButton(c, p, action.IconSpec{
				Key:      "scripts-up-" + sc.ID,
				Icon:     ic.MoveUp,
				Label:    lbl.MoveUp + " " + sc.Name,
				Tooltip:  lbl.MoveUp,
				Size:     theme.HeightSM,
				IconSize: 13,
				Disabled: idx == 0,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					_ = MoveScopeScript(st, host, idx, -1) // 错误写入 st.ActionError 横幅。
				},
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      "scripts-down-" + sc.ID,
				Icon:     ic.MoveDown,
				Label:    lbl.MoveDown + " " + sc.Name,
				Tooltip:  lbl.MoveDown,
				Size:     theme.HeightSM,
				IconSize: 13,
				Disabled: idx == total-1,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					_ = MoveScopeScript(st, host, idx, 1) // 错误写入 st.ActionError 横幅。
				},
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      "scripts-edit-" + sc.ID,
				Icon:     ic.Edit,
				Label:    lbl.EditNamed(sc.Name),
				Tooltip:  lbl.EditNamed(sc.Name),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					st.Editor.OpenEdit(sc)
				},
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      "scripts-del-" + sc.ID,
				Icon:     ic.Delete,
				Label:    lbl.DeleteNamed(sc.Name),
				Tooltip:  lbl.DeleteNamed(sc.Name),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneDangerHover,
				OnClick: func() {
					cp := sc
					st.DeleteTarget = &cp
				},
			})
		})
	})
}

func buildRepoCandidatesSection(
	c *ui.Context,
	p theme.Palette,
	st *statediag.ScriptsSettingsState,
	host Host,
	importable []corescripts.ProjectScript,
	lbl Labels,
	ic Icons,
) {
	ui.Column(c.Key("scripts-repo-candidates")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.RepoSectionTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, strconv.Itoa(len(importable))).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint)
		})
		ui.Text(c, lbl.RepoSectionDetail).FontSize(theme.FontCaption).TextColor(p.InkFaint)
		ui.Column(c).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
			for idx, raw := range importable {
				cand := raw
				row := ui.Row(c.Key(fmt.Sprintf("scripts-repo-cand-%d", idx))).FillWidth().
					Padding(theme.Space10, theme.Space16).AlignItems(ui.Center).Gap(theme.Space12)
				if idx > 0 {
					row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
				}
				row.Children(func() {
					ui.Icon(c, ic.ForScript(cand.Icon)).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, cand.Name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
						ui.Text(c, cand.Command).Font("monospace").FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine().Ellipsis("…")
					})
					action.Button(c, p, action.ButtonSpec{
						Key:   fmt.Sprintf("scripts-repo-import-%d", idx),
						Label: lbl.ImportSingleAction,
						Icon:  ic.Import,
						Tone:  action.ToneOutline,
						Size:  action.SizeSM,
						OnClick: func() {
							_, _ = ImportSingleRepoCandidate(st, host, cand, lbl, c.Now()) // 错误写入 st.ActionError。
						},
					})
				})
			}
		})
	})
}

func isDevLikeScript(sc corescripts.ProjectScript) bool {
	if sc.Icon != corescripts.IconPlay {
		return false
	}
	lower := strings.ToLower(sc.Name + " " + sc.Command)
	return strings.Contains(lower, "dev") || strings.Contains(lower, "serve") || sc.PreviewURL != ""
}
