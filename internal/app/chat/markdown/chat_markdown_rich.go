// chat_markdown_rich.go 装配对话与文档预览的离线数学公式（KaTeX/LaTeX）、Mermaid 图表与 ```ui 原生界面块渲染。
package markdown

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

const inlineMathCacheCap = 400

type inlineMathSVGEntry struct {
	svg  *ui.SVG
	tick atomic.Int64
}

type inlineMathCache struct {
	items sync.Map
	count atomic.Int32
	clock atomic.Int64
}

var coloredInlineMathCache = &inlineMathCache{}

func (c *inlineMathCache) get(key string) (*ui.SVG, bool) {
	if raw, ok := c.items.Load(key); ok {
		entry := raw.(*inlineMathSVGEntry)
		entry.tick.Store(c.clock.Add(1))
		return entry.svg, true
	}
	return nil, false
}

func (c *inlineMathCache) put(key string, svg *ui.SVG) {
	if svg == nil {
		return
	}
	entry := &inlineMathSVGEntry{svg: svg}
	entry.tick.Store(c.clock.Add(1))
	if _, loaded := c.items.LoadOrStore(key, entry); !loaded {
		if c.count.Add(1) > inlineMathCacheCap {
			cutoff := c.clock.Load() - inlineMathCacheCap/2
			c.items.Range(func(k, v any) bool {
				if v.(*inlineMathSVGEntry).tick.Load() <= cutoff {
					if _, removed := c.items.LoadAndDelete(k); removed {
						c.count.Add(-1)
					}
				}
				return true
			})
		}
		return
	}
	c.items.Store(key, entry)
}

func coloredInlineMathSVG(tex, rawSVG string, fallback *ui.SVG, size float32, col s.Color) *ui.SVG {
	if rawSVG == "" || !strings.Contains(rawSVG, "currentColor") {
		return fallback
	}
	key := fmt.Sprintf("%s|%.1f|%02x%02x%02x%02x", tex, size, col.R, col.G, col.B, col.A)
	if cached, ok := coloredInlineMathCache.get(key); ok {
		return cached
	}
	parsed, err := ui.ParseSVG([]byte(strings.ReplaceAll(rawSVG, "currentColor", cssRGBA(col))))
	if err != nil || parsed == nil {
		return fallback
	}
	coloredInlineMathCache.put(key, parsed)
	return parsed
}

// bindRichMarkdownOptions 启用 ExtDollarMath 并注册行内/块级公式、Mermaid 图表与 ```ui 原生界面块渲染回调。
func (a *view) bindRichMarkdownOptions(opts *markdown.Options, b *state.MdOptionBinding, kind OptionKind, allowNativeUI bool) {
	opts.Extensions = parser.Default | parser.ExtDollarMath
	opts.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		res, err := diagram.RenderMath(tex, false, size)
		if err != nil || res.SVG == nil {
			return markdown.InlineObject{}, false
		}
		rawSVG, fallbackSVG := res.RawSVG, res.SVG
		_ = coloredInlineMathSVG(tex, rawSVG, fallbackSVG, size, inlineMathTargetColor(b.P, kind))
		return markdown.InlineObject{
			Width:  res.Width,
			Height: res.Ascent,
			Depth:  res.Descent,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				// 必须走 Painter.Image（drawSVG 管线）而非 Painter.Icon：
				// MyGo 的 drawIcon 经 text.System.Mask 持锁后再调 svgFonts.Shape 会死锁含 <text> 的 SVG；
				// 绘制前按当前 Palette（含 DarkMix 插值）替换 currentColor 并走量化 LRU 缓存，确保深色与过渡态可读。
				svg := coloredInlineMathSVG(tex, rawSVG, fallbackSVG, size, inlineMathTargetColor(b.P, kind))
				painter.Image(svg, r, ui.Contain)
			},
		}, true
	}
	opts.Math = func(tex string) { a.buildDisplayMathBlock(tex, b.P, kind) }
	if opts.Code == nil {
		opts.Code = map[string]func(cb *markdown.CodeBlockView){}
	}
	opts.Code["mermaid"] = func(cb *markdown.CodeBlockView) {
		a.buildMermaidBlock(cb, b.P, b.MsgID, b.SessionID, b.PaneID)
	}
	if allowNativeUI {
		opts.Code["ui"] = func(cb *markdown.CodeBlockView) { a.buildNativeUIBlock(cb, b, kind) }
	} else {
		delete(opts.Code, "ui")
	}
}

