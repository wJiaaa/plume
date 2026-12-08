// page.go 渲染「设置 › 个性化 › 记忆」页面壳层：标题栏、全局开关卡片、
// 用户全局记忆区（含新增输入条与 USER_MEMORY.md），并组合按主仓归属的项目记忆区。
package memory

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// BuildMemoryPage 渲染「设置 › 个性化 › 记忆」管理页主体内容（弹窗与浮层由 BuildMemoryOverlays 挂载）。
func BuildMemoryPage(p theme.Palette, st *State, host Host) {
	if st == nil {
		return
	}
	loadInitial(st, host)
	st.ensureSignals()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced

	ui.Watch(st.focusSig.Get, func(next, _ string) {
		st.FocusField = next
	})

	ui.Column().Key("memory-settings-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		ui.Row().Key("memory-header").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Icon(ic.Brain).Style(s.Width(17), s.Height(17), s.TextColor(p.InkMuted), s.NoShrink(true))
					ui.Text(lbl.Title).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
				})
				ui.Text(lbl.Subtitle).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
			})
			action.IconButton(p, action.IconSpec{
				Key:      "memory-refresh-btn",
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
		})

		buildSwitchesCard(p, st, host, lbl, reduced)

		ui.Show(func() bool { return !st.projectEnabledSig.Get() }, func() {
			feedback.Banner(p, feedback.BannerSpec{
				Key:    "memory-project-disabled-banner",
				Tone:   feedback.BannerWarning,
				Icon:   ic.Alert,
				Title:  lbl.ProjectDisabledBanner,
				Detail: lbl.ProjectDisabledDetail,
			})
		})

		ui.Dynamic(func() {
			_ = st.pageRev.Get()
			if st.LoadError != "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "memory-load-error",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: st.LoadError,
				})
			}
			if st.ActionError != "" {
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "memory-action-error",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: st.ActionError,
				})
			}
		})

		buildUserMemorySection(p, st, host, lbl, ic)
		buildProjectMemorySection(p, st, host, lbl, ic, reduced)
	})
}

func buildSwitchesCard(p theme.Palette, st *State, host Host, lbl Labels, reduced bool) {
	autoSumDisabledReason := strings.TrimSpace(host.AutoSummarizeDisabledReason)
	ui.Column().Key("memory-switches-card").Style(
		s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
		s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
	).Children(func() {
		buildSwitchRow(p, "memory-sw-user", lbl.SwitchUserTitle, lbl.SwitchUserDetail, "", st.userEnabledSig, reduced, false, func(on bool) {
			next := st.Settings
			next.UserEnabled = on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
		buildSwitchRow(p, "memory-sw-project", lbl.SwitchProjectTitle, lbl.SwitchProjectDetail, "", st.projectEnabledSig, reduced, true, func(on bool) {
			next := st.Settings
			next.ProjectEnabled = on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
		buildSwitchRow(p, "memory-sw-autosum", lbl.SwitchAutoSumTitle, lbl.SwitchAutoSumDetail, autoSumDisabledReason, st.autoSumEnabledSig, reduced, true, func(on bool) {
			if autoSumDisabledReason != "" {
				return
			}
			next := st.Settings
			next.AutoSummarizeEnabled = on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
	})
}

func buildSwitchRow(p theme.Palette, key, title, detail, disabledReason string, checked *ui.Signal[bool], reduced, topDivider bool, onChange func(bool)) {
	disabled := strings.TrimSpace(disabledReason) != ""
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Align(s.Center), s.Gap(theme.Space12)}
	if topDivider {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	titleCol := p.Ink
	if disabled {
		titleCol = p.InkMuted
	}
	ui.Row().Key(key + "-row").Style(rowAttrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(titleCol))
			ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkMuted))
			if disabled {
				ui.Text(disabledReason).Key(key+"-disabled-reason").Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.Warning),
				)
			}
		})
		sw := form.SwitchDisabled(p, key, "开关："+title, checked, disabled, reduced, onChange)
		if disabled {
			sw.Tooltip(disabledReason)
		}
	})
}

