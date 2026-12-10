// ext_hub_server_dialog.go 渲染添加/编辑 MCP 服务器模态弹窗：
// 全输入框使用 FocusBind 实现 Esc 先退焦再关窗，支持 stdio/http/sse 切换、机密变量掩码保护与常驻/每会话独立/只读信任开关。
package extensions

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func buildServerEditorDialog(_ ui.Reader[theme.Palette], st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, rawLbl Labels, ic Icons) {
	c := ui.Current()
	lc := extmarket.NewLiveColors()
	ui.Show(sig.ServerEditorOpen, func() {
		ed := &st.ServerEditor
		editing := ed.EditingID != ""
		titleFn := pickExtText(c, rawLbl.AddConnector, "添加连接器", "Add Connector")
		if editing {
			titleFn = pickExtText(c, "", "编辑连接器", "Edit Connector")
		}
		cancelFn := pickExtText(c, rawLbl.Cancel, "取消", "Cancel")
		saveFn := pickExtText(c, rawLbl.Save, "保存", "Save")
		ui.Watch(sig.ServerEditorFocus.Get, func(cur, _ string) { ed.FocusField = cur })
		isInputFocused := func() bool {
			f := sig.ServerEditorFocus.Peek()
			return f != "" && f != "dialog"
		}

		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: "ext-srv-ed-backdrop",
			DialogKey:   "ext-srv-ed-dialog",
			Label:       titleFn,
			Width:       stateext.ServerEditorWidth,
			BlockClose:  sig.ServerEditorSaving.Peek,
			OnEscape: func() bool {
				if isInputFocused() {
					ed.FocusField = "dialog"
					sig.ServerEditorFocus.Set("dialog")
					return true
				}
				return false
			},
			OnClose: extmarket.WithSync(ed.Close, sig.SyncFromState),
			Body: func() {
				ui.Column().Key("ext-srv-ed-shell").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space12)).Children(func() {
					ui.Box().Key("ext-srv-ed-focus-anchor").Style(s.Position(s.Absolute), s.Width(0), s.Height(0)).FocusBind(sig.ServerEditorFocus, "dialog")
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Icon(ic.Connectors).Style(s.Width(16), s.Height(16), s.TextColor(lc.InkMuted), s.NoShrink(true))
						ui.Text(titleFn).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink))
					})
					layout.NativeScroll("ext-srv-ed-scroll", nil, layout.NativeScrollOptions{TopInset: 4, BottomInset: 4}, func() {
						buildServerEditorFields(c, lc, ed, sig, rawLbl, ic)
					})
					ui.Show(func() bool { return sig.ServerEditorError.Get() != "" }, func() {
						ui.Text(sig.ServerEditorError).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(lc.Danger))
					})
					ui.Row().Key("ext-srv-ed-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
						action.Button(action.ButtonSpec{
							Key:      "ext-srv-ed-cancel",
							Label:    cancelFn,
							Tone:     action.ToneSecondary,
							Size:     action.SizeXL,
							Disabled: sig.ServerEditorSaving.Get,
							OnClick:  extmarket.WithSync(ed.Close, sig.SyncFromState),
						})
						action.Button(action.ButtonSpec{
							Key:      "ext-srv-ed-save",
							Label:    saveFn,
							Tone:     action.TonePrimary,
							Size:     action.SizeXL,
							Disabled: sig.ServerEditorSaving.Get,
							OnClick:  func() { saveServerEditor(c, st, sig, host) },
						})
					})
				})
			},
		})
	})
}

