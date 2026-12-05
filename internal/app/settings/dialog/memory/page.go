// page.go 渲染「设置 › 个性化 › 记忆」页面壳层：标题栏、全局开关与记忆整理模型卡片、
// 用户全局记忆区（含新增输入条与 USER_MEMORY.md），并组合按主仓归属的项目记忆区。
package memory

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// BuildMemoryPage 渲染「设置 › 个性化 › 记忆」管理页主体内容（弹窗与浮层由 BuildMemoryOverlays 挂载）。
func BuildMemoryPage(c *ui.Context, p theme.Palette, st *State, host Host) {
	if st == nil {
		return
	}
	ensureLoaded(st, host)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced
	wsRoot, wsName := activeWorkspace(st, host)

	ui.Column(c.Key("memory-settings-page")).FillWidth().Gap(theme.Space20).Children(func() {
		ui.Row(c.Key("memory-header")).FillWidth().AlignItems(ui.Start).Gap(theme.Space12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.Brain).Size(17, 17).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, lbl.Title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				})
				ui.Text(c, lbl.Subtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
			})
			action.IconButton(c, p, action.IconSpec{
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

		buildSwitchesCard(c, p, st, host, lbl, reduced)

		if !st.Settings.ProjectEnabled {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "memory-project-disabled-banner",
				Tone:   feedback.BannerWarning,
				Icon:   ic.Alert,
				Title:  lbl.ProjectDisabledBanner,
				Detail: lbl.ProjectDisabledDetail,
			})
		}

		if st.LoadError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "memory-load-error",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Detail: st.LoadError,
			})
		}
		if st.ActionError != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "memory-action-error",
				Tone:   feedback.BannerDanger,
				Icon:   ic.Alert,
				Detail: st.ActionError,
			})
		}

		buildUserMemorySection(c, p, st, host, lbl, ic)
		buildProjectMemorySection(c, p, st, host, wsRoot, wsName, lbl, ic, reduced)
	})
}

func buildSwitchesCard(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, reduced bool) {
	ui.Column(c.Key("memory-switches-card")).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		buildSwitchRow(c, p, "memory-sw-user", lbl.SwitchUserTitle, lbl.SwitchUserDetail, st.Settings.UserEnabled, reduced, false, func(on bool) {
			next := st.Settings
			next.UserEnabled = on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
		buildSwitchRow(c, p, "memory-sw-project", lbl.SwitchProjectTitle, lbl.SwitchProjectDetail, st.Settings.ProjectEnabled, reduced, true, func(on bool) {
			next := st.Settings
			next.ProjectEnabled = on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
		buildSwitchRow(c, p, "memory-sw-autosum", lbl.SwitchAutoSumTitle, lbl.SwitchAutoSumDetail, st.Settings.AutoSummarizeEnabled, reduced, true, func(on bool) {
			next := st.Settings
			next.AutoSummarizeEnabled = on
			_ = SaveSettings(st, host, next) // 错误写入 st.ActionError 横幅。
		})
		buildSummarizeModelRow(c, p, st, host, lbl)
	})
}

func buildSummarizeModelRow(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels) {
	ui.Row(c.Key("memory-summarize-model-row")).FillWidth().Wrap().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Center).GapX(theme.Space12).GapY(theme.Space10).
		BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(theme.Space2).Children(func() {
			ui.Text(c, lbl.SummarizeModelTitle).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ui.Text(c, lbl.SummarizeModelDetail).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
		})
		modelpicker.BuildTrigger(c, p, &st.ModelPicker, modelpicker.TriggerSpec{
			Key:                "memory-summarize-model-select",
			Label:              lbl.SummarizeModelTitle,
			SelectedID:         st.Settings.SummarizeModel,
			Options:            modelPickerOptions(host.Models),
			FollowDefaultLabel: lbl.SummarizeModelFollowDefault,
			Width:              220,
			OnClick: func() {
				st.ProjectMenuOpen = false
				st.ModelPicker.Toggle()
				st.ModelMenuOpen = st.ModelPicker.Open
			},
		})
	})
}

func buildSwitchRow(c *ui.Context, p theme.Palette, key, title, detail string, checked, reduced, topDivider bool, onChange func(bool)) {
	row := ui.Row(c.Key(key+"-row")).FillWidth().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Center).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ui.Text(c, detail).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
		})
		form.Switch(c, p, key, "开关："+title, checked, reduced, onChange)
	})
}

func buildUserMemorySection(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	userPath := ""
	if host.Store != nil {
		userPath = host.Store.UserMemoryFilePath()
	}
	userPrompted := userLatestPromptedAt(st.UserEntries)

	ui.Column(c.Key("memory-user-section")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, lbl.UserSectionTitle).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
		})

		ui.Column(c.Key("memory-user-card")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			buildAddUserMemoryBar(c, p, st, host, lbl, ic)
			buildMemoryFileRow(c, p, memoryRowSpec{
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
					st.Preview = &PreviewFile{
						Kind:           "user",
						Title:          lbl.UserFileTitle,
						Badge:          lbl.UserFileBadge,
						Path:           userPath,
						Content:        formatUserMemoryContent(st.UserEntries),
						LastPromptedAt: userPrompted,
					}
				},
				OnClear: func() {
					st.ClearTarget = &ClearTarget{
						Kind:        ClearKindUserAll,
						Title:       lbl.ClearUserTitle,
						Detail:      lbl.ClearUserDetail(len(st.UserEntries)),
						ConfirmText: lbl.ConfirmDelete,
					}
				},
			}, lbl, ic)
		})
	})
}

func buildAddUserMemoryBar(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	ui.Row(c.Key("memory-add-user-bar")).FillWidth().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		box := ui.Row(c.Key("memory-add-user-box")).Grow(1).MinWidth(0).Height(theme.HeightForm).
			Padding(0, theme.Space10).Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
		focused := st.NewUserHandle.Focused(c)
		p.HoverWith(box.Border(1, fieldBorderColor(p, focused, box.Hovered())), motion.FieldFocus())
		box.Children(func() {
			in := ui.TextInputBase(c.Key("memory-add-user-in"), &st.NewUserDraft).
				Bind(&st.NewUserHandle).
				FocusBind(&st.FocusField, "new-user-memory").
				Label(lbl.AddUserAction).
				Placeholder(lbl.AddUserPlaceholder).PlaceholderColor(p.InkFaint).
				FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					st.FocusField = ""
					return true
				}
				if k.Mods == 0 && k.Key == ui.KeyEnter {
					_ = AddUserMemory(st, host) // 错误写入 st.ActionError 横幅。
					return true
				}
				return false
			})
			if in.Changed() {
				st.ActionError = ""
			}
		})
		action.Button(c, p, action.ButtonSpec{
			Key:      "memory-add-user-btn",
			Label:    lbl.AddUserAction,
			Icon:     ic.Plus,
			Tone:     action.ToneOutline,
			Size:     action.SizeMD,
			Disabled: strings.TrimSpace(st.NewUserDraft) == "",
			OnClick: func() {
				_ = AddUserMemory(st, host) // 错误写入 st.ActionError 横幅。
			},
		})
	})
}

func fieldBorderColor(p theme.Palette, focused, hovered bool) ui.Color {
	if focused {
		return p.Accent.Alpha(0.55)
	}
	if hovered {
		return p.InkFaint.Alpha(0.55)
	}
	return p.Line
}
