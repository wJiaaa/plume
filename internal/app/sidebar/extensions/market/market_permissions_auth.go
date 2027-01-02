// market_permissions_auth.go 实现插件详情页高危权限（session.manage 与 mcp.external_manage）按插件独立授权区块、
// 权限判定、「试试这样问」快捷提示词及安全本地 README 渲染。
package market

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func emitMarketNotice(fn func(string), msg string) {
	if fn == nil {
		return
	}
	if trimmed := strings.TrimSpace(msg); trimmed != "" {
		fn(trimmed)
	}
}

type pluginGrantViewSnap struct {
	installed bool
	granted   bool
	disabled  bool
}

func buildDetailSessionManageSection(st *stateext.HubState, sig *HubSignals, entry coremarket.Entry, installedFn func() bool, cb DetailCallbacks) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.InkFaint })

	snapMemo := ui.NewMemo(func() pluginGrantViewSnap {
		_ = sig.Rev.Get()
		installed := installedFn != nil && installedFn()
		granted := cb.SessionManageGranted != nil && cb.SessionManageGranted()
		enabled := true
		if cb.PluginEnabled != nil {
			if en, canToggle := cb.PluginEnabled(); canToggle {
				enabled = en
			}
		}
		disabled := (!installed && !granted) || (!granted && !enabled) || cb.OnSetSessionManageGranted == nil
		return pluginGrantViewSnap{
			installed: installed,
			granted:   granted,
			disabled:  disabled,
		}
	})

	ui.Row().Key("market-detail-session-manage").Style(
		style.Width(style.Fill), style.Padding(theme.Space12, theme.Space16), style.Gap(theme.Space12),
		style.BorderWidth(1), style.Align(style.Center),
		theme.StyleOf(r, func(cur theme.Palette) style.Attr {
			return style.Of(style.Radius(cur.RCard), style.Background(cur.SettingsCard), style.BorderColor(cur.SettingsCardBorder))
		}),
	).Children(func() {
		ui.Icon(icons.ShieldAlert).Style(style.Width(18), style.Height(18), style.TextColor(style.Palette.Warning), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
				ui.Text(locales.ExtSessionManageSectionTitle).Style(
					style.FontSize(marketFontLabel), style.FontWeight(style.Weight(theme.WeightSemibold)), style.TextColor(style.Palette.Text),
				)
				ui.DynamicOn(func() display.BadgeTone {
					if snapMemo.Get().granted {
						return display.BadgeWarning
					}
					return display.BadgeNeutral
				}, func(tone display.BadgeTone) {
					display.Badge(display.BadgeSpec{
						Key: "market-detail-session-manage-status",
						Text: func() string {
							if snapMemo.Get().granted {
								return locales.ExtSessionManageStatusOn()
							}
							return locales.ExtSessionManageStatusOff()
						},
						Tone: tone,
						Dot:  true,
					})
				})
			})
			ui.Text(locales.ExtSessionManageSecurityNotice).
				Style(style.FontSize(theme.FontCaption), style.LineHeight(1.45), style.TextColor(style.Palette.TextMuted))
			ui.Show(func() bool {
				s := snapMemo.Get()
				return !s.installed && !s.granted
			}, func() {
				ui.Text(locales.ExtSessionManageInstallFirstHint).Style(style.FontSize(theme.FontCaption), style.TextColor(inkFaint))
			})
		})
		buildAuthToggleSwitch(
			"market-detail-session-manage-switch",
			func() string {
				if snapMemo.Get().granted {
					return locales.ExtSessionManageStopLabel()
				}
				return locales.ExtSessionManageStartLabel()
			},
			func() bool { return snapMemo.Get().granted },
			func() bool { return snapMemo.Get().disabled },
			func() {
				cur := snapMemo.Peek()
				if cur.disabled {
					return
				}
				if cur.granted {
					if err := cb.OnSetSessionManageGranted(entry.ID, false); err != nil {
						st.ActionError = err.Error()
						sig.SyncFromState()
						return
					}
					st.ActionError = ""
					emitMarketNotice(cb.OnNotice, locales.In(locales.ActiveLocale()).ExtSessionManageStoppedNotice())
					sig.SyncFromState()
					return
				}
				st.OpenSessionManageConfirm(entry.ID, entry.Name)
				sig.SyncFromState()
			},
		)
	})
}

