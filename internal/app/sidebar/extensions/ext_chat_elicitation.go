// ext_chat_elicitation.go 渲染对话区输入框上方的 MCP Elicitation 三出口表单卡：
// 动态渲染 string / enum / number / integer / boolean 平铺字段，全文本输入经 FocusBind 真失焦，
// 必填与格式错误内联展示，底部明确区分「取消(cancel) / 拒绝提供(decline) / 提交(accept)」三出口。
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
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

// ElicitationHost 向 MCP Elicitation 三出口表单卡注入动效偏好、当前会话隔离标识与统一决议回调（零 *state.App 耦合）。
type ElicitationHost struct {
	Revision *ui.Signal[uint64]
	Reduced  bool
	Labels   Labels
	Icons    Icons

	// FilterBySession 为 true 时，即使 CurrentSessionID 为空（例如处于欢迎页）也启用会话隔离。
	FilterBySession      bool
	CurrentSessionID     string
	CurrentSessionIDFunc func() string
	OnSwitchSession      func(sessionID string)
	OnAnswer             func(req mcp.ElicitContext, ans mcp.ElicitAnswer) error
}

type elicitSignals struct {
	st    *stateext.ElicitationState
	rev   *ui.Signal[uint64]
	focus *ui.Signal[string]
}

var elicitBridge stateBridge[*stateext.ElicitationState, *elicitSignals]

func acquireElicitSignals(st *stateext.ElicitationState) *elicitSignals {
	return elicitBridge.acquire(st, func() *elicitSignals {
		st.EnsureInit()
		return &elicitSignals{st: st, rev: ui.NewSignal[uint64](0), focus: ui.NewSignal(st.FocusField)}
	})
}

func (e *elicitSignals) sync() {
	if e == nil || e.st == nil {
		return
	}
	e.focus.Set(e.st.FocusField)
	e.rev.Update(func(v uint64) uint64 { return v + 1 })
}

// SyncElicitationState 在外部宿主入队、切换或重置 ElicitationState 后同步推送至 1.0 信号图。
func SyncElicitationState(st *stateext.ElicitationState) {
	if st != nil {
		elicitBridge.forEach(st, func(sig *elicitSignals) { sig.sync() })
	}
}

