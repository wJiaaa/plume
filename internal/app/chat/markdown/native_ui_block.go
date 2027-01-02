// native_ui_block.go 把回复里的 ```ui 内容接成嵌入正文的智能界面：保存作答与参数，右键可复制，也可在侧栏继续同一份内容。
package markdown

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/engines/nativeui/quiz"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	blockImagePadding = 24
	blockImageScale   = 2
	blockImageMaxSide = 8000
	blockPanelPane    = "panel"
)

type nativeUIOuterKey struct {
	enabled bool
	locale  string
}

// nativeBlock 是一块智能界面的数据来源与归属；对话与侧栏各持一份，但共用同一个 BlockState。
type nativeBlock struct {
	view      *view
	shown     func() blockSlot // 这个位置此刻画的内容及其出处；写错的内容重写好以后，出处换成重写稿
	sessionID string
	sid       string
	childMode bool
	kind      OptionKind
	locale    string
	open      func() bool
	state     *nativeui.BlockState

	capturedEpoch uint64
	epochLocked   bool
	flushedKey    string
	reportedDiag  string
}

func (b *nativeBlock) code() string { return b.shown().body }

// ref 返回当前内容的出处；搭建与事件里也会用到，因此不订阅，需要跟随变化的地方另读 shown。
func (b *nativeBlock) ref() blockRef { return ui.Untrack(b.shown).last }

type nativeBlockMeta struct {
	interactive bool
	canSend     bool
	persistKey  string
	open        bool
}

func (a *view) buildNativeUIBlock(
	cb *markdown.CodeBlockView,
	msgID int,
	sessionID, paneID string,
	childMode bool,
	kind OptionKind,
) {
	srcLine := cb.SourceLine()
	c := ui.Current()
	// 外层仅按「是否启用、语言」重建；流式写作中、闭合、拿到落库序号与存档恢复全程复用同一 RenderLive 与 BlockState。
	outerMemo := ui.NewMemo(func() nativeUIOuterKey {
		key := nativeUIOuterKey{enabled: a.app.NativeUIEnabled() && kind != KindThinking}
		if c != nil {
			key.locale = c.Locale()
		}
		return key
	})
	ui.DynamicOn(outerMemo.Get, func(outer nativeUIOuterKey) {
		b := &nativeBlock{
			view: a, sessionID: sessionID, sid: strings.TrimSpace(sessionID),
			childMode: childMode, kind: kind, locale: outer.locale,
		}
		sv := a.resolveSessionView(sessionID)
		if sv != nil && sv.Id != "" {
			b.sid = sv.Id
		}
		if !outer.enabled || kind != KindReply || b.subsession(b.sid) {
			a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
			return
		}
		home := blockRef{msgID: msgID, line: srcLine}
		b.shown = ui.NewMemo(func() blockSlot {
			own := blockSlot{home: home, last: home, body: cb.Code()}
			if cb.Open() {
				return own
			}
			return b.latestDraw(own)
		}).Get
		redrawing := ui.NewMemo(func() bool { return !cb.Open() && b.redrawing() })
		b.open = func() bool { return cb.Open() || redrawing.Get() }
		b.state = resolveBlockState(sv, b.persistKey(findOwnerMessage(sv, b.ref().msgID)))
		a.ensureSessionNativeUIStatesLoaded(sv, b.sid)
		initMeta := ui.Untrack(b.meta)
		b.syncLifecycle(initMeta.open, initMeta.persistKey)
		ui.Watch(b.meta, func(cur, _ nativeBlockMeta) { b.syncLifecycle(cur.open, cur.persistKey) })

		renderKey := fmt.Sprintf("nui-%s-%d-%d", paneID, msgID, srcLine)
		if sv != nil {
			renderKey = fmt.Sprintf("nui-%s-%s-%d-%d", paneID, sv.UiKey(), msgID, srcLine)
		}
		b.mountInline(renderKey, a.resolveNativeUIPaneKey(paneID))
	})
}

