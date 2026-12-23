// session_markdown.go 给插件原生视图（拍档群聊）按主对话回复的样子画一段正文：Markdown 选项、看大图左右翻与流式放字的节拍都和主对话相同。
// 核心入口为 BuildSessionMarkdown 与 SessionMarkdownOptions；replyReveal 是主对话回复与插件正文共用的入场配置。
package transcript

import (
	"cmp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// BuildSessionMarkdown 用主对话正文的同一套 Markdown 选项渲染插件原生视图里的一段正文：代码块、文件链接、表格与图片都和主对话一致。
// 文件链接与图片按 cwd、sessionID 解析；stream 非 nil 时按主对话回复的节拍流式渲染、done 返回真后收尾；bubble 为真时按用户气泡样式。
// settled 非 nil 时实时写入这段正文是否已全部放完（静态正文、空文、减少动效与放完积压字均立即写入 true）。
func BuildSessionMarkdown(a *state.App, h *Host, key, sessionID, cwd, text string, stream func() string, done func() bool, settled *ui.Signal[bool], bubble bool) {
	src := func() string { return text }
	if stream != nil {
		src = stream
	}
	opts := SessionMarkdownOptions(a, h, sessionID, cwd, bubble, src)
	switch rp := h.finishingPace(sessionID, text); {
	case stream != nil:
		buildPacedStream(a, h.replyPaceFor(sessionID, ui.Current().Now()), key, opts, stream, done, settled)
	case rp != nil:
		// 回复刚落定时流式那行可能还有字没放出来：落定这行接着同一条时间线放完，不一下子整段蹦出来。
		buildPacedStream(a, rp, key, opts, src, func() bool { return true }, settled)
	case strings.TrimSpace(text) != "":
		markdown.View(text, opts).Key(key)
		markStaticSettled(settled)
	default:
		markStaticSettled(settled)
	}
}

func markStaticSettled(settled *ui.Signal[bool]) {
	if settled == nil || settled.Peek() {
		return
	}
	// 通过 Post 异步写回，避免在构建体内直接写外部信号或挂无依赖 StaticEffect。
	if c := ui.Current(); c != nil {
		c.Post(func() { kit.SetSignalIfChanged(settled, true) })
	}
}

// SessionMarkdownOptions 返回 BuildSessionMarkdown 用的 Markdown 选项：与主对话回复（或用户气泡）同一套，
// 图片点开看大图、文件链接点开预览（视频在预览里播放）、代码块带复制与高亮，都按 cwd、sessionID 解析。
// text 返回整段正文，点开一张图时收齐这段正文里的全部本机图片，像主对话回复那样左右翻。
func SessionMarkdownOptions(a *state.App, h *Host, sessionID, cwd string, bubble bool, text func() string) *markdown.Options {
	var mdHost *chatmd.Host
	if h != nil {
		mdHost = h.Markdown
	}
	kind := chatmd.KindReply
	if bubble {
		kind = chatmd.KindBubble
	}
	// 消息号传 0：插件正文不挂主对话按消息绑定的选择卡，```choices 按普通代码块显示。
	opts := chatmd.OptionsForSession(a, mdHost, theme.Peek(), cwd, sessionID, 0, kind)
	// 没有消息号就找不到同一条回复里的其它图，所以按正文本身收图，与文档预览走同一个入口。
	if mdHost != nil && mdHost.OpenDocumentMarkdownImageLightbox != nil && text != nil {
		open := mdHost.OpenDocumentMarkdownImageLightbox
		opts.OpenImage = func(info markdown.ImageInfo) { open(cwd, text(), info.URL, cmp.Or(info.Alt, info.Title)) }
	}
	return opts
}

// replyReveal 返回主对话回复的流式入场配置：节拍器放出多少字就画多少（Direct），逐字淡入，效果取用户的流式设置。
func replyReveal(a *state.App, reduced bool) *markdown.Reveal {
	fade := anim.PaceFade
	if reduced {
		fade = -1
	}
	return &markdown.Reveal{
		Unit:         markdown.ByCharacter,
		Fade:         fade,
		Phrase:       32 * time.Millisecond,
		Rush:         120 * time.Millisecond,
		Direct:       true,
		CompleteTail: true,
		StreamEffect: func() markdown.StreamTextConfig { return a.Prefs.ResolvedStreamText() },
	}
}

// replyPace 是一个会话正在放字的回复的时间线。流式那行与回复落定后的那行共用它，切走再回来接着放，
// 和主对话同一条回复从流式到落定不换节拍一样。
type replyPace struct {
	pace *anim.StreamPace
	// fed 是交给节拍器排过的正文；finishing 表示流已结束、只剩没放完的字；used 是最近一次推进的时刻。
	fed       string
	finishing bool
	used      time.Time
}

// replyPaceKeep 是时间线闲置多久后清掉：切走后再没回来的流不一直占着。
const replyPaceKeep = 10 * time.Minute

// feed 把流来的正文交给时间线：接着来的字照排；只是短了一截（宿主去首尾空白、交接记录整段收走）时仍按长的那份排，
// 节拍器见到变短会从头重放；不是接着来的字（会话开了新的一轮）就换一条新的时间线。
func (rp *replyPace) feed(raw string) {
	switch {
	case strings.HasPrefix(raw, rp.fed):
		rp.fed = raw
	case !strings.HasPrefix(rp.fed, raw):
		rp.pace, rp.fed, rp.finishing = nil, raw, false
	}
}

// replyPaceFor 取会话的放字时间线，没有就新建，并顺手清掉闲置太久的；没有会话时每次给一条新的。
func (h *Host) replyPaceFor(sessionID string, now time.Time) *replyPace {
	if h == nil || sessionID == "" {
		return &replyPace{}
	}
	for sid, rp := range h.replyPaces {
		if sid != sessionID && now.Sub(rp.used) > replyPaceKeep {
			delete(h.replyPaces, sid)
		}
	}
	rp := h.replyPaces[sessionID]
	if rp == nil {
		if h.replyPaces == nil {
			h.replyPaces = map[string]*replyPace{}
		}
		rp = &replyPace{}
		h.replyPaces[sessionID] = rp
	}
	return rp
}

// finishingPace 返回会话里流已结束、但 text 还没放完的时间线；text 不是那段流的正文时返回 nil。
func (h *Host) finishingPace(sessionID, text string) *replyPace {
	if h == nil || sessionID == "" {
		return nil
	}
	rp := h.replyPaces[sessionID]
	if rp == nil || !rp.finishing || rp.pace == nil || rp.pace.MaxShown() >= len(text) {
		return nil
	}
	if !strings.HasPrefix(rp.fed, text) && !strings.HasPrefix(text, rp.fed) {
		return nil
	}
	return rp
}

// buildPacedStream 照主对话回复的节拍流式画正文：新到的字交给会话的时间线，按用户流式设置里的单位与速度平滑放出，
// 已放出过的字挂上时直接显示、不再淡入一遍。
func buildPacedStream(a *state.App, rp *replyPace, key string, opts *markdown.Options, stream func() string, done func() bool, settled *ui.Signal[bool]) {
	c := ui.Current()
	reducedPal := theme.ReducedOf(theme.Reader())
	reduced := func() bool {
		rp := reducedPal()
		return a.ReduceMotion() || rp
	}
	finished := func() bool { return done != nil && done() }
	eval := func(now time.Time) (string, bool, bool, time.Time) {
		raw, fin := ui.Untrack(stream), ui.Untrack(finished)
		rp.feed(raw)
		rp.finishing, rp.used = fin, now
		cfg := a.Prefs.ResolvedStreamText()
		shown, wake := anim.AdvanceReplyPrefixFor(&rp.pace, rp.fed, fin, now, ui.Untrack(reduced), string(cfg.ActiveUnit()), cfg.ActiveSpeed())
		if shown < len(raw) {
			return raw[:shown], false, false, wake
		}
		return raw, fin, fin, wake
	}
	rp.feed(ui.Untrack(stream))
	prevShown := rp.pace.MaxShown()
	initText, initDone, initSettled, initWake := eval(c.Now())
	textSig, doneSig := ui.NewSignal(initText), ui.NewSignal(initDone)
	var cancelWake func()
	var advance func(time.Time)
	needFrame := false
	loop := ui.OnFrame(func(f ui.Frame) bool {
		needFrame = false
		advance(f.Now)
		return needFrame
	})
	loop.Stop()
	stopWake := func() {
		if cancelWake != nil {
			cancelWake()
			cancelWake = nil
		}
		needFrame = false
		loop.Stop()
	}
	ui.OnCleanup(stopWake)
	// 下一个字很快就到时逐帧推，远一些就定时醒来，和主对话回复一样不空转。
	scheduleWake := func(now, wake time.Time) {
		if wake.IsZero() {
			return
		}
		if wait := wake.Sub(now); wait <= 25*time.Millisecond {
			needFrame = true
			loop.Start()
			return
		}
		cancelWake = c.After(wake.Sub(now), func() {
			cancelWake = nil
			advance(c.Now())
		})
	}
	advance = func(now time.Time) {
		stopWake()
		text, fin, isSettled, wake := eval(now)
		kit.SetSignalIfChanged(textSig, text)
		kit.SetSignalIfChanged(doneSig, fin)
		if settled != nil {
			kit.SetSignalIfChanged(settled, isSettled)
		}
		scheduleWake(now, wake)
	}
	scheduleWake(c.Now(), initWake)
	ui.Watch(func() uint64 {
		return kit.FnvMixBool(kit.FnvMixBool(fnvMixStreamText(0, stream()), finished()), reduced())
	}, func(_, _ uint64) { advance(c.Now()) })
	if settled != nil && settled.Peek() != initSettled {
		c.Post(func() { kit.SetSignalIfChanged(settled, initSettled) })
	}
	opts.Reveal = replyReveal(a, ui.Untrack(reduced))
	markdown.StreamFrom(textSig, doneSig, min(len(initText), prevShown), opts).Key(key)
}
