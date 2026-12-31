// chat_markdown_mermaid.go 在正文里显示 Mermaid 图：流程图与状态图跟着文字一步步往下画，其余图写完后展开；途中不露出源码。
package markdown

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/tokens/theme"
)

const (
	mermaidGrow     = 320 * time.Millisecond // 图变大一次用的时间，与图形移动的时间一致
	mermaidTail     = 300 * time.Millisecond // 写完后这段时间内仍算正在生成，最后一行才来得及画出来
	mermaidDraw     = 260 * time.Millisecond // 画出一个图形的时间
	mermaidStep     = 60 * time.Millisecond  // 同时到达的图形依次开始，相隔这么久
	mermaidQueue    = 240 * time.Millisecond // 一次到达很多时最多排这么久，其余一起开始
	mermaidHintWait = 260 * time.Millisecond // 等这么久还没有内容可画才出现提示，多数图用不上
	mermaidHintFade = 200 * time.Millisecond
	mermaidHintSize = nativeui.StreamingPlaceholderHeight // 与统一流式占位横条等高（32px），图从这里开始往下长
)

// mermaidLook 是一块 Mermaid 此刻的显示方式；方式不变时只更新内容，不重建。
type mermaidLook uint8

const (
	mermaidWaiting mermaidLook = iota // 还没有能画的内容
	mermaidFlow                       // 流程图与状态图，生成中和写完后是同一个画面
	mermaidPicture                    // 其余类型，写完才画
	mermaidPlugin
	mermaidSource
)

// mermaidText 是用来画图的源码；writing 表示后面还会接着写。
type mermaidText struct {
	code    string
	writing bool
}

type mermaidView struct {
	look mermaidLook
	flow *diagram.FlowScene
	// 以下仅在插件接管时有值，内容或插件变了就重建。
	pluginRev  uint64
	pluginCode string
}

func (a *view) buildMermaidBlock(cb *markdown.CodeBlockView, pal ui.Reader[theme.Palette], msgID int, sessionID, paneID string) {
	if pal == nil {
		pal = theme.Reader()
	}
	text := ui.NewMemo(func() mermaidText {
		code := cb.Code()
		if cb.Writing() {
			// 生成中不看最后一行：Code 会给它补上换行，分不出是否写完；写到一半的字也不该让图反复重排。
			return mermaidText{code: withoutLastLine(code), writing: true}
		}
		if cb.Open() && !drawsMermaid(code) {
			// 回复停在半路时，最后一行多半只写了一半，去掉它，前面已经画出的部分照旧。
			code = withoutLastLine(code)
		}
		return mermaidText{code: code}
	})
	now := ui.NewMemo(func() mermaidView {
		cur, rev := text.Get(), a.app.PluginsSignals().WatchCatalog()
		if code := strings.TrimSuffix(cur.code, "\n"); a.pluginDrawsBlock(cb, msgID, sessionID, paneID, code) {
			if cur.writing {
				return mermaidView{look: mermaidSource}
			}
			return mermaidView{look: mermaidPlugin, pluginRev: rev, pluginCode: code}
		}
		return readMermaid(cur, pal.Peek())
	})
	key := fmt.Sprintf("mermaid-%s-%d-%d", paneID, msgID, cb.SourceLine())
	arrival := newMermaidArrival(cb.Writing, theme.ReducedOf(pal))
	// 滚走再滚回时图已经画了一部分，直接显示，不从头再画一遍。
	resumed := ui.Untrack(now.Get).look == mermaidFlow
	ui.DynamicOn(func() mermaidLook { return now.Get().look }, func(look mermaidLook) {
		switch look {
		case mermaidSource:
			a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
		case mermaidPlugin:
			ui.DynamicOn(now.Get, func(cur mermaidView) {
				if !a.renderPluginCodeBlock(cb, msgID, sessionID, paneID, cur.pluginCode) {
					a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
				}
			})
		default:
			ui.Column().Key(key).Style(s.Width(s.Fill), s.Margin(theme.Space12, 0)).Children(func() {
				switch look {
				case mermaidFlow:
					buildMermaidFlow(key, pal, func() *diagram.FlowScene { return now.Get().flow }, arrival, resumed)
				case mermaidPicture:
					a.buildMermaidPicture(key, pal, func() string { return text.Get().code }, arrival)
				default:
					buildMermaidHint(key, arrival)
				}
			})
		}
		resumed = false
	})
}

func withoutLastLine(code string) string {
	return code[:strings.LastIndexByte(strings.TrimSuffix(code, "\n"), '\n')+1]
}

func drawsMermaid(code string) bool {
	_, err := diagram.ParseMermaid(code)
	return err == nil
}

