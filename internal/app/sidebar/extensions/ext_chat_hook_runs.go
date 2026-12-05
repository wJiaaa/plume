// ext_chat_hook_runs.go 渲染回复底部点击「钩子」打开的 500 条运行记录查看弹窗：
// 支持按事件与状态筛选、FocusBind 搜索、展示脱敏命令、耗时、退出码以及点击展开结果摘要与错误信息。
package extensions

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// HookRunsHost 向 500 条钩子运行记录查看弹窗注入记录快照与辅助回调（零 *state.App 耦合）。
type HookRunsHost struct {
	Records    []hooks.RunRecord
	Labels     Labels
	Icons      Icons
	OnCopyText func(text string)
}

var allHookRunStatuses = []hooks.RunStatus{
	hooks.RunStatusOK,
	hooks.RunStatusBlocked,
	hooks.RunStatusUntrusted,
	hooks.RunStatusFailed,
	hooks.RunStatusTimeout,
	hooks.RunStatusAsync,
}

// BuildHookRunsModal 渲染回复底部「钩子」运行记录查看模态弹窗（最多展示最新 500 条，零 PressedOutside 冲突）。
func BuildHookRunsModal(c *ui.Context, p theme.Palette, st *stateext.HookRunsModalState, host HookRunsHost) {
	if st == nil || !st.Open {
		return
	}
	st.EnsureInit()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	filtered := st.FilteredRecords(host.Records)
	totalCapped := st.ScopedCount(host.Records)
	inputFocused := st.FocusField == "search" || st.SearchHandle.Focused(c)

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "ext-hook-runs-backdrop",
		DialogKey:   "ext-hook-runs-dialog",
		Label:       lbl.HookRunsTitle,
		Width:       stateext.HookRunsModalWidth,
		BlockEscape: inputFocused,
		OnClose:     st.Close,
		Body: func() {
			if inputFocused {
				c.OnShortcut(0, ui.KeyEscape, func() {
					st.FocusField = "dialog"
				})
			}
			ui.Column(c.Key("ext-hook-runs-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space12).FocusBind(&st.FocusField, "dialog").Children(func() {
				// 顶部标题与计数
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.History).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, lbl.HookRunsTitle).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					display.Badge(c, p, display.BadgeSpec{
						Text: fmt.Sprintf("%d / %d", len(filtered), totalCapped),
						Tone: display.BadgeNeutral,
					})
					ui.Spacer(c)
					action.IconButton(c, p, action.IconSpec{
						Key:      "ext-hook-runs-x",
						Icon:     ic.Close,
						Label:    lbl.Close,
						Size:     theme.HeightMD,
						IconSize: 14,
						OnClick:  st.Close,
					})
				})

				// 搜索框 + 状态筛选 + 事件筛选
				buildHookRunsFilters(c, p, st, lbl, ic)

				// 列表主体
				if len(filtered) == 0 {
					ui.Box(c).FillWidth().Height(220).Children(func() {
						feedback.EmptyState(c, p, feedback.EmptySpec{
							Key:      "ext-hook-runs-empty",
							Icon:     ic.Webhook,
							Title:    lbl.HookRunsEmpty,
							Subtitle: "钩子执行后会自动脱敏并记录于此（单会话最多保留 500 条）。",
						})
					})
				} else {
					layout.NativeScroll(c, p, "ext-hook-runs-scroll", &st.Scroll, layout.NativeScrollOptions{
						MinHeight:   200,
						MaxHeight:   400,
						Grow:        true,
						TopInset:    4,
						BottomInset: 4,
					}, func() {
						ui.Column(c.Key("ext-hook-runs-list")).FillWidth().Gap(theme.Space6).Children(func() {
							for _, rec := range filtered {
								buildHookRunRow(c, p, st, host, rec, lbl, ic)
							}
						})
					})
				}

				ui.Row(c.Key("ext-hook-runs-footer")).FillWidth().Shrink(0).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "所有命令与输出摘要均已脱敏处理，环形缓冲上限 500 条。").
						FontSize(theme.FontLabel).TextColor(p.InkFaint)
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "ext-hook-runs-close", lbl.Close, overlay.DialogToneSecondary, false, st.Close)
				})
			})
		},
	})
}

