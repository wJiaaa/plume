// native_ui_block.go 把回复里的 ```ui 内容接成嵌入正文的智能界面：保存作答与参数、提供悬停操作，并可在侧栏继续同一份内容。
package markdown

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/engines/nativeui/quiz"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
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
	msgID     int
	srcLine   int
	sessionID string
	sid       string
	childMode bool
	kind      OptionKind
	locale    string
	code      func() string
	open      func() bool
	state     *nativeui.BlockState

	capturedEpoch uint64
	epochLocked   bool
	flushedSeqKey bool
	reportedDiag  string
}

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
			view: a, msgID: msgID, srcLine: srcLine, sessionID: sessionID, sid: strings.TrimSpace(sessionID),
			childMode: childMode, kind: kind, locale: outer.locale, code: cb.Code, open: cb.Open,
		}
		sv := a.resolveSessionView(sessionID)
		if sv != nil && sv.Id != "" {
			b.sid = sv.Id
		}
		if !outer.enabled || kind != KindReply || b.subsession(b.sid) {
			a.renderPlainCodeBlock(cb, msgID, sessionID, paneID)
			return
		}
		b.state = resolveBlockState(sv, b.persistKey(findOwnerMessage(sv, msgID)))
		a.ensureSessionNativeUIStatesLoaded(sv, b.sid)
		initMeta := ui.Untrack(b.meta)
		b.syncLifecycle(initMeta.open, initMeta.persistKey)
		ui.Watch(b.meta, func(cur, _ nativeBlockMeta) { b.syncLifecycle(cur.open, cur.persistKey) })

		renderKey := fmt.Sprintf("nui-%s-%d-%d", paneID, msgID, srcLine)
		if sv != nil {
			renderKey = fmt.Sprintf("nui-%s-%s-%d-%d", paneID, sv.UiKey(), msgID, srcLine)
		}
		replaced := ui.NewMemo(b.replaced)
		ui.Show(func() bool { return !replaced.Get() }, func() { b.mountInline(renderKey, a.resolveNativeUIPaneKey(paneID)) })
	})
}

// replaced 报告这块写错的内容是否已由同一轮的下一步回复重画；重画开始后不再显示它，避免一错一对两份并排。
func (b *nativeBlock) replaced() bool {
	if b.open() {
		return false
	}
	sv, _, _ := b.current()
	if sig := b.view.app.ViewSignal(b.sid, sv); sig != nil {
		_ = sig.WatchMessages()
	}
	sv, owner, _ := b.current()
	if sv == nil || owner == nil || owner.Mine || !owner.Done || len(owner.ToolCalls) > 0 {
		return false
	}
	at := slices.Index(sv.Messages, owner)
	for _, m := range sv.Messages[at+1:] {
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		if !m.Done || strings.Contains(m.Text, "```ui") {
			return len(nativeui.BlockProblems(b.code())) > 0
		}
	}
	return false
}

// mountInline 在正文中渲染内容并挂上悬停操作。
func (b *nativeBlock) mountInline(key, paneKey string) {
	m := locales.In(b.locale)
	c := ui.Current()
	pal := theme.Reader()
	var body ui.Element
	actions := []overlay.InlineAction{{
		Key: "copy", Icon: icons.Image, Label: m.ChatAttachmentMenuCopyImage, DoneLabel: m.CommonCopied,
		Run: func(done func(bool)) { b.copyImage(c, body, paneKey, pal, done) },
	}}
	if b.view.host.OpenBlockInPanel != nil {
		actions = append(actions, overlay.InlineAction{
			Key: "panel", Icon: icons.Columns, Label: m.RichUiOpenInPanel, Run: func(func(bool)) { b.openInPanel(m) },
		})
	}
	body = overlay.InlineFrame(overlay.InlineFrameSpec{
		Key: key, Ready: func() bool { return !b.open() }, Actions: actions, MoreLabel: m.CommonMore,
		More: []overlay.InlineMenuItem{
			{Key: "text", Icon: icons.Copy, Title: m.RichUiCopyText, Run: func() {
				if write := b.view.app.Host.WriteClipboardText; write != nil {
					write(nativeui.RenderBlockForCopy(b.code(), b.state))
				}
			}},
			{Key: "reset", Icon: icons.RotateCcw, Title: m.RichUiStartOver, Shown: b.state.Touched, Run: func() {
				if b.state.ResetValues() {
					b.saveState(b.state.MarshalState())
				}
			}},
		},
		Body: func() { b.render(key, paneKey) },
	})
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
	id := fmt.Sprintf("ui:%s:%d:%d", b.sid, b.msgID, b.srcLine)
	b.view.host.OpenBlockInPanel(b.sid, id, title, func() {
		sv := b.view.resolveSessionView(b.sessionID)
		panel := &nativeBlock{
			view: b.view, msgID: b.msgID, srcLine: b.srcLine, sessionID: b.sessionID, sid: b.sid, childMode: b.childMode,
			kind: b.kind, locale: b.locale, code: func() string { return src }, open: func() bool { return false },
		}
		panel.state = resolveBlockState(sv, panel.persistKey(findOwnerMessage(sv, b.msgID)))
		panel.syncLifecycle(false, panel.persistKey(findOwnerMessage(sv, b.msgID)))
		panel.render("nui-panel-"+id, blockPanelPane)
	})
}