func buildServerEditorFields(c *ui.Context, lc extmarket.LiveColors, ed *stateext.ServerEditorState, sig *extmarket.HubSignals, rawLbl Labels, ic Icons) {
	transportSig := ui.NewSignal(ed.Transport)
	trIdxSig := ui.NewSignal(transportIndex(ed.Transport))
	varsRev := ui.NewSignal[uint64](0)
	pinnedSig := ui.NewSignal(ed.Pinned)
	perSessSig := ui.NewSignal(ed.PerSession)
	trustSig := ui.NewSignal(ed.TrustReadOnly)
	lastEditingID := ed.EditingID
	extmarket.WatchAfterInit(sig.Rev.Get, func(uint64) {
		transportSig.Set(ed.Transport)
		trIdxSig.Set(transportIndex(ed.Transport))
		pinnedSig.Set(ed.Pinned)
		perSessSig.Set(ed.PerSession)
		trustSig.Set(ed.TrustReadOnly)
		// 仅在切换编辑对象时重建变量行；外部无关 DomainOverlays/Rev 刷新绝不递增 varsRev 踢掉 API Key 焦点。
		if ed.EditingID != lastEditingID {
			lastEditingID = ed.EditingID
			varsRev.Update(func(v uint64) uint64 { return v + 1 })
		}
	})
	clearErr := func() {
		ed.Error = ""
		sig.ServerEditorError.Set("")
	}
	t := func(zh, en string) func() string { return pickExtText(c, "", zh, en) }

	ui.Column().Key("ext-srv-ed-fields").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(t("服务器名称", "Server name")).Style(
				s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
			)
			buildModalFocusInput(modalFocusInputSpec{
				Key:         "ext-srv-name",
				ValPtr:      &ed.Name,
				Ref:         &ed.NameHandle,
				FocusSig:    sig.ServerEditorFocus,
				FocusValue:  "name",
				Label:       t("服务器名称", "Server name"),
				Placeholder: t("例如：GitHub / Postgres", "e.g. GitHub / Postgres"),
				SyncRev:     sig.Rev,
				OnChanged:   clearErr,
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			if ed.EditingID == "" {
				scopeInit := 0
				if ed.Scope == store.ScopeProject {
					scopeInit = 1
				}
				scopeSig := ui.NewSignal(scopeInit)
				ui.Column().Style(s.Gap(theme.Space4)).Children(func() {
					ui.Text(t("配置作用域", "Scope")).Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkMuted))
					form.SegmentedOptions("ext-srv-scope", scopeSig, []form.SegmentedOption{
						{Label: t("用户级", "User")},
						{Label: t("项目级", "Project")},
					}, true, func(sel int) {
						if sel == 1 {
							ed.Scope = store.ScopeProject
						} else {
							ed.Scope = store.ScopeUser
						}
					})
				})
			}
			ui.Column().Style(s.Gap(theme.Space4)).Children(func() {
				ui.Text(t("传输协议", "Transport")).Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkMuted))
				form.Segmented("ext-srv-transport", trIdxSig, []string{"stdio", "http", "sse"}, true, func(sel int) {
					ed.Transport = indexToTransport(sel)
					transportSig.Set(ed.Transport)
					clearErr()
				})
			})
		})
		ui.DynamicOn(transportSig.Get, func(tr mcp.TransportKind) {
			if tr == mcp.TransportStdio {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					ui.Text(t("启动命令", "Command")).Style(
						s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
					)
					buildModalFocusInput(modalFocusInputSpec{
						Key:         "ext-srv-cmd",
						ValPtr:      &ed.Command,
						Ref:         &ed.CommandHandle,
						FocusSig:    sig.ServerEditorFocus,
						FocusValue:  "command",
						Label:       t("启动命令", "Command"),
						Placeholder: t("例如：npx / uvx / python3", "e.g. npx / uvx / python3"),
						Mono:        true,
						SyncRev:     sig.Rev,
						OnChanged:   clearErr,
					})
				})
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					ui.Text(t("命令参数（每行一个）", "Arguments (one per line)")).Style(
						s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
					)
					argsSig := ui.NewSignal(ed.ArgsText)
					extmarket.SyncSignalOnRev(sig.Rev, argsSig, func() string { return ed.ArgsText })
					ui.Box().Key("ext-srv-args-box").Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.BorderWidth(1), lc.FieldBox()).Children(func() {
						ui.TextAreaBase(argsSig).
							Placeholder("-y\n@modelcontextprotocol/server-github").
							OnChange(func() { ed.ArgsText = argsSig.Peek() }).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEscape {
									ed.FocusField = "dialog"
									sig.ServerEditorFocus.Set("dialog")
									return true
								}
								return false
							}).
							Key("ext-srv-args-in").
							Ref(&ed.ArgsHandle).
							FocusBind(sig.ServerEditorFocus, "args").
							Style(
								s.Width(s.Fill), s.MinHeight(56), s.MaxHeight(100),
								s.Font("monospace"), s.FontSize(theme.FontControl), s.LineHeight(1.4),
								s.TextColor(lc.Ink), s.PlaceholderColor(lc.InkFaint),
							).
							Label(t("命令参数", "Arguments")).
							ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					})
				})
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
				ui.Text(t("服务端点 URL", "Endpoint URL")).Style(
					s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
				)
				buildModalFocusInput(modalFocusInputSpec{
					Key:         "ext-srv-url",
					ValPtr:      &ed.URL,
					Ref:         &ed.URLHandle,
					FocusSig:    sig.ServerEditorFocus,
					FocusValue:  "url",
					Label:       t("服务端点 URL", "Endpoint URL"),
					Placeholder: func() string { return "https://mcp.example.com/sse" },
					Mono:        true,
					SyncRev:     sig.Rev,
					OnChanged:   clearErr,
				})
			})
		})
		ui.Column().Key("ext-srv-vars-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if transportSig.Get() != mcp.TransportStdio {
						return pickExtText(c, "", "HTTP 请求头（机密值自动掩码保护）", "HTTP headers (secrets auto-masked)")()
					}
					return pickExtText(c, "", "环境变量（机密值自动掩码保护）", "Environment variables (secrets auto-masked)")()
				}).Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink))
				ui.Spacer()
				action.Button(action.ButtonSpec{
					Key:   "ext-srv-add-var",
					Label: t("添加变量", "Add variable"),
					Icon:  ic.Plus,
					Tone:  action.ToneOutline,
					Size:  action.SizeSM,
					OnClick: func() {
						ed.AddVarRow()
						extmarket.BumpRev(varsRev)
					},
				})
			})
			buildServerVarRows(serverVarRowsSpec{
				VarsRev:       varsRev,
				FocusSig:      sig.ServerEditorFocus,
				TrashIcon:     ic.Trash,
				KeyPrefix:     "ext-srv",
				NameLabel:     t("键名", "Key"),
				ValueLabel:    t("值", "Value"),
				SecretHolder:  t("••••••••（已保存，留空保持不变）", "•••••••• (saved, leave blank to keep)"),
				DeleteLabel:   t("删除变量行", "Remove variable"),
				DeleteSize:    theme.HeightMD,
				DeleteIconSz:  13,
				ReadVars:      func() []stateext.ServerVarRow { return ed.Vars },
				OnNameChange:  ed.MarkVarNameChanged,
				OnValueChange: ed.MarkVarValueChanged,
				OnRemove:      ed.RemoveVarRow,
			})
		})
		ui.Column().Key("ext-srv-switches").Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(lc.R, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			pinnedTitle := pickExtText(c, rawLbl.ConnectorPinned, "常驻（Pinned）", "Pinned")
			perSessTitle := pickExtText(c, rawLbl.ConnectorPerSession, "每会话独立（PerSession）", "Per-session isolated")
			trustTitle := pickExtText(c, rawLbl.ConnectorTrustRO, "信任只读注解", "Trust read-only annotations")
			buildExtSwitchRow("ext-srv-sw-pinned", pinnedTitle, t("直接向模型暴露全部工具，跳过按需搜索代理。", "Expose all tools directly to the model, bypassing on-demand search."), pinnedSig, false, func(on bool) { ed.Pinned = on })
			buildExtSwitchRow("ext-srv-sw-persess", perSessTitle, t("每个会话启动独立进程与上下文，不跨会话复用。", "Run an isolated process and context per session instead of sharing."), perSessSig, true, func(on bool) { ed.PerSession = on })
			buildExtSwitchRow("ext-srv-sw-ro", trustTitle, t("信任服务端声明的只读非破坏性注解以减少重复审批。", "Trust server read-only annotations to reduce repeated approval prompts."), trustSig, true, func(on bool) { ed.TrustReadOnly = on })
		})
	})
}

