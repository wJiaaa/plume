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

func buildServerEditorDialog(_ ui.Reader[theme.Palette], st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, lbl Labels, ic Icons) {
	lc := extmarket.NewLiveColors()
	ui.Show(sig.ServerEditorOpen, func() {
		ed := &st.ServerEditor
		title := lbl.AddConnector
		if ed.EditingID != "" {
			title = "编辑连接器"
		}
		ui.Watch(sig.ServerEditorFocus.Get, func(cur, _ string) { ed.FocusField = cur })
		isInputFocused := func() bool {
			f := sig.ServerEditorFocus.Peek()
			return f != "" && f != "dialog"
		}

		overlay.ModalDialog(overlay.ModalDialogSpec{
			BackdropKey: "ext-srv-ed-backdrop", DialogKey: "ext-srv-ed-dialog",
			Label: title, Width: stateext.ServerEditorWidth,
			BlockCloseFunc: sig.ServerEditorSaving.Peek,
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
						ui.Text(title).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink))
					})
					layout.NativeScroll("ext-srv-ed-scroll", nil, layout.NativeScrollOptions{TopInset: 4, BottomInset: 4}, func() {
						buildServerEditorFields(lc, ed, sig, lbl, ic)
					})
					ui.Show(func() bool { return sig.ServerEditorError.Get() != "" }, func() {
						ui.Text(sig.ServerEditorError).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(lc.Danger))
					})
					ui.Row().Key("ext-srv-ed-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
						action.Button(action.ButtonSpec{
							Key:          "ext-srv-ed-cancel",
							Label:        lbl.Cancel,
							Tone:         action.ToneSecondary,
							Size:         action.SizeXL,
							DisabledFunc: sig.ServerEditorSaving.Get,
							OnClick:      extmarket.WithSync(ed.Close, sig.SyncFromState),
						})
						action.Button(action.ButtonSpec{
							Key: "ext-srv-ed-save", Label: lbl.Save, Tone: action.TonePrimary, Size: action.SizeXL,
							DisabledFunc: sig.ServerEditorSaving.Get, OnClick: func() { saveServerEditor(st, sig, host) },
						})
					})
				})
			},
		})
	})
}

func buildServerEditorFields(lc extmarket.LiveColors, ed *stateext.ServerEditorState, sig *extmarket.HubSignals, lbl Labels, ic Icons) {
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

	ui.Column().Key("ext-srv-ed-fields").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text("服务器名称").Style(
				s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
			)
			buildModalFocusInput(modalFocusInputSpec{
				Key:         "ext-srv-name",
				ValPtr:      &ed.Name,
				Ref:         &ed.NameHandle,
				FocusSig:    sig.ServerEditorFocus,
				FocusValue:  "name",
				Label:       "服务器名称",
				Placeholder: "例如：GitHub / Postgres",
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
					ui.Text("配置作用域").Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkMuted))
					form.Segmented("ext-srv-scope", scopeSig, []string{"用户级", "项目级"}, true, func(sel int) {
						if sel == 1 {
							ed.Scope = store.ScopeProject
						} else {
							ed.Scope = store.ScopeUser
						}
					})
				})
			}
			ui.Column().Style(s.Gap(theme.Space4)).Children(func() {
				ui.Text("传输协议").Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkMuted))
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
					ui.Text("启动命令").Style(
						s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
					)
					buildModalFocusInput(modalFocusInputSpec{
						Key:         "ext-srv-cmd",
						ValPtr:      &ed.Command,
						Ref:         &ed.CommandHandle,
						FocusSig:    sig.ServerEditorFocus,
						FocusValue:  "command",
						Label:       "启动命令",
						Placeholder: "例如：npx / uvx / python3",
						Mono:        true,
						SyncRev:     sig.Rev,
						OnChanged:   clearErr,
					})
				})
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					ui.Text("命令参数（每行一个）").Style(
						s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
					)
					argsSig := ui.NewSignal(ed.ArgsText)
					extmarket.SyncSignalOnRev(sig.Rev, argsSig, func() string { return ed.ArgsText })
					ui.Box().Key("ext-srv-args-box").Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.BorderWidth(1), lc.FieldBox()).Children(func() {
						ta := ui.TextAreaBase(argsSig).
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
							Label("命令参数").
							ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
						layout.ProtectInnerScroll(ta)
					})
				})
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
				ui.Text("服务端点 URL").Style(
					s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
				)
				buildModalFocusInput(modalFocusInputSpec{
					Key:         "ext-srv-url",
					ValPtr:      &ed.URL,
					Ref:         &ed.URLHandle,
					FocusSig:    sig.ServerEditorFocus,
					FocusValue:  "url",
					Label:       "服务端点 URL",
					Placeholder: "https://mcp.example.com/sse",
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
						return "HTTP 请求头（机密值自动掩码保护）"
					}
					return "环境变量（机密值自动掩码保护）"
				}).Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink))
				ui.Spacer()
				action.Button(action.ButtonSpec{
					Key:   "ext-srv-add-var",
					Label: "添加变量",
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
				NameLabel:     "键名",
				ValueLabel:    "值",
				SecretHolder:  "••••••••（已保存，留空保持不变）",
				DeleteLabel:   "删除变量行",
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
			buildExtSwitchRow("ext-srv-sw-pinned", lbl.ConnectorPinned+"（Pinned）", "直接向模型暴露全部工具，跳过按需搜索代理。", pinnedSig, false, func(on bool) { ed.Pinned = on })
			buildExtSwitchRow("ext-srv-sw-persess", lbl.ConnectorPerSession+"（PerSession）", "每个会话启动独立进程与上下文，不跨会话复用。", perSessSig, true, func(on bool) { ed.PerSession = on })
			buildExtSwitchRow("ext-srv-sw-ro", lbl.ConnectorTrustRO, "信任服务端声明的只读非破坏性注解以减少重复审批。", trustSig, true, func(on bool) { ed.TrustReadOnly = on })
		})
	})
}