// mountInline 在正文中渲染内容；画面上不放按钮，复制、侧栏打开与重新开始收在右键菜单里。
func (b *nativeBlock) mountInline(key, paneKey string) {
	c := ui.Current()
	pal := theme.Reader()
	body := ui.Column().Key(key+"-body").Style(s.Width(s.Fill), s.MinWidth(0))
	body.ContextMenu(func(menu *ui.Menu) {
		theme.StylePopoverMenu(menu)
		if !ui.Untrack(b.open) {
			b.addMenuItems(menu, func() { b.copyImage(c, body, paneKey, pal) })
			menu.Separator()
		}
		menu.EditItems()
	})
	body.Children(func() { b.render(key, paneKey) })
	if sv, _, _ := b.current(); sv != nil {
		ui.OnCleanup(b.view.app.TranscriptViewportFor(b.view.app.WindowPopoutPane(), sv).TrackInlineBlock(func() ui.Rect {
			if !body.Valid() {
				return ui.Rect{}
			}
			return body.Bounds()
		}))
	}
}

func (b *nativeBlock) addMenuItems(menu *ui.Menu, copyImage func()) {
	m := locales.In(b.locale)
	menu.Item(m.ChatAttachmentMenuCopyImage()).OnClick(copyImage)
	menu.Item(m.RichUiCopyText()).OnClick(func() {
		if write := b.view.app.Host.WriteClipboardText; write != nil {
			write(nativeui.RenderBlockForCopy(b.code(), b.state))
		}
	})
	if b.view.host.OpenBlockInPanel != nil {
		menu.Item(m.RichUiOpenInPanel()).OnClick(func() { b.openInPanel(m) })
	}
	if ui.Untrack(b.state.Touched) {
		menu.Item(m.RichUiStartOver()).OnClick(func() {
			if b.state.ResetValues() {
				b.saveState(b.state.MarshalState())
			}
		})
	}
}

func (b *nativeBlock) render(key, paneKey string) {
	interactive := ui.NewMemo(func() bool { return b.meta().interactive })
	canSend := ui.NewMemo(func() bool { return b.meta().canSend })
	opts := b.options(key, paneKey)
	opts.Interactive, opts.CanSend = interactive.Get, canSend.Get
	opts.Settled = !ui.Untrack(b.open)
	c := ui.Current()
	opts.BeforeSwitch = func() {
		// 对话正贴着底部时，变高的内容会把刚点的页签往上顶；按住位置，让它只向下展开。
		if sv, _, _ := b.current(); sv != nil {
			b.view.app.HoldTranscriptFor(b.view.app.WindowPopoutPane(), sv, c.Now(), 0)
		}
	}
	nativeui.RenderLive(b.code, b.open, b.state, opts)
}

// openInPanel 在侧栏打开同一份内容；两处共用 BlockState，作答、参数与播放位置互相同步。
func (b *nativeBlock) openInPanel(m locales.Messages) {
	src := b.code()
	title := nativeui.BlockTitle(src)
	if title == "" {
		title = m.RichUiPluginName()
	}
	cur := b.shown()
	id := fmt.Sprintf("ui:%s:%d:%d", b.sid, cur.last.msgID, cur.last.line)
	b.view.host.OpenBlockInPanel(b.sid, id, title, func() {
		sv := b.view.resolveSessionView(b.sessionID)
		panel := &nativeBlock{
			view: b.view, shown: func() blockSlot { return cur }, sessionID: b.sessionID, sid: b.sid, childMode: b.childMode,
			kind: b.kind, locale: b.locale, open: func() bool { return false },
		}
		key := panel.persistKey(findOwnerMessage(sv, cur.last.msgID))
		panel.state = resolveBlockState(sv, key)
		panel.syncLifecycle(false, key)
		panel.render("nui-panel-"+id, blockPanelPane)
	})
}

// copyImage 按当前宽度、主题与操作状态离屏重画一遍并写入剪贴板，因此不受窗口可见区域限制。
func (b *nativeBlock) copyImage(c *ui.Context, body ui.Element, paneKey string, reader ui.Reader[theme.Palette]) {
	write := b.view.app.Host.WriteClipboardImage
	bounds := body.Bounds()
	if write == nil || bounds.W <= 0 || bounds.H <= 0 {
		return
	}
	src, pal := b.code(), reader.Peek()
	w := int(math.Ceil(float64(bounds.W))) + 2*blockImagePadding
	h := min(blockImageMaxSide, int(math.Ceil(float64(bounds.H)))+2*blockImagePadding)
	img := ui.Render(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(blockImagePadding), s.Background(overlay.InlinePageColor(pal)),
		).Children(func() {
			opts := b.options("nui-image", paneKey)
			opts.ReducedMotion = true
			opts.OnDiagnostics = nil
			opts.OnRedraw = nil
			opts.DeckSpeech = nil
			opts.Interactive = func() bool { return true } // 只为避免控件画成禁用态，离屏画面不接收操作
			nativeui.RenderLive(func() string { return src }, nil, b.state, opts)
		})
	}, w, h, blockImageScale)
	go func() {
		var buf bytes.Buffer
		err := png.Encode(&buf, img)
		c.Post(func() {
			if err == nil {
				err = write(buf.Bytes())
			}
			if err != nil {
				b.view.app.PushToast(ui.Toast{Title: locales.In(b.locale).RichUiCopyImageFailed(), Type: "error"})
			}
		})
	}()
}