func saveServerEditor(c *ui.Context, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost) {
	ed := &st.ServerEditor
	if code := ed.ValidateCode(); code != "" {
		ed.Error = serverDraftErrorText(c, code)
		sig.ServerEditorError.Set(ed.Error)
		return
	}
	draft := ed.BuildDraft()
	if host.OnSaveServer == nil {
		ed.Close()
		sig.SyncFromState()
		return
	}
	ed.Saving = true
	sig.ServerEditorSaving.Set(true)
	err := host.OnSaveServer(ed.Scope, ed.EditingID, draft)
	ed.Saving = false
	sig.ServerEditorSaving.Set(false)
	if err != nil {
		ed.Error = err.Error()
		sig.ServerEditorError.Set(ed.Error)
		return
	}
	st.ActionError = ""
	st.ActionNotice = extTextNow(c, fmt.Sprintf("已保存连接器「%s」。", draft.Name), fmt.Sprintf("Saved connector %q.", draft.Name))
	ed.Close()
	sig.SyncFromState()
}

func serverDraftErrorText(c *ui.Context, code string) string {
	switch code {
	case "badName":
		return extTextNow(c, "请填写有效的服务器名称。", "Enter a valid server name.")
	case "badCommand":
		return extTextNow(c, "stdio 模式下必须填写启动命令。", "Command is required for stdio transport.")
	case "badUrl":
		return extTextNow(c, "远程连接器 URL 必须以 http:// 或 https:// 开头。", "Remote connector URL must start with http:// or https://.")
	case "badVar":
		return extTextNow(c, "存在不合法的环境变量名或 HTTP 请求头名称。", "Invalid environment variable or HTTP header name.")
	default:
		return extTextNow(c, "连接器配置校验失败，请检查表单内容。", "Connector validation failed. Check the form fields.")
	}
}

