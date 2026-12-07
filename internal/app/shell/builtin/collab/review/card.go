// card.go 实现 plume.review 的 ChatCardContributor，在对话流中渲染 ReviewBriefCard 并经 Bus.OpenFilePreview 预览 intent.md。
package review

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	reviewdomain "plume/internal/plugin/builtin/collab/review"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	briefCardMaxFilesShown = 4
	briefCardMaxBgRunes    = 220
	briefCardMaxFocusRunes = 180
)

// MatchToolCard 声明接管 review_brief 工具调用的对话流卡片渲染；插件停用时退回宿主默认渲染。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p.enabled.Load() && req.ToolName == reviewdomain.BriefToolName
}

// BuildToolCard 渲染 ReviewBriefCard：展示审阅简报背景、关注点、涉及文件数与已批准计划标签，并支持一键打开右侧预览。
func (p *Plugin) BuildToolCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	t := textForUI(m)
	det := parseBriefDetails(req)
	if det.Path != "" && req.Done && !req.IsError {
		p.recordSessionBrief(req.SessionID, det)
	}

	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	cardKey := "review-brief-card-" + panePfx + strings.TrimSpace(req.CallID)
	if strings.TrimSpace(req.CallID) == "" {
		cardKey = "review-brief-card-" + panePfx + strings.TrimSpace(req.SessionID)
	}

	canPreview := !req.IsError && strings.TrimSpace(det.Path) != ""
	statusLabel, statusTone, leadIcon, iconCol := briefCardVisualState(t, pal, req)

	ui.Column().Key(cardKey).Style(
		s.Width(s.Fill), s.Radius(pal.RCard),
		s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Overflow(s.Clip),
	).Children(func() {
		// 1. 头部行：图标 + 标题 + 状态/文件数/计划标签 + 预览按钮。
		ui.Row().Key(cardKey+"-hdr").Style(
			s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12),
			s.Align(s.Center), s.Gap(theme.Space8),
		).Children(func() {
			ui.Box().Style(
				s.Width(24), s.Height(24), s.Radius(pal.RSM),
				s.Background(pal.Elevated), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Children(func() {
				ui.Icon(leadIcon).Style(s.Width(13.5), s.Height(13.5), s.TextColor(iconCol))
			})

			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
				ui.Text(t.BriefTitle).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(pal.Ink), s.SingleLine(true),
				)
				display.Badge(pal, display.BadgeSpec{
					Key:  cardKey + "-status",
					Text: statusLabel,
					Tone: statusTone,
					Dot:  true,
				})
				if det.FileCount > 0 {
					display.Badge(pal, display.BadgeSpec{
						Key:  cardKey + "-files-cnt",
						Text: fileCountLabel(t, det.FileCount),
						Tone: display.BadgeNeutral,
					})
				}
				if det.HasApprovedPlan {
					display.Badge(pal, display.BadgeSpec{
						Key:  cardKey + "-plan",
						Text: t.BriefPlanBadge,
						Tone: display.BadgeInfo,
					})
				}
			})

			if canPreview {
				intentPath := det.Path
				action.Button(pal, action.ButtonSpec{
					Key:     cardKey + "-preview",
					Label:   t.PreviewIntentBtn,
					Tooltip: t.PreviewIntentTip,
					Icon:    icons.Eye,
					Tone:    action.ToneOutline,
					Size:    action.SizeSM,
					OnClick: func() {
						p.openIntentPreview(intentPath)
					},
				})
			}
		})

		// 2. 正文区：错误提示 或 背景/关注点/文件清单/可点路径脚标。
		if req.IsError {
			errText := strings.TrimSpace(req.Result)
			if errText == "" {
				errText = strings.TrimSpace(req.Summary)
			}
			if errText != "" {
				ui.Column().Key(cardKey+"-err").Style(
					s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12),
					s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
				).Children(func() {
					ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.Danger))
				})
			}
			return
		}

		hasBody := det.Background != "" || det.Focus != "" || len(det.Files) > 0 || canPreview
		if !hasBody {
			return
		}
		ui.Column().Key(cardKey+"-body").Style(
			s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			if det.Background != "" {
				buildBriefFieldRow(pal, cardKey+"-bg", t.BriefBackground, clipRunes(det.Background, briefCardMaxBgRunes))
			}
			if det.Focus != "" {
				buildBriefFieldRow(pal, cardKey+"-focus", t.BriefFocus, clipRunes(det.Focus, briefCardMaxFocusRunes))
			}
			if len(det.Files) > 0 {
				buildBriefFilesRow(pal, cardKey+"-files", t.BriefFiles, det.Files)
			}
			if canPreview {
				intentPath := det.Path
				relLabel := det.RelPath
				if strings.TrimSpace(relLabel) == "" {
					relLabel = reviewdomain.IntentRelPath
				}
				link := ui.ButtonBase().Key(cardKey+"-path-link").Style(
					s.Width(s.Fill), s.Padding(theme.Space4, theme.Space6), s.Radius(pal.RSM),
					s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
					s.Hover(s.Background(pal.CardHover)),
					s.Focused(s.Background(pal.CardHover)),
					s.Pressed(s.Background(pal.Elevated)),
				).Label(relLabel)
				pal.Hover(link).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
						ui.Icon(icons.FileText).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkFaint), s.NoShrink(true))
						ui.Text(relLabel).Style(
							s.Font("monospace"), s.FontSize(theme.FontLabel),
							s.TextColor(pal.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						)
						ui.Icon(icons.ArrowUpRight).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkFaint), s.NoShrink(true))
					})
				})
				link.OnClick(func() {
					p.openIntentPreview(intentPath)
				})
			}
		})
	})
}

