// render_layout.go 提供 ```ui Retained 渲染总入口、流式占位卡片及 8 类布局组件渲染（Card/Stack/Row/Grid/Tabs/Tab/Divider）。
package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// blockMaxWidth 与对话正文列等宽，让卡片右缘与正文、输入框对齐。
const blockMaxWidth = 760

type renderCtx struct {
	pal         ui.Reader[theme.Palette]
	state       *BlockState
	opts        RenderOptions
	interactive bool
	labels      Labels
	live        *liveTree
	inRow       bool           // 直接位于 <Row> 内，子项按剩余空间并排
	inGrid      bool           // 直接位于 <Grid> 的格子内，格子之间已有间距
	statFit     func() statFit // 并排数值共用的字号与每格宽度
	seq         int
}

// still 报告数字和进度条是否应直接换、不做过渡：内容还不能操作（生成中或只读），或用户正拖着控件。
func (r *renderCtx) still() bool { return !r.isInteractive() || r.state.Held() }

func (r *renderCtx) isInteractive() bool {
	if r.live != nil {
		if r.opts.Interactive == nil {
			return false
		}
		return r.opts.Interactive()
	}
	return r.interactive
}

func (r *renderCtx) canSend() bool {
	if r.live != nil {
		fn := r.opts.canSendReader()
		if fn == nil {
			return false
		}
		return fn()
	}
	return r.interactive
}

func (r *renderCtx) nodeKey(n *ResolvedNode, tag string) string {
	if n != nil && n.Path != "" {
		return fmt.Sprintf("%s-%s-%s", r.opts.Key, n.Path, tag)
	}
	return r.nextKey(tag)
}

func (r *renderCtx) nodeReader(n *ResolvedNode) func() *ResolvedNode {
	if r.live != nil && n != nil && n.Path != "" {
		sig := r.live.nodeSig(n.Path)
		return func() *ResolvedNode {
			if cur := sig.Get(); cur != nil {
				return cur
			}
			return n
		}
	}
	return func() *ResolvedNode { return n }
}

func (r *renderCtx) renderChildren(n *ResolvedNode) {
	if r.live != nil && n != nil && n.Path != "" {
		mountLiveChildren(r, r.live, n.Path, nil)
		return
	}
	for _, ch := range n.Children {
		r.renderNode(ch)
	}
}

// sectionTop 返回一段内容与上文之间另加的间距：带标题的分组、图表和成排的数值各成一段，不能与上一段挤在一起。
func (r *renderCtx) sectionTop(n *ResolvedNode) float32 {
	at := n.Path[strings.LastIndexByte(n.Path, '.')+1:]
	if at == "" || at[0] == '0' || r.inRow || r.inGrid {
		return 0
	}
	switch n.Type {
	case CompCard:
		if propString(n.Props, "title") != "" {
			return theme.Space10
		}
	case CompQuiz, CompDeck, CompDiagram, CompWeather:
		return theme.Space12
	case CompChart, CompFigure:
		return theme.Space6
	case CompRow:
		if len(n.Children) > 0 && !slices.ContainsFunc(n.Children, func(c *ResolvedNode) bool { return c.Type != CompStat }) {
			return theme.Space6
		}
	}
	return 0
}

func (r *renderCtx) applyEnter(el ui.Element, n *ResolvedNode) { r.enter(el, n, false) }

// enter 安排新节点出现；drawn 表示内容会自己一笔笔画出来，不再叠加整体淡入，否则开头一段什么也看不见。
func (r *renderCtx) enter(el ui.Element, n *ResolvedNode, drawn bool) {
	if n != nil {
		if top := r.sectionTop(n); top > 0 {
			el.Style(s.Margin(top, 0, 0, 0))
		}
	}
	if r.live == nil || n == nil || n.Path == "" {
		return
	}
	seenKey := r.opts.Key + "\x00" + nodeSlot{path: n.Path, typ: n.Type}.key() // 原位换成另一种内容时也要淡入
	attachNodeEnterMotion(el, seenKey, r.transient(), r.reader(), r.opts.ReducedMotion || r.live.still || drawn)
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

// RenderStreamingPlaceholder 在 ```ui 流式围栏尚未闭合时展示一行带动画指示的安静占位，闭合后自动展开。
func RenderStreamingPlaceholder(key string, labels Labels, reduced bool) ui.Element {
	pal := theme.Reader()
	themeReduced := theme.ReducedOf(pal)
	lbl := labels.withDefaults()
	card := ui.Row().Key(key+"-streaming").Style(
		s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Center),
	)
	card.Children(func() {
		dotAttrs := []s.Attr{
			s.Width(8), s.Height(8), s.Radius(4),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })),
			s.NoShrink(true),
		}
		// 无响应式主题绑定的静态/测试环境（含 StaticReader 与 ThemedBox）沿用静态 reduced；
		// 绑定主窗响应式色板后直接由 MyGo beta.16 托管 ui.Loop，避免 DisableAnimations 打停并在 ReduceMotion 关闭后自动恢复。
		_, isStaticScope := theme.Scoped()
		if (!theme.IsBound() || isStaticScope) && (reduced || pal.Peek().Reduced) {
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
		ui.Box().Style(dotAttrs...)
		ui.Text(lbl.Streaming).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	})
	return card
}

