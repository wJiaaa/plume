// chat_markdown_rich.go 装配对话与文档预览的离线数学公式（KaTeX/LaTeX）、Mermaid 图表与 ```ui 原生界面块渲染。
package markdown

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

// bindRichMarkdownOptions 启用 ExtDollarMath 并注册行内/块级公式、Mermaid 图表与 ```ui 原生界面块渲染回调。
func (a *view) bindRichMarkdownOptions(opts *markdown.Options, b *state.MdOptionBinding, kind OptionKind, allowNativeUI bool) {
	opts.Extensions = parser.Default | parser.ExtDollarMath
	opts.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		res, err := diagram.RenderMath(tex, false, size)
		if err != nil || res.SVG == nil {
			return markdown.InlineObject{}, false
		}
		svg := res.SVG
		return markdown.InlineObject{
			Width:  res.Width,
			Height: res.Ascent,
			Depth:  res.Descent,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				// 必须走 Painter.Image（drawSVG 管线）而非 Painter.Icon：
				// MyGo 的 drawIcon 经 text.System.Mask 持锁后再调 svgFonts.Shape 会死锁含 <text> 的 SVG。
				painter.Image(svg, r, ui.Contain)
			},
		}, true
	}
	opts.Math = func(c *ui.Context, tex string) {
		a.buildDisplayMathBlock(c, tex, b.P, kind)
	}
	if opts.Code == nil {
		opts.Code = map[string]func(c *ui.Context, cb *markdown.CodeBlockView){}
	}
	opts.Code["mermaid"] = func(c *ui.Context, cb *markdown.CodeBlockView) {
		a.buildMermaidBlock(c, cb, b.P, b.MsgID, b.SessionID, b.PaneID)
	}
	if allowNativeUI {
		opts.Code["ui"] = func(c *ui.Context, cb *markdown.CodeBlockView) {
			a.buildNativeUIBlock(c, cb, b, kind)
		}
	} else {
		delete(opts.Code, "ui")
	}
}

// bindDocRichMarkdownOptions 为文件面板 Markdown 预览开启数学公式与 Mermaid 矢量渲染（不启用交互 ```ui）。
func (a *view) bindDocRichMarkdownOptions(opts *markdown.Options, p theme.Palette) {
	b := &state.MdOptionBinding{P: p}
	a.bindRichMarkdownOptions(opts, b, KindReply, false)
}

func (a *view) buildDisplayMathBlock(c *ui.Context, tex string, p theme.Palette, kind OptionKind) {
	fontSize := a.Prefs.FontSizeValue()
	if fontSize <= 0 {
		fontSize = theme.FontTitle
	}
	res, err := diagram.RenderMath(tex, true, fontSize*1.08)
	if err != nil || res.SVG == nil {
		// 解析或 trust:false 失败时安静退回等宽源码文本，宽公式允许横向滚动。
		ui.ScrollHorizontal(c).FillWidth().Padding(theme.Space6, theme.Space8).Children(func() {
			ui.Text(c, tex).Font("monospace").FontSize(theme.FontSmall).TextColor(p.InkMuted).NoWrap().Margin(0, ui.Auto).Selectable()
		})
		return
	}
	col := p.Ink
	if kind == KindThinking {
		col = p.InkFaint
	}
	ui.ScrollHorizontal(c).FillWidth().Margin(theme.Space6, 0).Padding(theme.Space6, theme.Space4).Children(func() {
		ui.Row(c).MinWidthPercent(100).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			// 必须走 ui.Image（drawSVG 管线）配合 TextColor 传递 currentColor，避免 drawIcon 对含 <text> SVG 死锁。
			ui.Image(c, res.SVG).Size(res.Width, res.Height).Fit(ui.Contain).TextColor(col).Shrink(0)
		})
	})
}

func (a *view) buildMermaidBlock(c *ui.Context, cb *markdown.CodeBlockView, p theme.Palette, msgID int, sessionID, paneID string) {
	if cb.Open && markdown.StreamingActive(c) {
		// 流式未闭合时保持普通代码块，杜绝残缺语法渲染抖动。
		a.buildCodeBlock(c, cb, p, msgID, sessionID, paneID)
		return
	}
	res, err := diagram.RenderMermaid(cb.Code(), p)
	if err != nil || res.SVG == nil {
		a.buildCodeBlock(c, cb, p, msgID, sessionID, paneID)
		return
	}
	boxKey := fmt.Sprintf("mermaid-%s-%d-%d", paneID, msgID, cb.Index)
	wrap := ui.Column(c.Key(boxKey)).FillWidth().Margin(theme.Space6, 0).
		Radius(p.RCard).Background(p.Card.Alpha(theme.Lerp(0.35, 0.28, p.DarkMix))).
		Border(1, p.LineSoft).Clip()
	wrap.Children(func() {
		ui.ScrollHorizontal(c.Key(boxKey+"-sc")).FillWidth().Padding(theme.Space12, theme.Space12).Children(func() {
			ui.Row(c).MinWidthPercent(100).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Image(c, res.SVG).Size(res.Width, res.Height).Fit(ui.Contain).Shrink(0)
			})
		})
	})
}