func buildUserMemorySection(p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	userPath := ""
	if host.Store != nil {
		userPath = host.Store.UserMemoryFilePath()
	}

	ui.Column().Key("memory-user-section").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text(lbl.UserSectionTitle).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
		})

		ui.Column().Key("memory-user-card").Style(
			s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
			s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		).Children(func() {
			buildAddUserMemoryBar(p, st, host, lbl, ic)
			ui.Dynamic(func() {
				_ = st.pageRev.Get()
				userPrompted := userLatestPromptedAt(st.UserEntries)
				buildMemoryFileRow(p, memoryRowSpec{
					Key:            "memory-file-user",
					Icon:           ic.Book,
					Title:          lbl.UserFileTitle,
					Badge:          lbl.UserFileBadge,
					BadgeTone:      display.BadgeInfo,
					StatusText:     lbl.EntriesCount(len(st.UserEntries)),
					Path:           userPath,
					LastPromptedAt: userPrompted,
					ClearDisabled:  len(st.UserEntries) == 0,
					TopDivider:     true,
					OnView: func() {
						st.setPreview(&PreviewFile{
							Kind:           "user",
							Title:          lbl.UserFileTitle,
							Badge:          lbl.UserFileBadge,
							Path:           userPath,
							Content:        formatUserMemoryContent(st.UserEntries),
							LastPromptedAt: userPrompted,
						})
					},
					OnClear: func() {
						st.setClearTarget(&ClearTarget{
							Kind:        ClearKindUserAll,
							Title:       lbl.ClearUserTitle,
							Detail:      lbl.ClearUserDetail(len(st.UserEntries)),
							ConfirmText: lbl.ConfirmDelete,
						})
					},
				}, lbl, ic)
			})
		})
	})
}

func buildAddUserMemoryBar(p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	ui.Row().Key("memory-add-user-bar").Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Key("memory-add-user-box").Style(
			s.Grow(1), s.MinWidth(0), s.Height(theme.HeightForm), s.Padding(0, theme.Space10),
			s.Radius(p.RBtn), s.Background(p.Input), s.Align(s.Center),
			s.BorderWidth(1), s.BorderColor(p.Line),
			s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
			s.FocusWithin(s.BorderColor(p.Accent.Alpha(0.55))),
			theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
		).Children(func() {
			ti := ui.TextInputBase(st.newUserDraftSig).
				Placeholder(lbl.AddUserPlaceholder).
				OnChange(func() {
					st.NewUserDraft = st.newUserDraftSig.Peek()
					if st.ActionError != "" {
						st.ActionError = ""
						st.notifyPage()
					}
				}).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.FocusField = ""
						st.focusSig.Set("")
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						_ = AddUserMemory(st, host) // 错误写入 st.ActionError 横幅。
						return true
					}
					return false
				})
			ti.Key("memory-add-user-in").
				Ref(&st.NewUserHandle).
				FocusBind(st.focusSig, "new-user-memory").
				Label(lbl.AddUserAction).
				Style(s.PlaceholderColor(p.InkFaint), s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		})

		emptyDraft := ui.NewMemo(func() bool { return strings.TrimSpace(st.newUserDraftSig.Get()) == "" })
		ui.DynamicOn(emptyDraft.Get, func(isEmpty bool) {
			action.Button(p, action.ButtonSpec{
				Key:      "memory-add-user-btn",
				Label:    lbl.AddUserAction,
				Icon:     ic.Plus,
				Tone:     action.ToneOutline,
				Size:     action.SizeMD,
				Disabled: isEmpty,
				OnClick: func() {
					_ = AddUserMemory(st, host) // 错误写入 st.ActionError 横幅。
				},
			})
		})
	})
}
