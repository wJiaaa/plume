// page.go 渲染「设置 › 代码与版本控制 › 项目脚本」管理页主体：作用域切换、继承说明与重置入口、.plume/scripts.json 导入反馈与脚本列表。
package scripts

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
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
func BuildPage(p theme.Palette, st *statediag.ScriptsSettingsState, host Host) {
	if st == nil {
		return
	}
	st.EnsureInit()
	sig := bindSignals(st)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	ui.Column().Key("scripts-settings-page").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		// 标题与说明
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(lbl.Title).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(lbl.Subtitle).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
		})

		// 顶部作用域切换栏保持常驻，稳定 ScopeAnchor 引用。
		buildScopeBar(p, st, sig, host, lbl, ic)

		// 作用域相关的继承说明、导入横幅、脚本列表与仓库候选区随 pageRev 增量更新。
		ui.Dynamic(func() {
			_ = sig.pageRev.Get()
			proj := selectedProject(st, host.Projects)
			if st.Scope == statediag.ScopeProject && proj == nil {
				st.SelectGlobal()
			}
			list, overridden := currentScriptsForScope(host, proj)
			var importable []corescripts.ProjectScript
			if proj != nil && st.Import.Status == corescripts.RepoScriptsOK && len(st.Import.Candidates) > 0 {
				importable = corescripts.FilterImportableScripts(list, st.Import.Candidates)
			}

			if proj != nil {
				note := lbl.InheritingGlobal
				if overridden {
					note = lbl.ProjectOverride
				}
				ui.Text(note).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkFaint))
			}

			if proj != nil && st.Import.Error != "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "scripts-repo-error-banner",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Title:  lbl.RepoInvalidTitle,
					Detail: st.Import.Error,
				})
			}

			if proj != nil && st.Import.Error == "" && st.Import.LastNotice != "" {
				tone := feedback.BannerInfo
				if st.Import.LastImportedCount > 0 {
					tone = feedback.BannerSuccess
				}
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "scripts-repo-notice-banner",
					Tone:   tone,
					Icon:   ic.Import,
					Detail: st.Import.LastNotice,
				})
			}

			if st.ActionError != "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "scripts-action-error-banner",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: st.ActionError,
				})
			}

			buildScriptsListHeader(p, st, host, proj, len(list), lbl, ic)

			if len(list) == 0 {
				buildEmptyScriptsCard(p, st, proj != nil, lbl, ic)
			} else {
				buildScriptsListCard(p, st, sig, host, list, lbl, ic)
			}

			if proj != nil && len(importable) > 0 {
				buildRepoCandidatesSection(p, st, host, importable, lbl, ic)
			}
		})
	})
}

func buildScopeBar(p theme.Palette, st *statediag.ScriptsSettingsState, sig *stateSignals, host Host, lbl Labels, ic Icons) {
	ui.Row().Key("scripts-scope-bar").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
		form.Select(p, form.SelectSpec{
			Key:   "scripts-scope-select",
			Label: lbl.ScopeLabel,
			ValueFunc: func() string {
				_ = sig.pageRev.Get()
				if proj := selectedProject(st, host.Projects); proj != nil {
					return proj.Name
				}
				return lbl.GlobalDefaults
			},
			Width: 220,
			Open:  sig.scopeMenuSig,
			Ref:   &st.ScopeAnchor,
			OnClick: func() {
				setScopeMenuOpen(st, !st.ScopeMenuOpen)
			},
		})
		ui.Show(func() bool {
			_ = sig.pageRev.Get()
			proj := selectedProject(st, host.Projects)
			if proj == nil {
				return false
			}
			_, overridden := currentScriptsForScope(host, proj)
			return overridden
		}, func() {
			action.Button(p, action.ButtonSpec{
				Key:   "scripts-reset-global-btn",
				Label: lbl.ResetToGlobal,
				Icon:  ic.Reset,
				Tone:  action.ToneOutline,
				Size:  action.SizeMD,
				OnClick: func() {
					setConfirmReset(st, true)
				},
			})
		})
	})
}

func buildScriptsListHeader(p theme.Palette, st *statediag.ScriptsSettingsState, host Host, proj *statediag.ProjectChoice, count int, lbl Labels, ic Icons) {
	c := ui.Current()
	ui.Row().Key("scripts-list-head").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.Title).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(strconv.Itoa(count)).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.InkFaint))
		})
		ui.Spacer()
		if proj != nil {
			action.Button(p, action.ButtonSpec{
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
		action.Button(p, action.ButtonSpec{
			Key:   "scripts-add-btn",
			Label: lbl.AddScript,
			Icon:  ic.Add,
			Tone:  action.TonePrimary,
			Size:  action.SizeSM,
			OnClick: func() {
				openEditorCreate(st)
			},
		})
	})
}

