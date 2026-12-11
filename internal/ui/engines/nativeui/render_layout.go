// render_layout.go 提供 ```ui Retained 渲染总入口、流式占位卡片及 8 类布局组件渲染（Card/Stack/Row/Grid/Tabs/Tab/Divider）。
package nativeui

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type renderCtx struct {
	pal         ui.Reader[theme.Palette]
	state       *BlockState
	opts        RenderOptions
	interactive bool
	labels      Labels
	seq         int
}

func (r *renderCtx) reader() ui.Reader[theme.Palette] {
	if r.pal != nil {
		return r.pal
	}
	return theme.Reader()
}

func (r *renderCtx) nextKey(tag string) string {
	r.seq++
	return fmt.Sprintf("%s-%s-%d", r.opts.Key, tag, r.seq)
}

func (r *renderCtx) transient() *PaneTransient {
	return r.state.Transient(r.opts.PaneKey)
}

func (r *renderCtx) persist() {
	if r.opts.OnStateChange != nil && r.state != nil {
		if raw := r.state.MarshalState(); len(raw) > 0 {
			r.opts.OnStateChange(raw)
		}
	}
}

// RenderStreamingPlaceholder 在 ```ui 流式围栏尚未闭合时展示带动画指示的安静占位卡片，闭合后自动展开。
func RenderStreamingPlaceholder(key string, labels Labels, reduced bool) ui.Element {
	pal := theme.Reader()
	themeReduced := theme.ReducedOf(pal)
	lbl := labels.withDefaults()
	card := ui.Row().Key(key+"-streaming").Style(
		s.Width(s.Fill), s.MaxWidth(560), s.Margin(8, 0),
		s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10), s.Align(s.Center),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Card.Alpha(theme.Lerp(0.55, 0.45, cur.DarkMix))),
				s.BorderColor(cur.LineSoft),
			)
		}),
	)
	card.Children(func() {
		dotAttrs := []s.Attr{
			s.Width(8), s.Height(8), s.Radius(4),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })),
			s.NoShrink(true),
		}
		if reduced || (!theme.IsBound() && pal.Peek().Reduced) {
			dotAttrs = append(dotAttrs, s.Opacity(0.75))
		} else {
			pulse := ui.Loop(1200*time.Millisecond, ui.Bounce(ui.EaseInOut))
			dotAttrs = append(dotAttrs, ui.LiveOpacity(func() float32 {
				v := pulse.Get()
				if themeReduced() {
					return 0.75
				}
				return 0.35 + 0.55*v
			}))
		}
		mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
		ui.Box().Style(dotAttrs...)
		ui.Icon(icons.Sparkles).Style(s.Width(14), s.Height(14), s.TextColor(mutedCol), s.NoShrink(true))
		ui.Text(lbl.Streaming).Style(s.FontSize(theme.FontControl), s.TextColor(mutedCol), s.SingleLine(true))
	})
	return card
}

// Render 解析、校验并渲染完整的 ```ui 原生界面块；解析或硬门限越界时返回诊断与 error，由上层整块退源码。
func Render(src string, state *BlockState, opts RenderOptions) (*Diagnostic, error) {
	if state == nil {
		state = NewBlockState()
	}
	state.ensureMaps()
	roots, diag, err := ResolveAndValidate(src, state.Values)
	if err != nil {
		if diag != nil && diag.BlockKey == "" {
			diag.BlockKey = opts.Key
		}
		return diag, err
	}
	RenderResolved(roots, state, opts)
	return nil, nil
}

// RenderResolved 将已经完成求值与校验的节点树渲染为原生 MyGo 1.0 Retained 组件。
func RenderResolved(roots []*ResolvedNode, state *BlockState, opts RenderOptions) ui.Element {
	if state == nil {
		state = NewBlockState()
	}
	state.ensureMaps()
	if opts.Key == "" {
		opts.Key = "nativeui"
	}
	pal := theme.Reader()
	labels := opts.Labels.withDefaults()
	wrap := ui.Column().Key(opts.Key+"-root").Style(s.Width(s.Fill), s.MaxWidth(680), s.Margin(8, 0), s.Gap(theme.Space10))
	buildTree := func(inter bool) {
		rc := &renderCtx{pal: pal, state: state, opts: opts, interactive: inter, labels: labels}
		for _, node := range roots {
			rc.renderNode(node)
		}
	}
	wrap.Children(func() {
		if opts.Interactive != nil {
			ui.DynamicOn(opts.Interactive, buildTree)
			return
		}
		buildTree(false)
	})
	return wrap
}