func buildCenteredHScroll(key string, reduced bool, marginV, padV, padH float32, child func()) {
	sc := ui.ScrollView()
	if key != "" {
		sc.Key(key)
	}
	attrs := []s.Attr{s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Padding(padV, padH)}
	if marginV > 0 {
		attrs = append(attrs, s.Margin(marginV, 0))
	}
	sc.Style(attrs...)
	overX := anim.AttachNativeHorizontalPhysics(sc, nil, anim.NativeScrollHorizontalOptions{Reduced: reduced})
	sc.Children(func() {
		ui.Row().Style(
			s.MinWidth(s.Percent(100)), s.Justify(s.Center), s.Align(s.Center),
			ui.LivePose(func() s.Transform {
				if ox := overX.Get(); ox != 0 {
					return s.Transform{X: -ox}
				}
				return s.Transform{}
			}),
		).Children(child)
	})
}

func (a *view) buildDisplayMathBlock(tex string, p theme.Palette, kind OptionKind) {
	fontSize := a.Prefs.FontSizeValue()
	if fontSize <= 0 {
		fontSize = theme.FontTitle
	}
	res, err := diagram.RenderMath(tex, true, fontSize*1.08)
	if err != nil || res.SVG == nil {
		// 解析或 trust:false 失败时安静退回等宽源码文本，宽公式允许横向滚动。
		buildCenteredHScroll("", p.Reduced, 0, theme.Space6, theme.Space8, func() {
			ui.Text(tex).Style(s.Font("monospace"), s.FontSize(theme.FontSmall), s.TextColor(p.InkMuted), s.NoWrap(true)).Selectable()
		})
		return
	}
	col := p.Ink
	if kind == KindThinking {
		col = p.InkFaint
	}
	buildCenteredHScroll("", p.Reduced, theme.Space6, theme.Space6, theme.Space4, func() {
		// 必须走 ui.Image（drawSVG 管线）配合 TextColor 传递 currentColor，避免 drawIcon 对含 <text> SVG 死锁。
		ui.Image(res.SVG).Fit(ui.Contain).Style(s.Width(res.Width), s.Height(res.Height), s.TextColor(col), s.NoShrink(true))
	})
}

func (a *view) buildMermaidBlock(cb *markdown.CodeBlockView, p theme.Palette, msgID int, sessionID, paneID string) {
	srcLine := cb.SourceLine()
	ui.Dynamic(func() {
		open := cb.Open()
		code := cb.Code()
		_ = a.Signals.Watch(kit.DomainPlugins)
		if open {
			// 流式未闭合时保持普通代码块，杜绝残缺语法渲染抖动。
			a.renderPlainCodeBlock(cb, p, msgID, sessionID, paneID)
			return
		}
		if a.renderPluginCodeBlock(cb, p, msgID, sessionID, paneID, strings.TrimSuffix(code, "\n")) {
			return
		}
		res, err := diagram.RenderMermaid(code, p)
		if err != nil || res.SVG == nil {
			a.renderPlainCodeBlock(cb, p, msgID, sessionID, paneID)
			return
		}
		boxKey := fmt.Sprintf("mermaid-%s-%d-%d", paneID, msgID, srcLine)
		ui.Column().Key(boxKey).Style(
			s.Width(s.Fill), s.Margin(theme.Space6, 0), s.Radius(p.RCard),
			s.Background(p.Card.Alpha(theme.Lerp(0.35, 0.28, p.DarkMix))),
			s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		).Children(func() {
			buildCenteredHScroll(boxKey+"-sc", p.Reduced, 0, theme.Space12, theme.Space12, func() {
				ui.Image(res.SVG).Fit(ui.Contain).Style(s.Width(res.Width), s.Height(res.Height), s.NoShrink(true))
			})
		})
	})
}