func buildEmptyScriptsCard(p theme.Palette, st *statediag.ScriptsSettingsState, isProject bool, lbl Labels, ic Icons) {
	title, detail := lbl.EmptyGlobalTitle, lbl.EmptyGlobalDetail
	if isProject {
		title, detail = lbl.EmptyProjectTitle, lbl.EmptyProjectDetail
	}
	ui.Column().Key("scripts-empty-card").Style(
		s.Width(s.Fill), s.Padding(theme.Space24, theme.Space16),
		s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft),
		s.Align(s.Center), s.Gap(theme.Space8),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
		ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkFaint), s.TextAlign(s.Center))
		action.Button(p, action.ButtonSpec{
			Key:   "scripts-empty-add-btn",
			Label: lbl.AddScript,
			Icon:  ic.Add,
			Tone:  action.TonePrimary,
			Size:  action.SizeMD,
			OnClick: func() {
				openEditorCreate(st)
			},
		})
	})
}

func buildScriptsListCard(p theme.Palette, st *statediag.ScriptsSettingsState, sig *stateSignals, host Host, list []corescripts.ProjectScript, lbl Labels, ic Icons) {
	ui.Column().Key("scripts-list-card").Style(
		s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
		s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
	).Children(func() {
		for idx, raw := range list {
			sc := raw
			buildScriptRow(p, st, sig, host, sc, idx, len(list), lbl, ic)
		}
	})
}

func buildScriptRow(p theme.Palette, st *statediag.ScriptsSettingsState, sig *stateSignals, host Host, sc corescripts.ProjectScript, idx, total int, lbl Labels, ic Icons) {
	rowAttrs := []s.Attr{
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16),
		s.Align(s.Center), s.Gap(theme.Space12),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover.Alpha(0.6))),
		theme.HoverAttr(p.Animating),
	}
	if idx > 0 {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	row := ui.Row().Key("scripts-row-" + sc.ID).Style(rowAttrs...)

	row.Children(func() {
		ui.Box().Style(
			s.Width(28), s.Height(28), s.Radius(p.RSM), s.Background(p.Elevated),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Icon(ic.ForScript(sc.Icon)).Style(s.Width(15), s.Height(15), s.TextColor(p.InkMuted))
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
				ui.Text(sc.Name).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				if sc.RunOnWorktreeCreate {
					display.Badge(p, display.BadgeSpec{Text: lbl.BadgeInit, Tone: display.BadgeInfo})
				}
				if sc.RunOnWorktreeCreate && sc.WaitForSetup {
					display.Badge(p, display.BadgeSpec{Text: lbl.BadgeWait, Tone: display.BadgeWarning})
				}
				if sc.StopOnArchive {
					display.Badge(p, display.BadgeSpec{Text: lbl.BadgeStopOnArchive, Tone: display.BadgeNeutral})
				}
				if sc.PreviewURL != "" && sc.AutoOpenPreview {
					display.Badge(p, display.BadgeSpec{Text: lbl.BadgePreview, Tone: display.BadgeSuccess})
				} else if isDevLikeScript(sc) {
					display.Badge(p, display.BadgeSpec{Text: lbl.BadgeDev, Tone: display.BadgeNeutral})
				}
			})
			ui.Text(sc.Command).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true), s.Ellipsis("…"))
		})

		ui.Row().Key("scripts-row-acts-"+sc.ID).Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
			action.IconButton(p, action.IconSpec{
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
			action.IconButton(p, action.IconSpec{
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
			action.IconButton(p, action.IconSpec{
				Key:      "scripts-edit-" + sc.ID,
				Icon:     ic.Edit,
				Label:    lbl.EditNamed(sc.Name),
				Tooltip:  lbl.EditNamed(sc.Name),
				Size:     theme.HeightSM,
				IconSize: 13,
				Tone:     action.IconToneMuted,
				OnClick: func() {
					st.Editor.OpenEdit(sc)
					openEditorEdit(st, sig)
				},
			})
			action.IconButton(p, action.IconSpec{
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
					setDeleteTarget(st, true)
				},
			})
		})
	})
}

func buildRepoCandidatesSection(p theme.Palette, st *statediag.ScriptsSettingsState, host Host, importable []corescripts.ProjectScript, lbl Labels, ic Icons) {
	c := ui.Current()
	ui.Column().Key("scripts-repo-candidates").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.RepoSectionTitle).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(strconv.Itoa(len(importable))).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.InkFaint))
		})
		ui.Text(lbl.RepoSectionDetail).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
		ui.Column().Style(
			s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
			s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		).Children(func() {
			for idx, raw := range importable {
				cand := raw
				rowAttrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space12)}
				if idx > 0 {
					rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
				}
				ui.Row().Key(fmt.Sprintf("scripts-repo-cand-%d", idx)).Style(rowAttrs...).Children(func() {
					ui.Icon(ic.ForScript(cand.Icon)).Style(s.Width(15), s.Height(15), s.TextColor(p.InkMuted), s.NoShrink(true))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(cand.Name).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
						ui.Text(cand.Command).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true), s.Ellipsis("…"))
					})
					action.Button(p, action.ButtonSpec{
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