// readMermaid 判断这段 Mermaid 此刻该怎么显示；画不成图的写法一认出来就显示源码，不等写完再换。
func readMermaid(text mermaidText, pal theme.Palette) mermaidView {
	if text.writing {
		switch flow, err := diagram.DraftMermaid(text.code); {
		case err != nil:
			return mermaidView{look: mermaidSource}
		case flow != nil:
			return mermaidView{look: mermaidFlow, flow: flow}
		}
		return mermaidView{look: mermaidWaiting}
	}
	res, err := diagram.RenderMermaid(text.code, pal)
	switch {
	case err != nil || res.Flow == nil && res.SVG == nil:
		return mermaidView{look: mermaidSource}
	case res.Flow != nil:
		return mermaidView{look: mermaidFlow, flow: res.Flow}
	}
	return mermaidView{look: mermaidPicture}
}

// pluginDrawsBlock 报告是否有插件接管这块内容的显示。
func (a *view) pluginDrawsBlock(cb *markdown.CodeBlockView, msgID int, sessionID, paneID, code string) bool {
	if a.host.MatchCodeBlock == nil || a.host.BuildCodeBlock == nil {
		return false
	}
	return a.host.MatchCodeBlock(a.buildPluginCodeBlockReq(cb, msgID, sessionID, paneID, code))
}

// newMermaidArrival 返回一个函数，报告图是否正在生成；历史内容与减少动效时恒为假，图直接是成品。
func newMermaidArrival(writing, reduced func() bool) func() bool {
	if !ui.Untrack(writing) {
		return func() bool { return false }
	}
	ctx := ui.Current()
	var until time.Time
	ui.Watch(writing, func(now, before bool) {
		if before && !now {
			until = ctx.Now().Add(mermaidTail)
		}
	})
	return func() bool {
		return ui.Untrack(func() bool { return !reduced() && (writing() || until.IsZero() || ctx.Now().Before(until)) })
	}
}

// buildMermaidHint 在还没有内容可画时显示一行提示；很快就能画出来的图不会闪过它。
func buildMermaidHint(key string, arriving func() bool) {
	c := ui.Current()
	locale := ui.NewMemo(c.Locale)
	clock := figure.Clock(arriving(), mermaidHintWait+mermaidHintFade)
	ui.Row().Style(s.Width(s.Fill), s.Height(mermaidHintSize), s.Align(s.Center), ui.LiveOpacity(func() float32 {
		return max(0, float32(clock()-mermaidHintWait)/float32(mermaidHintFade))
	})).Children(func() {
		ui.DynamicOn(locale.Get, func(lang string) {
			nativeui.RenderStreamingPlaceholder(key, nativeui.Labels{Streaming: locales.In(lang).MermaidDrawing()}, !arriving())
		})
	})
}

// mermaidPace 安排边写边画的先后：每行写完就立刻开始画，不等前面的画完，输出再快也不会空出一段。
type mermaidPace struct {
	*figure.Flow
	seen       map[mermaidShape]bool
	begin, now time.Time
	fresh      int // 这一帧里新到的图形数
}

type mermaidShape struct {
	name string
	i    int
}

// Grown 实现 diagram.FlowMotion。
func (m *mermaidPace) Grown(name string, i int) float32 {
	wait := time.Duration(0)
	if key := (mermaidShape{name, i}); m.Flow != nil && !m.seen[key] {
		m.seen[key] = true
		wait = min(mermaidQueue, time.Duration(m.fresh)*mermaidStep)
		m.fresh++
	}
	return m.Cue(name, i, m.now.Sub(m.begin)+wait, mermaidDraw)
}

func (m *mermaidPace) paint(p *ui.Painter, draw func()) {
	if m.now, m.fresh = p.Now(), 0; m.begin.IsZero() {
		m.begin = m.now
	}
	m.Paint(p, draw)
}

