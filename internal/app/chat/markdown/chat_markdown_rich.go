// chat_markdown_rich.go 装配对话与文档预览的离线数学公式（KaTeX/LaTeX）、Mermaid 图表与 ```ui 原生界面块渲染。
package markdown

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

// bindRichMarkdownOptions 启用 ExtDollarMath 并注册行内/块级公式、Mermaid 图表与 ```ui 原生界面块渲染回调。
// 全部按值捕获上下文参数，杜绝同窗格多条消息共享可变绑定导致的串号。
func (a *view) bindRichMarkdownOptions(
	opts *markdown.Options,
	pal ui.Reader[theme.Palette],
	cwd, sessionID, paneID string,
	childMode bool,
	msgID int,
	kind OptionKind,
	allowNativeUI bool,
) {
	_ = cwd
	if pal == nil {
		pal = theme.Reader()
	}
	opts.Extensions = parser.Default | parser.ExtDollarMath
	opts.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		// 对齐 Electron markdown.css .markdown .katex { font-size: 1.06em }，行内与块级公式统一 1.06 倍。
		scaled := size * 1.06
		res, err := diagram.RenderMath(tex, false, scaled)
		if err != nil || res.SVG == nil {
			return markdown.InlineObject{}, false
		}
		rawSVG, fallbackSVG := res.RawSVG, res.SVG
		_ = coloredInlineMathSVG(tex, rawSVG, fallbackSVG, scaled, inlineMathTargetColor(pal.Peek(), kind))
		return markdown.InlineObject{
			Width:  res.Width,
			Height: res.Ascent,
			Depth:  res.Descent,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				// 必须走 Painter.Image（drawSVG 管线）而非 Painter.Icon：
				// MyGo 的 drawIcon 经 text.System.Mask 持锁后再调 svgFonts.Shape 会死锁含 <text> 的 SVG；
				// 绘制前按当前 Palette（含 DarkMix 插值）替换 currentColor 并走量化 LRU 缓存，确保深色与过渡态可读。
				svg := coloredInlineMathSVG(tex, rawSVG, fallbackSVG, scaled, inlineMathTargetColor(pal.Peek(), kind))
				painter.Image(svg, r, ui.Contain)
			},
		}, true
	}
	opts.Math = func(tex string) { a.buildDisplayMathBlock(tex, pal, kind) }
	if opts.Code == nil {
		opts.Code = map[string]func(cb *markdown.CodeBlockView){}
	}
	opts.Code["mermaid"] = func(cb *markdown.CodeBlockView) {
		a.buildMermaidBlock(cb, pal, msgID, sessionID, paneID)
	}
	if allowNativeUI {
		opts.Code["ui"] = func(cb *markdown.CodeBlockView) {
			a.buildNativeUIBlock(cb, pal, msgID, sessionID, paneID, childMode, kind)
		}
	} else {
		delete(opts.Code, "ui")
	}
}

type mermaidBlockKey struct {
	code      string
	pluginRev uint64
	animating bool
	darkMixQ  uint8
	card      s.Color
	ink       s.Color
	accent    s.Color
	line      s.Color
}

func (a *view) buildMermaidBlock(cb *markdown.CodeBlockView, pal ui.Reader[theme.Palette], msgID int, sessionID, paneID string) {
	if pal == nil {
		pal = theme.Reader()
	}
	srcLine := cb.SourceLine()
	ui.DynamicOn(cb.Open, func(open bool) {
		if open {
			// 流式未闭合时保持普通代码块，不读 cb.Code() 避免每 token 销毁重建。
			a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
			return
		}
		keyMemo := ui.NewMemo(func() mermaidBlockKey {
			cur := pal.Get()
			mk := mermaidBlockKey{
				code:      cb.Code(),
				pluginRev: a.app.PluginsSignals().WatchCatalog(),
				animating: cur.Animating,
				darkMixQ:  uint8(theme.QuantizedDarkMix(cur.DarkMix)*4 + 0.5),
			}
			// 主题明暗渐变期省略逐帧插值色，仅按 4 阶 darkMixQ 重建；落定后恢复精确色板，避免 60fps 重复渲染 SVG。
			if !cur.Animating {
				mk.card = cur.Card
				mk.ink = cur.Ink
				mk.accent = cur.Accent
				mk.line = cur.Line
			}
			return mk
		})
		ui.DynamicOn(keyMemo.Get, func(mk mermaidBlockKey) {
			curP := pal.Peek()
			if mk.animating {
				curP = ui.Untrack(func() theme.Palette { return a.quantizedAnimPalette(curP) })
			}
			if a.renderPluginCodeBlock(cb, msgID, sessionID, paneID, strings.TrimSuffix(mk.code, "\n")) {
				return
			}
			res, err := diagram.RenderMermaid(mk.code, curP)
			if err != nil || res.SVG == nil {
				a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
				return
			}
			boxKey := fmt.Sprintf("mermaid-%s-%d-%d", paneID, msgID, srcLine)
			ui.Column().Key(boxKey).Style(s.Width(s.Fill), s.Margin(theme.Space12, 0)).Children(func() {
				buildCenteredHScroll(boxKey+"-sc", 0, 0, 0, func() {
					ui.Image(res.SVG).Fit(ui.Contain).Style(s.Width(res.Width), s.Height(res.Height), s.NoShrink(true))
				})
			})
		})
	})
}

