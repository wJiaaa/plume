// cards.go 实现 plume.sessions 的 ChatCardContributor，渲染发信回执状态行 SentRow（五态实时追踪 + ArrowUpRight 跳转目标会话）。
package sessions

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	sessionsdomain "plume/internal/plugin/builtin/collab/sessions"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const sentRowChevronAnimDur = 150 * time.Millisecond

// SentStatus 表示 SentRow 发信回执状态行面向用户的五档实时状态。
type SentStatus string

const (
	SentQueued      SentStatus = "queued"
	SentHeld        SentStatus = "held"
	SentDelivered   SentStatus = "delivered"
	SentReplied     SentStatus = "replied"
	SentUndelivered SentStatus = "undelivered"
)

// MatchToolCard 声明在插件启用时接管 send_message 工具调用卡片的原生 SentRow 渲染。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p.enabled.Load() && req.ToolName == sessionsdomain.ToolSendMessage
}

// MatchDeliveryRow 保持收件方来信行交由宿主通用 PeerLetterRow 渲染，不接管投递行。
func (p *Plugin) MatchDeliveryRow(_ stateplugins.DeliveryRowReq) bool {
	return false
}

// BuildDeliveryRow 是未匹配投递行时的空实现。
func (p *Plugin) BuildDeliveryRow(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

// ResolveSentStatus 结合实时 LetterLedger 回执与工具调用状态解析 SentRow 的五态与附加原因。
func ResolveSentStatus(req stateplugins.ToolCardReq, receipt *delivery.LetterReceipt, det sessionsdomain.SendMessageDetails) (SentStatus, string) {
	if receipt != nil {
		return mapFateToSentStatus(receipt.Fate), strings.TrimSpace(receipt.Reason)
	}
	if req.IsError {
		reason := strings.TrimSpace(req.Result)
		if reason == "" {
			reason = strings.TrimSpace(req.Summary)
		}
		return SentUndelivered, reason
	}
	if det.Fate != "" {
		return mapFateToSentStatus(det.Fate), strings.TrimSpace(det.Reason)
	}
	if req.Pending || !req.Done {
		return SentQueued, ""
	}
	return SentQueued, ""
}

func mapFateToSentStatus(fate delivery.LetterFate) SentStatus {
	switch fate {
	case delivery.LetterReplied:
		return SentReplied
	case delivery.LetterRead:
		return SentDelivered
	case delivery.LetterHeld:
		return SentHeld
	case delivery.LetterDropped, delivery.LetterClosed:
		return SentUndelivered
	default:
		return SentQueued
	}
}

// BuildToolCard 渲染发信回执状态行 SentRow：
// 实时读取 LetterLedger 显示「排队中 / 等对方开口 / 已送达 / 已回复 / 未送达」，行尾提供 ArrowUpRight 跳转目标会话。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if c == nil || !p.enabled.Load() {
		return
	}
	msg := messagesFor(c, m)
	det, inputTo, inputBody := parseSendMessageCardData(req)

	var receipt *delivery.LetterReceipt
	if ledger := p.ledger(); ledger != nil && det.LetterID != "" {
		if r, ok := ledger.Get(det.LetterID); ok {
			receipt = &r
		}
	}

	status, reason := ResolveSentStatus(req, receipt, det)
	statusText, statusTone := sentStatusAppearance(status, msg)

	targetID := strings.TrimSpace(det.ToSession)
	if targetID == "" && receipt != nil {
		targetID = strings.TrimSpace(receipt.Letter.ToSessionID)
	}
	targetLabel := p.resolveTargetLabel(targetID, det.ToLabel, inputTo, msg.TargetFallback)

	bodyText := strings.TrimSpace(inputBody)
	if bodyText == "" && receipt != nil {
		bodyText = strings.TrimSpace(receipt.Letter.Text)
	}
	if bodyText == "" {
		bodyText = strings.TrimSpace(det.Preview)
	}
	preview := strings.TrimSpace(det.Preview)
	if preview == "" {
		preview = firstNonEmptyLine(bodyText)
	}
	reasonDisplay := msg.reasonLabel(reason)
	hasExpandable := bodyText != "" || reasonDisplay != ""

	headline := msg.SentToPrefix + targetLabel
	rowKey := "sent-row-" + req.CallID
	if strings.TrimSpace(req.CallID) == "" {
		rowKey = "sent-row-" + det.LetterID + "-" + targetID
	}
	if req.PaneID != "" {
		rowKey = req.PaneID + ":" + rowKey
	}

	reduced := pal.Reduced
	if p.app != nil {
		reduced = reduced || p.app.ReduceMotion(c)
	}

	card := ui.Column(c.Key(rowKey)).FillWidth().Radius(pal.RCard).
		Background(pal.Card).Border(1, pal.LineSoft).Clip()
	open := ui.Local(card, "open", func() bool { return false })

	card.Children(func() {
		ui.Row(c.Key(rowKey+"-hdr")).FillWidth().MinHeight(32).Padding(0, theme.Space6, 0, theme.Space4).
			AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
			toggle := ui.ButtonBase(c.Key(rowKey+"-toggle")).Grow(1).MinWidth(0).MinHeight(theme.HeightDefault).
				Padding(theme.Space4, theme.Space6).Radius(pal.RSM).AlignItems(ui.Center).
				Label(headline).Expanded(*open).Disabled(!hasExpandable).DimDisabled(false)
			if hasExpandable {
				toggle.Cursor(ui.CursorPointer)
			}
			hot := hasExpandable && (toggle.Hovered() || toggle.Focused())
			bg := ui.Transparent
			if hasExpandable && toggle.Pressed() {
				bg = pal.Elevated
			} else if hot {
				bg = pal.CardHover
			}
			pal.Hover(toggle.Background(bg))

			chevTarget := pal.InkFaint
			if hot || *open {
				chevTarget = pal.InkMuted
			}
			chevCol := pal.AnimateColor(toggle, "sent-chev-col", chevTarget, ui.Animation{
				Duration:  sentRowChevronAnimDur,
				Ease:      theme.EasePlumeOut,
				NonMotion: true,
			})

			toggle.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					if hasExpandable {
						deg := float32(0)
						if *open {
							deg = 90
						}
						chev := ui.Icon(c.Key(rowKey+"-chev"), icons.Chevron).Size(12, 12).TextColor(chevCol).Shrink(0)
						theme.AnimatePoseOrInstant(chev, ui.Pose{Rotate: deg}, ui.Animation{
							Duration: sentRowChevronAnimDur,
							Ease:     theme.EasePlumeOut,
						}, reduced)
					}
					ui.Icon(c, icons.Send).Size(12.5, 12.5).TextColor(pal.InkMuted).Shrink(0)
					ui.Text(c, headline).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine().Shrink(0)
					if !*open && preview != "" {
						ui.Text(c, preview).FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
					} else {
						ui.Spacer(c).MinWidth(theme.Space4)
					}
					display.Badge(c, pal, display.BadgeSpec{
						Key:      rowKey + "-status",
						Text:     statusText,
						Tone:     statusTone,
						Dot:      true,
						FontSize: theme.FontMicro,
					})
				})
			})
			if hasExpandable {
				toggle.OnClick(func() { *open = !*open })
			}

			if targetID != "" {
				jumpID := targetID
				action.IconButton(c, pal, action.IconSpec{
					Key:        rowKey + "-jump",
					Icon:       icons.ArrowUpRight,
					Label:      msg.OpenTargetSession,
					Tooltip:    msg.OpenTargetSession,
					Size:       theme.HeightXS,
					IconSize:   12.5,
					Radius:     pal.RSM,
					ShrinkZero: true,
					OnClick:    func() { p.openTargetSession(jumpID) },
				})
			}
		})

		if hasExpandable {
			display.Collapse(c, rowKey+"-body", *open, reduced, func() {
				ui.Column(c.Key(rowKey+"-body-inner")).FillWidth().Gap(theme.Space6).
					Padding(theme.Space8, theme.Space12, theme.Space10, theme.Space24).
					BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
					if bodyText != "" {
						ui.Text(c, bodyText).FontSize(theme.FontSmall).LineHeight(1.5).TextColor(pal.Ink).Selectable()
					}
					if reasonDisplay != "" {
						noteCol := pal.InkMuted
						if status == SentHeld {
							noteCol = pal.Warning
						} else if status == SentUndelivered {
							noteCol = pal.Danger
						}
						ui.Text(c, reasonDisplay).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(noteCol)
					}
				})
			})
		}
	})
}

