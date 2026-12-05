// ext_hub_server_dialog.go 渲染添加/编辑 MCP 服务器模态弹窗：
// 全输入框使用 FocusBind 实现 Esc 先退焦再关窗，支持 stdio/http/sse 切换、机密变量掩码保护与常驻/每会话独立/只读信任开关。
package extensions

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func buildServerEditorDialog(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons, reduced bool) {
	ed := &st.ServerEditor
	if !ed.Open {
		return
	}
	editing := ed.EditingID != ""
	title := lbl.AddConnector
	if editing {
		title = "编辑连接器"
	}

	inputFocused := serverEditorHasInputFocus(c, ed)

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "ext-srv-ed-backdrop",
		DialogKey:   "ext-srv-ed-dialog",
		Label:       title,
		Width:       stateext.ServerEditorWidth,
		BlockClose:  ed.Saving,
		BlockEscape: inputFocused,
		OnClose:     ed.Close,
		Body: func() {
			if inputFocused {
				c.OnShortcut(0, ui.KeyEscape, func() {
					ed.FocusField = "dialog"
				})
			}
			ui.Column(c.Key("ext-srv-ed-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space12).FocusBind(&ed.FocusField, "dialog").Children(func() {
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.Connectors).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				})

				layout.NativeScroll(c, p, "ext-srv-ed-scroll", nil, layout.NativeScrollOptions{
					Reduced:     reduced,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					buildServerEditorFields(c, p, ed, lbl, ic, reduced)
				})

				if ed.Error != "" {
					ui.Text(c, ed.Error).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.Danger)
				}

				ui.Row(c.Key("ext-srv-ed-footer")).FillWidth().Shrink(0).Justify(ui.End).Gap(theme.Space8).Children(func() {
					overlay.DialogActionButton(c, p, "ext-srv-ed-cancel", lbl.Cancel, overlay.DialogToneSecondary, ed.Saving, ed.Close)
					overlay.DialogActionButton(c, p, "ext-srv-ed-save", lbl.Save, overlay.DialogTonePrimary, ed.Saving, func() {
						saveServerEditor(st, host)
					})
				})
			})
		},
	})
}