// copyImage 按当前宽度、主题与操作状态离屏重画一遍并写入剪贴板，因此不会带上按钮，也不受窗口可见区域限制。
func (b *nativeBlock) copyImage(c *ui.Context, body ui.Element, paneKey string, reader ui.Reader[theme.Palette], done func(bool)) {
	write := b.view.app.Host.WriteClipboardImage
	bounds := body.Bounds()
	if write == nil || bounds.W <= 0 || bounds.H <= 0 {
		done(false)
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
			opts.ReducedMotion, opts.OnDiagnostics = true, nil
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
			done(err == nil)
		})
	}()
}

func (b *nativeBlock) options(key, paneKey string) nativeui.RenderOptions {
	return nativeui.RenderOptions{
		Key:           key,
		PaneKey:       paneKey,
		ReducedMotion: b.view.app.ReduceMotion(),
		Labels:        nativeUILabelsFor(locales.In(b.locale)),
		RenderRich:    b.view.buildBlockRichText,
		RenderFormula: func(tex string) { b.view.buildDisplayMathBlock(tex, nil, KindReply) },
		OnStateChange: b.saveState,
		OnSend:        b.send,
		OnDiagnostics: b.reportDiagnostics,
	}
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

func (b *nativeBlock) stewarded(sid string) bool {
	if b.view.app.AgentRuntime.Steward.Active {
		return true
	}
	if sid == "" {
		return false
	}
	sum, ok := b.view.app.FindSession(sid)
	return ok && strings.TrimSpace(sum.Steward) != ""
}

func (b *nativeBlock) messageKey() string { return fmt.Sprintf("msg:%d:idx:%d", b.msgID, b.srcLine) }

func (b *nativeBlock) persistKey(owner *state.ChatMessage) string {
	if owner != nil && owner.Seq >= 0 {
		return fmt.Sprintf("seq:%d:idx:%d", owner.Seq, b.srcLine)
	}
	return b.messageKey()
}

// current 返回此刻的会话视图、所属消息与会话标识；会话落库后标识可能从空变为正式值。
func (b *nativeBlock) current() (*state.SessionView, *state.ChatMessage, string) {
	sv := b.view.resolveSessionView(b.sessionID)
	sid := b.sid
	if sv != nil && sv.Id != "" {
		sid = sv.Id
	}
	return sv, findOwnerMessage(sv, b.msgID), sid
}

func (b *nativeBlock) meta() nativeBlockMeta {
	app := b.view.app
	_ = app.PluginsSignals().WatchSteward()
	_ = app.SidebarSignals().WatchSessions()
	sv, owner, sid := b.current()
	hasStore := app.RT != nil && app.RT.Data != nil && app.RT.Data.Store != nil
	needLoad := sv != nil && !sv.NativeUI.Loaded && hasStore
	if owner == nil || !owner.Done || (owner.Seq < 0 && b.msgID > 0) || needLoad {
		_ = app.WatchViewsRev()
		if sig := app.ViewSignal(b.sid, sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchMeta()
		}
		if owner != nil && !owner.Done {
			_ = owner.EnsureStream().Done.Get()
		}
		_, owner, sid = b.current()
	}
	interactive := b.kind == KindReply && !b.subsession(sid) && !b.stewarded(sid) && (owner == nil || !owner.Mine)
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
	if persistKey == msgKey || b.msgID <= 0 || sv == nil {
		return
	}
	if sv.NativeUI.Live == nil {
		sv.NativeUI.Live = map[string]*nativeui.BlockState{}
	}
	if _, exists := sv.NativeUI.Live[persistKey]; !exists {
		sv.NativeUI.Live[persistKey] = b.state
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
	if b.flushedSeqKey {
		return
	}
	b.flushedSeqKey = true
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
	if b.msgID > 0 && (owner == nil || owner.Seq < 0) {
		b.remember(sv, key, raw)
		return
	}
	b.store(sv, sid, key, raw)
}

func (b *nativeBlock) send(displayText, modelText string) bool {
	_, owner, sid := b.current()
	if b.subsession(sid) || b.stewarded(sid) || owner == nil || owner.Mine ||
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
	if b.msgID > 0 {
		key = b.messageKey()
	}
	b.view.host.RecordNativeUIDiagnostic(sid, key, merged)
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
		FallbackTruncated: m.RichUiFallbackTruncated("{limit}"),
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
