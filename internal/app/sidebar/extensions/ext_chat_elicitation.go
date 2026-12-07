// ext_chat_elicitation.go 渲染对话区输入框上方的 MCP Elicitation 三出口表单卡：
// 动态渲染 string / enum / number / integer / boolean 平铺字段，全文本输入经 FocusBind 真失焦，
// 必填与格式错误内联展示，底部明确区分「取消(cancel) / 拒绝提供(decline) / 提交(accept)」三出口。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// ElicitationHost 向 MCP Elicitation 三出口表单卡注入动效偏好、当前会话隔离标识与统一决议回调（零 *state.App 耦合）。
type ElicitationHost struct {
	Reduced bool
	Labels  Labels
	Icons   Icons

	// FilterBySession 为 true 时，即使 CurrentSessionID 为空（例如处于欢迎页）也启用会话隔离：
	// 若活跃请求属于某个具体后台会话（req.SessionID != ""），仅展示跨会话跳转轻提示，避免欢迎页串显敏感表单。
	FilterBySession bool

	// CurrentSessionID 为空且 FilterBySession 为 false 时不做会话过滤；启用过滤时仅当 Active.SessionID == CurrentSessionID 才渲染表单卡，
	// 避免在错误会话或欢迎页中串显其他会话的敏感表单；其他会话存在待答请求时仅展示轻量跳转提示。
	CurrentSessionID string
	OnSwitchSession  func(sessionID string)

	// OnAnswer 在用户点击「提交(accept)」「拒绝提供(decline)」或「取消(cancel)」时触发。
	// 若为空则回退调用 st.OnResolve。
	OnAnswer func(req mcp.ElicitContext, ans mcp.ElicitAnswer) error
}

// BuildElicitationCard 渲染当前活跃的 MCP Elicitation 三出口表单卡；无活跃请求时零渲染，跨会话时仅显示轻提示防止串显。
func BuildElicitationCard(c *ui.Context, p theme.Palette, st *stateext.ElicitationState, host ElicitationHost) {
	if st == nil || st.Active == nil {
		return
	}
	st.EnsureInit()
	req := *st.Active
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced

	title := strings.TrimSpace(req.ServerName)
	if title == "" {
		title = req.ServerID
	}
	if title == "" {
		title = "MCP 连接器"
	}

	if (host.FilterBySession || host.CurrentSessionID != "") && req.SessionID != "" && req.SessionID != host.CurrentSessionID {
		buildOtherSessionElicitNotice(c, p, title, req.SessionID, st.QueuedCount, host, ic)
		return
	}

	activeToken := st.ActiveToken()
	resolve := func(ans mcp.ElicitAnswer) {
		if st.Submitting || st.ActiveToken() != activeToken {
			return
		}
		st.Submitting = true
		var err error
		if host.OnAnswer != nil {
			err = host.OnAnswer(req, ans)
		} else if st.OnResolve != nil {
			err = st.OnResolve(ans)
		}
		st.Submitting = false
		if err != nil {
			st.SubmitError = err.Error()
			return
		}
		st.Close()
	}

	d := p.DarkMix
	ui.Column(c.Key("ext-elicit-card")).FillWidth().Radius(p.RDialog).Background(p.Float).
		Border(1, p.Ink.Alpha(theme.Lerp(0.11, 0.15, d))).Clip().Children(func() {
		// 顶部标题栏：服务器名 + 排队计数（无底部分隔线）
		ui.Row(c.Key("ext-elicit-head")).FillWidth().Shrink(0).
			Padding(10, 14, 4, 14).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, ic.Connectors).Size(15, 15).TextColor(p.Icon).Shrink(0)
			ui.Text(c, fmt.Sprintf("%s 请求补充信息", title)).FontSize(theme.FontControl).
				FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			if st.QueuedCount > 0 {
				display.Badge(c, p, display.BadgeSpec{
					Text: fmt.Sprintf("+%d 排队", st.QueuedCount),
					Tone: display.BadgeNeutral,
				})
			}
		})

		// 可滚动表单主体
		layout.NativeScroll(c, p, "ext-elicit-scroll", &st.Scroll, layout.NativeScrollOptions{
			MaxHeight:   280,
			GuardNested: true,
			Reduced:     reduced,
			TopInset:    2,
			BottomInset: 2,
		}, func() {
			ui.Column(c.Key("ext-elicit-body")).FillWidth().Padding(2, 14, 6, 14).Gap(theme.Space10).Children(func() {
				if msg := strings.TrimSpace(req.Request.Message); msg != "" {
					ui.Text(c, msg).FontSize(theme.FontControl).LineHeight(1.45).TextColor(p.Ink)
				}
				ui.Text(c, fmt.Sprintf("提交后的内容将发送给连接器「%s」。", title)).
					FontSize(theme.FontLabel).TextColor(p.InkFaint)

				for _, field := range req.Request.Fields {
					buildElicitationField(c, p, st, field, reduced)
				}

				if st.SubmitError != "" {
					ui.Text(c, st.SubmitError).FontSize(theme.FontCaption).TextColor(p.Danger)
				}
			})
		})

		// 底部三出口动作栏：取消 / 拒绝提供 / 提交（无顶部分隔线，紧凑胶囊对齐输入框）
		ui.Row(c.Key("ext-elicit-actions")).FillWidth().Shrink(0).
			Padding(4, 14, 10, 14).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			action.Button(c, p, action.ButtonSpec{
				Key:        "ext-elicit-cancel",
				Label:      lbl.ElicitCancel,
				Tone:       action.ToneGhost,
				Size:       action.SizeMD,
				Pill:       true,
				FontWeight: theme.WeightMedium,
				Disabled:   st.Submitting,
				OnClick: func() {
					resolve(st.CancelAnswer())
				},
			})
			ui.Spacer(c)
			action.Button(c, p, action.ButtonSpec{
				Key:        "ext-elicit-decline",
				Label:      lbl.ElicitDecline,
				Icon:       ic.Close,
				IconSize:   12.5,
				Tone:       action.ToneOutline,
				Size:       action.SizeMD,
				Pill:       true,
				FontWeight: theme.WeightMedium,
				Disabled:   st.Submitting,
				OnClick: func() {
					resolve(st.DeclineAnswer())
				},
			})
			action.Button(c, p, action.ButtonSpec{
				Key:        "ext-elicit-accept",
				Label:      lbl.ElicitSubmit,
				Icon:       ic.Check,
				IconSize:   12.5,
				Tone:       action.TonePrimary,
				Size:       action.SizeMD,
				Pill:       true,
				FontWeight: theme.WeightMedium,
				Disabled:   st.Submitting,
				OnClick: func() {
					ans, ok := st.TryAccept()
					if !ok {
						return
					}
					resolve(ans)
				},
			})
		})
	})
}