func buildHookRunsFilters(c *ui.Context, p theme.Palette, st *stateext.HookRunsModalState, lbl Labels, ic Icons) {
	ui.Column(c.Key("ext-hook-runs-filters")).FillWidth().Shrink(0).Gap(theme.Space8).Children(func() {
		// 搜索框（FocusBind 真失焦）
		box := ui.Row(c.Key("ext-hr-search-box")).FillWidth().Height(theme.HeightDefault).
			Padding(0, theme.Space8).Gap(theme.Space6).Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
		p.HoverWith(box.Border(1, focusBorderColor(p, st.SearchHandle.Focused(c), box.Hovered())), motion.FieldFocus())
		box.Children(func() {
			ui.Icon(c, ic.Search).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
			in := ui.TextInputBase(c.Key("ext-hr-search-in"), &st.Query).
				Bind(&st.SearchHandle).
				FocusBind(&st.FocusField, "search").
				Label("筛选钩子运行记录").Placeholder("按命令、事件、匹配词或摘要筛选…").PlaceholderColor(p.InkFaint).
				FontSize(theme.FontSmall).TextColor(p.Ink).Grow(1).MinWidth(0).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					st.FocusField = "dialog"
					return true
				}
				return false
			})
			if st.Query != "" {
				action.IconButton(c, p, action.IconSpec{
					Key:      "ext-hr-search-clear",
					Icon:     ic.Close,
					Label:    lbl.ClearSearch,
					Size:     18,
					IconSize: 11,
					OnClick: func() {
						st.Query = ""
					},
				})
			}
		})

		// 状态筛选芯片
		ui.Row(c.Key("ext-hr-status-chips")).FillWidth().Wrap().Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
			action.Chip(c, p, action.ChipSpec{
				Key:      "ext-hr-st-all",
				Label:    "全部状态",
				Selected: st.FilterStatus == "",
				Accent:   true,
				Height:   theme.HeightSM,
				OnClick:  func() { st.FilterStatus = "" },
			})
			for _, candidate := range allHookRunStatuses {
				status := candidate
				action.Chip(c, p, action.ChipSpec{
					Key:      "ext-hr-st-" + string(status),
					Label:    hookStatusLabel(status),
					Selected: st.FilterStatus == status,
					Accent:   true,
					Height:   theme.HeightSM,
					OnClick:  func() { st.FilterStatus = status },
				})
			}
		})

		// 事件筛选芯片
		ui.Row(c.Key("ext-hr-event-chips")).FillWidth().Wrap().Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
			action.Chip(c, p, action.ChipSpec{
				Key:      "ext-hr-ev-all",
				Label:    "全部事件",
				Selected: st.FilterEvent == "",
				Height:   theme.HeightXS,
				FontSize: theme.FontLabel,
				OnClick:  func() { st.FilterEvent = "" },
			})
			for _, candidate := range hooks.AllEvents {
				ev := candidate
				action.Chip(c, p, action.ChipSpec{
					Key:      "ext-hr-ev-" + string(ev),
					Label:    string(ev),
					Selected: st.FilterEvent == ev,
					Height:   theme.HeightXS,
					FontSize: theme.FontLabel,
					OnClick:  func() { st.FilterEvent = ev },
				})
			}
		})
	})
}