func buildAuthToggleSwitch(key string, labelFn func() string, checkedFn, disabledFn func() bool, onToggle func()) {
	r := theme.Reader()
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          key,
		Label:        labelFn,
		Tone:         primitive.ToneBare,
		CustomRadius: 11,
		Width:        38,
		Height:       22,
		Padding:      style.Padding(3),
		Disabled:     disabledFn,
		ExtraStyle: []style.Attr{
			theme.StyleOf(r, func(cur theme.Palette) style.Attr {
				checked := checkedFn()
				disabled := disabledFn()
				bg := cur.Line
				if checked {
					bg = cur.Warning
				}
				parts := []style.Attr{style.Background(bg), theme.HoverAttr(cur.Animating)}
				if !disabled {
					parts = append(parts, style.Hover(style.Background(bg.Alpha(0.86))))
				} else {
					parts = append(parts, style.Opacity(0.42))
				}
				return style.Of(parts...)
			}),
		},
		OnClick: onToggle,
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(
				style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center),
				style.Dynamic(func() style.Attr {
					if checkedFn() {
						return style.Justify(style.End)
					}
					return style.Justify(style.Start)
				}),
			).Children(func() {
				ui.Box().Style(
					style.Width(16), style.Height(16), style.Radius(8),
					style.Background(style.Palette.Background),
				)
			})
		},
	})
}

// BuildSessionManageConfirmDialog 渲染开启会话管理（session.manage）高危授权前的二次确认弹窗，强制告知安全边界。
func BuildSessionManageConfirmDialog(st *stateext.HubState, onGrant func(pluginID string, granted bool) error, onNotice func(string)) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	ui.Show(func() bool { return strings.TrimSpace(sig.SessionManageConfirmID.Get()) != "" }, func() {
		ui.DynamicOn(func() string {
			return strings.TrimSpace(sig.SessionManageConfirmID.Get())
		}, func(pid string) {
			if pid == "" {
				return
			}
			name := st.SessionManageConfirmName
			if name == "" {
				name = pid
			}
			overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
				BackdropKey:  "market-session-manage-confirm-backdrop",
				DialogKey:    "market-session-manage-confirm-dialog",
				Label:        locales.ExtSessionManageConfirmAria,
				Width:        460,
				Icon:         icons.ShieldAlert,
				IconColor:    func(cur theme.Palette) style.Color { return cur.Warning },
				Title:        func() string { return locales.ExtSessionManageConfirmTitle(name) },
				Detail:       locales.ExtSessionManageConfirmDetail,
				CancelKey:    "market-session-manage-confirm-cancel",
				CancelLabel:  locales.ExtCancel,
				ConfirmKey:   "market-session-manage-confirm-ok",
				ConfirmLabel: locales.ExtSessionManageConfirmOk,
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel: func() {
					st.CloseSessionManageConfirm()
					sig.SyncFromState()
				},
				OnConfirm: func() {
					st.CloseSessionManageConfirm()
					if onGrant == nil {
						st.ActionError = locales.ExtSessionManageErrHostUnavailable()
						sig.SyncFromState()
						return
					}
					if err := onGrant(pid, true); err != nil {
						st.ActionError = err.Error()
						sig.SyncFromState()
						return
					}
					st.ActionError = ""
					emitMarketNotice(onNotice, locales.In(locales.ActiveLocale()).ExtSessionManageGrantedNotice(name))
					sig.SyncFromState()
				},
			})
		})
	})
}

// detailHasObserveAll 判断插件是否声明全局会话观察权限：
// 已读取本地清单元数据（hasLocalMeta=true）时以解析结果 observeAll 为唯一真源，避免市场索引简写 "session.observe" 误判 owned 作用域。
func detailHasObserveAll(entry coremarket.Entry, observeAll, hasLocalMeta bool) bool {
	if observeAll {
		return true
	}
	if hasLocalMeta {
		return false
	}
	for _, raw := range entry.Permissions {
		norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
		if norm == "session.observe" || norm == "session.observe(all)" || norm == "session.observe(all-drafts)" {
			return true
		}
	}
	return false
}

func detailHasManageSessions(entry coremarket.Entry, extraPermissions []string) bool {
	check := func(list []string) bool {
		for _, raw := range list {
			norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
			if norm == "session.manage" {
				return true
			}
		}
		return false
	}
	return check(entry.Permissions) || check(extraPermissions)
}

func localPreviewHasObserveAll(caps []stateext.LocalPluginCapPreview) bool {
	for _, c := range caps {
		if strings.EqualFold(strings.TrimSpace(c.Name), "session.observe") {
			sc := strings.ToLower(strings.TrimSpace(c.Scope))
			if sc == "" || sc == "all" || sc == "all-drafts" {
				return true
			}
		}
	}
	return false
}