func (b *nativeBlock) options(key, paneKey string) nativeui.RenderOptions {
	opts := nativeui.RenderOptions{
		Key:           key,
		PaneKey:       paneKey,
		ReducedMotion: b.view.app.ReduceMotion(),
		Labels:        nativeUILabelsFor(locales.In(b.locale)),
		RenderRich:    b.view.buildBlockRichText,
		RenderFormula: func(tex string) { b.view.buildDisplayMathBlock(tex, nil, KindReply) },
		OnStateChange: b.saveState,
		OnSend:        b.send,
		OnDiagnostics: b.reportDiagnostics,
		CanRedraw:     b.canRedraw,
		OnRedraw: func() {
			ask := locales.In(b.locale).RichUiRedrawRequest()
			b.send(ask, ask)
		},
	}
	if h := b.view.host; h != nil && h.HasReplySpeech != nil {
		// 使用会话与持久化块键构建稳定作用域，确保正文与侧栏共用播放状态且不同会话/不同卡片块互不串态。
		_, owner, sid := b.current()
		opts.DeckSpeechScope = sid + "\x00" + b.persistKey(owner)
		opts.DeckSpeech = &quiz.DeckSpeech{
			Enabled: h.HasReplySpeech,
			ActiveID: func() string {
				if h.ActiveReplySpeechTarget == nil {
					return ""
				}
				_, _, curSID := b.current()
				return h.ActiveReplySpeechTarget(curSID)
			},
			Toggle: func(itemID, text string, kind quiz.SpeakKind) {
				if h.SpeakReplyText == nil {
					return
				}
				_, _, curSID := b.current()
				h.SpeakReplyText(curSID, itemID, text, string(kind))
			},
			StopPrefix: func(prefix string) {
				if h.StopReplySpeech == nil {
					return
				}
				_, _, curSID := b.current()
				h.StopReplySpeech(curSID, "", prefix)
			},
		}
	}
	return opts
}

func (b *nativeBlock) subsession(sid string) bool {
	if b.childMode {
		return true
	}
	if sid == "" {
		return false
	}
	sum, ok := b.view.app.FindSession(sid)
	return ok && sum.IsChild()
}

func (b *nativeBlock) messageKey() string {
	return fmt.Sprintf("msg:%d:idx:%d", b.ref().msgID, b.ref().line)
}

func (b *nativeBlock) persistKey(owner *statetranscript.ChatMessage) string {
	if owner != nil && owner.Seq >= 0 {
		return fmt.Sprintf("seq:%d:idx:%d", owner.Seq, b.ref().line)
	}
	return b.messageKey()
}

// current 返回此刻的会话视图、所属消息与会话标识；会话落库后标识可能从空变为正式值。
func (b *nativeBlock) current() (*state.SessionView, *statetranscript.ChatMessage, string) {
	sv := b.view.resolveSessionView(b.sessionID)
	sid := b.sid
	if sv != nil && sv.Id != "" {
		sid = sv.Id
	}
	return sv, findOwnerMessage(sv, b.ref().msgID), sid
}

func (b *nativeBlock) meta() nativeBlockMeta {
	app := b.view.app
	_, _ = app.SidebarSignals().WatchSessions(), b.shown()
	sv, owner, sid := b.current()
	hasStore := app.RT != nil && app.RT.Data != nil && app.RT.Data.Store != nil
	needLoad := sv != nil && !sv.NativeUI.Loaded && hasStore
	if owner == nil || !owner.Done || (owner.Seq < 0 && b.ref().msgID > 0) || needLoad {
		_ = app.WatchViewsRev()
		if sig := app.ViewSignal(b.sid, sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchMeta()
		}
		if owner != nil && !owner.Done {
			_ = owner.EnsureStream().Done.Get()
		}
		_, owner, sid = b.current()
	}
	interactive := b.kind == KindReply && !b.subsession(sid) && (owner == nil || !owner.Mine)
	return nativeBlockMeta{
		interactive: interactive,
		canSend:     interactive && owner != nil && owner.Done && !owner.Stopped && owner.Failed == "",
		persistKey:  b.persistKey(owner),
		open:        b.open(),
	}
}