func buildHookRunRow(c *ui.Context, p theme.Palette, st *stateext.HookRunsModalState, host HookRunsHost, rec hooks.RunRecord, lbl Labels, ic Icons) {
	expanded := st.ExpandedIDs[rec.ID]
	ui.Column(c.Key("ext-hr-row-"+rec.ID)).FillWidth().Radius(p.RBtn).Background(p.Card).
		Border(1, p.LineSoft).Clip().Children(func() {
		head := ui.ButtonBase(c.Key("ext-hr-head-"+rec.ID)).FillWidth().Padding(theme.Space8, theme.Space10).
			Cursor(ui.CursorPointer).Label(rec.ID).Expanded(expanded)
		bg := ui.Transparent
		if head.Hovered() {
			bg = p.CardHover
		}
		p.Hover(head.Background(bg))
		head.OnClick(func() { st.ToggleExpanded(rec.ID) })
		head.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).MinWidth(0).Children(func() {
				rot := float32(0)
				if expanded {
					rot = 90
				}
				ui.Icon(c, ic.Chevron).Size(12, 12).TextColor(p.InkMuted).Rotate(rot).Shrink(0)
				display.Badge(c, p, display.BadgeSpec{
					Text: hookStatusLabel(rec.Status),
					Tone: hookRunBadgeTone(rec.Status),
					Dot:  true,
				})
				display.Badge(c, p, display.BadgeSpec{Text: string(rec.Event), Tone: display.BadgeNeutral})
				ui.Text(c, rec.Command).Font("monospace").FontSize(theme.FontCaption).
					TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, fmt.Sprintf("exit %d", rec.ExitCode)).Font("monospace").FontSize(theme.FontLabel).
					FontFeatures("tnum").TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, formatDurationMs(rec.DurationMs)).Font("monospace").FontSize(theme.FontLabel).
					FontFeatures("tnum").TextColor(p.InkFaint).Shrink(0)
			})
		})

		if expanded {
			ui.Column(c.Key("ext-hr-detail-"+rec.ID)).FillWidth().
				Padding(theme.Space8, theme.Space12).Gap(theme.Space6).
				Background(p.Input).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				metaParts := []string{"作用域：" + string(rec.Scope)}
				if rec.HookName != "" {
					metaParts = append(metaParts, "名称："+rec.HookName)
				}
				if rec.Matcher != "" {
					metaParts = append(metaParts, "匹配词："+rec.Matcher)
				}
				if rec.Timestamp > 0 {
					ts := time.UnixMilli(rec.Timestamp)
					if rec.Timestamp < 1_000_000_000_000 {
						ts = time.Unix(rec.Timestamp, 0)
					}
					metaParts = append(metaParts, "时间："+formatTimestamp(ts))
				}
				ui.Text(c, strings.Join(metaParts, " · ")).FontSize(theme.FontLabel).TextColor(p.InkFaint)

				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Text(c, "脱敏命令："+rec.Command).Font("monospace").FontSize(theme.FontCaption).
						TextColor(p.Ink).Grow(1).MinWidth(0)
					if host.OnCopyText != nil {
						action.IconButton(c, p, action.IconSpec{
							Key:      "ext-hr-copy-" + rec.ID,
							Icon:     ic.Copy,
							Label:    lbl.Copy,
							Tooltip:  lbl.Copy,
							Size:     theme.HeightSM,
							IconSize: 12,
							OnClick:  func() { host.OnCopyText(rec.Command) },
						})
					}
				})

				if summary := strings.TrimSpace(rec.Summary); summary != "" {
					ui.Box(c).FillWidth().Padding(theme.Space6, theme.Space8).Radius(p.RSM).
						Background(p.Card).Border(1, p.LineSoft).Children(func() {
						ui.Text(c, "结果摘要："+summary).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					})
				}
				if errTxt := strings.TrimSpace(rec.Error); errTxt != "" {
					ui.Text(c, "错误明细："+errTxt).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.Danger)
				}
			})
		}
	})
}

func hookRunBadgeTone(st hooks.RunStatus) display.BadgeTone {
	switch st {
	case hooks.RunStatusOK:
		return display.BadgeSuccess
	case hooks.RunStatusBlocked, hooks.RunStatusUntrusted:
		return display.BadgeWarning
	case hooks.RunStatusFailed, hooks.RunStatusTimeout:
		return display.BadgeDanger
	case hooks.RunStatusAsync:
		return display.BadgeInfo
	default:
		return display.BadgeNeutral
	}
}
