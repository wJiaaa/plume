// market_steward.go 实现插件详情页 Steward 独占代管区块、权限判定、「试试这样问」快捷提示词及安全本地 README 渲染。
package market

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stewardViewSnap struct {
	statusText string
	statusTone display.BadgeTone
	installed  bool
	isCurrent  bool
	disabled   bool
}

func buildDetailStewardSection(st *stateext.HubState, sig *HubSignals, entry coremarket.Entry, installedFn func() bool, cb DetailCallbacks) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.InkFaint })
	warnCol := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.Warning })

	snapMemo := ui.NewMemo(func() stewardViewSnap {
		_ = sig.Rev.Get()
		installed := installedFn != nil && installedFn()
		activeID := cb.StewardActivePluginID
		if cb.StewardActiveFunc != nil {
			activeID = cb.StewardActiveFunc()
		}
		displayName := cb.StewardDisplayName
		if cb.StewardDisplayNameFunc != nil {
			displayName = cb.StewardDisplayNameFunc()
		}
		isCurrent := activeID != "" && activeID == entry.ID
		otherActive := activeID != "" && !isCurrent
		statusText, statusTone := "未开启", display.BadgeNeutral
		if isCurrent {
			statusText, statusTone = "当前代管中", display.BadgeWarning
		} else if otherActive {
			holder := displayName
			if holder == "" {
				holder = activeID
			}
			statusText, statusTone = "由 "+holder+" 代管", display.BadgeInfo
		}
		disabled := (!installed && !isCurrent) || (!isCurrent && cb.OnClaimSteward == nil) || (isCurrent && cb.OnStopSteward == nil)
		return stewardViewSnap{
			statusText: statusText,
			statusTone: statusTone,
			installed:  installed,
			isCurrent:  isCurrent,
			disabled:   disabled,
		}
	})

	ui.Row().Key("market-detail-steward").Style(
		style.Width(style.Fill), style.Padding(theme.Space12, theme.Space16), style.Gap(theme.Space12),
		style.BorderWidth(1), style.Align(style.Center),
		theme.StyleOf(r, func(cur theme.Palette) style.Attr {
			return style.Of(style.Radius(cur.RCard), style.Background(cur.Card), style.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Icon(icons.ShieldAlert).Style(style.Width(18), style.Height(18), style.TextColor(warnCol), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
				ui.Text("独占代管会话（Steward）").Style(style.FontSize(marketFontLabel), style.FontWeight(style.Weight(theme.WeightSemibold)), style.TextColor(ink))
				type badgeKey struct {
					text string
					tone display.BadgeTone
				}
				ui.DynamicOn(func() badgeKey {
					s := snapMemo.Get()
					return badgeKey{text: s.statusText, tone: s.statusTone}
				}, func(bk badgeKey) {
					display.Badge(display.BadgeSpec{
						Key:  "market-detail-steward-status",
						Text: func() string { return bk.text },
						Tone: bk.tone,
						Dot:  true,
					})
				})
			})
			ui.Text("安全边界：代管插件发起的转话一律标注为「来源未核实」，且代管期间永久禁用「以后不再问」永久授权；全局仅允许一个插件独占代管。").
				Style(style.FontSize(theme.FontCaption), style.LineHeight(1.45), style.TextColor(inkMuted))
			ui.Show(func() bool {
				s := snapMemo.Get()
				return !s.installed && !s.isCurrent
			}, func() {
				ui.Text("请先安装该插件后再开启独占代管授权。").Style(style.FontSize(theme.FontCaption), style.TextColor(inkFaint))
			})
		})
		buildStewardSwitch(
			"market-detail-steward-switch",
			func() string {
				if snapMemo.Get().isCurrent {
					return "停止独占代管"
				}
				return "开启独占代管"
			},
			func() bool { return snapMemo.Get().isCurrent },
			func() bool { return snapMemo.Get().disabled },
			func() {
				cur := snapMemo.Peek()
				if cur.disabled {
					return
				}
				if cur.isCurrent {
					if cb.OnStopSteward != nil {
						cb.OnStopSteward()
						st.ActionError = ""
						st.ActionNotice = "已停止插件会话代管。"
						sig.SyncFromState()
					}
					return
				}
				st.OpenStewardConfirm(entry.ID, entry.Name)
				sig.SyncFromState()
			},
		)
	})
}