func (r *renderCtx) renderNode(n *ResolvedNode) {
	if n == nil {
		return
	}
	switch n.Type {
	case CompCard:
		r.renderCard(n)
	case CompStack, CompTab:
		r.renderStack(n)
	case CompRow:
		r.renderRow(n)
	case CompGrid:
		r.renderGrid(n)
	case CompTabs:
		r.renderTabs(n)
	case CompDivider:
		r.renderDivider(n)
	case CompText:
		r.renderText(n)
	case CompHeading:
		r.renderHeading(n)
	case CompStat:
		r.renderStat(n)
	case CompBadge:
		r.renderBadge(n)
	case CompCallout:
		r.renderCallout(n)
	case CompProgress:
		r.renderProgress(n)
	case CompTable:
		r.renderTable(n)
	case CompChart:
		r.renderChart(n)
	case CompInput:
		r.renderInput(n)
	case CompSelect:
		r.renderSelect(n)
	case CompChoice:
		r.renderChoice(n)
	case CompToggle:
		r.renderToggle(n)
	case CompSlider:
		r.renderSlider(n)
	case CompButton:
		r.renderButton(n)
	}
}

func (r *renderCtx) renderCard(n *ResolvedNode) {
	pal := r.reader()
	title := propString(n.Props, "title")
	subtitle := propString(n.Props, "subtitle", "description")
	card := ui.Column().Key(r.nextKey("card")).Style(
		s.Width(s.Fill), s.Padding(theme.Space16, theme.Space16), s.Gap(theme.Space12),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Card.Alpha(theme.Lerp(0.55, 0.45, cur.DarkMix))),
				s.BorderColor(cur.LineSoft),
			)
		}),
	)
	card.Children(func() {
		if title != "" || subtitle != "" {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				if title != "" {
					ui.Text(title).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })))
				}
				if subtitle != "" {
					ui.Text(subtitle).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.45), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })))
				}
			})
		}
		for _, ch := range n.Children {
			r.renderNode(ch)
		}
	})
}

func (r *renderCtx) renderStack(n *ResolvedNode) {
	gap := clampGap(propFloat(n.Props, float64(theme.Space8), "gap"))
	ui.Column().Key(r.nextKey("stack")).Style(s.Width(s.Fill), s.Gap(gap)).Children(func() {
		for _, ch := range n.Children {
			r.renderNode(ch)
		}
	})
}

func (r *renderCtx) renderRow(n *ResolvedNode) {
	gap := clampGap(propFloat(n.Props, float64(theme.Space8), "gap"))
	attrs := []s.Attr{s.Width(s.Fill), s.Gap(gap), s.Align(s.Center)}
	if !propBool(n.Props, "nowrap") {
		attrs = append(attrs, s.Wrap(true))
	}
	switch propString(n.Props, "justify") {
	case "end", "right":
		attrs = append(attrs, s.Justify(s.End))
	case "center":
		attrs = append(attrs, s.Justify(s.Center))
	case "between":
		attrs = append(attrs, s.Justify(s.SpaceBetween))
	}
	ui.Row().Key(r.nextKey("row")).Style(attrs...).Children(func() {
		for _, ch := range n.Children {
			r.renderNode(ch)
		}
	})
}

func (r *renderCtx) renderGrid(n *ResolvedNode) {
	cols := max(1, min(6, int(propFloat(n.Props, 2, "cols", "columns"))))
	gap := clampGap(propFloat(n.Props, float64(theme.Space10), "gap"))
	ui.Box().Key(r.nextKey("grid")).Style(
		s.Width(s.Fill), s.Columns(s.Repeat(cols, s.Fr(1))), s.Gap(gap),
	).Children(func() {
		for _, ch := range n.Children {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() { r.renderNode(ch) })
		}
	})
}

