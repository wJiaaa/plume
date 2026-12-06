// delivery_row.go 实现关联会话投递行的插件扩展派发、对齐 Electron DeliveryRow 的无框过程行与对话流插件工具卡片派发入口。
package cards

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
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
func TryBuildPluginToolCard(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) bool {
	if a == nil || c == nil || (a.RT == nil || a.RT.Plugins == nil) {
		return false
	}
	cc := a.RT.Plugins.FindToolCardContributor(req)
	if cc == nil {
		return false
	}
	cc.BuildToolCard(c, p, m, req)
	return true
}

// BuildDeliveryRow 渲染关联会话投递/汇报行：优先委托匹配的 ChatCardContributor 自绘，
// 未命中插件时回落为对齐 Electron DefaultDelivery 的无框过程行与右侧跳转按钮。
func BuildDeliveryRow(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages, spec DeliveryRowSpec) {
	if c == nil {
		return
	}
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
	if a != nil && a.RT != nil && a.RT.Plugins != nil {
		if cc := a.RT.Plugins.FindDeliveryRowContributor(req); cc != nil {
			cc.BuildDeliveryRow(c, p, m, req)
			return
		}
	}

	buildFallbackDeliveryRow(a, h.orEmpty(), c, p, spec)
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

func buildFallbackDeliveryRow(a *state.App, h *Host, c *ui.Context, p theme.Palette, spec DeliveryRowSpec) {
	en := isEnglishUI(c)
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

	wrap := ui.Column(c.Key(rowKey)).FillWidth()
	open := ui.Local(wrap, "open", func() bool { return spec.DefaultOpen })

	wrap.Children(func() {
		ui.Row(c.Key(rowKey + "-hdr")).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
			AlignItems(ui.Center).Gap(4).Children(func() {
			toggle := ui.ButtonBase(c.Key(rowKey + "-toggle")).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
				Padding(0).Radius(p.RSM).AlignItems(ui.Center).
				Label(ariaLabel).Expanded(*open).Disabled(!hasBody).DimDisabled(false)
			if hasBody {
				toggle.Cursor(ui.CursorPointer)
			}
			hot := hasBody && (toggle.Hovered() || toggle.Focused())
			fg := anim.ChevronHoverColor(p, toggle, "deliv-flow-fg", hot, p.InkFaint, p.InkMuted)
			p.Hover(toggle)

			leadIcon := icons.Inbox
			leadCol := fg
			if failed {
				leadIcon = icons.CircleAlert
				leadCol = p.Danger
			} else if targetID != "" {
				leadIcon = icons.SquarePen
			}

			toggle.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).MaxWidthPercent(100).Children(func() {
					ui.Icon(c, leadIcon).Size(13, 13).TextColor(leadCol).Shrink(0)
					if targetID != "" {
						prefixCol := p.InkMuted
						if *open {
							prefixCol = p.Ink
						}
						spans := []ui.Span{{Text: fromPrefix, Size: 13, Color: prefixCol}}
						if title != "" {
							spans = append(spans, ui.Span{Text: " " + title, Size: 13, Color: p.Ink})
						}
						ui.RichText(c, spans...).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					} else {
						ui.Text(c, title).FontSize(13).TextColor(fg).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					}
					if outcomeText != "" {
						outCol := fg
						if failed {
							outCol = p.Danger
						}
						ui.Text(c, outcomeText).FontSize(13).TextColor(outCol).Margin(0, 0, 0, 2).SingleLine().Shrink(0)
					}
					if hasBody {
						deg := float32(0)
						if *open {
							deg = 90
						}
						chev := ui.Icon(c.Key(rowKey+"-chev"), icons.Chevron).Size(12, 12).TextColor(fg.Alpha(0.80)).Shrink(0)
						theme.AnimatePoseOrInstant(chev, ui.Pose{Rotate: deg}, ui.Animation{
							Duration: collabChevronAnimDur,
							Ease:     theme.EasePlumeOut,
						}, reduced)
					}
				})
			})
			if hasBody {
				toggle.OnClick(func() { *open = !*open })
			}

			if onJump != nil {
				action.IconButton(c, p, action.IconSpec{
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
			display.Collapse(c, rowKey+"-body", *open, reduced, func() {
				ui.Box(c.Key(rowKey+"-body-inner")).FillWidth().
					Margin(6, 0, 0, 0).BorderWidth(0, 0, 0, 2).BorderColor(p.Line).
					Padding(0, 0, 0, 12).Children(func() {
					if h.BuildMarkdown != nil {
						docDir := ""
						if a != nil {
							docDir = a.SessionCWD(spec.SessionID)
						}
						h.BuildMarkdown(c, rowKey+"-md", bodyText, docDir, p)
						return
					}
					ui.Text(c, bodyText).FontSize(13).LineHeight(1.5).TextColor(p.InkMuted).Selectable()
				})
			})
		}
	})
}
