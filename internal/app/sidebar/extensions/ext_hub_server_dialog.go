// ext_hub_server_dialog.go 渲染添加/编辑 MCP 服务器模态弹窗：
// 全输入框使用 FocusBind 实现 Esc 先退焦再关窗，支持 stdio/http/sse 切换、机密变量掩码保护与常驻/每会话独立/只读信任开关。
package extensions

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func buildServerEditorDialog(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, lbl Labels, ic Icons, reduced bool) {
	ui.Show(sig.ServerEditorOpen, func() {
		ed := &st.ServerEditor
		title := lbl.AddConnector
		if ed.EditingID != "" {
			title = "编辑连接器"
		}
		ui.Watch(sig.ServerEditorFocus.Get, func(cur, _ string) {
			ed.FocusField = cur
		})
		isInputFocused := func() bool {
			f := sig.ServerEditorFocus.Peek()
			return f != "" && f != "dialog"
		}

		overlay.ModalDialog(p, overlay.ModalDialogSpec{
			BackdropKey:     "ext-srv-ed-backdrop",
			DialogKey:       "ext-srv-ed-dialog",
			Label:           title,
			Width:           stateext.ServerEditorWidth,
			BlockCloseFunc:  sig.ServerEditorSaving.Peek,
			BlockEscapeFunc: isInputFocused,
			OnClose:         func() { ed.Close(); sig.SyncFromState() },
			Body: func() {
				shell := ui.Column().Key("ext-srv-ed-shell").
					Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space12))
				shell.OnShortcut(0, ui.KeyEscape, func() {
					if isInputFocused() {
						ed.FocusField = "dialog"
						sig.ServerEditorFocus.Set("dialog")
					}
				})
				shell.Children(func() {
					ui.Box().Key("ext-srv-ed-focus-anchor").Style(s.Position(s.Absolute), s.Width(0), s.Height(0)).FocusBind(sig.ServerEditorFocus, "dialog")
					ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Icon(ic.Connectors).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted), s.NoShrink(true))
						ui.Text(title).Style(s.FontSize(theme.FontH2), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink))
					})

					layout.NativeScroll(p, "ext-srv-ed-scroll", nil, layout.NativeScrollOptions{
						Reduced: reduced, TopInset: 4, BottomInset: 4,
					}, func() {
						buildServerEditorFields(p, ed, sig, lbl, ic, reduced)
					})

					ui.Show(func() bool { return sig.ServerEditorError.Get() != "" }, func() {
						ui.Text(sig.ServerEditorError).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.Danger))
					})

					ui.Dynamic(func() {
						saving := sig.ServerEditorSaving.Get()
						ui.Row().Key("ext-srv-ed-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
							overlay.DialogActionButton(p, "ext-srv-ed-cancel", lbl.Cancel, overlay.DialogToneSecondary, saving, func() {
								ed.Close()
								sig.SyncFromState()
							})
							overlay.DialogActionButton(p, "ext-srv-ed-save", lbl.Save, overlay.DialogTonePrimary, saving, func() {
								saveServerEditor(st, sig, host)
							})
						})
					})
				})
			},
		})
	})
}

