// render_env.go 实现环境卡片内插件 environment_section 槽位的无外框紧凑行渲染与元信息提取，
// 对齐宿主环境卡片原生行规格，避免在外层分组内重复嵌套二级卡片、来源头与重复标题。
package pluginsurface

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	envCompactRowHeight  float32 = 26
	envCompactRowIcon    float32 = 14
	envCompactRunningDot float32 = 6
)

type compactEnvRow struct {
	actionID string
	title    string
	tooltip  string
	fact     string
	icon     string
	tone     uischema.Tone
	disabled bool
}

// EnvSectionMeta 从 environment_section 文档提取条目计数、运行态与可见内容标志，
// 供环境卡片分组头在折叠态展示条数与运行圆点，且在 Disabled 且无节点时返回空态。
func EnvSectionMeta(doc uischema.Document) (itemCount int, running, hasContent bool) {
	if doc.Disabled && len(doc.Nodes) == 0 {
		return 0, false, false
	}
	if rows, ok := extractCompactEnvRows(doc); ok {
		for _, row := range rows {
			if row.tone == uischema.ToneInfo {
				running = true
				break
			}
		}
		return len(rows), running, len(rows) > 0
	}
	hasContent = len(doc.Nodes) > 0 || strings.TrimSpace(doc.Subtitle) != ""
	if badge := strings.TrimSpace(doc.Badge); badge != "" {
		if n, err := strconv.Atoi(badge); err == nil && n > 0 {
			itemCount = n
		}
	}
	return itemCount, false, hasContent
}

// BuildEnvSectionBody 在环境卡片外层分组内无外框渲染 environment_section 文档正文：
// 单动作列表文档渲染为对齐宿主原生规格的 26px 紧凑交互行，其余通用文档以无卡片紧凑节点渲染。
func (st *State) BuildEnvSectionBody(surf Surface) {
	ms := st.mountDirectSurface("env-direct", surf)
	st.buildEnvSectionBodyReactive(ms)
}

func (st *State) buildEnvSectionBodyReactive(ms *mountedSurface) {
	r := theme.Reader()
	initSurf := ms.surfPeek()
	kp := surfaceKeyPrefix(initSurf)

	compactRows := ui.NewMemoFunc(func() []compactEnvRow {
		rows, ok := extractCompactEnvRows(ms.surf().Document)
		if !ok {
			return nil
		}
		return rows
	}, slices.Equal)
	rowKeys := ui.NewMemoFunc(func() []string {
		rows := compactRows.Get()
		if len(rows) == 0 {
			return nil
		}
		out := make([]string, len(rows))
		for i, row := range rows {
			out[i] = row.actionID
		}
		return out
	}, slices.Equal)

	root := ui.Column().Key(kp+"-env-body").Style(
		s.Width(s.Fill),
		s.Dynamic(func() s.Attr {
			if ms.surf().Document.Disabled {
				return s.Opacity(0.55)
			}
			return s.Of()
		}),
	)
	root.Children(func() {
		ui.Show(func() bool { return len(compactRows.Get()) > 0 }, func() {
			ui.Column().Key(kp+"-env-rows").Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.For(rowKeys, func(k string) string { return k }, func(actID string) {
					initRow, ok := findCompactEnvRow(compactRows.Peek(), actID)
					if !ok {
						return
					}
					rowMemo := ui.NewMemoFunc(func() compactEnvRow {
						if cur, found := findCompactEnvRow(compactRows.Get(), actID); found {
							return cur
						}
						return initRow
					}, func(a, b compactEnvRow) bool { return a == b })
					st.renderCompactEnvRow(kp+"-env-row-"+actID, ms, actID, rowMemo.Get)
				})
			})
		}, func() {
			ui.Column().Key(kp+"-env-generic").Style(
				s.Width(s.Fill),
				s.Padding(theme.Space2, theme.Space10),
				s.Gap(theme.Space6),
			).Children(func() {
				ui.Show(func() bool { return strings.TrimSpace(ms.surf().Document.Subtitle) != "" }, func() {
					ui.Text(func() string { return strings.TrimSpace(ms.surf().Document.Subtitle) }).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(theme.ColorOf(r, colorInkMuted)),
					)
				})
				st.buildNodesReactive(kp, ms, func() []uischema.Node { return ms.surf().Document.Nodes }, nodeRenderMode{compact: true})
			})
		})
		st.buildValidationSummary(ms)
	})
	bindDisplayedSurface(root, ms)
}