func localPreviewHasSessionManage(caps []stateext.LocalPluginCapPreview) bool {
	for _, c := range caps {
		if strings.EqualFold(strings.TrimSpace(c.Name), "session.manage") {
			return true
		}
	}
	return false
}

func detailHasExternalMCPManage(entry coremarket.Entry, extraPermissions []string) bool {
	check := func(list []string) bool {
		for _, raw := range list {
			norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
			if norm == "mcp.external_manage" {
				return true
			}
		}
		return false
	}
	return check(entry.Permissions) || check(extraPermissions)
}

func buildDetailExternalMCPSection(st *stateext.HubState, sig *HubSignals, entry coremarket.Entry, installedFn func() bool, cb DetailCallbacks) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.InkFaint })

	snapMemo := ui.NewMemo(func() pluginGrantViewSnap {
		_ = sig.Rev.Get()
		installed := installedFn != nil && installedFn()
		granted := cb.ExternalMCPGranted != nil && cb.ExternalMCPGranted()
		enabled := true
		if cb.PluginEnabled != nil {
			if en, canToggle := cb.PluginEnabled(); canToggle {
				enabled = en
			}
		}
		disabled := (!installed && !granted) || (!granted && !enabled) || cb.OnSetExternalMCPGranted == nil
		return pluginGrantViewSnap{
			installed: installed,
			granted:   granted,
			disabled:  disabled,
		}
	})

	ui.Row().Key("market-detail-external-mcp").Style(
		style.Width(style.Fill), style.Padding(theme.Space12, theme.Space16), style.Gap(theme.Space12),
		style.BorderWidth(1), style.Align(style.Center),
		theme.StyleOf(r, func(cur theme.Palette) style.Attr {
			return style.Of(style.Radius(cur.RCard), style.Background(cur.SettingsCard), style.BorderColor(cur.SettingsCardBorder))
		}),
	).Children(func() {
		ui.Icon(icons.ShieldAlert).Style(style.Width(18), style.Height(18), style.TextColor(style.Palette.Warning), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
				ui.Text(locales.ExtExternalMCPSectionTitle).Style(
					style.FontSize(marketFontLabel), style.FontWeight(style.Weight(theme.WeightSemibold)), style.TextColor(style.Palette.Text),
				)
				ui.DynamicOn(func() display.BadgeTone {
					if snapMemo.Get().granted {
						return display.BadgeWarning
					}
					return display.BadgeNeutral
				}, func(tone display.BadgeTone) {
					display.Badge(display.BadgeSpec{
						Key: "market-detail-external-mcp-status",
						Text: func() string {
							if snapMemo.Get().granted {
								return locales.ExtExternalMCPStatusOn()
							}
							return locales.ExtExternalMCPStatusOff()
						},
						Tone: tone,
						Dot:  true,
					})
				})
			})
			ui.Text(locales.ExtExternalMCPSecurityNotice).
				Style(style.FontSize(theme.FontCaption), style.LineHeight(1.45), style.TextColor(style.Palette.TextMuted))
			ui.Show(func() bool {
				s := snapMemo.Get()
				return !s.installed && !s.granted
			}, func() {
				ui.Text(locales.ExtExternalMCPInstallFirstHint).Style(style.FontSize(theme.FontCaption), style.TextColor(inkFaint))
			})
		})
		buildAuthToggleSwitch(
			"market-detail-external-mcp-switch",
			func() string {
				if snapMemo.Get().granted {
					return locales.ExtExternalMCPStopLabel()
				}
				return locales.ExtExternalMCPStartLabel()
			},
			func() bool { return snapMemo.Get().granted },
			func() bool { return snapMemo.Get().disabled },
			func() {
				cur := snapMemo.Peek()
				if cur.disabled {
					return
				}
				if cur.granted {
					if err := cb.OnSetExternalMCPGranted(entry.ID, false); err != nil {
						st.ActionError = err.Error()
						sig.SyncFromState()
						return
					}
					st.ActionError = ""
					emitMarketNotice(cb.OnNotice, locales.In(locales.ActiveLocale()).ExtExternalMCPRevokedNotice())
					sig.SyncFromState()
					return
				}
				st.OpenExternalMCPConfirm(entry.ID, entry.Name)
				sig.SyncFromState()
			},
		)
	})
}