func buildServerEditorFields(p theme.Palette, ed *stateext.ServerEditorState, sig *extmarket.HubSignals, lbl Labels, ic Icons, reduced bool) {
	transportSig := ui.NewSignal(ed.Transport)
	trIdxSig := ui.NewSignal(transportIndex(ed.Transport))
	varsRev := ui.NewSignal[uint64](0)
	pinnedSig := ui.NewSignal(ed.Pinned)
	perSessSig := ui.NewSignal(ed.PerSession)
	trustSig := ui.NewSignal(ed.TrustReadOnly)
	ui.Watch(sig.Rev.Get, func(_, _ uint64) {
		transportSig.Set(ed.Transport)
		trIdxSig.Set(transportIndex(ed.Transport))
		pinnedSig.Set(ed.Pinned)
		perSessSig.Set(ed.PerSession)
		trustSig.Set(ed.TrustReadOnly)
		varsRev.Update(func(v uint64) uint64 { return v + 1 })
	})
	clearErr := func() { ed.Error = ""; sig.ServerEditorError.Set("") }

	ui.Column().Key("ext-srv-ed-fields").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		// 1. 名称
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text("服务器名称").Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
			buildModalFocusInput(p, "ext-srv-name", &ed.Name, &ed.NameHandle, sig.ServerEditorFocus, "name", "服务器名称", "例如：GitHub / Postgres", false, sig.Rev, clearErr)
		})

		// 2. 作用域（仅新建时可选）与传输协议
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			if ed.EditingID == "" {
				scopeInit := 0
				if ed.Scope == store.ScopeProject {
					scopeInit = 1
				}
				scopeSig := ui.NewSignal(scopeInit)
				ui.Column().Style(s.Gap(theme.Space4)).Children(func() {
					ui.Text("配置作用域").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
					form.Segmented(p, "ext-srv-scope", scopeSig, []string{"用户级", "项目级"}, true, reduced, func(sel int) {
						if sel == 1 {
							ed.Scope = store.ScopeProject
						} else {
							ed.Scope = store.ScopeUser
						}
					})
				})
			}

			ui.Column().Style(s.Gap(theme.Space4)).Children(func() {
				ui.Text("传输协议").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
				form.Segmented(p, "ext-srv-transport", trIdxSig, []string{"stdio", "http", "sse"}, true, reduced, func(sel int) {
					ed.Transport = indexToTransport(sel)
					transportSig.Set(ed.Transport)
					clearErr()
				})
			})
		})

		// 3. 协议专属字段
		ui.DynamicOn(transportSig.Get, func(tr mcp.TransportKind) {
			if tr == mcp.TransportStdio {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					ui.Text("启动命令").Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
					buildModalFocusInput(p, "ext-srv-cmd", &ed.Command, &ed.CommandHandle, sig.ServerEditorFocus, "command", "启动命令", "例如：npx / uvx / python3", true, sig.Rev, clearErr)
				})
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
					ui.Text("命令参数（每行一个）").Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
					argsSig := ui.NewSignal(ed.ArgsText)
					ui.Watch(sig.Rev.Get, func(_, _ uint64) { argsSig.Set(ed.ArgsText) })
					ui.Box().Key("ext-srv-args-box").Style(
						s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Radius(p.RBtn), s.Background(p.Input),
						s.BorderWidth(1), s.BorderColor(p.Line),
						s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
						s.FocusWithin(s.BorderColor(p.Accent.Alpha(0.55))),
						theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
					).Children(func() {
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
							Style(s.Width(s.Fill), s.MinHeight(56), s.MaxHeight(100), s.Font("monospace"), s.FontSize(theme.FontControl), s.LineHeight(1.4), s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint)).
							Label("命令参数").ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
						layout.ProtectInnerScroll(ta)
					})
				})
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
				ui.Text("服务端点 URL").Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
				buildModalFocusInput(p, "ext-srv-url", &ed.URL, &ed.URLHandle, sig.ServerEditorFocus, "url", "服务端点 URL", "https://mcp.example.com/sse", true, sig.Rev, clearErr)
			})
		})

		// 4. 环境变量 / 请求头动态键值行
		ui.Column().Key("ext-srv-vars-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if transportSig.Get() != mcp.TransportStdio {
						return "HTTP 请求头（机密值自动掩码保护）"
					}
					return "环境变量（机密值自动掩码保护）"
				}).Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
				ui.Spacer()
				action.Button(p, action.ButtonSpec{
					Key: "ext-srv-add-var", Label: "添加变量", Icon: ic.Plus,
					Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() { ed.AddVarRow(); varsRev.Update(func(v uint64) uint64 { return v + 1 }) },
				})
			})
			ui.Dynamic(func() {
				_ = varsRev.Get()
				varFocus := ui.NewSignal("")
				ui.Watch(varFocus.Get, func(cur, _ string) {
					if cur == "dialog" {
						sig.ServerEditorFocus.Set("dialog")
					} else if cur != "" {
						sig.ServerEditorFocus.Set(cur)
					}
				})
				for i := range ed.Vars {
					idx := i
					row := &ed.Vars[idx]
					valHolder := "值"
					if row.Secret && row.Filled && !row.Changed {
						valHolder = "••••••••（已保存，留空保持不变）"
					}
					ui.Row().Key(fmt.Sprintf("ext-srv-var-%d", idx)).Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							buildModalFocusInput(p, fmt.Sprintf("ext-srv-vn-%d", idx), &row.Name, &row.NameHandle, varFocus, fmt.Sprintf("vn-%d", idx), "键名", "KEY_NAME", true, nil, func() {
								ed.MarkVarNameChanged(idx, row.Name)
							})
						})
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							buildModalFocusInput(p, fmt.Sprintf("ext-srv-vv-%d", idx), &row.Value, &row.ValueHandle, varFocus, fmt.Sprintf("vv-%d", idx), "值", valHolder, true, nil, func() {
								ed.MarkVarValueChanged(idx, row.Value)
							})
						})
						action.IconButton(p, action.IconSpec{
							Key: fmt.Sprintf("ext-srv-vdel-%d", idx), Icon: ic.Trash, Label: "删除变量行",
							Tone: action.IconToneDangerHover, Size: theme.HeightMD, IconSize: 13,
							OnClick: func() { ed.RemoveVarRow(idx); varsRev.Update(func(v uint64) uint64 { return v + 1 }) },
						})
					})
				}
			})
		})

		// 5. 高级行为开关组：常驻 / 每会话独立 / 信任只读注解
		ui.Column().Key("ext-srv-switches").Style(s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip)).Children(func() {
			buildExtSwitchRow(p, "ext-srv-sw-pinned", lbl.ConnectorPinned+"（Pinned）", "直接向模型暴露全部工具，跳过按需搜索代理。", pinnedSig, reduced, false, func(on bool) { ed.Pinned = on })
			buildExtSwitchRow(p, "ext-srv-sw-persess", lbl.ConnectorPerSession+"（PerSession）", "每个会话启动独立进程与上下文，不跨会话复用。", perSessSig, reduced, true, func(on bool) { ed.PerSession = on })
			buildExtSwitchRow(p, "ext-srv-sw-ro", lbl.ConnectorTrustRO, "信任服务端声明的只读非破坏性注解以减少重复审批。", trustSig, reduced, true, func(on bool) { ed.TrustReadOnly = on })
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

func buildModalFocusInput(
	p theme.Palette, key string, valPtr *string, ref *ui.Element,
	focusSig *ui.Signal[string], focusValue, label, placeholder string,
	mono bool, syncRev *ui.Signal[uint64], onChanged func(),
) {
	valSig := ui.NewSignal(*valPtr)
	if syncRev != nil {
		ui.Watch(syncRev.Get, func(_, _ uint64) {
			valSig.Set(*valPtr)
		})
	}
	box := ui.Row().Key(key+"-box").Style(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space10),
		s.Radius(p.RBtn), s.Background(p.Input), s.Align(s.Center),
		s.BorderWidth(1), s.BorderColor(p.Line),
		s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
		s.FocusWithin(s.BorderColor(p.Accent.Alpha(0.55))),
		theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
	)
	box.Children(func() {
		styleAttrs := []s.Attr{s.PlaceholderColor(p.InkFaint), s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)}
		if mono {
			styleAttrs = append(styleAttrs, s.Font("monospace"))
		}
		el := ui.TextInputBase(valSig).
			Placeholder(placeholder).
			OnChange(func() {
				*valPtr = valSig.Peek()
				if onChanged != nil {
					onChanged()
				}
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					focusSig.Set("dialog")
					return true
				}
				return false
			}).
			Key(key+"-in").
			FocusBind(focusSig, focusValue).
			Label(label).
			Style(styleAttrs...).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if ref != nil {
			el.Ref(ref)
		}
	})
}

func buildExtSwitchRow(p theme.Palette, key, title, detail string, checked *ui.Signal[bool], reduced, topDivider bool, onChange func(bool)) {
	attrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Align(s.Center), s.Gap(theme.Space12)}
	if topDivider {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	ui.Row().Key(key + "-row").Style(attrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkFaint))
			}
		})
		form.Switch(p, key, title, checked, reduced, onChange)
	})
}

func transportIndex(t mcp.TransportKind) int {
	switch t {
	case mcp.TransportHTTP:
		return 1
	case mcp.TransportSSE:
		return 2
	default:
		return 0
	}
}

func indexToTransport(i int) mcp.TransportKind {
	switch i {
	case 1:
		return mcp.TransportHTTP
	case 2:
		return mcp.TransportSSE
	default:
		return mcp.TransportStdio
	}
}

func connectorEndpointText(cfg mcp.ServerConfig) string {
	if cfg.Transport == mcp.TransportStdio {
		if len(cfg.Args) == 0 {
			return cfg.Command
		}
		return strings.TrimSpace(cfg.Command + " " + strings.Join(cfg.Args, " "))
	}
	return cfg.URL
}