func buildStewardSwitch(key string, labelFn func() string, checkedFn, disabledFn func() bool, onToggle func()) {
	r := theme.Reader()
	track := ui.ButtonBase().Key(key).Style(
		style.Width(38), style.Height(22), style.Padding(3), style.Radius(11),
		theme.StyleOf(r, func(cur theme.Palette) style.Attr {
			checked := checkedFn()
			disabled := disabledFn()
			bg := cur.Line
			if checked {
				bg = cur.Warning
			}
			parts := []style.Attr{style.Background(bg), theme.HoverAttr(cur.Animating)}
			if !disabled {
				parts = append(parts, style.Cursor(style.CursorPointer), style.Hover(style.Background(bg.Alpha(0.86))))
			} else {
				parts = append(parts, style.Opacity(0.42), style.Cursor(style.CursorDefault))
			}
			return style.Of(parts...)
		}),
	).Label(labelFn).Disabled(disabledFn)
	if onToggle != nil {
		track.OnClick(func() {
			if !ui.Untrack(disabledFn) {
				onToggle()
			}
		})
	}
	track.Children(func() {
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
				style.Background(theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.Shell })),
			)
		})
	})
}

// BuildStewardConfirmDialog 渲染开启 Steward 独占代管前的二次确认弹窗，强制告知安全边界。
func BuildStewardConfirmDialog(st *stateext.HubState, onClaim func(pluginID string) error) {
	if st == nil {
		return
	}
	r := theme.Reader()
	sig, _ := AcquireHubSignals(st)
	ui.Show(func() bool { return strings.TrimSpace(sig.StewardConfirmID.Get()) != "" }, func() {
		ui.DynamicOn(sig.StewardConfirmID.Get, func(pid string) {
			pid = strings.TrimSpace(pid)
			if pid == "" {
				return
			}
			name := st.StewardConfirmName
			if name == "" {
				name = pid
			}
			overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
				BackdropKey:  "market-steward-confirm-backdrop",
				DialogKey:    "market-steward-confirm-dialog",
				Label:        "确认开启 Steward 独占代管",
				Width:        460,
				Icon:         icons.ShieldAlert,
				IconColor:    r.Peek().Warning,
				Title:        fmt.Sprintf("授权「%s」独占代管会话？", name),
				Detail:       "开启后该插件将独占接管会话调度，若已有其他插件代管将立即切换。\n• 代管转话一律标注为「来源未核实」\n• 代管期间永久禁用审批中的「以后不再问」永久授权",
				CancelKey:    "market-steward-confirm-cancel",
				CancelLabel:  func() string { return "取消" },
				ConfirmKey:   "market-steward-confirm-ok",
				ConfirmLabel: "确认开启代管",
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel: func() {
					st.CloseStewardConfirm()
					sig.SyncFromState()
				},
				OnConfirm: func() {
					st.CloseStewardConfirm()
					if onClaim == nil {
						sig.SyncFromState()
						return
					}
					if err := onClaim(pid); err != nil {
						st.ActionError = err.Error()
						sig.SyncFromState()
						return
					}
					st.ActionError = ""
					st.ActionNotice = fmt.Sprintf("已授权「%s」独占代管会话。", name)
					sig.SyncFromState()
				},
			})
		})
	})
}

func detailHasObserveAll(entry coremarket.Entry, observeScope string) bool {
	if strings.EqualFold(strings.TrimSpace(observeScope), "all") {
		return true
	}
	for _, raw := range entry.Permissions {
		norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
		if norm == "observe:all" || norm == "observe=all" || norm == "session.observe" || norm == "sessions.observe" {
			return true
		}
	}
	return false
}