// Render 解析、校验并渲染完整的 ```ui 原生界面块；严格校验或硬门限越界时返回诊断与 error，由上层整块退源码。
func Render(src string, state *BlockState, opts RenderOptions) (*Diagnostic, error) {
	if state == nil {
		state = NewBlockState()
	}
	state.ensureMaps()
	_, diag, err := ResolveAndValidate(src, state.MergedValues())
	if err != nil {
		if diag != nil && diag.BlockKey == "" {
			diag.BlockKey = opts.Key
		}
		return diag, err
	}
	RenderLive(func() string { return src }, nil, state, opts)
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
	wrap := ui.Column().Key(opts.Key+"-root").Style(s.Width(s.Fill), s.MaxWidth(blockMaxWidth), s.Margin(0, 0, theme.Space8, 0), s.Gap(theme.Space10))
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
	case CompSteps:
		r.renderSteps(n)
	case CompInput:
		r.renderInput(n)
	case CompSelect:
		r.renderSelect(n)
	case CompChoice:
		r.renderChoice(n)
	case CompToggle:
		r.renderToggle(n)
	case CompCheck:
		r.renderCheck(n)
	case CompSlider:
		r.renderSlider(n)
	case CompButton:
		r.renderButton(n)
	default:
		r.renderLearningNode(n)
	}
}

func (r *renderCtx) renderLearningNode(n *ResolvedNode) {
	switch n.Type {
	case CompQuiz:
		r.renderQuiz(n)
	case CompFormula:
		r.renderFormula(n)
	case CompFigure:
		r.renderFigure(n)
	case CompDeck:
		r.renderDeck(n)
	case CompDiagram:
		r.renderDiagram(n)
	case CompWeather:
		r.renderWeather(n)
	}
}

// renderCard 把内容分为一组：可选标题加正文，不画外框和底色，与对话正文融为一体。
func (r *renderCtx) renderCard(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	titleFn := func() string { return propString(readNode().Props, "title") }
	subFn := func() string { return propString(readNode().Props, "subtitle", "description") }
	hasHeader := func() bool { return titleFn() != "" || subFn() != "" }

	card := ui.Column().Key(r.nodeKey(n, "card")).Style(s.Width(s.Fill), s.Gap(theme.Space12))
	r.applyEnter(card, n)
	card.Children(func() {
		ui.Show(hasHeader, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Show(func() bool { return titleFn() != "" }, func() {
					ui.Text(titleFn).Style(
						s.FontSize(theme.FontH3),
						s.FontWeight(theme.WeightSemibold),
						s.MinWidth(0),
						s.TextColor(s.Palette.Text),
					)
				})
				ui.Show(func() bool { return subFn() != "" }, func() {
					ui.Text(subFn).Style(
						s.FontSize(theme.FontSmall),
						s.LineHeight(1.45),
						s.MinWidth(0),
						s.TextColor(s.Palette.TextMuted),
					)
				})
			})
		})
		cardRC := *r
		cardRC.inRow, cardRC.inGrid, cardRC.statFit = false, false, nil
		cardRC.renderChildren(n)
	})
}

func (r *renderCtx) renderStack(n *ResolvedNode) {
	gap := clampGap(propFloat(n.Props, float64(theme.Space8), "gap"))
	col := ui.Column().Key(r.nodeKey(n, "stack")).Style(s.Width(s.Fill), s.Gap(gap))
	r.applyEnter(col, n)
	col.Children(func() {
		r.renderChildren(n)
	})
}

