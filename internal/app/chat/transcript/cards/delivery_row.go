// delivery_row.go 实现关联会话投递行的插件扩展派发、通用降级行与对话流插件工具卡片派发入口。
package cards

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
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
	if a == nil || c == nil || a.AgentRuntime.Plugins == nil {
		return false
	}
	cc := a.AgentRuntime.Plugins.FindToolCardContributor(req)
	if cc == nil {
		return false
	}
	cc.BuildToolCard(c, p, m, req)
	return true
}

// BuildDeliveryRow 渲染关联会话投递/汇报行：优先委托匹配的 ChatCardContributor 自绘，
// 未命中插件时回落为通用的「来自关联会话 · 标题」折叠行与跳转按钮。
func BuildDeliveryRow(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages, spec DeliveryRowSpec) {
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
	if a != nil && a.AgentRuntime.Plugins != nil {
		if cc := a.AgentRuntime.Plugins.FindDeliveryRowContributor(req); cc != nil {
			cc.BuildDeliveryRow(c, p, m, req)
			return
		}
	}

	buildFallbackDeliveryRow(a, c, p, spec)
}

func resolveDeliveryTitle(a *state.App, spec DeliveryRowSpec) string {
	if t := strings.TrimSpace(spec.Title); t != "" {
		return t
	}
	if s := strings.TrimSpace(spec.Summary); s != "" {
		return s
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

func buildFallbackDeliveryRow(a *state.App, c *ui.Context, p theme.Palette, spec DeliveryRowSpec) {
	en := isEnglishUI(c)
	title := resolveDeliveryTitle(a, spec)
	headline := "来自关联会话"
	openTip := "打开关联会话"
	if en {
		headline = "From linked session"
		openTip = "Open linked session"
	}
	if title != "" {
		headline += " · " + title
	}

	targetID := strings.TrimSpace(spec.SourceSession)
	if targetID == "" {
		targetID = strings.TrimSpace(spec.TargetSession)
	}
	var onJump func()
	if targetID != "" {
		if spec.OnOpenSource != nil {
			onJump = func() { spec.OnOpenSource(targetID) }
		} else if a != nil && a.Bus.OpenSession != nil {
			onJump = func() { a.Bus.OpenSession(targetID) }
		}
	}

	rowKey := strings.TrimSpace(spec.Key)
	if rowKey == "" {
		rowKey = "delivery-row-" + spec.SessionID + "-" + targetID + "-" + spec.ToolCallID
	}
	bodyText := strings.TrimSpace(spec.Body)
	hasBody := bodyText != ""
	reduced := spec.Reduced || p.Reduced

	card := ui.Column(c.Key(rowKey)).FillWidth().Radius(p.RCard).
		Background(p.Card).Border(1, p.LineSoft).Clip()
	open := ui.Local(card, "open", func() bool { return spec.DefaultOpen })

	card.Children(func() {
		ui.Row(c.Key(rowKey+"-hdr")).FillWidth().MinHeight(32).Padding(0, 6, 0, 4).
			AlignItems(ui.Center).Gap(4).Children(func() {
			toggle := ui.ButtonBase(c.Key(rowKey+"-toggle")).Grow(1).MinWidth(0).MinHeight(30).
				Padding(4, 6).Radius(p.RSM).AlignItems(ui.Center).
				Label(headline).Expanded(*open).Disabled(!hasBody).DimDisabled(false)
			if hasBody {
				toggle.Cursor(ui.CursorPointer)
			}
			hot := hasBody && (toggle.Hovered() || toggle.Focused())
			bg := ui.Transparent
			if hasBody && toggle.Pressed() {
				bg = p.Elevated
			} else if hot {
				bg = p.CardHover
			}
			p.Hover(toggle.Background(bg))

			chevTarget := p.InkFaint
			if hot || *open {
				chevTarget = p.InkMuted
			}
			chevCol := p.AnimateColor(toggle, "deliv-chev-col", chevTarget, ui.Animation{
				Duration:  collabChevronAnimDur,
				Ease:      theme.EasePlumeOut,
				NonMotion: true,
			})
			dotCol := collabStatusColor(spec.Status, p)

			toggle.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					if hasBody {
						deg := float32(0)
						if *open {
							deg = 90
						}
						chev := ui.Icon(c.Key(rowKey+"-chev"), icons.Chevron).Size(12, 12).TextColor(chevCol).Shrink(0)
						theme.AnimatePoseOrInstant(chev, ui.Pose{Rotate: deg}, ui.Animation{
							Duration: collabChevronAnimDur,
							Ease:     theme.EasePlumeOut,
						}, reduced)
					}
					ui.Box(c).Size(6, 6).Radius(3).Background(dotCol).Shrink(0)
					ui.Text(c, headline).FontSize(12.5).FontWeight(500).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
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
					Size:       22,
					IconSize:   12.5,
					Radius:     p.RSM,
					ShrinkZero: true,
					OnClick:    onJump,
				})
			}
		})

		if hasBody {
			display.Collapse(c, rowKey+"-body", *open, reduced, func() {
				ui.Column(c.Key(rowKey+"-body-inner")).FillWidth().
					Padding(8, 12, 10, 24).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
					ui.Text(c, bodyText).FontSize(12.5).LineHeight(1.5).TextColor(p.InkMuted).Selectable()
				})
			})
		}
	})
}

func activePopoutPane(a *state.App) *state.ChatPane {
	if a != nil && a.RenderPopout != nil {
		return a.RenderPopout.EnsurePane()
	}
	return nil
}

func focusMainFromPopoutPane(a *state.App, popoutPane *state.ChatPane) {
	if a == nil || popoutPane == nil {
		return
	}
	if a.Update != nil {
		a.Update(func() {})
	}
	if a.FocusMainWindow != nil {
		a.FocusMainWindow()
	}
}

func markConfirmTargetForPane(a *state.App, popoutPane *state.ChatPane, sessionID string) {
	if a == nil {
		return
	}
	if popoutPane != nil {
		a.SetConfirmTarget(popoutPane.ID, sessionID)
		return
	}
	a.SetConfirmTarget("", sessionID)
}