// syncLifecycle 在内容闭合时锁定上下文代号，并在消息拿到落库序号后把临时状态迁移到正式键下。
func (b *nativeBlock) syncLifecycle(open bool, persistKey string) {
	sv, _, sid := b.current()
	if !open {
		b.lockEpoch(sid)
	}
	msgKey := b.messageKey()
	if sv == nil {
		return
	}
	if sv.NativeUI.Live == nil {
		sv.NativeUI.Live = map[string]*nativeui.BlockState{}
	}
	if _, exists := sv.NativeUI.Live[persistKey]; !exists {
		sv.NativeUI.Live[persistKey] = b.state
	}
	if persistKey == msgKey || b.ref().msgID <= 0 {
		return
	}
	if sv.NativeUI.Live[msgKey] == b.state {
		delete(sv.NativeUI.Live, msgKey)
	}
	if !b.state.Dirty {
		if raw, ok := sv.NativeUI.Raw[persistKey]; ok && len(raw) > 0 {
			_ = b.state.Restore(raw)
		}
		return
	}
	if b.flushedKey == persistKey {
		return
	}
	b.flushedKey = persistKey
	if raw := b.state.MarshalState(); len(raw) > 0 {
		b.store(sv, sid, persistKey, raw)
	}
}

func (b *nativeBlock) lockEpoch(sid string) {
	if sid != "" && !b.epochLocked {
		b.capturedEpoch = b.view.app.SessionContextEpoch(sid)
		b.epochLocked = true
	}
}

func (b *nativeBlock) store(sv *state.SessionView, sid, key string, raw json.RawMessage) {
	b.remember(sv, key, raw)
	if sid != "" && b.view.host.SaveNativeUIState != nil {
		b.view.host.SaveNativeUIState(sid, key, raw)
	}
}

func (b *nativeBlock) remember(sv *state.SessionView, key string, raw json.RawMessage) {
	if sv == nil {
		return
	}
	if sv.NativeUI.Raw == nil {
		sv.NativeUI.Raw = map[string]json.RawMessage{}
	}
	sv.NativeUI.Raw[key] = append(json.RawMessage(nil), raw...)
}

func (b *nativeBlock) saveState(raw json.RawMessage) {
	sv, owner, sid := b.current()
	key := b.persistKey(owner)
	// 无落库序号时仅暂存内存，待 Seq 回填迁移时由 syncLifecycle 补存一次。
	if b.ref().msgID > 0 && (owner == nil || owner.Seq < 0) {
		b.remember(sv, key, raw)
		return
	}
	b.store(sv, sid, key, raw)
}

func (b *nativeBlock) send(displayText, modelText string) bool {
	_, owner, sid := b.current()
	if b.subsession(sid) || owner == nil || owner.Mine ||
		!owner.Done || owner.Stopped || owner.Failed != "" || b.view.host.SendNativeUIMessage == nil {
		return false
	}
	b.lockEpoch(sid)
	return b.view.host.SendNativeUIMessage(sid, b.persistKey(owner), displayText, modelText, b.capturedEpoch)
}

func (b *nativeBlock) reportDiagnostics(diags []nativeui.Diagnostic, failed bool) {
	if len(diags) == 0 && !failed {
		return
	}
	_, owner, sid := b.current()
	if b.kind != KindReply || b.subsession(sid) || sid == "" || b.view.host.RecordNativeUIDiagnostic == nil {
		return
	}
	merged := formatMergedDiagnostics(diags, failed)
	if merged == "" || b.reportedDiag == merged {
		return
	}
	b.reportedDiag = merged
	key := b.persistKey(owner)
	if b.ref().msgID > 0 {
		key = b.messageKey()
	}
	// 挂载时就会记一次，宿主里要看一眼功能开关；这里只记录，不随开关变化重来。
	ui.Untrack(func() struct{} {
		b.view.host.RecordNativeUIDiagnostic(sid, key, merged)
		return struct{}{}
	})
}