type nativeUIOuterKey struct {
	enabled bool
	locale  string
}

func (a *view) buildNativeUIBlock(
	cb *markdown.CodeBlockView,
	pal ui.Reader[theme.Palette],
	msgID int,
	sessionID, paneID string,
	childMode bool,
	kind OptionKind,
) {
	if pal == nil {
		pal = theme.Reader()
	}
	srcLine := cb.SourceLine()
	c := ui.Current()
	readLocale := func() string {
		if c != nil {
			return c.Locale()
		}
		return ""
	}
	resolveSubsession := func(resolvedSID string) bool {
		if childMode {
			return true
		}
		if resolvedSID != "" {
			if sum, ok := a.app.FindSession(resolvedSID); ok && sum.IsChild() {
				return true
			}
		}
		return false
	}
	isStewarded := func(resolvedSID string) bool {
		if a.app.AgentRuntime.Steward.Active {
			return true
		}
		if resolvedSID != "" {
			if sum, ok := a.app.FindSession(resolvedSID); ok && strings.TrimSpace(sum.Steward) != "" {
				return true
			}
		}
		return false
	}
	currentPersistKey := func(owner *statetranscript.ChatMessage) string {
		if owner != nil && owner.Seq >= 0 {
			return fmt.Sprintf("seq:%d:idx:%d", owner.Seq, srcLine)
		}
		return fmt.Sprintf("msg:%d:idx:%d", msgID, srcLine)
	}

	// 外层仅按「是否启用、语言」重建；流式写作中、闭合、拿到落库序号与存档恢复全程复用同一 RenderLive 与 BlockState。
	outerMemo := ui.NewMemo(func() nativeUIOuterKey {
		return nativeUIOuterKey{
			enabled: a.app.NativeUIEnabled() && kind != KindThinking,
			locale:  readLocale(),
		}
	})

	ui.DynamicOn(outerMemo.Get, func(okState nativeUIOuterKey) {
		if !okState.enabled {
			a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
			return
		}
		sv := a.resolveSessionView(sessionID)
		resolvedSID := strings.TrimSpace(sessionID)
		if sv != nil && sv.Id != "" {
			resolvedSID = sv.Id
		}
		if kind != KindReply || resolveSubsession(resolvedSID) {
			a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
			return
		}
		msgPersistKey := fmt.Sprintf("msg:%d:idx:%d", msgID, srcLine)
		ownerInit := findOwnerMessage(sv, msgID)
		initPersistKey := currentPersistKey(ownerInit)
		blockState := resolveBlockState(sv, initPersistKey)
		a.ensureSessionNativeUIStatesLoaded(sv, resolvedSID)

		var (
			capturedEpoch uint64
			epochLocked   bool
			flushedSeqKey bool
			reportedDiag  string
		)
		hasStore := a.app.RT != nil && a.app.RT.Data != nil && a.app.RT.Data.Store != nil
		watchMeta := func() struct {
			interactive bool
			canSend     bool
			persistKey  string
			open        bool
		} {
			_ = a.app.PluginsSignals().WatchSteward()
			_ = a.app.SidebarSignals().WatchSessions()
			svCur := a.resolveSessionView(sessionID)
			ownerCur := findOwnerMessage(svCur, msgID)
			needLoad := svCur != nil && !svCur.NativeUI.Loaded && hasStore
			if ownerCur == nil || !ownerCur.Done || (ownerCur.Seq < 0 && msgID > 0) || needLoad {
				_ = a.app.WatchViewsRev()
				if sig := a.app.ViewSignal(resolvedSID, svCur); sig != nil {
					_, _ = sig.WatchMessages(), sig.WatchMeta()
				}
				if ownerCur != nil && !ownerCur.Done {
					_ = ownerCur.EnsureStream().Done.Get()
				}
				svCur = a.resolveSessionView(sessionID)
				ownerCur = findOwnerMessage(svCur, msgID)
			}
			sid := resolvedSID
			if svCur != nil && svCur.Id != "" {
				sid = svCur.Id
			}
			sub := resolveSubsession(sid)
			stew := isStewarded(sid)
			interactive := kind == KindReply && !sub && !stew && (ownerCur == nil || !ownerCur.Mine)
			canSend := interactive && ownerCur != nil && ownerCur.Done && !ownerCur.Stopped && ownerCur.Failed == ""
			return struct {
				interactive bool
				canSend     bool
				persistKey  string
				open        bool
			}{
				interactive: interactive,
				canSend:     canSend,
				persistKey:  currentPersistKey(ownerCur),
				open:        cb.Open(),
			}
		}
		syncLifecycle := func(open bool, persistKey string) {
			svCur := a.resolveSessionView(sessionID)
			sid := resolvedSID
			if svCur != nil && svCur.Id != "" {
				sid = svCur.Id
			}
			if !open && sid != "" && !epochLocked {
				capturedEpoch = a.app.SessionContextEpoch(sid)
				epochLocked = true
			}
			if persistKey != msgPersistKey && msgID > 0 && svCur != nil {
				if svCur.NativeUI.Live == nil {
					svCur.NativeUI.Live = map[string]*nativeui.BlockState{}
				}
				if _, exists := svCur.NativeUI.Live[persistKey]; !exists {
					svCur.NativeUI.Live[persistKey] = blockState
				}
				if svCur.NativeUI.Live[msgPersistKey] == blockState {
					delete(svCur.NativeUI.Live, msgPersistKey)
				}
				if !blockState.Dirty {
					if raw, ok := svCur.NativeUI.Raw[persistKey]; ok && len(raw) > 0 {
						_ = blockState.Restore(raw)
					}
				} else if !flushedSeqKey {
					flushedSeqKey = true
					if raw := blockState.MarshalState(); len(raw) > 0 {
						if svCur.NativeUI.Raw == nil {
							svCur.NativeUI.Raw = map[string]json.RawMessage{}
						}
						svCur.NativeUI.Raw[persistKey] = append(json.RawMessage(nil), raw...)
						if sid != "" && a.host.SaveNativeUIState != nil {
							a.host.SaveNativeUIState(sid, persistKey, raw)
						}
					}
				}
			}
		}

		interactiveMemo := ui.NewMemo(func() bool { return watchMeta().interactive })
		canSendMemo := ui.NewMemo(func() bool { return watchMeta().canSend })
		initMeta := ui.Untrack(watchMeta)
		syncLifecycle(initMeta.open, initMeta.persistKey)
		ui.Watch(watchMeta, func(cur, _ struct {
			interactive bool
			canSend     bool
			persistKey  string
			open        bool
		}) {
			syncLifecycle(cur.open, cur.persistKey)
		})

		renderKey := fmt.Sprintf("nui-%s-%d-%d", paneID, msgID, srcLine)
		if sv != nil {
			renderKey = fmt.Sprintf("nui-%s-%s-%d-%d", paneID, sv.UiKey(), msgID, srcLine)
		}
		diagKey := initPersistKey
		if msgID > 0 {
			diagKey = msgPersistKey
		}
		opts := nativeui.RenderOptions{
			Key:           renderKey,
			PaneKey:       a.resolveNativeUIPaneKey(paneID),
			Interactive:   interactiveMemo.Get,
			CanSend:       canSendMemo.Get,
			ReducedMotion: a.app.ReduceMotion(),
			Labels:        nativeUILabelsFor(locales.In(okState.locale)),
			OnStateChange: func(raw json.RawMessage) {
				svCur := a.resolveSessionView(sessionID)
				ownerCur := findOwnerMessage(svCur, msgID)
				key := currentPersistKey(ownerCur)
				if svCur != nil {
					if svCur.NativeUI.Raw == nil {
						svCur.NativeUI.Raw = map[string]json.RawMessage{}
					}
					svCur.NativeUI.Raw[key] = append(json.RawMessage(nil), raw...)
				}
				// 无落库序号时仅暂存内存，待 Seq 回填迁移时由 syncLifecycle 补存一次。
				if msgID > 0 && (ownerCur == nil || ownerCur.Seq < 0) {
					return
				}
				sid := resolvedSID
				if svCur != nil && svCur.Id != "" {
					sid = svCur.Id
				}
				if sid != "" && a.host.SaveNativeUIState != nil {
					a.host.SaveNativeUIState(sid, key, raw)
				}
			},
			OnSend: func(displayText, modelText string) bool {
				svCur := a.resolveSessionView(sessionID)
				ownerCur := findOwnerMessage(svCur, msgID)
				sid := resolvedSID
				if svCur != nil && svCur.Id != "" {
					sid = svCur.Id
				}
				if resolveSubsession(sid) || isStewarded(sid) || ownerCur == nil || ownerCur.Mine ||
					!ownerCur.Done || ownerCur.Stopped || ownerCur.Failed != "" || a.host.SendNativeUIMessage == nil {
					return false
				}
				if sid != "" && !epochLocked {
					capturedEpoch = a.app.SessionContextEpoch(sid)
					epochLocked = true
				}
				key := currentPersistKey(ownerCur)
				return a.host.SendNativeUIMessage(sid, key, displayText, modelText, capturedEpoch)
			},
			OnDiagnostics: func(diags []nativeui.Diagnostic, failed bool) {
				if len(diags) == 0 && !failed {
					return
				}
				svCur := a.resolveSessionView(sessionID)
				sid := resolvedSID
				if svCur != nil && svCur.Id != "" {
					sid = svCur.Id
				}
				if kind != KindReply || resolveSubsession(sid) || sid == "" || a.host.RecordNativeUIDiagnostic == nil {
					return
				}
				merged := formatMergedDiagnostics(diags, failed)
				if merged == "" || reportedDiag == merged {
					return
				}
				reportedDiag = merged
				a.host.RecordNativeUIDiagnostic(sid, diagKey, merged)
			},
		}
		nativeui.RenderLive(cb.Code, cb.Open, blockState, opts)
	})
}

