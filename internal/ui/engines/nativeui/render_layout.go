// render_layout.go 提供 ```ui 渲染总入口、流式占位卡片及 8 类布局组件渲染（Card/Stack/Row/Grid/Tabs/Tab/Divider）。
package nativeui

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type renderCtx struct {
	p      theme.Palette
	state  *BlockState
	opts   RenderOptions
	labels Labels
	seq    int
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
func RenderStreamingPlaceholder(c *ui.Context, p theme.Palette, key string, labels Labels, reduced bool) ui.Element {
	lbl := labels.withDefaults()
	card := ui.Row(c.Key(key+"-streaming")).FillWidth().MaxWidth(560).Margin(8, 0).
		Padding(theme.Space12, theme.Space16).Gap(theme.Space10).AlignItems(ui.Center).
		Radius(p.RCard).Background(p.Card.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))).Border(1, p.LineSoft)
	card.Children(func() {
		alpha := float32(0.75)
		if !reduced {
			phase := float64(c.Now().UnixMilli()%1200) / 1200.0
			alpha = 0.35 + 0.55*float32(0.5-0.5*math.Cos(phase*2*math.Pi))
			c.After(60 * time.Millisecond)
		}
		ui.Box(c).Size(8, 8).Radius(4).Background(p.Accent.Alpha(alpha)).Shrink(0)
		ui.Icon(c, icons.Sparkles).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
		ui.Text(c, lbl.Streaming).FontSize(theme.FontControl).TextColor(p.InkMuted).SingleLine()
	})
	return card
}

// Render 解析、校验并渲染完整的 ```ui 原生界面块；解析或硬门限越界时返回诊断与 error，由上层整块退源码。
func Render(c *ui.Context, p theme.Palette, src string, state *BlockState, opts RenderOptions) (*Diagnostic, error) {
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
	RenderResolved(c, p, roots, state, opts)
	return nil, nil
}

// RenderResolved 将已经完成求值与校验的节点树渲染为原生 MyGo 组件。
func RenderResolved(c *ui.Context, p theme.Palette, roots []*ResolvedNode, state *BlockState, opts RenderOptions) ui.Element {
	if state == nil {
		state = NewBlockState()
	}
	state.ensureMaps()
	if opts.Key == "" {
		opts.Key = "nativeui"
	}
	rc := &renderCtx{p: p, state: state, opts: opts, labels: opts.Labels.withDefaults()}
	wrap := ui.Column(c.Key(opts.Key+"-root")).FillWidth().MaxWidth(680).Margin(8, 0).Gap(theme.Space10)
	wrap.Children(func() {
		for _, node := range roots {
			rc.renderNode(c, node)
		}
	})
	return wrap
}

func (r *renderCtx) renderNode(c *ui.Context, n *ResolvedNode) {
	if n == nil {
		return
	}
	switch n.Type {
	case CompCard:
		r.renderCard(c, n)
	case CompStack, CompTab:
		r.renderStack(c, n)
	case CompRow:
		r.renderRow(c, n)
	case CompGrid:
		r.renderGrid(c, n)
	case CompTabs:
		r.renderTabs(c, n)
	case CompDivider:
		r.renderDivider(c, n)
	case CompText:
		r.renderText(c, n)
	case CompHeading:
		r.renderHeading(c, n)
	case CompStat:
		r.renderStat(c, n)
	case CompBadge:
		r.renderBadge(c, n)
	case CompCallout:
		r.renderCallout(c, n)
	case CompProgress:
		r.renderProgress(c, n)
	case CompTable:
		r.renderTable(c, n)
	case CompChart:
		r.renderChart(c, n)
	case CompInput:
		r.renderInput(c, n)
	case CompSelect:
		r.renderSelect(c, n)
	case CompChoice:
		r.renderChoice(c, n)
	case CompToggle:
		r.renderToggle(c, n)
	case CompSlider:
		r.renderSlider(c, n)
	case CompButton:
		r.renderButton(c, n)
	}
}

func (r *renderCtx) renderCard(c *ui.Context, n *ResolvedNode) {
	p := r.p
	title := propString(n.Props, "title")
	subtitle := propString(n.Props, "subtitle", "description")
	card := ui.Column(c.Key(r.nextKey("card"))).FillWidth().Padding(theme.Space16, theme.Space16).Gap(theme.Space12).
		Radius(p.RCard).Background(p.Card.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))).Border(1, p.LineSoft)
	card.Children(func() {
		if title != "" || subtitle != "" {
			ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
				if title != "" {
					ui.Text(c, title).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				}
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(theme.FontSmall).LineHeight(1.45).TextColor(p.InkMuted)
				}
			})
		}
		for _, ch := range n.Children {
			r.renderNode(c, ch)
		}
	})
}

func (r *renderCtx) renderStack(c *ui.Context, n *ResolvedNode) {
	gap := clampGap(propFloat(n.Props, float64(theme.Space8), "gap"))
	ui.Column(c.Key(r.nextKey("stack"))).FillWidth().Gap(gap).Children(func() {
		for _, ch := range n.Children {
			r.renderNode(c, ch)
		}
	})
}

