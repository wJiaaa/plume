// card.go 实现 plume.review 的 ChatCardContributor，在对话流中渲染 ReviewBriefCard 并经 Bus.OpenFilePreview 预览 intent.md。
package review

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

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
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if c == nil {
		return
	}
	t := textForUI(c, m)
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

	ui.Column(c.Key(cardKey)).FillWidth().Radius(pal.RCard).
		Background(pal.Card).Border(1, pal.LineSoft).Clip().Children(func() {
		// 1. 头部行：图标 + 标题 + 状态/文件数/计划标签 + 预览按钮。
		ui.Row(c.Key(cardKey+"-hdr")).FillWidth().Padding(theme.Space8, theme.Space12).
			AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Box(c).Size(24, 24).Radius(pal.RSM).Background(pal.Elevated).Border(1, pal.LineSoft).
				Center().Shrink(0).Children(func() {
				ui.Icon(c, leadIcon).Size(13.5, 13.5).TextColor(iconCol)
			})

			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
				ui.Text(c, t.BriefTitle).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine()
				display.Badge(c, pal, display.BadgeSpec{
					Key:  cardKey + "-status",
					Text: statusLabel,
					Tone: statusTone,
					Dot:  true,
				})
				if det.FileCount > 0 {
					display.Badge(c, pal, display.BadgeSpec{
						Key:  cardKey + "-files-cnt",
						Text: fileCountLabel(t, det.FileCount),
						Tone: display.BadgeNeutral,
					})
				}
				if det.HasApprovedPlan {
					display.Badge(c, pal, display.BadgeSpec{
						Key:  cardKey + "-plan",
						Text: t.BriefPlanBadge,
						Tone: display.BadgeInfo,
					})
				}
			})

			if canPreview {
				intentPath := det.Path
				action.Button(c, pal, action.ButtonSpec{
					Key:     cardKey + "-preview",
					Label:   t.PreviewIntentBtn,
					Tooltip: t.PreviewIntentTip,
					Icon:    icons.Eye,
					Tone:    action.ToneOutline,
					Size:    action.SizeSM,
					OnClick: func() {
						p.openIntentPreview(c, intentPath)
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
				ui.Column(c.Key(cardKey+"-err")).FillWidth().Padding(theme.Space8, theme.Space12).
					BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
					ui.Text(c, errText).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.Danger)
				})
			}
			return
		}

		hasBody := det.Background != "" || det.Focus != "" || len(det.Files) > 0 || canPreview
		if !hasBody {
			return
		}
		ui.Column(c.Key(cardKey+"-body")).FillWidth().Padding(theme.Space8, theme.Space12).Gap(theme.Space8).
			BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			if det.Background != "" {
				buildBriefFieldRow(c, pal, cardKey+"-bg", t.BriefBackground, clipRunes(det.Background, briefCardMaxBgRunes))
			}
			if det.Focus != "" {
				buildBriefFieldRow(c, pal, cardKey+"-focus", t.BriefFocus, clipRunes(det.Focus, briefCardMaxFocusRunes))
			}
			if len(det.Files) > 0 {
				buildBriefFilesRow(c, pal, cardKey+"-files", t.BriefFiles, det.Files)
			}
			if canPreview {
				intentPath := det.Path
				relLabel := det.RelPath
				if strings.TrimSpace(relLabel) == "" {
					relLabel = reviewdomain.IntentRelPath
				}
				link := ui.ButtonBase(c.Key(cardKey+"-path-link")).FillWidth().Padding(theme.Space4, theme.Space6).
					Radius(pal.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(relLabel)
				bg := ui.Transparent
				if link.Pressed() {
					bg = pal.Elevated
				} else if link.Hovered() || link.Focused() {
					bg = pal.CardHover
				}
				pal.Hover(link.Background(bg))
				link.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
						ui.Icon(c, icons.FileText).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
						ui.Text(c, relLabel).Font("monospace").FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
						ui.Icon(c, icons.ArrowUpRight).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
					})
				})
				link.OnClick(func() {
					p.openIntentPreview(c, intentPath)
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
func (p *Plugin) BuildDeliveryRow(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

func (p *Plugin) openIntentPreview(c *ui.Context, intentPath string) {
	clean := filepath.FromSlash(strings.TrimSpace(intentPath))
	if clean == "" || p.app == nil || p.shellHost.OpenFilePreview == nil {
		return
	}
	p.shellHost.OpenFilePreview(c, clean)
}

func briefCardVisualState(t uiText, pal theme.Palette, req stateplugins.ToolCardReq) (string, display.BadgeTone, *ui.SVG, ui.Color) {
	if req.IsError {
		return t.BriefFailed, display.BadgeDanger, icons.CircleAlert, pal.Danger
	}
	if req.Pending && !req.Done {
		return t.BriefPending, display.BadgeInfo, icons.FileSearch, pal.Accent
	}
	return t.BriefReady, display.BadgeSuccess, icons.FileSearch, pal.InkMuted
}

func buildBriefFieldRow(c *ui.Context, pal theme.Palette, key, label, value string) {
	ui.Column(c.Key(key)).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Text(c, label).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkFaint)
		ui.Text(c, value).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.Ink)
	})
}

func buildBriefFilesRow(c *ui.Context, pal theme.Palette, key, label string, files []string) {
	shown := files
	overflow := 0
	if len(shown) > briefCardMaxFilesShown {
		overflow = len(shown) - briefCardMaxFilesShown
		shown = shown[:briefCardMaxFilesShown]
	}
	ui.Column(c.Key(key)).FillWidth().Gap(theme.Space4).Children(func() {
		ui.Text(c, label).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkFaint)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Wrap().Children(func() {
			for idx, f := range shown {
				ui.Box(c.Key(fmt.Sprintf("%s-item-%d", key, idx))).Padding(theme.Space2, theme.Space6).
					Radius(pal.RXS).Background(pal.Elevated).Border(1, pal.LineSoft).Shrink(0).Children(func() {
					ui.Text(c, filepath.Base(f)).Font("monospace").FontSize(theme.FontMicro).TextColor(pal.InkMuted).SingleLine()
				})
			}
			if overflow > 0 {
				ui.Box(c.Key(key+"-more")).Padding(theme.Space2, theme.Space6).
					Radius(pal.RXS).Background(pal.Elevated).Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprintf("+%d", overflow)).Font("monospace").FontSize(theme.FontMicro).TextColor(pal.InkFaint).SingleLine()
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