func (r *renderCtx) renderRow(n *ResolvedNode) {
	kids, gap := r.childrenReader(n), clampGap(propFloat(n.Props, float64(theme.Space8), "gap"))
	statGap := max(gap, theme.Space20) // 间距够大，说明才不会和下一个数值连读
	attrs := []s.Attr{s.Width(s.Fill), s.Dynamic(func() s.Attr {
		if onlyStats(kids()) {
			return s.Of(s.Gap(statGap), s.Align(s.Start)) // 顶端对齐，说明文字换行时标题仍在一条线上
		}
		return s.Of(s.Gap(gap), s.Align(s.Center))
	})}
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
	row := ui.Row().Key(r.nodeKey(n, "row")).Style(attrs...)
	fit := fitStats(kids, row, func(width, ems float32, count int) statFit {
		return arrangeStats(width, statGap, ems, count)
	})
	r.applyEnter(row, n)
	row.Children(func() {
		rowRC := *r
		rowRC.inRow, rowRC.statFit = true, fit
		rowRC.renderChildren(n)
	})
}

func (r *renderCtx) renderGrid(n *ResolvedNode) {
	cols := max(1, min(6, int(propFloat(n.Props, 2, "cols", "columns"))))
	gap := clampGap(propFloat(n.Props, float64(theme.Space10), "gap"))
	grid := ui.Box().Key(r.nodeKey(n, "grid")).Style(s.Width(s.Fill), s.Gap(gap))
	sz := grid.Size()
	grid.Style(s.Dynamic(func() s.Attr {
		eff := cols
		if w := sz.Get().Width; w > 0 && w < 420 {
			eff = 1
		}
		return s.Columns(s.Repeat(eff, s.Fr(1)))
	}))
	r.applyEnter(grid, n)
	cellRC := *r
	cellRC.inGrid = true
	cellRC.statFit = fitStats(r.childrenReader(n), grid, func(width, ems float32, _ int) statFit {
		if width >= 420 {
			width = (width - gap*float32(cols-1)) / float32(cols)
		}
		return statFit{font: soloStatFont(ems, width)}
	})
	grid.Children(func() {
		if r.live != nil && n.Path != "" {
			mountLiveChildren(&cellRC, r.live, n.Path, func(_ nodeSlot, render func()) {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(render)
			})
			return
		}
		for _, ch := range n.Children {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() { cellRC.renderNode(ch) })
		}
	})
}