// BuildElicitationCard 渲染当前活跃的 MCP Elicitation 三出口表单卡；无活跃请求时零渲染，跨会话时仅显示轻提示防止串显。
func BuildElicitationCard(p theme.Palette, st *stateext.ElicitationState, host ElicitationHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	sig := acquireElicitSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.sync)
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced

	type cardKey struct {
		hasActive bool
		token     uint64
		otherSess bool
	}
	ui.DynamicOn(func() cardKey {
		_ = sig.rev.Get()
		curSID := host.CurrentSessionID
		if host.CurrentSessionIDFunc != nil {
			curSID = host.CurrentSessionIDFunc()
		}
		if st.Active == nil {
			return cardKey{}
		}
		other := (host.FilterBySession || curSID != "") && st.Active.SessionID != "" && st.Active.SessionID != curSID
		return cardKey{hasActive: true, token: st.ActiveToken(), otherSess: other}
	}, func(ck cardKey) {
		if !ck.hasActive || st.Active == nil {
			return
		}
		req := *st.Active
		title := firstNonEmpty(req.ServerName, req.ServerID, "MCP 连接器")
		if ck.otherSess {
			ui.Dynamic(func() {
				_ = sig.rev.Get()
				buildOtherSessionElicitNotice(p, title, req.SessionID, st.QueuedCount, host, ic)
			})
			return
		}

		cardFocus := ui.NewSignal(st.FocusField)
		ui.Watch(cardFocus.Get, func(cur, _ string) { st.FocusField = cur })
		ui.Watch(sig.focus.Get, func(cur, _ string) { cardFocus.Set(cur) })

		activeToken := ck.token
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
				sig.sync()
				return
			}
			st.Close()
			sig.sync()
		}

		d := p.DarkMix
		ui.Column().Key("ext-elicit-card").Style(s.Width(s.Fill), s.Radius(p.RDialog), s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.Ink.Alpha(theme.Lerp(0.11, 0.15, d))), s.Overflow(s.Clip)).Children(func() {
			ui.Row().Key("ext-elicit-head").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(10, 14, 4, 14), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Icon(ic.Connectors).Style(s.Width(15), s.Height(15), s.TextColor(p.Icon), s.NoShrink(true))
				ui.Textf("%s 请求补充信息", title).Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Show(func() bool { _ = sig.rev.Get(); return st.QueuedCount > 0 }, func() {
					ui.Dynamic(func() {
						_ = sig.rev.Get()
						if st.QueuedCount > 0 {
							display.Badge(p, display.BadgeSpec{Text: fmt.Sprintf("+%d 排队", st.QueuedCount), Tone: display.BadgeNeutral})
						}
					})
				})
			})
			layout.NativeScroll(p, "ext-elicit-scroll", st.ScrollState(), layout.NativeScrollOptions{
				MaxHeight: 280, GuardNested: true, Reduced: reduced, TopInset: 2, BottomInset: 2,
			}, func() {
				ui.Column().Key("ext-elicit-body").Style(s.Width(s.Fill), s.Padding(2, 14, 6, 14), s.Gap(theme.Space10)).Children(func() {
					if msg := strings.TrimSpace(req.Request.Message); msg != "" {
						ui.Text(msg).Style(s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(p.Ink))
					}
					ui.Textf("提交后的内容将发送给连接器「%s」。", title).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
					for _, field := range req.Request.Fields {
						buildElicitationField(p, st, sig, cardFocus, field, reduced)
					}
					ui.Show(func() bool { _ = sig.rev.Get(); return st.SubmitError != "" }, func() {
						ui.Text(func() string { _ = sig.rev.Get(); return st.SubmitError }).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
					})
				})
			})
			ui.Row().Key("ext-elicit-actions").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(4, 14, 10, 14), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
				action.Button(p, action.ButtonSpec{Key: "ext-elicit-cancel", Label: lbl.ElicitCancel, Tone: action.ToneGhost, Size: action.SizeMD, Pill: true, FontWeight: theme.WeightMedium, Disabled: st.Submitting, OnClick: func() { resolve(st.CancelAnswer()) }})
				ui.Spacer()
				action.Button(p, action.ButtonSpec{Key: "ext-elicit-decline", Label: lbl.ElicitDecline, Icon: ic.Close, IconSize: 12.5, Tone: action.ToneOutline, Size: action.SizeMD, Pill: true, FontWeight: theme.WeightMedium, Disabled: st.Submitting, OnClick: func() { resolve(st.DeclineAnswer()) }})
				action.Button(p, action.ButtonSpec{Key: "ext-elicit-accept", Label: lbl.ElicitSubmit, Icon: ic.Check, IconSize: 12.5, Tone: action.TonePrimary, Size: action.SizeMD, Pill: true, FontWeight: theme.WeightMedium, Disabled: st.Submitting, OnClick: func() {
					ans, ok := st.TryAccept()
					if !ok {
						sig.sync()
						return
					}
					resolve(ans)
				}})
			})
		})
	})
}