func (a *view) buildNativeUIBlock(c *ui.Context, cb *markdown.CodeBlockView, b *state.MdOptionBinding, kind OptionKind) {
	// 插件热停用或思考过程块：立即整块退回源码展示。
	if !a.IsNativeUIPluginEnabled() || kind == KindThinking {
		a.buildCodeBlock(c, cb, b.P, b.MsgID, b.SessionID, b.PaneID)
		return
	}
	view := a.resolveSessionView(b.SessionID)
	resolvedSID := strings.TrimSpace(b.SessionID)
	if view != nil && view.Id != "" {
		resolvedSID = view.Id
	}
	ownerMsg := findOwnerMessage(view, b.MsgID)
	isSubsession := b.ChildMode
	if !isSubsession && resolvedSID != "" {
		if sum, ok := a.FindSession(resolvedSID); ok && (sum.IsSubsession() || sum.IsChild()) {
			isSubsession = true
		}
	}

	streaming := markdown.StreamingActive(c)
	msgs := locales.In(c.Locale())
	labels := nativeUILabelsFor(msgs)
	renderKey := fmt.Sprintf("nui-%s-%d-%d", b.PaneID, b.MsgID, cb.Index)
	if view != nil {
		renderKey = fmt.Sprintf("nui-%s-%s-%d-%d", b.PaneID, view.UiKey(), b.MsgID, cb.Index)
	}

	// 流式尚未闭合围栏：展示平滑占位动画指示，闭合后自动展开。
	if streaming && cb.Open {
		if kind == KindReply && !isSubsession {
			nativeui.RenderStreamingPlaceholder(c, b.P, renderKey, labels, a.ReduceMotion(c))
			return
		}
		a.buildCodeBlock(c, cb, b.P, b.MsgID, b.SessionID, b.PaneID)
		return
	}

	// 异步加载该会话已持久化的原生界面块状态（最多 200 块）。
	a.ensureSessionNativeUIStatesLoaded(view, resolvedSID)

	persistKey := fmt.Sprintf("msg:%d:idx:%d", b.MsgID, cb.Index)
	if ownerMsg != nil && ownerMsg.Seq >= 0 {
		persistKey = fmt.Sprintf("seq:%d:idx:%d", ownerMsg.Seq, cb.Index)
	}
	blockState := resolveBlockState(view, persistKey)

	// 仅顶层助手完整回复允许交互；用户气泡、子会话、流式未完与中断/失败后一律禁用。
	interactive := kind == KindReply && !isSubsession && !streaming &&
		ownerMsg != nil && !ownerMsg.Mine && ownerMsg.Done && !ownerMsg.Stopped && ownerMsg.Failed == ""

	opts := nativeui.RenderOptions{
		Key:           renderKey,
		Interactive:   interactive,
		ReducedMotion: a.ReduceMotion(c),
		Labels:        labels,
		OnStateChange: func(raw json.RawMessage) {
			if view != nil {
				if view.NativeUI.Raw == nil {
					view.NativeUI.Raw = map[string]json.RawMessage{}
				}
				view.NativeUI.Raw[persistKey] = append(json.RawMessage(nil), raw...)
			}
			if resolvedSID != "" && a.Bus.SaveNativeUIState != nil {
				a.Bus.SaveNativeUIState(resolvedSID, persistKey, raw)
			}
		},
		OnSend: func(displayText, modelText string) bool {
			if !interactive {
				return false
			}
			if a.Bus.SendNativeUIMessage != nil {
				return a.Bus.SendNativeUIMessage(c, resolvedSID, persistKey, displayText, modelText)
			}
			return false
		},
	}

	if diag, err := nativeui.Render(c, b.P, cb.Code(), blockState, opts); err != nil {
		if diag != nil && kind == KindReply && !isSubsession && resolvedSID != "" && a.Bus.RecordNativeUIDiagnostic != nil {
			a.Bus.RecordNativeUIDiagnostic(resolvedSID, persistKey, diag.Message)
		}
		a.buildCodeBlock(c, cb, b.P, b.MsgID, b.SessionID, b.PaneID)
	}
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
	if view == nil || sessionID == "" || view.NativeUI.Loaded || view.NativeUI.Loading || a.Store == nil {
		return
	}
	view.NativeUI.Loading = true
	store := a.Store
	update := a.Update
	applyLoaded := func(loaded map[string]json.RawMessage, err error) {
		view.NativeUI.Loading = false
		view.NativeUI.Loaded = true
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
			if view.NativeUI.Live != nil {
				if cur, ok := view.NativeUI.Live[k].(*nativeui.BlockState); ok && cur != nil && !cur.Dirty {
					view.NativeUI.Live[k] = nativeui.UnmarshalState(raw)
				}
			}
		}
	}
	if update == nil {
		loaded, err := store.LoadNativeUIStates(context.Background(), sessionID)
		applyLoaded(loaded, err)
		return
	}
	go func() {
		loaded, err := store.LoadNativeUIStates(context.Background(), sessionID)
		update(func() { applyLoaded(loaded, err) })
	}()
}