func (a *view) buildNativeUIBlock(cb *markdown.CodeBlockView, b *state.MdOptionBinding, kind OptionKind) {
	srcLine := cb.SourceLine()
	c := ui.Current()
	ui.Dynamic(func() {
		open := cb.Open()
		code := cb.Code()
		_ = a.Signals.Watch(kit.DomainPlugins)
		_ = a.Signals.Watch(kit.DomainChat)

		// 插件热停用或思考过程块：立即整块退回源码展示。
		if !a.IsNativeUIPluginEnabled() || kind == KindThinking {
			a.renderPlainCodeBlock(cb, b.P, b.MsgID, b.SessionID, b.PaneID)
			return
		}
		sv := a.resolveSessionView(b.SessionID)
		resolvedSID := strings.TrimSpace(b.SessionID)
		if sv != nil && sv.Id != "" {
			resolvedSID = sv.Id
		}
		ownerMsg := findOwnerMessage(sv, b.MsgID)
		isSubsession := b.ChildMode
		if !isSubsession && resolvedSID != "" {
			if sum, ok := a.FindSession(resolvedSID); ok && (sum.IsSubsession() || sum.IsChild()) {
				isSubsession = true
			}
		}

		streaming := open || (ownerMsg != nil && !ownerMsg.Done)
		locale := ""
		if cur := activeUICtx(c); cur != nil {
			locale = cur.Locale()
		}
		labels := nativeUILabelsFor(locales.In(locale))
		renderKey := fmt.Sprintf("nui-%s-%d-%d", b.PaneID, b.MsgID, srcLine)
		if sv != nil {
			renderKey = fmt.Sprintf("nui-%s-%s-%d-%d", b.PaneID, sv.UiKey(), b.MsgID, srcLine)
		}

		// 流式尚未闭合围栏：展示平滑占位动画指示，闭合后自动展开。
		if open {
			if kind == KindReply && !isSubsession {
				nativeui.RenderStreamingPlaceholder(b.P, renderKey, labels, a.ReduceMotion())
				return
			}
			a.renderPlainCodeBlock(cb, b.P, b.MsgID, b.SessionID, b.PaneID)
			return
		}

		// 异步加载该会话已持久化的原生界面块状态（最多 200 块）。
		a.ensureSessionNativeUIStatesLoaded(sv, resolvedSID)

		msgPersistKey := fmt.Sprintf("msg:%d:idx:%d", b.MsgID, srcLine)
		persistKey := msgPersistKey
		if ownerMsg != nil && ownerMsg.Seq >= 0 {
			persistKey = fmt.Sprintf("seq:%d:idx:%d", ownerMsg.Seq, srcLine)
			if sv != nil && sv.NativeUI.Live != nil && b.MsgID > 0 {
				if prev, ok := sv.NativeUI.Live[msgPersistKey]; ok {
					if _, exists := sv.NativeUI.Live[persistKey]; !exists {
						sv.NativeUI.Live[persistKey] = prev
					}
					delete(sv.NativeUI.Live, msgPersistKey)
				}
			}
		}
		diagKey := persistKey
		if b.MsgID > 0 {
			diagKey = msgPersistKey
		}
		blockState := resolveBlockState(sv, persistKey)
		paneKey := a.resolveNativeUIPaneKey(b.PaneID)

		// 仅顶层助手完整回复允许交互；用户气泡、子会话、流式未完与中断/失败后一律禁用。
		interactive := kind == KindReply && !isSubsession && !streaming &&
			ownerMsg != nil && !ownerMsg.Mine && ownerMsg.Done && !ownerMsg.Stopped && ownerMsg.Failed == ""

		opts := nativeui.RenderOptions{
			Key:           renderKey,
			PaneKey:       paneKey,
			Interactive:   interactive,
			ReducedMotion: a.ReduceMotion(),
			Labels:        labels,
			OnStateChange: func(raw json.RawMessage) {
				if sv != nil {
					if sv.NativeUI.Raw == nil {
						sv.NativeUI.Raw = map[string]json.RawMessage{}
					}
					sv.NativeUI.Raw[persistKey] = append(json.RawMessage(nil), raw...)
				}
				if resolvedSID != "" && a.host.SaveNativeUIState != nil {
					a.host.SaveNativeUIState(resolvedSID, persistKey, raw)
				}
			},
			OnSend: func(displayText, modelText string) bool {
				if !interactive || a.host.SendNativeUIMessage == nil {
					return false
				}
				return a.host.SendNativeUIMessage(resolvedSID, persistKey, displayText, modelText)
			},
		}

		if diag, err := nativeui.Render(b.P, code, blockState, opts); err != nil {
			if diag != nil && kind == KindReply && !isSubsession && resolvedSID != "" && a.host.RecordNativeUIDiagnostic != nil {
				a.host.RecordNativeUIDiagnostic(resolvedSID, diagKey, diag.Message)
			}
			a.renderPlainCodeBlock(cb, b.P, b.MsgID, b.SessionID, b.PaneID)
		}
	})
}