func detailHasManageSessions(entry coremarket.Entry, manageScope string) bool {
	if strings.EqualFold(strings.TrimSpace(manageScope), "sessions") {
		return true
	}
	for _, raw := range entry.Permissions {
		norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
		if norm == "manage:sessions" || norm == "manage=sessions" || norm == "session.manage" || norm == "sessions.manage" || norm == "steward" {
			return true
		}
	}
	return false
}

// SafeReadmeImageLoader 构造受控的本地插件 README 相对路径图片加载器：
// 严格经 coremarket.ResolveSafeReadmeImage 校验路径边界、禁止软链、限制格式与 5MiB 上限后解码为原生图像。
func SafeReadmeImageLoader(pluginDir string) func(rawURL string) (ui.ImageSource, error) {
	dir := strings.TrimSpace(pluginDir)
	if dir == "" {
		return nil
	}
	return func(rawURL string) (ui.ImageSource, error) {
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
		if mimeType == "image/svg+xml" {
			return ui.ParseSVG(raw)
		}
		return ui.DecodeBitmap(raw)
	}
}

func buildDetailPromptsSection(entry coremarket.Entry, onTry func(string)) {
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.InkMuted })
	accent := theme.ColorOf(r, func(cur theme.Palette) style.Color { return cur.Accent })
	ui.Column().Key("market-detail-prompts").Style(style.Width(style.Fill), style.Gap(theme.Space8)).Children(func() {
		ui.Text("试试这样问").Style(style.FontSize(marketFontDetail), style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(inkMuted))
		for i, pr := range entry.Prompts {
			promptText := strings.TrimSpace(pr)
			if promptText == "" {
				continue
			}
			btn := ui.ButtonBase().Key(fmt.Sprintf("market-detail-prompt-%s-%d", entry.ID, i)).Style(
				style.Width(style.Fill), style.Padding(theme.Space10, theme.Space12+2),
				style.Cursor(style.CursorPointer), style.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) style.Attr {
					return style.Of(
						style.Radius(cur.RBtn), style.Background(cur.Card), style.BorderColor(cur.LineSoft),
						style.Hover(style.Background(cur.CardHover)), theme.HoverAttr(cur.Animating),
					)
				}),
			).Label(promptText)
			btn.OnClick(func() { onTry(promptText) })
			btn.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space8)).Children(func() {
					ui.Icon(icons.Sparkles).Style(style.Width(14), style.Height(14), style.TextColor(accent), style.NoShrink(true))
					ui.Text(promptText).Style(style.FontSize(marketFontLabel), style.TextColor(ink), style.Grow(1), style.MinWidth(0))
				})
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
	renderBody := func(rawBody string, loading bool, errText string) {
		if loading && strings.TrimSpace(rawBody) == "" {
			ui.Text("正在加载详细介绍…").Style(style.FontSize(marketFontDetail), style.TextColor(inkFaint))
			return
		}
		if strings.TrimSpace(errText) != "" && strings.TrimSpace(rawBody) == "" {
			ui.Text("读取 README 失败："+errText).Style(style.FontSize(marketFontDetail), style.TextColor(inkFaint))
			return
		}
		body := strings.TrimSpace(rawBody)
		if body == "" {
			body = strings.TrimSpace(entry.Description)
		}
		if body == "" {
			ui.Text("该条目未提供更多介绍。").Style(style.FontSize(marketFontDetail), style.TextColor(inkFaint))
			return
		}
		markdown.View(body, mdOpts)
	}
	type readmeKey struct {
		body    string
		loading bool
		errText string
	}
	ui.Column().Key("market-detail-readme-"+entry.ID).Style(style.Width(style.Fill), style.Gap(theme.Space8)).Children(func() {
		if readmeFn != nil {
			ui.DynamicOn(func() readmeKey {
				_ = sig.Rev.Get()
				b, l, e := readmeFn()
				return readmeKey{body: b, loading: l, errText: e}
			}, func(rk readmeKey) {
				renderBody(rk.body, rk.loading, rk.errText)
			})
			return
		}
		renderBody(readme, loadingReadme, readmeErr)
	})
}