// MatchDeliveryRow 代码审阅插件不自定义后台投递行。
func (p *Plugin) MatchDeliveryRow(_ stateplugins.DeliveryRowReq) bool {
	return false
}

// BuildDeliveryRow 代码审阅插件不自定义后台投递行。
func (p *Plugin) BuildDeliveryRow(_ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

func (p *Plugin) openIntentPreview(intentPath string) {
	clean := filepath.FromSlash(strings.TrimSpace(intentPath))
	if clean == "" || p.app == nil || p.shellHost.OpenFilePreview == nil {
		return
	}
	p.shellHost.OpenFilePreview(clean)
}

func briefCardVisualState(t uiText, pal theme.Palette, req stateplugins.ToolCardReq) (string, display.BadgeTone, *ui.SVG, s.Color) {
	if req.IsError {
		return t.BriefFailed, display.BadgeDanger, icons.CircleAlert, pal.Danger
	}
	if req.Pending && !req.Done {
		return t.BriefPending, display.BadgeInfo, icons.FileSearch, pal.Accent
	}
	return t.BriefReady, display.BadgeSuccess, icons.FileSearch, pal.InkMuted
}

func buildBriefFieldRow(pal theme.Palette, key, label, value string) {
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
		ui.Text(label).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkFaint))
		ui.Text(value).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.Ink))
	})
}

func buildBriefFilesRow(pal theme.Palette, key, label string, files []string) {
	shown := files
	overflow := 0
	if len(shown) > briefCardMaxFilesShown {
		overflow = len(shown) - briefCardMaxFilesShown
		shown = shown[:briefCardMaxFilesShown]
	}
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Text(label).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkFaint))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4), s.Wrap(true)).Children(func() {
			for idx, f := range shown {
				ui.Box().Key(fmt.Sprintf("%s-item-%d", key, idx)).Style(
					s.Padding(theme.Space2, theme.Space6), s.Radius(pal.RXS),
					s.Background(pal.Elevated), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.NoShrink(true),
				).Children(func() {
					ui.Text(filepath.Base(f)).Style(
						s.Font("monospace"), s.FontSize(theme.FontMicro),
						s.TextColor(pal.InkMuted), s.SingleLine(true),
					)
				})
			}
			if overflow > 0 {
				ui.Box().Key(key+"-more").Style(
					s.Padding(theme.Space2, theme.Space6), s.Radius(pal.RXS),
					s.Background(pal.Elevated), s.NoShrink(true),
				).Children(func() {
					ui.Text(fmt.Sprintf("+%d", overflow)).Style(
						s.Font("monospace"), s.FontSize(theme.FontMicro),
						s.TextColor(pal.InkFaint), s.SingleLine(true),
					)
				})
			}
		})
	})
}

func parseBriefDetails(req stateplugins.ToolCardReq) reviewdomain.BriefDetails {
	var det reviewdomain.BriefDetails
	if len(req.Details) > 0 && json.Unmarshal(req.Details, &det) == nil {
		if det.FileCount == 0 && len(det.Files) > 0 {
			det.FileCount = len(det.Files)
		}
		if det.RelPath == "" {
			det.RelPath = reviewdomain.IntentRelPath
		}
		return det
	}
	if len(req.Input) > 0 {
		if in, err := reviewdomain.ParseBriefInput(req.Input); err == nil {
			det.Background = in.Background
			det.Decisions = in.Decisions
			det.Implementation = in.Implementation
			det.Files = in.Files
			det.FileCount = len(in.Files)
			det.OutOfScope = in.OutOfScope
			det.Unverified = in.Unverified
			det.Focus = in.Focus
			det.RelPath = reviewdomain.IntentRelPath
		}
	}
	return det
}

func clipRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	r := []rune(trimmed)
	if len(r) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}