func (a *view) resolveNativeUIPaneKey(paneID string) string {
	if k := strings.TrimSpace(paneID); k != "" {
		return k
	}
	if rp := a.Overlays.RenderPane; rp != nil && rp.IsPopout() {
		return "popout:" + rp.SessionID
	}
	if wp := a.WindowPopoutPane(); wp != nil {
		return wp.ID
	}
	return "primary"
}

func nativeUILabelsFor(m locales.Messages) nativeui.Labels {
	return nativeui.Labels{
		Streaming:   m.RichUiStreaming(),
		Sent:        m.RichUiSent(),
		Send:        m.RichUiSend(),
		EmptyTable:  m.RichUiEmptyTable(),
		SelectEmpty: m.RichUiSelectPlaceholder(),
		On:          m.RichUiOn(),
		Off:         m.RichUiOff(),
	}
}

func resolveBlockState(view *state.SessionView, persistKey string) *nativeui.BlockState {
	if view == nil {
		return nativeui.NewBlockState()
	}
	if view.NativeUI.Live == nil {
		view.NativeUI.Live = map[string]any{}
	}
	if existing, ok := view.NativeUI.Live[persistKey].(*nativeui.BlockState); ok && existing != nil {
		return existing
	}
	var st *nativeui.BlockState
	if raw, ok := view.NativeUI.Raw[persistKey]; ok && len(raw) > 0 {
		st = nativeui.UnmarshalState(raw)
	} else {
		st = nativeui.NewBlockState()
	}
	view.NativeUI.Live[persistKey] = st
	return st
}

func (a *view) ensureSessionNativeUIStatesLoaded(view *state.SessionView, sessionID string) {
	if view == nil || sessionID == "" || view.NativeUI.Loaded || view.NativeUI.Loading || a.RT == nil || a.RT.Store == nil {
		return
	}
	view.NativeUI.Loading = true
	rt, store, lifeCtx := a.RT, a.RT.Store, a.RT.LifeCtx
	if lifeCtx == nil {
		lifeCtx = context.Background()
	}
	update := rt.DispatchFn()
	applyLoaded := func(loaded map[string]json.RawMessage, err error, notify bool) {
		view.NativeUI.Loading, view.NativeUI.Loaded = false, true
		if err != nil || len(loaded) == 0 {
			return
		}
		if view.NativeUI.Raw == nil {
			view.NativeUI.Raw = map[string]json.RawMessage{}
		}
		for k, raw := range loaded {
			if _, exists := view.NativeUI.Raw[k]; !exists {
				view.NativeUI.Raw[k] = raw
			}
			if cur, ok := view.NativeUI.Live[k].(*nativeui.BlockState); ok && cur != nil && !cur.Dirty {
				view.NativeUI.Live[k] = nativeui.UnmarshalState(raw)
			}
		}
		if notify {
			a.Signals.Notify(kit.DomainChat)
		}
	}
	if update == nil {
		loaded, err := store.LoadNativeUIStates(lifeCtx, sessionID)
		applyLoaded(loaded, err, false)
		return
	}
	rt.Spawn(func() {
		loaded, err := store.LoadNativeUIStates(lifeCtx, sessionID)
		update(func() { applyLoaded(loaded, err, true) })
	})
}