func (r *renderCtx) renderTabs(n *ResolvedNode) {
	pal := r.reader()
	tabsKey := r.nodeKey(n, "tabs")
	tabsSigFn := func() string {
		if r.live != nil && n.Path != "" {
			slots := r.live.kidsSig(n.Path).Get()
			var sig string
			for _, sl := range slots {
				if sl.typ == CompTab {
					sig += sl.path + "\x00"
				}
			}
			return sig
		}
		var sig string
		for _, ch := range n.Children {
			if ch != nil && ch.Type == CompTab {
				sig += ch.Path + "\x00"
			}
		}
		return sig
	}
	collectTabs := func() []*ResolvedNode {
		if r.live != nil && n.Path != "" {
			slots := ui.Untrack(r.live.kidsSig(n.Path).Get)
			out := make([]*ResolvedNode, 0, len(slots))
			for _, sl := range slots {
				if sl.typ != CompTab {
					continue
				}
				if rn := ui.Untrack(r.live.nodeSig(sl.path).Get); rn != nil {
					out = append(out, rn)
				}
			}
			return out
		}
		out := make([]*ResolvedNode, 0, len(n.Children))
		for _, ch := range n.Children {
			if ch != nil && ch.Type == CompTab {
				out = append(out, ch)
			}
		}
		return out
	}

	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "tabs-box")
	initCur := ui.Untrack(readNode)
	tabsID := propString(initCur.Props, "id", "name")
	if tabsID == "" {
		tabsID = tabsKey
	}
	// 页签栏与内容面板分离订阅：流式新增 <Tab> 仅更新页签栏，只要激活页签路径未变，内容面板零重建。
	activePath := ui.NewMemo(func() string {
		_ = tabsSigFn()
		cur := readNode()
		defaultID := propString(cur.Props, "default", "value")
		_ = r.state.Rev()
		activeID := r.state.Tabs[tabsID]
		if activeID == "" {
			activeID = defaultID
		}
		tabs := collectTabs()
		if len(tabs) == 0 {
			return ""
		}
		for i, tb := range tabs {
			if tabIDFor(tb, i) == activeID {
				return tb.Path
			}
		}
		return tabs[0].Path
	})

	box := ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10))
	r.applyEnter(box, n)
	box.Children(func() {
		ui.DynamicOn(tabsSigFn, func(_ string) {
			tabs := collectTabs()
			if len(tabs) == 0 {
				return
			}
			ui.Row().Key(key+"-bar").Style(
				s.Width(s.Fill), s.Gap(theme.Space4), s.Wrap(true),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
				s.Padding(0, 0, theme.Space6, 0),
			).Children(func() {
				for i, tb := range tabs {
					tbPath := tb.Path
					tbReader := r.nodeReader(tb)
					id := tabIDFor(tb, i)
					lblFn := func() string {
						if l := propString(tbReader().Props, "label", "title"); l != "" {
							return l
						}
						return id
					}
					isSel := func() bool { return activePath.Get() == tbPath }
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:      fmt.Sprintf("%s-tab-%d", key, i),
						Label:    lblFn,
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
							inter := ui.Untrack(r.isInteractive)
							if r.opts.BeforeSwitch != nil {
								r.opts.BeforeSwitch()
							}
							if r.state.SetTab(tabsID, id, inter) && inter {
								r.persist()
							}
						},
						Children: func(st primitive.InteractiveState) {
							ui.Text(lblFn).Style(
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
		})
		r.renderTabStage(key, activePath.Get, func(path string) {
			if path == "" {
				r.renderChildren(n)
				return
			}
			panelRC := &renderCtx{
				pal: pal, state: r.state, opts: r.opts, interactive: r.interactive,
				labels: r.labels, live: r.live, seq: r.seq + 1000,
			}
			for _, tb := range collectTabs() {
				if tb.Path == path {
					panelRC.renderChildren(tb)
					return
				}
			}
		})
	})
}

// tabHeightSlack 是页签之间取齐高度的上限；相差更大时各用各的高度，避免矮的那页下方空出一大片。
const tabHeightSlack = float32(200)

// renderTabStage 渲染当前页签；看过的几页高度相近时取其中最高的，来回切换时下方文字不移动。
func (r *renderCtx) renderTabStage(key string, active func() string, panel func(path string)) {
	heights, width := map[string]float32{}, float32(0)
	reserved := ui.NewSignal(float32(0))
	stage := ui.Column().Key(key+"-stage").Style(s.Width(s.Fill), s.MinHeight(func() s.Length { return s.Px(reserved.Get()) }))
	measured := func(path string, size ui.Size) {
		if size.Width <= 0 {
			return // 刚挂载还没排版
		}
		if size.Width != width {
			width = size.Width
			clear(heights)
		}
		heights[path] = max(heights[path], size.Height)
		tallest := heights[path]
		for _, h := range heights {
			if h <= heights[path]+tabHeightSlack {
				tallest = max(tallest, h)
			}
		}
		reserved.Set(tallest)
	}
	stage.Children(func() {
		ui.DynamicOn(active, func(path string) {
			col := ui.Column().Key(key+"-panel-"+path).Style(s.Width(s.Fill), s.Gap(theme.Space12))
			ui.Watch(col.Size().Get, func(cur, _ ui.Size) { measured(path, cur) })
			col.Children(func() { panel(path) })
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
	readNode := r.nodeReader(n)
	lblFn := func() string { return propString(readNode().Props, "label", "text") }
	lineCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })
	key := r.nodeKey(n, "div")
	wrap := ui.Box().Key(key).Style(s.Width(s.Fill))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.Show(func() bool { return lblFn() == "" }, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineCol), s.Margin(theme.Space4, 0))
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8), s.Margin(theme.Space4, 0)).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(1), s.Background(lineCol))
				ui.Text(lblFn).Style(
					s.FontSize(theme.FontCaption),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					s.SingleLine(true),
				)
				ui.Box().Style(s.Grow(1), s.Height(1), s.Background(lineCol))
			})
		})
	})
}

func clampGap(v float64) float32 {
	if !(v >= 0 && v <= 48) {
		return theme.Space8
	}
	return float32(v)
}