// buildBlockRichText 用正文同款排版渲染题干、选项与解析里的代码和公式；不再解析嵌套的界面块。
func (a *view) buildBlockRichText(key, text string) {
	pal := theme.Reader()
	initTheme := ui.Untrack(func() *markdown.Theme { return a.replyMarkdownTheme(pal.Peek()) })
	opts := &markdown.Options{
		Theme:          func() *markdown.Theme { return initTheme },
		WrapCode:       a.resolvedMarkdownProfile().Params.CodeWrap,
		ShareSelection: true,
	}
	if theme.IsBound() {
		opts.Theme = func() *markdown.Theme {
			_ = a.watchMarkdownProfile()
			return a.replyMarkdownTheme(pal.Get())
		}
	}
	a.configureDocumentMarkdownOptions(opts, pal.Peek(), "", text)
	ui.Box().Key(key).Style(s.Width(s.Fill), s.MinWidth(0)).Selectable().Children(func() {
		markdown.View(text, opts).Key(key + "-md")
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
		Redraw:            m.RichUiRedraw(),
		FallbackTruncated: m.RichUiFallbackTruncated("{limit}"),
		ChartFallback:     m.RichUiChartFallback(),
		Quiz: quiz.Labels{
			True: m.RichUiQuizTrue(), False: m.RichUiQuizFalse(), Multiple: m.RichUiQuizMultiple(), Confirm: m.RichUiQuizConfirm(),
			Correct: m.RichUiQuizCorrect(), Wrong: m.RichUiQuizWrong("{answer}"), Partial: m.RichUiQuizPartial("{answer}"), Unscored: m.RichUiQuizUnscored(),
			Progress: m.RichUiQuizProgress("{n}", "{count}"), Submit: m.RichUiQuizSubmit(), Score: m.RichUiQuizScore("{score}"),
			Points: m.RichUiQuizPoints("{score}", "{full}"), Summary: m.RichUiQuizSummary("{n}", "{count}"),
			Retry: m.RichUiQuizRetry(), Joiner: m.RichUiQuizJoiner(),
		},
		Figure: figure.Labels{
			Play: m.RichUiFigurePlay(), Pause: m.RichUiFigurePause(), Replay: m.RichUiFigureReplay(), Timeline: m.RichUiFigureTimeline(),
		},
		Deck: quiz.DeckLabels{
			Hint: m.RichUiDeckHint(), Known: m.RichUiDeckKnown(), Unknown: m.RichUiDeckUnknown(), Position: m.RichUiDeckPosition("{n}", "{count}"),
			Summary: m.RichUiDeckSummary("{n}", "{count}"), Practice: m.RichUiDeckPractice("{n}"), Restart: m.RichUiDeckRestart(), Remaining: m.RichUiDeckRemaining(),
			SpeakWord: m.RichUiDeckSpeakWord(), SpeakExample: m.RichUiDeckSpeakExample(), StopSpeak: m.RichUiDeckStopSpeak(),
		},
		Diagram: figure.DiagramLabels{
			Hint: m.RichUiDiagramHint(), Back: m.RichUiDiagramBack(), Next: m.RichUiDiagramNext(), Restart: m.RichUiDiagramRestart(),
		},
		Weather: figure.WeatherLabels{
			Feels: m.RichUiWeatherFeels("{n}"), Low: m.RichUiWeatherLow("{n}"), Humid: m.RichUiWeatherHumidity("{n}"),
			Hours: m.RichUiWeatherHours(), NoHours: m.RichUiWeatherNoHours(),
			Skies: [...]string{
				figure.SkyClear: m.RichUiWeatherClear(), figure.SkyPartly: m.RichUiWeatherPartly(), figure.SkyCloudy: m.RichUiWeatherCloudy(),
				figure.SkyDrizzle: m.RichUiWeatherDrizzle(), figure.SkyRain: m.RichUiWeatherRain(), figure.SkyDownpour: m.RichUiWeatherHeavyRain(),
				figure.SkyThunder: m.RichUiWeatherThunder(), figure.SkySnow: m.RichUiWeatherSnow(), figure.SkyFog: m.RichUiWeatherFog(), figure.SkyWind: m.RichUiWeatherWind(),
			},
		},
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