func (p *Plugin) resolveTargetLabel(targetID, detLabel, inputTo, fallback string) string {
	if targetID != "" && p.app != nil {
		if sum, ok := p.app.FindSession(targetID); ok {
			if label := sessionsdomain.SessionLabel(sum); label != "" {
				return label
			}
		}
	}
	if s := strings.TrimSpace(detLabel); s != "" {
		return s
	}
	if s := strings.TrimSpace(inputTo); s != "" {
		return s
	}
	if targetID != "" {
		return targetID
	}
	return fallback
}

func parseSendMessageCardData(req stateplugins.ToolCardReq) (det sessionsdomain.SendMessageDetails, inputTo, inputBody string) {
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &det)
	}
	if len(req.Input) > 0 {
		var in struct {
			To      string `json:"to"`
			Message string `json:"message"`
		}
		if json.Unmarshal(req.Input, &in) == nil {
			inputTo = strings.TrimSpace(in.To)
			inputBody = strings.TrimSpace(in.Message)
		}
	}
	return det, inputTo, inputBody
}

func sentStatusAppearance(status SentStatus, msg uiMessages) (string, display.BadgeTone) {
	switch status {
	case SentQueued:
		return msg.StateQueued, display.BadgeInfo
	case SentHeld:
		return msg.StateHeld, display.BadgeWarning
	case SentDelivered:
		return msg.StateDelivered, display.BadgeSuccess
	case SentReplied:
		return msg.StateReplied, display.BadgeSuccess
	default:
		return msg.StateUndelivered, display.BadgeDanger
	}
}

func firstNonEmptyLine(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