// BuildExternalMCPConfirmDialog 渲染开启外部托管 MCP 权限前的二次确认弹窗，强制告知安全边界。
func BuildExternalMCPConfirmDialog(st *stateext.HubState, onGrant func(pluginID string, granted bool) error, onNotice func(string)) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	ui.Show(func() bool { return strings.TrimSpace(sig.ExternalMCPConfirmID.Get()) != "" }, func() {
		ui.DynamicOn(func() string {
			return strings.TrimSpace(sig.ExternalMCPConfirmID.Get())
		}, func(pid string) {
			if pid == "" {
				return
			}
			name := st.ExternalMCPConfirmName
			if name == "" {
				name = pid
			}
			overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
				BackdropKey:  "market-external-mcp-confirm-backdrop",
				DialogKey:    "market-external-mcp-confirm-dialog",
				Label:        locales.ExtExternalMCPConfirmAria,
				Width:        460,
				Icon:         icons.ShieldAlert,
				IconColor:    func(cur theme.Palette) style.Color { return cur.Warning },
				Title:        func() string { return locales.ExtExternalMCPConfirmTitle(name) },
				Detail:       locales.ExtExternalMCPConfirmDetail,
				CancelKey:    "market-external-mcp-confirm-cancel",
				CancelLabel:  locales.ExtCancel,
				ConfirmKey:   "market-external-mcp-confirm-ok",
				ConfirmLabel: locales.ExtExternalMCPConfirmOk,
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel: func() {
					st.CloseExternalMCPConfirm()
					sig.SyncFromState()
				},
				OnConfirm: func() {
					st.CloseExternalMCPConfirm()
					if onGrant == nil {
						st.ActionError = locales.ExtExternalMCPErrHostUnavailable()
						sig.SyncFromState()
						return
					}
					if err := onGrant(pid, true); err != nil {
						st.ActionError = err.Error()
						sig.SyncFromState()
						return
					}
					st.ActionError = ""
					emitMarketNotice(onNotice, locales.ExtExternalMCPGrantedNotice(name))
					sig.SyncFromState()
				},
			})
		})
	})
}

// SafeReadmeImageLoader 构造受控的本地插件 README 相对路径图片加载器：
// 严格经 coremarket.ResolveSafeReadmeImage 校验路径边界、禁止软链、限制格式与 5MiB 上限后解码为原生图像。
func SafeReadmeImageLoader(pluginDir string) func(ctx context.Context, rawURL string) (ui.ImageSource, error) {
	dir := strings.TrimSpace(pluginDir)
	if dir == "" {
		return nil
	}
	return func(ctx context.Context, rawURL string) (ui.ImageSource, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel := strings.TrimSpace(rawURL)
		if rel == "" || strings.Contains(rel, "://") || strings.HasPrefix(rel, "data:") {
			return nil, os.ErrNotExist
		}
		if idx := strings.IndexAny(rel, "?#"); idx >= 0 {
			rel = rel[:idx]
		}
		raw, mimeType, err := coremarket.ResolveSafeReadmeImage(dir, rel)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if mimeType == "image/svg+xml" {
			return ui.ParseSVG(raw)
		}
		return ui.DecodeBitmap(raw)
	}
}

func buildDetailToolsPinnedChip(st *stateext.HubState, sig *HubSignals, entry coremarket.Entry, cb DetailCallbacks) {
	if cb.PluginToolsPinned == nil || cb.OnSetPluginToolsPinned == nil {
		return
	}
	ui.Show(func() bool {
		_ = sig.Rev.Get()
		_, ok := cb.PluginToolsPinned()
		return ok
	}, func() {
		pinnedFn := func() bool {
			_ = sig.Rev.Get()
			on, _ := cb.PluginToolsPinned()
			return on
		}
		action.Chip(action.ChipSpec{
			Key:      "market-detail-pin-" + entry.ID,
			Label:    locales.ExtConnectorPinned,
			Icon:     icons.Pin,
			Accent:   true,
			Tooltip:  locales.ExtSwitchPinnedDetail,
			Selected: pinnedFn,
			OnClick: func() {
				st.ActionError = ""
				next := !ui.Untrack(pinnedFn)
				if err := cb.OnSetPluginToolsPinned(next); err != nil {
					st.ActionError = locales.SettingsPluginsToggleFailed(err.Error())
					sig.SyncFromState()
					return
				}
				sig.SyncFromState()
			},
		})
	})
}