// buildMermaidFlow 画流程图或状态图。生成中每写完一行就接着往下画，写完后停在同一画面。
func buildMermaidFlow(
	key string,
	pal ui.Reader[theme.Palette],
	scene func() *diagram.FlowScene,
	arriving func() bool,
	resumed bool,
) {
	pace := &mermaidPace{Flow: figure.NewFlow(arriving), seen: map[mermaidShape]bool{}}
	from := ui.Untrack(scene)
	if from == nil {
		return
	}
	height := from.Height
	if !resumed && arriving() {
		height = mermaidHintSize
	}
	size := func(start float32, read func(*diagram.FlowScene) float32) *ui.Animated {
		grow := ui.Animation{Duration: mermaidGrow, Ease: ui.EaseOut}
		val := ui.NewAnimated(start, grow)
		ui.Watch(func() float32 {
			if sc := scene(); sc != nil {
				return read(sc)
			}
			return ui.Untrack(val.Get)
		}, func(to, _ float32) { theme.JumpOrAnimate(val, to, grow, !arriving()) })
		return val
	}
	w := size(from.Width, func(sc *diagram.FlowScene) float32 { return sc.Width })
	h := size(height, func(sc *diagram.FlowScene) float32 { return sc.Height })
	buildCenteredHScroll(key+"-sc", 0, 0, 0, func() {
		canvas := ui.Box().Key(key+"-canvas").Style(s.Width(w.Get), s.Height(h.Get), s.NoShrink(true))
		canvas.Draw(func(p *ui.Painter, r ui.Rect) {
			sc := ui.Untrack(scene)
			if sc == nil {
				return
			}
			pace.paint(p, func() {
				if resumed {
					sc.Shapes(pace.Present)
				}
				sc.Draw(p, r, pal.Peek(), pace)
			})
		})
		ui.Watch(scene, func(_, _ *diagram.FlowScene) { canvas.Repaint() })
		theme.RepaintOn(canvas, pal)
	})
}

type mermaidPictureKey struct {
	code      string
	animating bool
	darkMixQ  uint8
	card      s.Color
	ink       s.Color
	accent    s.Color
	line      s.Color
}

func mermaidPictureKeyOf(code string, cur theme.Palette) mermaidPictureKey {
	key := mermaidPictureKey{
		code:      code,
		animating: cur.Animating,
		darkMixQ:  uint8(theme.QuantizedDarkMix(cur.DarkMix)*4 + 0.5),
	}
	// 主题明暗渐变期省略逐帧插值色，仅按 4 阶 darkMixQ 重建；落定后恢复精确色板，避免 60fps 重复渲染 SVG。
	if !cur.Animating {
		key.card, key.ink, key.accent, key.line = cur.Card, cur.Ink, cur.Accent, cur.Line
	}
	return key
}

// buildMermaidPicture 显示写完才画的图；刚写完时从提示那一行的高度往下展开，历史内容直接是成品。
func (a *view) buildMermaidPicture(key string, pal ui.Reader[theme.Palette], code func() string, arriving func() bool) {
	const shortest, longest = 420 * time.Millisecond, 1200 * time.Millisecond
	play := arriving()
	clock := figure.Clock(play, longest)
	keyMemo := ui.NewMemo(func() mermaidPictureKey { return mermaidPictureKeyOf(code(), pal.Get()) })
	ui.DynamicOn(keyMemo.Get, func(mk mermaidPictureKey) {
		curP := pal.Peek()
		if mk.animating {
			curP = ui.Untrack(func() theme.Palette { return a.quantizedAnimPalette(curP) })
		}
		res, err := diagram.RenderMermaid(mk.code, curP)
		if err != nil || res.SVG == nil {
			return
		}
		// 越高的图展开得越久，不让页面一下子冲过去。
		span := min(longest, shortest+time.Duration(res.Height/2)*time.Millisecond)
		opened := func() float32 {
			u := min(1, float32(clock())/float32(span))
			return 1 - (1-u)*(1-u)*(1-u)
		}
		ui.Column().Style(s.Width(s.Fill), ui.LiveOpacity(opened), s.Dynamic(func() s.Attr {
			if k := opened(); k < 1 {
				return s.Of(s.Height(s.Px(theme.Lerp(mermaidHintSize, res.Height, k))), s.Overflow(s.ClipY))
			}
			return s.Attr{}
		})).Children(func() {
			buildCenteredHScroll(key+"-sc", 0, 0, 0, func() { buildMermaidImage(res) })
		})
	})
}

// buildMermaidImage 按原始逻辑尺寸画出整张图；超大图由 diagram 预先切片，这里只负责无缝拼接。
func buildMermaidImage(res diagram.MermaidResult) {
	if len(res.Tiles) == 0 {
		ui.Image(res.SVG).Fit(ui.Contain).Style(s.Width(res.Width), s.Height(res.Height), s.NoShrink(true))
		return
	}
	ui.Column().Style(s.Width(res.Width), s.Height(res.Height), s.NoShrink(true)).Children(func() {
		for i, row := range res.Tiles {
			ui.Row().Key(i).Style(s.NoShrink(true)).Children(func() {
				for j, tile := range row {
					// 因为像素框取整后各片宽高比会有细微差别，等比缩放会让接缝错位，所以这里填满像素框。
					ui.Image(tile.SVG).Fit(ui.FillBox).Style(
						s.Width(tile.Width), s.Height(tile.Height), s.NoShrink(true),
					).Key(j)
				}
			})
		}
	})
}