type modalFocusInputSpec struct {
	Key         string
	ValPtr      *string
	Ref         *ui.Element
	FocusSig    *ui.Signal[string]
	FocusValue  string
	Label       func() string
	Placeholder func() string
	Mono        bool
	SyncRev     *ui.Signal[uint64]
	OnChanged   func()
}

func buildModalFocusInput(spec modalFocusInputSpec) *ui.Signal[string] {
	lc := extmarket.NewLiveColors()
	valSig := ui.NewSignal(*spec.ValPtr)
	extmarket.SyncSignalOnRev(spec.SyncRev, valSig, func() string { return *spec.ValPtr })
	ui.Row().Key(spec.Key+"-box").Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space10),
		s.Align(s.Center), s.BorderWidth(1), lc.FieldBox(),
	).Children(func() {
		styleAttrs := []s.Attr{
			s.PlaceholderColor(lc.InkFaint), s.FontSize(theme.FontControl),
			s.TextColor(lc.Ink), s.Grow(1), s.MinWidth(0),
		}
		if spec.Mono {
			styleAttrs = append(styleAttrs, s.Font("monospace"))
		}
		ti := ui.TextInputBase(valSig).
			OnChange(func() {
				*spec.ValPtr = valSig.Peek()
				if spec.OnChanged != nil {
					spec.OnChanged()
				}
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					spec.FocusSig.Set("dialog")
					return true
				}
				return false
			})
		if spec.Placeholder != nil {
			ti.Placeholder(spec.Placeholder)
		}
		el := ti.
			Key(spec.Key+"-in").
			FocusBind(spec.FocusSig, spec.FocusValue).
			Style(styleAttrs...).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.Label != nil {
			el.Label(spec.Label)
		}
		if spec.Ref != nil {
			el.Ref(spec.Ref)
		}
	})
	return valSig
}

type serverVarRowsSpec struct {
	VarsRev       *ui.Signal[uint64]
	FocusSig      *ui.Signal[string]
	TrashIcon     *ui.SVG
	KeyPrefix     string
	KeyScope      string
	NameLabel     func() string
	ValueLabel    func() string
	SecretHolder  func() string
	DeleteLabel   func() string
	DeleteSize    float32
	DeleteIconSz  float32
	ReadVars      func() []stateext.ServerVarRow
	OnNameChange  func(index int, name string)
	OnValueChange func(index int, val string)
	OnRemove      func(index int)
}

func (sp serverVarRowsSpec) rowKey(kind string, idx int) string {
	if sp.KeyScope != "" {
		return fmt.Sprintf("%s-%s-%s-%d", sp.KeyPrefix, kind, sp.KeyScope, idx)
	}
	return fmt.Sprintf("%s-%s-%d", sp.KeyPrefix, kind, idx)
}