func buildElicitationField(c *ui.Context, p theme.Palette, st *stateext.ElicitationState, f content.FormField, reduced bool) {
	errCode := ""
	if st.TriedSubmit {
		errCode = st.Errors[f.Name]
	}

	ui.Column(c.Key("ext-elicit-f-" + f.Name)).FillWidth().Gap(theme.Space4).Children(func() {
		// 标签行 + 必填星号 + 格式/类型提示
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
			label := f.Label
			if strings.TrimSpace(label) == "" {
				label = f.Name
			}
			ui.Text(c, label).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if f.Required {
				ui.Text(c, "*").FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(p.Danger)
			}
			if hint := elicitFieldConstraintHint(f); hint != "" {
				ui.Text(c, hint).FontSize(theme.FontLabel).TextColor(p.InkFaint)
			}
		})

		if desc := strings.TrimSpace(f.Description); desc != "" {
			ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
		}

		switch {
		case f.Type == "boolean":
			checked, _ := st.Values[f.Name].(bool)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				form.Switch(c, p, "ext-elicit-bool-"+f.Name, f.Label, checked, reduced, func(next bool) {
					st.SetBool(f.Name, next)
				})
				stateTxt := "关闭"
				if checked {
					stateTxt = "开启"
				}
				ui.Text(c, stateTxt).FontSize(theme.FontCaption).TextColor(p.InkMuted)
			})

		case f.Type == "string" && len(f.Options) > 0:
			cur, _ := st.Values[f.Name].(string)
			ui.Row(c.Key("ext-elicit-enum-" + f.Name)).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
				for _, opt := range f.Options {
					o := opt
					action.Chip(c, p, action.ChipSpec{
						Key:      fmt.Sprintf("ext-elicit-opt-%s-%s", f.Name, o.Value),
						Label:    o.Label,
						Selected: cur == o.Value,
						Accent:   true,
						Disabled: st.Submitting,
						OnClick: func() {
							st.SetOption(f.Name, o.Value)
						},
					})
				}
			})

		default:
			buildElicitationTextInput(c, p, st, f, errCode != "")
		}

		if errCode != "" {
			ui.Text(c, elicitProblemText(f, errCode)).FontSize(theme.FontCaption).TextColor(p.Danger)
		}
	})
}

