// ext_chat_hook_runs.go 渲染回复底部点击「钩子」打开的 500 条运行记录查看弹窗：
// 支持按事件与状态筛选、FocusBind 搜索、展示脱敏命令、耗时、退出码以及点击展开结果摘要与错误信息。
package extensions

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	extmarket "plume/internal/app/sidebar/extensions/market"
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
	Revision    *ui.Signal[uint64]
	Records     []hooks.RunRecord
	RecordsFunc func() []hooks.RunRecord
	Labels      Labels
	Icons       Icons
	OnCopyText  func(text string)
}

func (h HookRunsHost) records() []hooks.RunRecord {
	if h.RecordsFunc != nil {
		return h.RecordsFunc()
	}
	return h.Records
}

type hookRunsSignals struct {
	st    *stateext.HookRunsModalState
	open  *ui.Signal[bool]
	query *ui.Signal[string]
	focus *ui.Signal[string]
	rev   *ui.Signal[uint64]
}

var hookRunsBridge stateBridge[*stateext.HookRunsModalState, *hookRunsSignals]

func acquireHookRunsSignals(st *stateext.HookRunsModalState) *hookRunsSignals {
	return hookRunsBridge.acquire(st, func() *hookRunsSignals {
		st.EnsureInit()
		return &hookRunsSignals{
			st: st, open: ui.NewSignal(st.Open), query: ui.NewSignal(st.Query),
			focus: ui.NewSignal(st.FocusField), rev: ui.NewSignal[uint64](0),
		}
	})
}

func (h *hookRunsSignals) sync() {
	if h == nil || h.st == nil {
		return
	}
	h.open.Set(h.st.Open)
	h.query.Set(h.st.Query)
	h.focus.Set(h.st.FocusField)
	h.rev.Update(func(v uint64) uint64 { return v + 1 })
}

// SyncHookRunsState 在外部宿主打开、关闭或修改 HookRunsModalState 后同步推送至弹窗信号图。
func SyncHookRunsState(st *stateext.HookRunsModalState) {
	if st != nil {
		hookRunsBridge.forEach(st, func(sig *hookRunsSignals) { sig.sync() })
	}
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
func BuildHookRunsModal(p theme.Palette, st *stateext.HookRunsModalState, host HookRunsHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	sig := acquireHookRunsSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.sync)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	ui.Show(sig.open, func() {
		ui.Watch(sig.focus.Get, func(cur, _ string) {
			st.FocusField = cur
		})
		isSearchFocused := func() bool {
			return sig.focus.Peek() == "search"
		}

		overlay.ModalDialog(p, overlay.ModalDialogSpec{
			BackdropKey:     "ext-hook-runs-backdrop",
			DialogKey:       "ext-hook-runs-dialog",
			Label:           lbl.HookRunsTitle,
			Width:           stateext.HookRunsModalWidth,
			BlockEscapeFunc: isSearchFocused,
			OnClose:         func() { st.Close(); sig.sync() },
			Body: func() {
				shell := ui.Column().Key("ext-hook-runs-shell").
					Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space12))
				shell.OnShortcut(0, ui.KeyEscape, func() {
					if sig.focus.Peek() == "search" {
						st.FocusField = "dialog"
						sig.focus.Set("dialog")
					}
				})
				shell.Children(func() {
					ui.Box().Key("ext-hr-focus-anchor").Style(s.Position(s.Absolute), s.Width(0), s.Height(0)).FocusBind(sig.focus, "dialog")
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Icon(ic.History).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted), s.NoShrink(true))
						ui.Text(lbl.HookRunsTitle).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink))
						ui.Dynamic(func() {
							_ = sig.query.Get()
							_ = sig.rev.Get()
							recs := host.records()
							display.Badge(p, display.BadgeSpec{
								Text: fmt.Sprintf("%d / %d", len(st.FilteredRecords(recs)), st.ScopedCount(recs)),
								Tone: display.BadgeNeutral,
							})
						})
						ui.Spacer()
						action.IconButton(p, action.IconSpec{
							Key: "ext-hook-runs-x", Icon: ic.Close, Label: lbl.Close, Size: theme.HeightMD, IconSize: 14,
							OnClick: func() { st.Close(); sig.sync() },
						})
					})

					buildHookRunsFilters(p, st, sig, lbl, ic)

					ui.Dynamic(func() {
						_ = sig.query.Get()
						_ = sig.rev.Get()
						filtered := st.FilteredRecords(host.records())
						if len(filtered) == 0 {
							ui.Box().Style(s.Width(s.Fill), s.Height(220)).Children(func() {
								feedback.EmptyState(p, feedback.EmptySpec{
									Key: "ext-hook-runs-empty", Icon: ic.Webhook, Title: lbl.HookRunsEmpty,
									Subtitle: "钩子执行后会自动脱敏并记录于此（单会话最多保留 500 条）。",
								})
							})
							return
						}
						layout.NativeScroll(p, "ext-hook-runs-scroll", st.ScrollState(), layout.NativeScrollOptions{
							MinHeight: 200, MaxHeight: 400, Grow: true, TopInset: 4, BottomInset: 4,
						}, func() {
							ui.Column().Key("ext-hook-runs-list").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
								for _, rec := range filtered {
									buildHookRunRow(p, st, sig, host, rec, lbl, ic)
								}
							})
						})
					})

					ui.Row().Key("ext-hook-runs-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center)).Children(func() {
						ui.Text("所有命令与输出摘要均已脱敏处理，环形缓冲上限 500 条。").Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
						ui.Spacer()
						overlay.DialogActionButton(p, "ext-hook-runs-close", lbl.Close, overlay.DialogToneSecondary, false, func() { st.Close(); sig.sync() })
					})
				})
			},
		})
	})
}