func (st *State) renderCompactEnvRow(key string, ms *mountedSurface, actionID string, rowFn func() compactEnvRow) {
	r := theme.Reader()
	guard := newActionPressGuard()
	actionIDFn := func() string { return actionID }
	titleFn := func() string { return rowFn().title }
	tooltipFn := func() string {
		row := rowFn()
		if row.tooltip != "" {
			return row.tooltip
		}
		return row.title
	}
	disabledFn := func() bool { return ms.surf().Document.Disabled || rowFn().disabled }
	iconNameMemo := ui.NewMemo(func() string { return rowFn().icon })

	btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:              key,
		Label:            titleFn,
		Tooltip:          tooltipFn,
		TooltipPlacement: theme.TooltipLeft,
		Tone:             primitive.ToneGhost,
		Radius:           primitive.RadiusSM,
		Height:           envCompactRowHeight,
		Padding:          s.Padding(0, theme.Space10),
		Align:            s.Center,
		Justify:          s.Start,
		Disabled:         disabledFn,
		OnClick:          func() { guard.submitClick(ms, actionIDFn) },
		ExtraStyle: []s.Attr{
			s.Width(s.Fill),
			s.Cursor(theme.ControlCursor()),
			s.Background(s.Transparent),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RSM),
					s.Hover(s.Background(cur.CardHover)),
					s.Pressed(s.Background(cur.Elevated)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.DynamicOn(iconNameMemo.Get, func(iconName string) {
						ui.Icon(icons.ByName(iconName)).Style(
							s.Width(envCompactRowIcon), s.Height(envCompactRowIcon),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								base := envRowIconColor(cur, rowFn().tone)
								return s.Of(s.TextColor(base), s.GroupHover(s.TextColor(cur.InkMuted)), theme.HoverAttr(cur.Animating))
							}),
						)
					})
				})
				ui.Text(titleFn).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.TextColor(cur.Ink.Alpha(0.86)),
							s.GroupHover(s.TextColor(cur.Ink)),
							theme.HoverAttr(cur.Animating),
						)
					}),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				ui.Show(func() bool { return rowFn().tone == uischema.ToneInfo }, func() {
					ui.Box().Style(
						s.Width(envCompactRunningDot), s.Height(envCompactRunningDot),
						s.Radius(envCompactRunningDot/2), s.NoShrink(true),
						s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })),
					).IgnoreInput(true)
				})
				ui.Show(func() bool { return rowFn().fact != "" }, func() {
					ui.Text(func() string { return rowFn().fact }).Style(
						s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
							return envRowFactColor(cur, rowFn().tone)
						})),
						s.SingleLine(true), s.NoShrink(true),
					)
				})
			})
		},
	}).Group()
	guard.attachPress(btn, ms, actionIDFn)
}

func envRowIconColor(cur theme.Palette, tone uischema.Tone) s.Color {
	switch tone {
	case uischema.ToneDanger:
		return cur.Danger
	case uischema.ToneWarning:
		return cur.Warning
	case uischema.ToneInfo:
		return cur.Accent
	default:
		return cur.InkFaint
	}
}

func envRowFactColor(cur theme.Palette, tone uischema.Tone) s.Color {
	switch tone {
	case uischema.ToneDanger:
		return cur.Danger
	case uischema.ToneWarning:
		return cur.Warning
	default:
		return cur.InkFaint
	}
}

func extractCompactEnvRows(doc uischema.Document) ([]compactEnvRow, bool) {
	if strings.TrimSpace(doc.Subtitle) != "" || len(doc.Nodes) == 0 {
		return nil, false
	}
	nodes := doc.Nodes
	if len(nodes) == 1 && nodes[0].Kind == uischema.NodeStack {
		nodes = nodes[0].Children
	}
	if len(nodes) == 0 {
		return nil, false
	}
	rows := make([]compactEnvRow, 0, len(nodes))
	for _, nd := range nodes {
		row, ok := parseCompactEnvRow(nd, doc.Icon)
		if !ok {
			return nil, false
		}
		rows = append(rows, row)
	}
	return rows, true
}

func parseCompactEnvRow(nd uischema.Node, docIcon string) (compactEnvRow, bool) {
	if nd.Kind != uischema.NodeRow || len(nd.Children) == 0 {
		return compactEnvRow{}, false
	}
	var (
		hasText bool
		hasBtn  bool
		title   string
		tooltip string
		actID   string
		btnIcon string
		btnDis  bool
		facts   []string
		tone    uischema.Tone
	)
	for _, ch := range nd.Children {
		switch ch.Kind {
		case uischema.NodeText:
			if hasText || strings.TrimSpace(ch.Text) == "" {
				return compactEnvRow{}, false
			}
			hasText = true
			title = strings.TrimSpace(ch.Text)
			tooltip = strings.TrimSpace(ch.Tooltip)
		case uischema.NodeBadge:
			txt := strings.TrimSpace(ch.Text)
			if txt == "" {
				continue
			}
			if len(facts) == 0 {
				tone = ch.EffectiveTone()
			}
			facts = append(facts, txt)
		case uischema.NodeButton:
			if hasBtn || strings.TrimSpace(ch.ID) == "" {
				return compactEnvRow{}, false
			}
			hasBtn = true
			actID = strings.TrimSpace(ch.ID)
			btnIcon = strings.TrimSpace(ch.Icon)
			btnDis = ch.Disabled
		default:
			return compactEnvRow{}, false
		}
	}
	if !hasText || !hasBtn {
		return compactEnvRow{}, false
	}
	iconName := strings.TrimSpace(docIcon)
	if btnIcon != "" && btnIcon != "arrow-up-right" {
		iconName = btnIcon
	}
	if iconName == "" {
		iconName = "message-square-plus"
	}
	return compactEnvRow{
		actionID: actID,
		title:    title,
		tooltip:  tooltip,
		fact:     strings.Join(facts, " · "),
		icon:     iconName,
		tone:     tone,
		disabled: btnDis,
	}, true
}

func findCompactEnvRow(rows []compactEnvRow, actionID string) (compactEnvRow, bool) {
	for i := range rows {
		if rows[i].actionID == actionID {
			return rows[i], true
		}
	}
	return compactEnvRow{}, false
}
