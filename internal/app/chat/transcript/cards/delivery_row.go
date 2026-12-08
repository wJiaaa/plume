// delivery_row.go 实现关联会话投递行的插件扩展派发、对齐 Electron DeliveryRow 的无框过程行与对话流插件工具卡片派发入口。
package cards

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DeliveryRowSpec 描述对话流中关联会话投递/汇报行的纯值上下文、展示信息与跳转回调。
type DeliveryRowSpec struct {
	Key           string
	PaneID        string
	SessionID     string
	MessageSeq    int
	DeliveryKind  string
	SourceSession string
	TargetSession string
	ToolCallID    string
	Title         string
	Status        string
	Summary       string
	Body          string
	Details       json.RawMessage
	Width         float32
	DefaultOpen   bool
	Reduced       bool
	OnOpenSource  func(sessionID string)
}

// TryBuildPluginToolCard 查询已启用 ChatCardContributor 是否声明接管目标工具调用卡片；
// 命中时交由插件自绘并返回 true，未命中返回 false 由宿主回落默认工具组渲染。
func TryBuildPluginToolCard(a *state.App, p theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) bool {
	if a == nil || a.RT == nil || a.RT.Plugins == nil {
		return false
	}
	cc := a.RT.Plugins.FindToolCardContributor(req)
	if cc == nil {
		return false
	}
	cc.BuildToolCard(p, m, req)
	return true
}

// BuildDeliveryRow 渲染关联会话投递/汇报行：优先委托匹配的 ChatCardContributor 自绘，
// 未命中插件时回落为对齐 Electron DefaultDelivery 的无框过程行与右侧跳转按钮。
func BuildDeliveryRow(a *state.App, h *Host, p theme.Palette, m locales.Messages, spec DeliveryRowSpec) {
	summary := strings.TrimSpace(spec.Summary)
	if summary == "" {
		summary = strings.TrimSpace(spec.Title)
	}
	req := stateplugins.DeliveryRowReq{
		PaneID:        spec.PaneID,
		SessionID:     spec.SessionID,
		MessageSeq:    spec.MessageSeq,
		DeliveryKind:  spec.DeliveryKind,
		SourceSession: spec.SourceSession,
		TargetSession: spec.TargetSession,
		ToolCallID:    spec.ToolCallID,
		Status:        spec.Status,
		Summary:       summary,
		Body:          spec.Body,
		Details:       spec.Details,
		Width:         spec.Width,
	}
	render := func() {
		if a != nil && a.RT != nil && a.RT.Plugins != nil {
			if cc := a.RT.Plugins.FindDeliveryRowContributor(req); cc != nil {
				cc.BuildDeliveryRow(p, m, req)
				return
			}
		}
		buildFallbackDeliveryRow(a, h.orEmpty(), p, spec)
	}
	if a != nil {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainPlugins)
			render()
		})
		return
	}
	render()
}

func deliveryOutcomeLabel(status string, en bool) (label string, failed bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "failed", "error":
		if en {
			return "Failed", true
		}
		return "失败", true
	case "aborted", "stopped", "cancelled", "canceled", "incomplete":
		if en {
			return "Incomplete", false
		}
		return "未完成", false
	}
	return "", false
}

func resolveDeliveryTitle(a *state.App, spec DeliveryRowSpec) string {
	for _, cand := range []string{spec.Title, spec.Summary} {
		if t := strings.TrimSpace(cand); t != "" {
			return t
		}
	}
	targetID := strings.TrimSpace(spec.SourceSession)
	if targetID == "" {
		targetID = strings.TrimSpace(spec.TargetSession)
	}
	if a != nil && targetID != "" {
		if sum, ok := a.FindSession(targetID); ok && strings.TrimSpace(sum.Title) != "" {
			return strings.TrimSpace(sum.Title)
		}
	}
	return targetID
}