func buildElicitationTextInput(c *ui.Context, p theme.Palette, st *stateext.ElicitationState, f content.FormField, invalid bool) {
	draft := st.TextDrafts[f.Name]
	handle := st.HandleFor(f.Name)
	focusTag := stateext.FocusTagForField(f.Name)

	placeholder := "请输入" + f.Label
	switch f.Format {
	case "email":
		placeholder = "name@example.com"
	case "uri":
		placeholder = "https://example.com"
	case "date":
		placeholder = "YYYY-MM-DD"
	case "date-time":
		placeholder = "2026-12-04T10:30:00Z"
	}
	if f.Type == "integer" {
		placeholder = "请输入整数"
	} else if f.Type == "number" {
		placeholder = "请输入数字"
	}

	box := ui.Row(c.Key("ext-elicit-box-"+f.Name)).FillWidth().Height(theme.HeightDefault).
		Padding(0, theme.Space8).Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
	border := focusBorderColor(p, handle.Focused(c), box.Hovered())
	if invalid {
		border = p.Danger
	}
	p.HoverWith(box.Border(1, border), motion.FieldFocus())

	box.Children(func() {
		in := ui.TextInputBase(c.Key("ext-elicit-in-"+f.Name), &draft).
			Bind(handle).
			FocusBind(&st.FocusField, focusTag).
			Label(f.Label).Placeholder(placeholder).PlaceholderColor(p.InkFaint).
			FontSize(theme.FontControl).TextColor(p.Ink).Disabled(st.Submitting).
			Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if f.Type == "number" || f.Type == "integer" {
			in.Font("monospace")
		}
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				// 经 FocusBind 置空真正释放 rt.focused。
				st.BlurField()
				return true
			}
			return false
		})
		if in.Changed() {
			st.SetTextDraft(f.Name, draft)
		}
	})
}

func buildOtherSessionElicitNotice(c *ui.Context, p theme.Palette, title, targetSessionID string, queued int, host ElicitationHost, ic Icons) {
	msg := fmt.Sprintf("其他会话有来自「%s」的待补充信息请求", title)
	if queued > 0 {
		msg = fmt.Sprintf("%s（另有 %d 条排队）", msg, queued)
	}
	ui.Row(c.Key("ext-elicit-other-session")).FillWidth().
		Padding(theme.Space8, theme.Space12).Gap(theme.Space8).AlignItems(ui.Center).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Icon(c, ic.Connectors).Size(14, 14).TextColor(p.Accent).Shrink(0)
		ui.Text(c, msg).FontSize(theme.FontSmall).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
		if host.OnSwitchSession != nil && strings.TrimSpace(targetSessionID) != "" {
			action.Button(c, p, action.ButtonSpec{
				Key:   "ext-elicit-goto-session",
				Label: "前往处理",
				Tone:  action.ToneOutline,
				Size:  action.SizeSM,
				OnClick: func() {
					host.OnSwitchSession(targetSessionID)
				},
			})
		}
	})
}

func elicitFieldConstraintHint(f content.FormField) string {
	var parts []string
	if f.Format != "" {
		parts = append(parts, f.Format)
	}
	if f.Minimum != nil && f.Maximum != nil {
		parts = append(parts, fmt.Sprintf("[%g, %g]", *f.Minimum, *f.Maximum))
	} else if f.Minimum != nil {
		parts = append(parts, fmt.Sprintf("≥ %g", *f.Minimum))
	} else if f.Maximum != nil {
		parts = append(parts, fmt.Sprintf("≤ %g", *f.Maximum))
	}
	if f.MinLength != nil {
		parts = append(parts, fmt.Sprintf("至少 %d 字", *f.MinLength))
	}
	if f.MaxLength != nil {
		parts = append(parts, fmt.Sprintf("至多 %d 字", *f.MaxLength))
	}
	if len(parts) == 0 {
		return ""
	}
	return "（" + strings.Join(parts, "，") + "）"
}

func elicitProblemText(f content.FormField, code string) string {
	switch code {
	case "required":
		return "此项为必填项。"
	case "type":
		if f.Type == "integer" {
			return "请输入有效的整数。"
		}
		if f.Type == "number" {
			return "请输入有效的数字。"
		}
		return "输入类型不符合要求。"
	case "minimum":
		if f.Minimum != nil {
			return fmt.Sprintf("数值不能小于 %g。", *f.Minimum)
		}
		return "数值低于允许下限。"
	case "maximum":
		if f.Maximum != nil {
			return fmt.Sprintf("数值不能大于 %g。", *f.Maximum)
		}
		return "数值超过允许上限。"
	case "minLength":
		if f.MinLength != nil {
			return fmt.Sprintf("至少需要输入 %d 个字符。", *f.MinLength)
		}
		return "输入长度不足。"
	case "maxLength":
		if f.MaxLength != nil {
			return fmt.Sprintf("最多允许输入 %d 个字符。", *f.MaxLength)
		}
		return "输入超出最大长度。"
	case "format":
		return fmt.Sprintf("请填写符合 %s 格式的内容。", f.Format)
	case "option":
		return "请从候选选项中选择一项。"
	default:
		return "字段校验未通过：" + code
	}
}