func buildServerEditorFields(c *ui.Context, p theme.Palette, ed *stateext.ServerEditorState, lbl Labels, ic Icons, reduced bool) {
	ui.Column(c.Key("ext-srv-ed-fields")).FillWidth().Gap(theme.Space12).Children(func() {
		// 1. 名称
		ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, "服务器名称").FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			buildModalFocusInput(c, p, "ext-srv-name", &ed.Name, &ed.NameHandle, &ed.FocusField, "name", "服务器名称", "例如：GitHub / Postgres", false, func() { ed.Error = "" })
		})

		// 2. 作用域（仅新建时可选）与传输协议
		ui.Row(c).FillWidth().Wrap().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
			if ed.EditingID == "" {
				scopeSel := 0
				if ed.Scope == store.ScopeProject {
					scopeSel = 1
				}
				ui.Column(c).Gap(theme.Space4).Children(func() {
					ui.Text(c, "配置作用域").FontSize(theme.FontCaption).TextColor(p.InkMuted)
					if form.Segmented(c, p, "ext-srv-scope", &scopeSel, []string{"用户级", "项目级"}, true, reduced) {
						if scopeSel == 1 {
							ed.Scope = store.ScopeProject
						} else {
							ed.Scope = store.ScopeUser
						}
					}
				})
			}

			trSel := transportIndex(ed.Transport)
			ui.Column(c).Gap(theme.Space4).Children(func() {
				ui.Text(c, "传输协议").FontSize(theme.FontCaption).TextColor(p.InkMuted)
				if form.Segmented(c, p, "ext-srv-transport", &trSel, []string{"stdio", "http", "sse"}, true, reduced) {
					ed.Transport = indexToTransport(trSel)
					ed.Error = ""
				}
			})
		})

		// 3. 协议专属字段
		if ed.Transport == mcp.TransportStdio {
			ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
				ui.Text(c, "启动命令").FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				buildModalFocusInput(c, p, "ext-srv-cmd", &ed.Command, &ed.CommandHandle, &ed.FocusField, "command", "启动命令", "例如：npx / uvx / python3", true, func() { ed.Error = "" })
			})
			ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
				ui.Text(c, "命令参数（每行一个）").FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				box := ui.Box(c.Key("ext-srv-args-box")).FillWidth().Padding(theme.Space8, theme.Space10).
					Radius(p.RBtn).Background(p.Input)
				p.HoverWith(box.Border(1, focusBorderColor(p, ed.ArgsHandle.Focused(c), box.Hovered())), motion.FieldFocus())
				box.Children(func() {
					ta := ui.TextAreaBase(c.Key("ext-srv-args-in"), &ed.ArgsText).
						Bind(&ed.ArgsHandle).
						FocusBind(&ed.FocusField, "args").
						FillWidth().MinHeight(56).MaxHeight(100).
						Font("monospace").FontSize(theme.FontControl).LineHeight(1.4).
						TextColor(p.Ink).Placeholder("-y\n@modelcontextprotocol/server-github").PlaceholderColor(p.InkFaint).
						Label("命令参数").ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					layout.ProtectInnerScroll(c, ta)
					ta.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							ed.FocusField = "dialog"
							return true
						}
						return false
					})
				})
			})
		} else {
			ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
				ui.Text(c, "服务端点 URL").FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				buildModalFocusInput(c, p, "ext-srv-url", &ed.URL, &ed.URLHandle, &ed.FocusField, "url", "服务端点 URL", "https://mcp.example.com/sse", true, func() { ed.Error = "" })
			})
		}

		// 4. 环境变量 / 请求头动态键值行
		varTitle := "环境变量（机密值自动掩码保护）"
		if ed.Transport != mcp.TransportStdio {
			varTitle = "HTTP 请求头（机密值自动掩码保护）"
		}
		ui.Column(c.Key("ext-srv-vars-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, varTitle).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				ui.Spacer(c)
				action.Button(c, p, action.ButtonSpec{
					Key:   "ext-srv-add-var",
					Label: "添加变量",
					Icon:  ic.Plus,
					Tone:  action.ToneOutline,
					Size:  action.SizeSM,
					OnClick: func() {
						ed.AddVarRow()
					},
				})
			})
			for i := range ed.Vars {
				idx := i
				row := &ed.Vars[idx]
				valHolder := "值"
				if row.Secret && row.Filled && !row.Changed {
					valHolder = "••••••••（已保存，留空保持不变）"
				}
				ui.Row(c.Key(fmt.Sprintf("ext-srv-var-%d", idx))).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						buildModalFocusInput(c, p, fmt.Sprintf("ext-srv-vn-%d", idx), &row.Name, &row.NameHandle, &ed.FocusField, fmt.Sprintf("vn-%d", idx), "键名", "KEY_NAME", true, func() {
							ed.MarkVarNameChanged(idx, row.Name)
						})
					})
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						buildModalFocusInput(c, p, fmt.Sprintf("ext-srv-vv-%d", idx), &row.Value, &row.ValueHandle, &ed.FocusField, fmt.Sprintf("vv-%d", idx), "值", valHolder, true, func() {
							ed.MarkVarValueChanged(idx, row.Value)
						})
					})
					action.IconButton(c, p, action.IconSpec{
						Key:      fmt.Sprintf("ext-srv-vdel-%d", idx),
						Icon:     ic.Trash,
						Label:    "删除变量行",
						Tone:     action.IconToneDangerHover,
						Size:     theme.HeightMD,
						IconSize: 13,
						OnClick:  func() { ed.RemoveVarRow(idx) },
					})
				})
			}
		})

		// 5. 高级行为开关组：常驻 / 每会话独立 / 信任只读注解
		ui.Column(c.Key("ext-srv-switches")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			buildExtSwitchRow(c, p, "ext-srv-sw-pinned", lbl.ConnectorPinned+"（Pinned）", "直接向模型暴露全部工具，跳过按需搜索代理。", ed.Pinned, reduced, false, func(on bool) {
				ed.Pinned = on
			})
			buildExtSwitchRow(c, p, "ext-srv-sw-persess", lbl.ConnectorPerSession+"（PerSession）", "每个会话启动独立进程与上下文，不跨会话复用。", ed.PerSession, reduced, true, func(on bool) {
				ed.PerSession = on
			})
			buildExtSwitchRow(c, p, "ext-srv-sw-ro", lbl.ConnectorTrustRO, "信任服务端声明的只读非破坏性注解以减少重复审批。", ed.TrustReadOnly, reduced, true, func(on bool) {
				ed.TrustReadOnly = on
			})
		})
	})
}