func buildElicitationField(p theme.Palette, st *stateext.ElicitationState, sig *elicitSignals, cardFocus *ui.Signal[string], f content.FormField, reduced bool) {
	errCodeFn := func() string {
		_ = sig.rev.Get()
		if st.TriedSubmit {
			return st.Errors[f.Name]
		}
		return ""
	}

	ui.Column().Key("ext-elicit-f-"+f.Name).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
			label := firstNonEmpty(f.Label, f.Name)
			ui.Text(label).Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
			if f.Required {
				ui.Text("*").Style(s.FontSize(theme.FontControl), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Danger))
			}
			if hint := elicitFieldConstraintHint(f); hint != "" {
				ui.Text(hint).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
			}
		})
		if desc := strings.TrimSpace(f.Description); desc != "" {
			ui.Text(desc).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkMuted))
		}

		switch {
		case f.Type == "boolean":
			checked, _ := st.Values[f.Name].(bool)
			swSig := ui.NewSignal(checked)
			ui.Watch(sig.rev.Get, func(_, _ uint64) {
				v, _ := st.Values[f.Name].(bool)
				swSig.Set(v)
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				form.Switch(p, "ext-elicit-bool-"+f.Name, f.Label, swSig, reduced, func(next bool) {
					st.SetBool(f.Name, next)
					sig.sync()
				})
				ui.Text(func() string {
					if swSig.Get() {
						return "开启"
					}
					return "关闭"
				}).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted))
			})

		case f.Type == "string" && len(f.Options) > 0:
			ui.Row().Key("ext-elicit-enum-"+f.Name).Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
				for _, opt := range f.Options {
					o := opt
					action.Chip(p, action.ChipSpec{
						Key: fmt.Sprintf("ext-elicit-opt-%s-%s", f.Name, o.Value), Label: o.Label,
						SelectedFunc: func() bool { _ = sig.rev.Get(); cur, _ := st.Values[f.Name].(string); return cur == o.Value },
						Accent:       true,
						OnClick:      func() { st.SetOption(f.Name, o.Value); sig.sync() },
					})
				}
			})

		default:
			buildElicitationTextInput(p, st, sig, cardFocus, f, func() bool { return errCodeFn() != "" })
		}

		ui.Show(func() bool { return errCodeFn() != "" }, func() {
			ui.Text(func() string { return elicitProblemText(f, errCodeFn()) }).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
		})
	})
}

func buildElicitationTextInput(p theme.Palette, st *stateext.ElicitationState, sig *elicitSignals, cardFocus *ui.Signal[string], f content.FormField, invalidFn func() bool) {
	valSig := ui.NewSignal(st.TextDrafts[f.Name])
	ui.Watch(sig.rev.Get, func(_, _ uint64) {
		valSig.Set(st.TextDrafts[f.Name])
	})
	handlePtr := st.HandleFor(f.Name)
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

	ui.Row().Key("ext-elicit-box-"+f.Name).Style(
		s.Width(s.Fill), s.Height(theme.HeightDefault), s.Padding(0, theme.Space8),
		s.Radius(p.RBtn), s.Background(p.Input), s.Align(s.Center),
		s.BorderWidth(1), s.BorderColor(p.Line),
		s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
		s.FocusWithin(s.BorderColor(p.Accent.Alpha(0.55))),
		s.When(invalidFn, s.BorderColor(p.Danger)),
		theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
	).Children(func() {
		inStyle := []s.Attr{s.PlaceholderColor(p.InkFaint), s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)}
		if f.Type == "number" || f.Type == "integer" {
			inStyle = append(inStyle, s.Font("monospace"))
		}
		ui.TextInputBase(valSig).
			Placeholder(placeholder).
			OnChange(func() { st.SetTextDraft(f.Name, valSig.Peek()) }).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					st.BlurField()
					cardFocus.Set("")
					sig.focus.Set("")
					return true
				}
				return false
			}).
			Key("ext-elicit-in-"+f.Name).
			Ref(handlePtr).
			FocusBind(cardFocus, focusTag).
			Label(f.Label).
			Style(inStyle...).
			Disabled(st.Submitting).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func buildOtherSessionElicitNotice(p theme.Palette, title, targetSessionID string, queued int, host ElicitationHost, ic Icons) {
	msg := fmt.Sprintf("其他会话有来自「%s」的待补充信息请求", title)
	if queued > 0 {
		msg = fmt.Sprintf("%s（另有 %d 条排队）", msg, queued)
	}
	ui.Row().Key("ext-elicit-other-session").Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
		ui.Icon(ic.Connectors).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent), s.NoShrink(true))
		ui.Text(msg).Style(s.FontSize(theme.FontSmall), s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if host.OnSwitchSession != nil && strings.TrimSpace(targetSessionID) != "" {
			action.Button(p, action.ButtonSpec{
				Key: "ext-elicit-goto-session", Label: "前往处理", Tone: action.ToneOutline, Size: action.SizeSM,
				OnClick: func() { host.OnSwitchSession(targetSessionID) },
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