func buildFallbackDeliveryRow(a *state.App, h *Host, p theme.Palette, spec DeliveryRowSpec) {
	en := isEnglishUI()
	title, fromPrefix, openTip := resolveDeliveryTitle(a, spec), "来自关联会话", "打开关联会话"
	if en {
		fromPrefix, openTip = "From linked session", "Open linked session"
	}
	targetID := strings.TrimSpace(spec.SourceSession)
	if targetID == "" {
		targetID = strings.TrimSpace(spec.TargetSession)
	}
	var onJump func()
	if targetID != "" && spec.OnOpenSource != nil {
		onJump = func() { spec.OnOpenSource(targetID) }
	} else if targetID != "" && h.OpenSession != nil {
		onJump = func() { h.OpenSession(targetID) }
	}
	rowKey := strings.TrimSpace(spec.Key)
	if rowKey == "" {
		rowKey = "delivery-row-" + spec.SessionID + "-" + targetID + "-" + spec.ToolCallID
	}
	bodyText := strings.TrimSpace(spec.Body)
	hasBody, reduced := bodyText != "", spec.Reduced || p.Reduced
	outcomeText, failed := deliveryOutcomeLabel(spec.Status, en)
	ariaLabel := title
	if targetID != "" {
		ariaLabel = fromPrefix
		if title != "" {
			ariaLabel = fromPrefix + " " + title
		}
	}

	openSig := ui.NewSignal(spec.DefaultOpen)
	hotSig := ui.NewSignal(false)
	palSig := ui.NewSignal(p)
	fgAnim := anim.ChevronHoverColor(palSig, hotSig, func(pal theme.Palette) s.Color { return pal.InkFaint }, func(pal theme.Palette) s.Color { return pal.InkMuted })
	chevDeg := anim.AnimateToOrJump(func() float32 {
		if openSig.Get() {
			return 90
		}
		return 0
	}, ui.Animation{Duration: collabChevronAnimDur, Ease: theme.EasePlumeOut}, func() bool { return reduced })

	leadIcon := icons.Inbox
	if failed {
		leadIcon = icons.CircleAlert
	} else if targetID != "" {
		leadIcon = icons.SquarePen
	}

	ui.Column().Key(rowKey).Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Key(rowKey+"-hdr").Style(
			s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24), s.Align(s.Center), s.Gap(4),
		).Children(func() {
			attrs := []s.Attr{
				s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.Height(24),
				s.Padding(0), s.Radius(p.RSM), s.Align(s.Center), theme.HoverAttr(p.Animating),
			}
			if hasBody {
				attrs = append(attrs, s.Cursor(s.CursorPointer))
			}
			toggle := ui.ButtonBase().Key(rowKey + "-toggle").Style(attrs...).
				Label(ariaLabel).Expanded(openSig).Disabled(!hasBody).DimDisabled(false)
			if hasBody {
				var hovered, focused bool
				syncHot := func() { hotSig.Set(hovered || focused) }
				toggle.OnHover(func(in bool) { hovered = in; syncHot() })
				toggle.OnFocus(func(in bool) { focused = in; syncHot() })
				toggle.OnClick(func() { openSig.Set(!openSig.Peek()) })
			}

			toggle.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MaxWidth(s.Percent(100))).Children(func() {
					leadColAttr := s.TextColor(fgAnim.Get)
					if failed {
						leadColAttr = s.TextColor(p.Danger)
					}
					ui.Icon(leadIcon).Style(s.Width(13), s.Height(13), leadColAttr, s.Shrink(0))
					if targetID != "" {
						ui.RichText(func() {
							ui.Spans(func() []ui.Span {
								prefixCol := p.InkMuted
								if openSig.Get() {
									prefixCol = p.Ink
								}
								spans := []ui.Span{{Text: fromPrefix, Style: s.Of(s.FontSize(13), s.TextColor(prefixCol))}}
								if title != "" {
									spans = append(spans, ui.Span{Text: " " + title, Style: s.Of(s.FontSize(13), s.TextColor(p.Ink))})
								}
								return spans
							})
						}).Style(s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
					} else {
						ui.Text(title).Style(
							s.FontSize(13), s.TextColor(fgAnim.Get), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)
					}
					if outcomeText != "" {
						outColAttr := s.TextColor(fgAnim.Get)
						if failed {
							outColAttr = s.TextColor(p.Danger)
						}
						ui.Text(outcomeText).Style(
							s.FontSize(13), outColAttr, s.Margin(0, 0, 0, 2), s.SingleLine(true), s.Shrink(0),
						)
					}
					if hasBody {
						ui.Icon(icons.Chevron).Key(rowKey+"-chev").Style(
							s.Width(12), s.Height(12), s.Shrink(0),
							s.TextColor(func() s.Color { return fgAnim.Get().Alpha(0.80) }),
							ui.LivePose(func() s.Transform { return s.Transform{Rotate: chevDeg.Get()} }),
						)
					}
				})
			})

			if onJump != nil {
				action.IconButton(p, action.IconSpec{
					Key:        rowKey + "-jump",
					Icon:       icons.ArrowUpRight,
					Label:      openTip,
					Tooltip:    openTip,
					Size:       20,
					IconSize:   12,
					Radius:     p.RSM,
					ShrinkZero: true,
					OnClick:    onJump,
				})
			}
		})

		if hasBody {
			display.Collapse(rowKey+"-body", openSig, reduced, func() {
				ui.Box().Key(rowKey+"-body-inner").Style(
					s.Width(s.Fill), s.Margin(6, 0, 0, 0),
					s.BorderWidth(0, 0, 0, 2), s.BorderColor(p.Line), s.Padding(0, 0, 0, 12),
				).Children(func() {
					if h.BuildMarkdown != nil {
						docDir := ""
						if a != nil {
							docDir = a.SessionCWD(spec.SessionID)
						}
						h.BuildMarkdown(rowKey+"-md", bodyText, docDir, p)
						return
					}
					ui.Text(bodyText).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(p.InkMuted)).Selectable()
				})
			})
		}
	})
}