func buildDetailPromptsSection(entry coremarket.Entry, onTry func(string)) {
	r := theme.Reader()
	accent := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.Accent })
	ui.Column().Key("market-detail-prompts").Style(style.Width(style.Fill), style.Gap(theme.Space8)).Children(func() {
		ui.Text(locales.ExtMarketTryPromptsTitle).Style(
			style.FontSize(marketFontDetail), style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(style.Palette.TextMuted),
		)
		for i, pr := range entry.Prompts {
			promptText := strings.TrimSpace(pr)
			if promptText == "" {
				continue
			}
			action.CardSurface(primitive.ClickableBoxSpec{
				Key:       fmt.Sprintf("market-detail-prompt-%s-%d", entry.ID, i),
				Label:     func() string { return promptText },
				Tone:      primitive.ToneCard,
				Radius:    primitive.RadiusBtn,
				FillWidth: true,
				Align:     style.Center,
				Padding:   style.Padding(theme.Space10, theme.Space12+2),
				ExtraStyle: []style.Attr{
					theme.StyleOf(r, func(cur theme.Palette) style.Attr {
						return style.BorderColor(cur.LineSoft)
					}),
				},
				OnClick: func() { onTry(promptText) },
				Children: func(_ primitive.InteractiveState) {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space8)).Children(func() {
						ui.Icon(icons.Sparkles).Style(style.Width(14), style.Height(14), style.TextColor(accent), style.NoShrink(true))
						ui.Text(promptText).Style(style.FontSize(marketFontLabel), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
					})
				},
			})
		}
	})
}

func buildDetailReadmeSection(
	sig *HubSignals, entry coremarket.Entry, pluginDir string,
	readme string, loadingReadme bool, readmeErr string,
	readmeFn func() (string, bool, string), onOpenURL func(string),
) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.InkFaint })
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.LineSoft })))
	mdOpts := &markdown.Options{
		ImageScope: entry.ID + "@" + entry.Version + "@" + pluginDir,
		LoadImage:  SafeReadmeImageLoader(pluginDir),
		OnLink: func(raw string) {
			if onOpenURL != nil {
				onOpenURL(raw)
			}
		},
	}
	type readmeKey struct {
		body    string
		loading bool
		errText string
	}
	readKey := func() readmeKey {
		if readmeFn != nil {
			_ = sig.Rev.Get()
			b, l, e := readmeFn()
			return readmeKey{body: b, loading: l, errText: e}
		}
		return readmeKey{body: readme, loading: loadingReadme, errText: readmeErr}
	}
	renderBody := func(rk readmeKey) {
		if reason := strings.TrimSpace(rk.errText); reason != "" && strings.TrimSpace(rk.body) == "" {
			ui.Text(func() string { return locales.ExtMarketReadmeError(reason) }).Style(style.FontSize(marketFontDetail), style.TextColor(inkFaint))
			return
		}
		body := strings.TrimSpace(rk.body)
		if body == "" {
			body = strings.TrimSpace(entry.Description)
		}
		if body == "" {
			ui.Text(locales.ExtMarketNoMoreReadme).Style(style.FontSize(marketFontDetail), style.TextColor(inkFaint))
			return
		}
		markdown.View(body, mdOpts)
	}
	ui.Column().Key("market-detail-readme-"+entry.ID).Style(style.Width(style.Fill), style.Gap(theme.Space8)).Children(func() {
		if readmeFn == nil {
			if loadingReadme && strings.TrimSpace(readme) == "" {
				buildDetailReadmeSkeleton("market-detail-readme-sk-" + entry.ID)
				return
			}
			renderBody(readmeKey{body: readme, loading: loadingReadme, errText: readmeErr})
			return
		}
		feedback.SkeletonCrossFade(feedback.SkeletonCrossFadeSpec{
			Key: "market-detail-readme-cf-" + entry.ID,
			Loading: func() bool {
				rk := readKey()
				return rk.loading && strings.TrimSpace(rk.body) == ""
			},
			Skeleton: func() {
				buildDetailReadmeSkeleton("market-detail-readme-sk-" + entry.ID)
			},
			Content: func() {
				ui.DynamicOn(readKey, func(rk readmeKey) {
					renderBody(rk)
				})
			},
		})
	})
}

func buildDetailReadmeSkeleton(prefix string) {
	ui.Column().Key(prefix).Style(style.Width(style.Fill), style.Padding(theme.Space8, 0), style.Gap(theme.Space16)).Children(func() {
		feedback.Skeleton(feedback.SkeletonSpec{Key: prefix + "-h1", Shape: feedback.SkeletonText, Width: style.Percent(42), Height: 18})
		feedback.SkeletonLines(prefix+"-p1", 4, 12, 9)
		feedback.Skeleton(feedback.SkeletonSpec{Key: prefix + "-code", Shape: feedback.SkeletonRect, Width: style.Fill, Height: 78, Radius: 8})
		feedback.SkeletonLines(prefix+"-p2", 3, 12, 9)
	})
}