func saveServerEditor(st *stateext.HubState, host HubHost) {
	ed := &st.ServerEditor
	if code := ed.ValidateCode(); code != "" {
		ed.Error = serverDraftErrorText(code)
		return
	}
	draft := ed.BuildDraft()
	if host.OnSaveServer == nil {
		ed.Close()
		return
	}
	ed.Saving = true
	err := host.OnSaveServer(ed.Scope, ed.EditingID, draft)
	ed.Saving = false
	if err != nil {
		ed.Error = err.Error()
		return
	}
	st.ActionError = ""
	st.ActionNotice = fmt.Sprintf("已保存连接器「%s」。", draft.Name)
	ed.Close()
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

func serverEditorHasInputFocus(c *ui.Context, ed *stateext.ServerEditorState) bool {
	if ed.FocusField != "" && ed.FocusField != "dialog" {
		return true
	}
	if ed.NameHandle.Focused(c) || ed.CommandHandle.Focused(c) || ed.ArgsHandle.Focused(c) || ed.URLHandle.Focused(c) {
		return true
	}
	for i := range ed.Vars {
		if ed.Vars[i].NameHandle.Focused(c) || ed.Vars[i].ValueHandle.Focused(c) {
			return true
		}
	}
	return false
}

func buildModalFocusInput(
	c *ui.Context,
	p theme.Palette,
	key string,
	val *string,
	handle *ui.Handle,
	focusField *string,
	focusValue, label, placeholder string,
	mono bool,
	onChanged func(),
) {
	box := ui.Row(c.Key(key+"-box")).FillWidth().Height(theme.HeightForm).Padding(0, theme.Space10).
		Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
	p.HoverWith(box.Border(1, focusBorderColor(p, handle.Focused(c), box.Hovered())), motion.FieldFocus())
	box.Children(func() {
		in := ui.TextInputBase(c.Key(key+"-in"), val).
			Bind(handle).
			FocusBind(focusField, focusValue).
			Label(label).Placeholder(placeholder).PlaceholderColor(p.InkFaint).
			FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if mono {
			in.Font("monospace")
		}
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				*focusField = "dialog"
				return true
			}
			return false
		})
		if in.Changed() && onChanged != nil {
			onChanged()
		}
	})
}

func buildExtSwitchRow(c *ui.Context, p theme.Palette, key, title, detail string, checked, reduced, topDivider bool, onChange func(bool)) {
	row := ui.Row(c.Key(key+"-row")).FillWidth().Padding(theme.Space10, theme.Space12).
		AlignItems(ui.Center).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkFaint)
			}
		})
		form.Switch(c, p, key, title, checked, reduced, onChange)
	})
}

func focusBorderColor(p theme.Palette, focused, hovered bool) ui.Color {
	if focused {
		return p.Accent.Alpha(0.55)
	}
	if hovered {
		return p.InkFaint.Alpha(0.55)
	}
	return p.Line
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