// buildServerVarRows 统一渲染服务器编辑器（弹窗与卡片内编辑）的环境变量 / HTTP 请求头动态行列表。
func buildServerVarRows(sp serverVarRowsSpec) {
	ui.DynamicOn(sp.VarsRev.Get, func(_ uint64) {
		rows := sp.ReadVars()
		for i := range rows {
			idx := i
			row := &rows[i]
			valHolder := sp.ValueLabel
			if row.Secret && row.Filled && !row.Changed && sp.SecretHolder != nil {
				valHolder = sp.SecretHolder
			}
			ui.Row().Key(sp.rowKey("var", idx)).Style(
				s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center),
			).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					buildModalFocusInput(modalFocusInputSpec{
						Key:         sp.rowKey("vn", idx),
						ValPtr:      &row.Name,
						Ref:         &row.NameHandle,
						FocusSig:    sp.FocusSig,
						FocusValue:  fmt.Sprintf("vn-%d", idx),
						Label:       sp.NameLabel,
						Placeholder: func() string { return "KEY_NAME" },
						Mono:        true,
						OnChanged: func() {
							sp.OnNameChange(idx, row.Name)
						},
					})
				})
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					buildModalFocusInput(modalFocusInputSpec{
						Key:         sp.rowKey("vv", idx),
						ValPtr:      &row.Value,
						Ref:         &row.ValueHandle,
						FocusSig:    sp.FocusSig,
						FocusValue:  fmt.Sprintf("vv-%d", idx),
						Label:       sp.ValueLabel,
						Placeholder: valHolder,
						Mono:        true,
						OnChanged: func() {
							sp.OnValueChange(idx, row.Value)
						},
					})
				})
				action.IconButton(action.IconSpec{
					Key:      sp.rowKey("vdel", idx),
					Icon:     sp.TrashIcon,
					Label:    sp.DeleteLabel,
					Tone:     action.IconToneDangerHover,
					Size:     sp.DeleteSize,
					IconSize: sp.DeleteIconSz,
					OnClick: func() {
						sp.OnRemove(idx)
						extmarket.BumpRev(sp.VarsRev)
					},
				})
			})
		}
	})
}

func buildExtSwitchRow(key string, title, detail func() string, checked *ui.Signal[bool], topDivider bool, onChange func(bool)) {
	lc := extmarket.NewLiveColors()
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Align(s.Center), s.Gap(theme.Space12)}
	if topDivider {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.ColorOf(lc.R, func(cur theme.Palette) s.Color { return cur.LineSoft })))
	}
	ui.Row().Key(key + "-row").Style(attrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink))
			if detail != nil {
				ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(lc.InkFaint))
			}
		})
		form.Switch(key, title, checked, onChange)
	})
}

var transportKinds = [...]mcp.TransportKind{mcp.TransportStdio, mcp.TransportHTTP, mcp.TransportSSE}

func transportIndex(t mcp.TransportKind) int {
	for i, k := range transportKinds {
		if k == t {
			return i
		}
	}
	return 0
}

func indexToTransport(i int) mcp.TransportKind {
	if i >= 0 && i < len(transportKinds) {
		return transportKinds[i]
	}
	return mcp.TransportStdio
}

func connectorEndpointText(cfg mcp.ServerConfig) string {
	if cfg.Transport == mcp.TransportStdio {
		return strings.TrimSpace(cfg.Command + " " + strings.Join(cfg.Args, " "))
	}
	return cfg.URL
}