func (r *renderCtx) renderTabs(n *ResolvedNode) {
	pal := r.reader()
	var tabs []*ResolvedNode
	for _, ch := range n.Children {
		if ch != nil && ch.Type == CompTab {
			tabs = append(tabs, ch)
		}
	}
	if len(tabs) == 0 {
		r.renderStack(n)
		return
	}
	tabsID := propString(n.Props, "id", "name")
	if tabsID == "" {
		tabsID = r.nextKey("tabs")
	}
	defaultID := propString(n.Props, "default", "value")
	key := r.nextKey("tabs-box")

	activeIdx := ui.NewMemo(func() int {
		_ = r.state.Rev()
		activeID := r.state.Tabs[tabsID]
		if activeID == "" {
			activeID = defaultID
		}
		for i, tb := range tabs {
			if tabIDFor(tb, i) == activeID {
				return i
			}
		}
		return 0
	})

	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.Row().Key(key+"-bar").Style(
			s.Width(s.Fill), s.Gap(theme.Space4), s.Wrap(true),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })), s.Padding(0, 0, theme.Space6, 0),
		).Children(func() {
			for i, tb := range tabs {
				idx := i
				id := tabIDFor(tb, i)
				lbl := propString(tb.Props, "label", "title")
				if lbl == "" {
					lbl = id
				}
				isSel := func() bool { return activeIdx.Get() == idx }
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:      fmt.Sprintf("%s-tab-%d", key, i),
					Label:    func() string { return lbl },
					Tone:     primitive.ToneSubtle,
					Radius:   primitive.RadiusBtn,
					Height:   theme.HeightMD,
					Padding:  s.Padding(0, theme.Space10),
					Align:    s.Center,
					Justify:  s.Center,
					Selected: isSel,
					ExtraStyle: []s.Attr{
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(
								s.Hover(s.Background(cur.CardHover.Alpha(0.65)), s.TextColor(cur.Ink)),
								s.When(isSel,
									s.Background(cur.CardHover),
									s.TextColor(cur.Ink),
									s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
								),
							)
						}),
					},
					OnClick: func() {
						if r.state.SetTab(tabsID, id, r.interactive) && r.interactive {
							r.persist()
						}
					},
					Children: func(st primitive.InteractiveState) {
						ui.Text(lbl).Style(
							s.FontSize(theme.FontControl),
							s.FontWeight(func() s.Weight {
								if st.Selected() {
									return theme.WeightMedium
								}
								return theme.WeightRegular
							}),
							s.SingleLine(true),
						)
					},
				})
			}
		})
		ui.DynamicOn(activeIdx.Get, func(idx int) {
			panelRC := &renderCtx{pal: pal, state: r.state, opts: r.opts, interactive: r.interactive, labels: r.labels, seq: r.seq + (idx+1)*1000}
			ui.Column().Key(fmt.Sprintf("%s-panel-%d", key, idx)).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
				for _, ch := range tabs[idx].Children {
					panelRC.renderNode(ch)
				}
			})
		})
	})
}

func tabIDFor(tb *ResolvedNode, idx int) string {
	if id := propString(tb.Props, "id", "value", "label", "title"); id != "" {
		return id
	}
	return fmt.Sprintf("tab-%d", idx)
}

func (r *renderCtx) renderDivider(n *ResolvedNode) {
	pal := r.reader()
	lineCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })
	lbl := propString(n.Props, "label", "text")
	if lbl == "" {
		ui.Box().Key(r.nextKey("div")).Style(s.Width(s.Fill), s.Height(1), s.Background(lineCol), s.Margin(theme.Space4, 0))
		return
	}
	ui.Row().Key(r.nextKey("div")).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Margin(theme.Space4, 0)).Children(func() {
		ui.Box().Style(s.Grow(1), s.Height(1), s.Background(lineCol))
		ui.Text(lbl).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.SingleLine(true))
		ui.Box().Style(s.Grow(1), s.Height(1), s.Background(lineCol))
	})
}

func clampGap(v float64) float32 {
	if !(v >= 0 && v <= 48) {
		return theme.Space8
	}
	return float32(v)
}
