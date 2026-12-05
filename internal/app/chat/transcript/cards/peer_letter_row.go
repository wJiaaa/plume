// peer_letter_row.go 实现对话流内的跨会话来信可折叠行（来自 X、展开全文与行尾来源会话跳转按钮）。
package cards

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const collabChevronAnimDur = 150 * time.Millisecond

// PeerLetterSpec 描述对话流中单条跨会话来信折叠行的元信息、正文内容与来源跳转回调。
type PeerLetterSpec struct {
	Key           string
	FromSessionID string
	FromLabel     string
	Summary       string
	Body          string
	Status        string
	SentAt        time.Time
	DefaultOpen   bool
	Reduced       bool
	OnOpenSource  func(sessionID string)
}

func isEnglishUI(c *ui.Context) bool {
	return c != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Locale())), "en")
}

func firstNonEmptyLine(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func collabStatusColor(status string, p theme.Palette) ui.Color {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "waiting", "held", "approval", "pending":
		return p.Warning
	case "failed", "error", "dropped":
		return p.Danger
	case "done", "completed", "replied", "read":
		return p.Ok
	case "running", "queued":
		return p.Accent
	default:
		return p.InkFaint
	}
}

// BuildPeerLetterRow 渲染可折叠的「来自 X」跨会话来信行，支持展开阅读全文与行尾 ArrowUpRight 跳转来源会话。
func BuildPeerLetterRow(c *ui.Context, p theme.Palette, _ locales.Messages, spec PeerLetterSpec) {
	if c == nil {
		return
	}
	en := isEnglishUI(c)
	fromLabel := strings.TrimSpace(spec.FromLabel)
	if fromLabel == "" {
		fromLabel = strings.TrimSpace(spec.FromSessionID)
	}
	if fromLabel == "" {
		if en {
			fromLabel = "linked session"
		} else {
			fromLabel = "关联会话"
		}
	}
	headline := "来自 " + fromLabel
	openTip := "前往来源会话"
	if en {
		headline = "From " + fromLabel
		openTip = "Open source session"
	}

	rowKey := strings.TrimSpace(spec.Key)
	if rowKey == "" {
		rowKey = "peer-letter-" + spec.FromSessionID + "-" + fromLabel
	}
	reduced := spec.Reduced || p.Reduced
	bodyText := strings.TrimSpace(spec.Body)
	preview := strings.TrimSpace(spec.Summary)
	if preview == "" {
		preview = firstNonEmptyLine(bodyText)
	}
	hasBody := bodyText != ""

	card := ui.Column(c.Key(rowKey)).FillWidth().Radius(p.RCard).
		Background(p.Card).Border(1, p.LineSoft).Clip()
	open := ui.Local(card, "open", func() bool { return spec.DefaultOpen })

	card.Children(func() {
		hdrRow := ui.Row(c.Key(rowKey+"-hdr")).FillWidth().MinHeight(32).Padding(0, 6, 0, 4).
			AlignItems(ui.Center).Gap(4)
		hdrRow.Children(func() {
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
			chevCol := p.AnimateColor(toggle, "peer-chev-col", chevTarget, ui.Animation{
				Duration:  collabChevronAnimDur,
				Ease:      theme.EasePlumeOut,
				NonMotion: true,
			})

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
					mailIcon := icons.Mail
					if *open {
						mailIcon = icons.MailOpen
					}
					ui.Icon(c, mailIcon).Size(12.5, 12.5).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, headline).FontSize(12.5).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(0)
					if !*open && preview != "" {
						ui.Text(c, preview).FontSize(12).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
					} else {
						ui.Spacer(c).MinWidth(4)
					}
					if st := strings.TrimSpace(spec.Status); st != "" {
						stCol := collabStatusColor(st, p)
						ui.Box(c.Key(rowKey+"-status")).Height(16).Padding(0, 5).Radius(4).Shrink(0).Center().
							Background(stCol.Alpha(0.12)).Children(func() {
							ui.Text(c, st).FontSize(10.5).FontWeight(500).TextColor(stCol).SingleLine()
						})
					}
				})
			})
			if hasBody {
				toggle.OnClick(func() {
					*open = !*open
				})
			}

			if spec.OnOpenSource != nil && strings.TrimSpace(spec.FromSessionID) != "" {
				targetID := strings.TrimSpace(spec.FromSessionID)
				action.IconButton(c, p, action.IconSpec{
					Key:        rowKey + "-jump",
					Icon:       icons.ArrowUpRight,
					Label:      openTip,
					Tooltip:    openTip,
					Size:       22,
					IconSize:   12.5,
					Radius:     p.RSM,
					ShrinkZero: true,
					OnClick:    func() { spec.OnOpenSource(targetID) },
				})
			}
		})

		if hasBody {
			display.Collapse(c, rowKey+"-body", *open, reduced, func() {
				ui.Column(c.Key(rowKey+"-body-inner")).FillWidth().
					Padding(8, 12, 10, 26).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
					ui.Text(c, bodyText).FontSize(12.5).LineHeight(1.5).TextColor(p.Ink).Selectable()
				})
			})
		}
	})
}