func buildPluginVarsPanel(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, item stateext.ConnectorItem, pv *stateext.PluginVarsDraft, _ Labels, _ Icons) {
	c := ui.Current()
	lc := extmarket.NewLiveColors()
	t := func(zh, en string) func() string { return pickExtText(c, "", zh, en) }
	cfg := item.Config
	focusSig, errSig := ui.NewSignal(pv.FocusField), ui.NewSignal(pv.Error)
	ui.Watch(focusSig.Get, func(cur, _ string) { pv.FocusField = cur })
	ui.Column().Key("ext-plugin-vars-" + cfg.ID).Style(connectorSubPanelStyle(lc)...).Children(func() {
		ui.Text(t("插件连接器变量（${NAME}）", "Plugin connector variables (${NAME})")).Style(
			s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink),
		)
		if len(pv.Slots) == 0 {
			ui.Text(t("该插件连接器未声明需要填写的 ${NAME} 变量。", "No ${NAME} variables declared for this plugin connector.")).Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkFaint))
		}
		for i := range pv.Slots {
			idx := i
			sl := &pv.Slots[i]
			holder := t("输入变量值", "Enter value")
			if sl.Secret && sl.Filled && !sl.Changed {
				holder = t("••••••••（已填写，输入新值替换或点清除）", "•••••••• (set, enter a new value or clear)")
			}
			filledSig := ui.NewSignal(sl.Filled)
			extmarket.SyncSignalOnRev(sig.Rev, filledSig, func() bool { return sl.Filled })
			var valSig *ui.Signal[string]
			slotName := sl.Name
			ui.Row().Key(fmt.Sprintf("ext-pvar-%s-%s", cfg.ID, slotName)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Width(160), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.Text(slotName).Style(
						s.Font("monospace"), s.FontSize(theme.FontCaption),
						s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink), s.SingleLine(true),
					)
					if sl.Missing {
						display.Badge(display.BadgeSpec{Text: t("必填", "Required"), Tone: display.BadgeWarning})
					} else if sl.Filled {
						display.Badge(display.BadgeSpec{Text: t("已填", "Set"), Tone: display.BadgeSuccess})
					}
				})
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					valSig = buildModalFocusInput(modalFocusInputSpec{
						Key:         fmt.Sprintf("ext-pvar-in-%s-%d", cfg.ID, idx),
						ValPtr:      &sl.Value,
						Ref:         &sl.ValueHandle,
						FocusSig:    focusSig,
						FocusValue:  fmt.Sprintf("pv-%d", idx),
						Label:       func() string { return slotName },
						Placeholder: holder,
						Mono:        true,
						SyncRev:     sig.Rev,
						OnChanged: func() {
							pv.SetSlotValue(idx, sl.Value)
						},
					})
				})
				action.Button(action.ButtonSpec{
					Key:      fmt.Sprintf("ext-pvar-clear-%s-%s", cfg.ID, slotName),
					Label:    func() string { return t("清除 "+slotName, "Clear "+slotName)() },
					Tone:     action.ToneGhost,
					Size:     action.SizeXS,
					Disabled: func() bool { return !filledSig.Get() && valSig.Get() == "" },
					OnClick: func() {
						pv.ClearSlot(idx)
						valSig.Set("")
						filledSig.Set(false)
						sig.SyncFromState()
					},
				})
			})
		}
		ui.Show(func() bool { return errSig.Get() != "" }, func() {
			ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(lc.Danger))
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space6)).Children(func() {
			action.Button(action.ButtonSpec{
				Key:   "ext-pvar-cancel-" + cfg.ID,
				Label: pickExtText(c, host.Labels.Cancel, "取消", "Cancel"),
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					st.ClosePluginVars(cfg.ID)
					sig.SyncFromState()
				},
			})
			action.Button(action.ButtonSpec{
				Key:   "ext-pvar-save-" + cfg.ID,
				Label: t("保存变量", "Save variables"),
				Tone:  action.TonePrimary,
				Size:  action.SizeSM,
				OnClick: func() {
					vars := pv.BuildVarDrafts()
					var err error
					if host.OnSavePluginVars != nil {
						err = host.OnSavePluginVars(cfg.ID, vars)
					} else if host.OnSaveServer != nil {
						err = host.OnSaveServer(cfg.Scope, cfg.ID, mcp.ServerDraft{Name: cfg.Name, Transport: cfg.Transport, Command: cfg.Command, Args: cfg.Args, URL: cfg.URL, Vars: vars})
					}
					if err != nil {
						pv.Error = err.Error()
						errSig.Set(pv.Error)
						return
					}
					st.ActionError = ""
					st.ActionNotice = extTextNow(c, fmt.Sprintf("已更新插件连接器「%s」变量。", cfg.Name), fmt.Sprintf("Updated variables for plugin connector %q.", cfg.Name))
					st.ClosePluginVars(cfg.ID)
					sig.SyncFromState()
				},
			})
		})
	})
}