func buildHookRunsFilters(p theme.Palette, st *stateext.HookRunsModalState, sig *hookRunsSignals, lbl Labels, ic Icons) {
	ui.Column().Key("ext-hook-runs-filters").Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Key("ext-hr-search-box").Style(
			s.Width(s.Fill), s.Height(theme.HeightDefault), s.Padding(0, theme.Space8), s.Gap(theme.Space6),
			s.Radius(p.RBtn), s.Background(p.Input), s.Align(s.Center),
			s.BorderWidth(1), s.BorderColor(p.Line),
			s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
			s.FocusWithin(s.BorderColor(p.Accent.Alpha(0.55))),
			theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
		).Children(func() {
			ui.Icon(ic.Search).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.TextInputBase(sig.query).
				Placeholder("按命令、事件、匹配词或摘要筛选…").
				OnChange(func() { st.Query = sig.query.Peek() }).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.FocusField = "dialog"
						sig.focus.Set("dialog")
						return true
					}
					return false
				}).
				Key("ext-hr-search-in").
				Ref(&st.SearchHandle).
				FocusBind(sig.focus, "search").
				Label("筛选钩子运行记录").
				Style(s.PlaceholderColor(p.InkFaint), s.FontSize(theme.FontSmall), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			ui.Show(func() bool { return sig.query.Get() != "" }, func() {
				action.IconButton(p, action.IconSpec{
					Key: "ext-hr-search-clear", Icon: ic.Close, Label: lbl.ClearSearch, Size: 18, IconSize: 11,
					OnClick: func() { st.Query = ""; sig.query.Set("") },
				})
			})
		})

		ui.Row().Key("ext-hr-status-chips").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space4), s.Align(s.Center)).Children(func() {
			action.Chip(p, action.ChipSpec{
				Key: "ext-hr-st-all", Label: "全部状态", Accent: true, Height: theme.HeightSM,
				SelectedFunc: func() bool { _ = sig.rev.Get(); return st.FilterStatus == "" },
				OnClick:      func() { st.FilterStatus = ""; sig.sync() },
			})
			for _, candidate := range allHookRunStatuses {
				status := candidate
				action.Chip(p, action.ChipSpec{
					Key: "ext-hr-st-" + string(status), Label: hookStatusLabel(status), Accent: true, Height: theme.HeightSM,
					SelectedFunc: func() bool { _ = sig.rev.Get(); return st.FilterStatus == status },
					OnClick:      func() { st.FilterStatus = status; sig.sync() },
				})
			}
		})

		ui.Row().Key("ext-hr-event-chips").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space4), s.Align(s.Center)).Children(func() {
			action.Chip(p, action.ChipSpec{
				Key: "ext-hr-ev-all", Label: "全部事件", Height: theme.HeightXS, FontSize: theme.FontLabel,
				SelectedFunc: func() bool { _ = sig.rev.Get(); return st.FilterEvent == "" },
				OnClick:      func() { st.FilterEvent = ""; sig.sync() },
			})
			for _, candidate := range hooks.AllEvents {
				ev := candidate
				action.Chip(p, action.ChipSpec{
					Key: "ext-hr-ev-" + string(ev), Label: string(ev), Height: theme.HeightXS, FontSize: theme.FontLabel,
					SelectedFunc: func() bool { _ = sig.rev.Get(); return st.FilterEvent == ev },
					OnClick:      func() { st.FilterEvent = ev; sig.sync() },
				})
			}
		})
	})
}