func (r *renderCtx) renderRow(c *ui.Context, n *ResolvedNode) {
	gap := clampGap(propFloat(n.Props, float64(theme.Space8), "gap"))
	row := ui.Row(c.Key(r.nextKey("row"))).FillWidth().Gap(gap).AlignItems(ui.Center)
	if !propBool(n.Props, "nowrap") {
		row.Wrap()
	}
	switch propString(n.Props, "justify") {
	case "end", "right":
		row.Justify(ui.End)
	case "center":
		row.Justify(ui.Center)
	case "between":
		row.Justify(ui.SpaceBetween)
	}
	row.Children(func() {
		for _, ch := range n.Children {
			r.renderNode(c, ch)
		}
	})
}

func (r *renderCtx) renderGrid(c *ui.Context, n *ResolvedNode) {
	cols := max(1, min(6, int(propFloat(n.Props, 2, "cols", "columns"))))
	gap := clampGap(propFloat(n.Props, float64(theme.Space10), "gap"))
	tracks := make([]ui.Track, cols)
	for i := range tracks {
		tracks[i] = ui.Fr(1)
	}
	ui.Grid(c.Key(r.nextKey("grid"))).FillWidth().ColumnTracks(tracks...).Gap(gap).Children(func() {
		for _, ch := range n.Children {
			ui.Column(c).FillWidth().MinWidth(0).Children(func() { r.renderNode(c, ch) })
		}
	})
}

func (r *renderCtx) renderTabs(c *ui.Context, n *ResolvedNode) {
	p := r.p
	var tabs []*ResolvedNode
	for _, ch := range n.Children {
		if ch != nil && ch.Type == CompTab {
			tabs = append(tabs, ch)
		}
	}
	if len(tabs) == 0 {
		r.renderStack(c, n)
		return
	}
	tabsID := propString(n.Props, "id", "name")
	if tabsID == "" {
		tabsID = r.nextKey("tabs")
	}
	activeID := r.state.Tabs[tabsID]
	if activeID == "" {
		activeID = propString(n.Props, "default", "value")
	}
	activeIdx := 0
	for i, tb := range tabs {
		if tabIDFor(tb, i) == activeID {
			activeIdx = i
			break
		}
	}
	key := r.nextKey("tabs-box")
	ui.Column(c.Key(key)).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c.Key(key+"-bar")).FillWidth().Gap(theme.Space4).Wrap().
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Padding(0, 0, theme.Space6, 0).Children(func() {
			for i, tb := range tabs {
				idx := i
				id := tabIDFor(tb, i)
				lbl := propString(tb.Props, "label", "title")
				if lbl == "" {
					lbl = id
				}
				selected := idx == activeIdx
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-tab-%d", key, i))).
					Height(theme.HeightMD).Padding(0, theme.Space10).Radius(p.RBtn).Center().
					Cursor(ui.CursorPointer).Label(lbl)
				bg, fg, weight := ui.Transparent, p.InkMuted, theme.WeightRegular
				if selected {
					bg, fg, weight = p.CardHover, p.Ink, theme.WeightMedium
				} else if btn.Hovered() {
					bg, fg = p.CardHover.Alpha(0.65), p.Ink
				}
				p.Hover(btn.Background(bg))
				btn.Children(func() {
					ui.Text(c, lbl).FontSize(theme.FontControl).FontWeight(weight).TextColor(fg).SingleLine()
				})
				btn.OnClick(func() {
					if r.state.Tabs[tabsID] == id {
						return
					}
					r.state.Tabs[tabsID] = id
					if r.opts.Interactive {
						r.state.Dirty = true
						r.persist()
					}
				})
			}
		})
		ui.Column(c.Key(fmt.Sprintf("%s-panel-%d", key, activeIdx))).FillWidth().Gap(theme.Space8).Children(func() {
			for _, ch := range tabs[activeIdx].Children {
				r.renderNode(c, ch)
			}
		})
	})
}

func tabIDFor(tb *ResolvedNode, idx int) string {
	if id := propString(tb.Props, "id", "value", "label", "title"); id != "" {
		return id
	}
	return fmt.Sprintf("tab-%d", idx)
}

func (r *renderCtx) renderDivider(c *ui.Context, n *ResolvedNode) {
	p := r.p
	lbl := propString(n.Props, "label", "text")
	if lbl == "" {
		ui.Box(c.Key(r.nextKey("div"))).FillWidth().Height(1).Background(p.LineSoft).Margin(theme.Space4, 0)
		return
	}
	ui.Row(c.Key(r.nextKey("div"))).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Margin(theme.Space4, 0).Children(func() {
		ui.Box(c).Grow(1).Height(1).Background(p.LineSoft)
		ui.Text(c, lbl).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
		ui.Box(c).Grow(1).Height(1).Background(p.LineSoft)
	})
}

func clampGap(v float64) float32 {
	if !(v >= 0 && v <= 48) {
		return theme.Space8
	}
	return float32(v)
}