func saveServerEditor(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost) {
	ed := &st.ServerEditor
	if code := ed.ValidateCode(); code != "" {
		ed.Error = serverDraftErrorText(code)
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
	st.ActionNotice = fmt.Sprintf("已保存连接器「%s」。", draft.Name)
	ed.Close()
	sig.SyncFromState()
}

func serverDraftErrorText(code string) string {
	switch code {
	case "badName":
		return "请填写有效的服务器名称。"
	case "badCommand":
		return "stdio 模式下必须填写启动命令。"
	case "badUrl":
		return "远程连接器 URL 必须以 http:// 或 https:// 开头。"
	case "badVar":
		return "存在不合法的环境变量名或 HTTP 请求头名称。"
	default:
		return "连接器配置校验失败，请检查表单内容。"
	}
}

type modalFocusInputSpec struct {
	Key         string
	ValPtr      *string
	Ref         *ui.Element
	FocusSig    *ui.Signal[string]
	FocusValue  string
	Label       string
	Placeholder string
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
		el := ui.TextInputBase(valSig).
			Placeholder(spec.Placeholder).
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
			}).
			Key(spec.Key+"-in").
			FocusBind(spec.FocusSig, spec.FocusValue).
			Label(spec.Label).
			Style(styleAttrs...).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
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
	NameLabel     string
	ValueLabel    string
	SecretHolder  string
	DeleteLabel   string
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
			valHolder := "值"
			if row.Secret && row.Filled && !row.Changed {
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
						Placeholder: "KEY_NAME",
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

func buildExtSwitchRow(key, title, detail string, checked *ui.Signal[bool], topDivider bool, onChange func(bool)) {
	lc := extmarket.NewLiveColors()
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Align(s.Center), s.Gap(theme.Space12)}
	if topDivider {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.ColorOf(lc.R, func(cur theme.Palette) s.Color { return cur.LineSoft })))
	}
	ui.Row().Key(key + "-row").Style(attrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink))
			if detail != "" {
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

func buildPluginVarsPanel(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, item stateext.ConnectorItem, pv *stateext.PluginVarsDraft, lbl Labels, _ Icons) {
	lc := extmarket.NewLiveColors()
	cfg := item.Config
	focusSig, errSig := ui.NewSignal(pv.FocusField), ui.NewSignal(pv.Error)
	ui.Watch(focusSig.Get, func(cur, _ string) { pv.FocusField = cur })
	ui.Column().Key("ext-plugin-vars-" + cfg.ID).Style(connectorSubPanelStyle(lc)...).Children(func() {
		ui.Text("插件连接器变量（${NAME}）").Style(
			s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink),
		)
		if len(pv.Slots) == 0 {
			ui.Text("该插件连接器未声明需要填写的 ${NAME} 变量。").Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkFaint))
		}
		for i := range pv.Slots {
			idx := i
			sl := &pv.Slots[i]
			holder := "输入变量值"
			if sl.Secret && sl.Filled && !sl.Changed {
				holder = "••••••••（已填写，输入新值替换或点清除）"
			}
			filledSig := ui.NewSignal(sl.Filled)
			extmarket.SyncSignalOnRev(sig.Rev, filledSig, func() bool { return sl.Filled })
			var valSig *ui.Signal[string]
			ui.Row().Key(fmt.Sprintf("ext-pvar-%s-%s", cfg.ID, sl.Name)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Width(160), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.Text(sl.Name).Style(
						s.Font("monospace"), s.FontSize(theme.FontCaption),
						s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink), s.SingleLine(true),
					)
					if sl.Missing {
						display.Badge(display.BadgeSpec{Text: "必填", Tone: display.BadgeWarning})
					} else if sl.Filled {
						display.Badge(display.BadgeSpec{Text: "已填", Tone: display.BadgeSuccess})
					}
				})
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					valSig = buildModalFocusInput(modalFocusInputSpec{
						Key:         fmt.Sprintf("ext-pvar-in-%s-%d", cfg.ID, idx),
						ValPtr:      &sl.Value,
						Ref:         &sl.ValueHandle,
						FocusSig:    focusSig,
						FocusValue:  fmt.Sprintf("pv-%d", idx),
						Label:       sl.Name,
						Placeholder: holder,
						Mono:        true,
						SyncRev:     sig.Rev,
						OnChanged: func() {
							pv.SetSlotValue(idx, sl.Value)
						},
					})
				})
				action.Button(action.ButtonSpec{
					Key:          fmt.Sprintf("ext-pvar-clear-%s-%s", cfg.ID, sl.Name),
					Label:        "清除 " + sl.Name,
					Tone:         action.ToneGhost,
					Size:         action.SizeXS,
					DisabledFunc: func() bool { return !filledSig.Get() && valSig.Get() == "" },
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
				Label: lbl.Cancel,
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					st.ClosePluginVars(cfg.ID)
					sig.SyncFromState()
				},
			})
			action.Button(action.ButtonSpec{
				Key: "ext-pvar-save-" + cfg.ID, Label: "保存变量", Tone: action.TonePrimary, Size: action.SizeSM,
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
					st.ActionError, st.ActionNotice = "", fmt.Sprintf("已更新插件连接器「%s」变量。", cfg.Name)
					st.ClosePluginVars(cfg.ID)
					sig.SyncFromState()
				},
			})
		})
	})
}