func formatMergedDiagnostics(diags []nativeui.Diagnostic, failed bool) string {
	if len(diags) == 0 && !failed {
		return ""
	}
	var sb strings.Builder
	seen := make(map[string]bool, len(diags))
	for _, d := range diags {
		part := strings.TrimSpace(d.Message)
		if part == "" {
			part = strings.TrimSpace(d.Code)
		} else if d.Code != "" && !strings.HasPrefix(part, d.Code) {
			part = d.Code + ": " + part
		}
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		if sb.Len() > 0 {
			sb.WriteString("; ")
		}
		if sb.Len()+len(part) > 600 {
			sb.WriteString("…")
			break
		}
		sb.WriteString(part)
	}
	if sb.Len() == 0 && failed {
		return "render_error"
	}
	return sb.String()
}

func (a *view) resolveNativeUIPaneKey(paneID string) string {
	if k := strings.TrimSpace(paneID); k != "" {
		return k
	}
	if rp := a.app.CurrentWindow().RenderPane; rp != nil && rp.IsPopout() {
		return "popout:" + rp.SessionID
	}
	if wp := a.app.WindowPopoutPane(); wp != nil {
		return wp.ID
	}
	return "primary"
}

func nativeUILabelsFor(m locales.Messages) nativeui.Labels {
	return nativeui.Labels{
		Streaming:         m.RichUiStreaming(),
		Sent:              m.RichUiSent(),
		Send:              m.RichUiSend(),
		EmptyTable:        m.RichUiEmptyTable(),
		SelectEmpty:       m.RichUiSelectPlaceholder(),
		On:                m.RichUiOn(),
		Off:               m.RichUiOff(),
		NodeError:         m.RichUiNodeError(),
		ViewSource:        m.RichUiViewSource(),
		FallbackTruncated: m.RichUiFallbackTruncated("{limit}"),
		ChartFallback:     m.RichUiChartFallback(),
	}
}

func resolveBlockState(view *state.SessionView, persistKey string) *nativeui.BlockState {
	if view == nil {
		return nativeui.NewBlockState()
	}
	if view.NativeUI.Live == nil {
		view.NativeUI.Live = map[string]*nativeui.BlockState{}
	}
	if existing := view.NativeUI.Live[persistKey]; existing != nil {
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
	if view == nil || sessionID == "" || view.NativeUI.Loaded || view.NativeUI.Loading || a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil {
		return
	}
	view.NativeUI.Loading = true
	rt, store, lifeCtx := a.app.RT, a.app.RT.Data.Store, a.app.RT.LifeCtx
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
			if cur := view.NativeUI.Live[k]; cur != nil && !cur.Dirty {
				_ = cur.Restore(raw)
			}
		}
		if notify {
			a.app.ViewSignal(sessionID, view).BumpMeta()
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