func buildHookRunRow(p theme.Palette, st *stateext.HookRunsModalState, sig *hookRunsSignals, host HookRunsHost, rec hooks.RunRecord, lbl Labels, ic Icons) {
	expanded := st.ExpandedIDs[rec.ID]
	ui.Column().Key("ext-hr-row-"+rec.ID).Style(s.Width(s.Fill), s.Radius(p.RBtn), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip)).Children(func() {
		head := ui.ButtonBase().Key("ext-hr-head-"+rec.ID).Style(
			s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
		).Label(rec.ID).Expanded(expanded)
		head.OnClick(func() { st.ToggleExpanded(rec.ID); sig.sync() })
		head.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.MinWidth(0)).Children(func() {
				rot := float32(0)
				if expanded {
					rot = 90
				}
				ui.Icon(ic.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(p.InkMuted), s.NoShrink(true), s.Rotate(rot))
				display.Badge(p, display.BadgeSpec{Text: hookStatusLabel(rec.Status), Tone: hookRunBadgeTone(rec.Status), Dot: true})
				display.Badge(p, display.BadgeSpec{Text: string(rec.Event), Tone: display.BadgeNeutral})
				ui.Text(rec.Command).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Textf("exit %d", rec.ExitCode).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(p.InkMuted), s.NoShrink(true))
				ui.Text(formatDurationMs(rec.DurationMs)).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(p.InkFaint), s.NoShrink(true))
			})
		})

		if expanded {
			ui.Column().Key("ext-hr-detail-"+rec.ID).Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space6), s.Background(p.Input), s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0)).Children(func() {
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
				ui.Text(strings.Join(metaParts, " · ")).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					ui.Text("脱敏命令："+rec.Command).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0))
					if host.OnCopyText != nil {
						action.IconButton(p, action.IconSpec{
							Key: "ext-hr-copy-" + rec.ID, Icon: ic.Copy, Label: lbl.Copy, Tooltip: lbl.Copy,
							Size: theme.HeightSM, IconSize: 12, OnClick: func() { host.OnCopyText(rec.Command) },
						})
					}
				})

				if summary := strings.TrimSpace(rec.Summary); summary != "" {
					ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Radius(p.RSM), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
						ui.Text("结果摘要："+summary).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
					})
				}
				if errTxt := strings.TrimSpace(rec.Error); errTxt != "" {
					ui.Text("错误明细："+errTxt).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.Danger))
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
