// chat.go 负责对话主窗格装配、流式跟底平滑滚动状态机与回到底部控制。
package app

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	envview "plume/internal/view/environment"
)

// freshWindow 内发生的变化才播入场：消息流是 List，行滚出再滚回来会重新构建，不能每次都重播。
const freshWindow = 400 * time.Millisecond

const (
	// backToLatestThreshold 对齐旧 Plume follow.ts 的 AWAY_THRESHOLD：距底超过 160px 才显按钮，避免贴底轻滚闪烁。
	backToLatestThreshold float32 = 160
	// transcriptBottomInset 对齐旧 Plume scroll.css 的 --plume-bottom-inset（32px 按钮 + 12px 底距），不压最后一行消息。
	transcriptBottomInset float32 = 44
	// timeSeparatorPause 对齐旧 Plume question-navigation.ts 的 PAUSE_MS（30 分钟）。
	timeSeparatorPause = 30 * time.Minute
	// questionNavLimit 对齐旧 Plume question-navigation.ts 的 QUESTION_LIMIT（最多同时排 15 道刻痕）。
	questionNavLimit = 15
	// bubbleFoldAt / bubbleFoldTo 对齐旧 Plume BubbleText.tsx：超过 14 行自动折成 10 行并化开最后 3 行。
	bubbleFoldAt = 14
	bubbleFoldTo = 10
	// selectionDoubleClickWait 对齐旧 Plume QuoteMenu.tsx 的 DOUBLE_CLICK_WAIT：双击松开后等第三下，避免三击先闪再弹。
	selectionDoubleClickWait = 320 * time.Millisecond
	// selectionQuoteGap 是划词「引用到输入框」浮条与选区上/下沿之间的呼吸缝。
	selectionQuoteGap float32 = 6
)

// transcriptFollowFlow 跟踪转录内容长高速率，对齐 Electron useFollowBottom.ts 的自适应刚度公式
// （FLOW_TAU=800ms、CHASE_LAG=36px、TAU_MIN=12ms、TAU_MAX=60ms、BOOST=1400）：
// 慢速逐行输出时给更柔和的长周期（~430ms）把每行台阶连成平缓上移；高速突发输出时自动收紧周期（最低 120ms）不落后。
type transcriptFollowFlow struct {
	lastMaxY float32
	amount   float64
	at       time.Time
	since    time.Time
	anim     ui.Animation
	// chaseOmega 是正在输出的回复这一帧第一级弹簧的刚度（1/ms，见 buildGrowingReply），chaseAt 是它记下的时刻：
	// 有它时列表跟底弹簧就是第二级，刚度 2·chaseOmega，和 Electron 的两级弹簧一致。
	chaseOmega float64
	chaseAt    time.Time
}

const (
	followFlowTauMs = 800.0
	followChaseLag  = 36.0
	followChaseMax  = 200.0
	followTauMinMs  = 12.0
	followTauMaxMs  = 60.0
	followBoost     = 1400.0
	followDurMin    = 120 * time.Millisecond
	followDurMax    = 440 * time.Millisecond
)

func (v *sessionView) updateFollowAnimation(now time.Time) *ui.Animation {
	f := &v.followFlow
	maxY := v.scrollState.MaxY
	grew := float64(maxY - f.lastMaxY)
	if f.at.IsZero() {
		f.at = now
		f.since = now
	}
	dtMs := max(0.0, float64(now.Sub(f.at))/float64(time.Millisecond))
	kept := f.amount * math.Exp(-dtMs/followFlowTauMs)
	added := 0.0
	if f.lastMaxY > 0 && grew >= 1 && grew <= followChaseMax {
		added = grew
	}
	if added > 0 && kept < 1 {
		f.since = now
	}
	f.amount = kept + added
	f.at = now
	f.lastMaxY = maxY

	elapsedMs := max(150.0, float64(now.Sub(f.since))/float64(time.Millisecond))
	windowMs := followFlowTauMs * (1 - math.Exp(-elapsedMs/followFlowTauMs))
	rate := f.amount / windowMs // px/ms
	lag := max(0.0, float64(v.scrollState.MaxY-v.scrollState.Y))

	omega := min(1.0/followTauMinMs, max(1.0/followTauMaxMs, (3.0*rate)/followChaseLag, (lag-followChaseLag)/followBoost))
	// Electron 为双级弹簧（omega + 2*omega），等效单级临界阻尼周期约为 2π * 1.15 / omega。
	durMs := (2 * math.Pi * 1.15) / omega
	dur := time.Duration(math.Round(durMs)) * time.Millisecond
	dur = min(followDurMax, max(followDurMin, dur))
	f.anim = ui.Animation{Spring: ui.SpringOptions{Duration: dur}}
	// 回复正文自己在按第一级弹簧长高：列表这一级照 Electron 的 advance(view, ramp, 2ω) 直接给临界阻尼的刚度和阻尼
	// （MyGo 按秒积分），不再用单级周期近似两级。上一帧没记下（不在输出、刚停）就退回单级。
	if !f.chaseAt.IsZero() && now.Sub(f.chaseAt) <= 100*time.Millisecond {
		w := 2 * f.chaseOmega * 1000
		f.anim = ui.Animation{Spring: ui.SpringOptions{Stiffness: w * w, Damping: 2 * w}}
	}
	return &f.anim
}

// 对话区：消息流（含时间分隔线、回合归并、顶部/底部渐隐、左侧放大镜问题导航、划词引用、
// 用户气泡 Markdown+折叠+原地编辑、无框思考流水行、工具组、连接重试/继续行、底部统一运行行）
// 和输入框（含无套娃排队条、多引文签、56px 图片/32px 文件附件条、拖放蒙版、上下文圆环、思考档位）。
// 欢迎页在 welcome.go，工具组与审批/权限在 chat_tools.go。

// buildChatPane 画右边的对话卡片：没有消息时是欢迎页，有了是消息流加底部输入框，整区支持文件拖放蒙版。
func (a *app) buildChatPane(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	view := a.currentView()
	pane := ui.Column(c.Key("chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.shell).Bind(&a.chatPaneHandle)
	if files := pane.DroppedFiles(); len(files) > 0 {
		a.attachFilePaths(files)
	}
	dragOver := pane.FileDragOver()

	pane.Children(func() {
		if a.errorText != "" {
			p.motion(
				ui.Row(c.Key("error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.danger.Alpha(0.10)),
				motion.Collapse(),
			).Children(func() {
				ui.Text(c, a.errorText).FontSize(12.5).TextColor(p.danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(c.Key("error-dismiss")).Size(22, 22).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label(m.CommonDismissToast())
				dismiss.Children(func() {
					ui.Icon(c, iconClose).Size(12, 12).TextColor(p.danger)
				})
				dismiss.OnClick(func() { a.errorText = "" })
			})
		}
		switch {
		case view != nil && view.loading:
			// 冷会话加载记录期间保留消息区占位与底部输入框，避免从欢迎页切入时整页空白闪一下。
			ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
			a.buildComposer(c, p, false)
		case view == nil || len(view.messages) == 0:
			a.buildWelcome(c, p)
		default:
			a.buildTranscript(c, view, p)
			a.buildComposer(c, p, false)
		}

		// 拖放文件悬停在整个对话区上时的柔和蒙版（对齐旧 Plume .plume-drop-overlay）。
		if dragOver {
			overlayBg := ui.RGBA(0, 0, 0, 0.36).Mix(p.accent.Alpha(0.28), 0.22)
			pillBg := p.accent.Mix(ui.RGB(0, 0, 0), 0.28)
			p.motion(
				ui.Box(c.Key("chat-drop-overlay")).Absolute().Fill().ZIndex(50).Center().
					Background(overlayBg).IgnoreInput(true),
				motion.BackdropFade(),
			).Children(func() {
				ui.Box(c).Padding(7, 16).Radius(p.rBtn).Background(pillBg).
					Border(1, p.accent.Alpha(0.60)).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, 0.35)).Children(func() {
					ui.Text(c, m.ChatDropToAttach()).FontSize(14).FontWeight(500).TextColor(ui.RGB(255, 255, 255))
				})
			})
		}
	})
}

// transcriptHoldDuration 对齐旧 Plume useFollowBottom HOLD_MS：盖住 300ms 的展开动画再加上图片落位，
// 又不长到把后面一次无关的长高也按住。
const transcriptHoldDuration = 900 * time.Millisecond

// holdTranscript 在读者点开、收起转录里的一段时调用（对齐旧 Plume useFollowBottom hold）：接下来
// transcriptHoldDuration 里不跟随底部，点中的那块留在原处，点开的内容往下长、不把整页往上顶。
// shrinking 是这一下最多会收短多少（点开时为 0）：先全数垫进末尾空白，免得贴底收起时整页往下掉，
// 按住结束后再修剪到位置真正用得着的那截（见 buildTranscript）。
func (v *sessionView) holdTranscript(now time.Time, shrinking float32) {
	if v == nil {
		return
	}
	v.listState.HoldPlace()
	v.holdUntil = now.Add(transcriptHoldDuration)
	if shrinking <= 0 || v.scrollState.Y <= 0.5 {
		return
	}
	v.slack += shrinking
	// 视口内可见行收起后最多只需要一屏末尾空白即可稳住当前位置，避免连续折叠把空白无限累加。
	if viewH := v.selQuote.listRect.H; viewH > 0 && v.slack > viewH {
		v.slack = viewH
	}
}

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func (a *app) returnToBottom(view *sessionView, now time.Time, reduced bool) {
	// 贴底收起留下的空白垫先撤掉：回去要落在真正的末尾，不然刚发的话停在视口中间、下面一块空。
	view.slack = 0
	view.holdUntil = time.Time{}
	if reduced || view.listState.AtEnd() || view.scrollState.MaxY-view.scrollState.Y <= 1 {
		view.returning = false
		view.listState.ScrollToEnd()
		return
	}
	view.returning = true
	view.returnEndAt = now.Add(returnGlideDuration)
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: returnGlideDuration,
		Ease:     easeOutCubic,
	})
}

// syncReturnToBottom 在每帧构建列表前同步回底滑行。
func (a *app) syncReturnToBottom(view *sessionView, now time.Time) {
	if !view.returning {
		return
	}
	if !view.scrollState.Scrolling() {
		if !now.Before(view.returnEndAt) || view.listState.AtEnd() {
			view.listState.ScrollToEnd()
		}
		view.returning = false
		return
	}
	if math.Abs(float64(view.scrollState.MaxY-view.returnGoal)) <= 1 {
		return
	}
	remaining := view.returnEndAt.Sub(now)
	if remaining <= 16*time.Millisecond {
		return
	}
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: remaining,
		Ease:     easeOutCubic,
	})
}

// environmentOpenTargets 读取已预热的本机编辑器缓存组装「打开方式」目标列表，
// 渲染热路径绝不同步调 os.Stat/LookPath；仅在首次展开下拉菜单且尚未预热时补读。
func (a *app) environmentOpenTargets(m locales.Messages) ([]envview.OpenTarget, string) {
	editorsCacheMu.RLock()
	done := editorsCacheDone
	eds := editorsCacheList
	editorsCacheMu.RUnlock()
	if !done && a.envCard.OpenInMenu {
		eds = detectInstalledEditors()
	}

	targets := make([]envview.OpenTarget, 0, len(eds)+1)
	for _, ed := range eds {
		targets = append(targets, envview.OpenTarget{
			ID:    ed.ID,
			Label: ed.Name,
			Icon:  ed.Bitmap,
		})
	}
	targets = append(targets, envview.OpenTarget{
		ID:    preferredEditorReveal,
		Label: preferredEditorRevealLabel(m),
	})

	selectedID := strings.TrimSpace(a.prefs.PreferredEditor)
	if selectedID == "" {
		if ed, ok := a.preferredEditorCached(); ok {
			selectedID = ed.ID
		} else if len(eds) > 0 {
			selectedID = eds[0].ID
		} else {
			selectedID = preferredEditorReveal
		}
	}
	return targets, selectedID
}

func (a *app) openCWDWithTarget(targetID, cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	if targetID == preferredEditorReveal {
		mygo.Shell.ShowItemInFolder(cwd)
		return
	}
	for _, ed := range detectInstalledEditors() {
		if ed.ID == targetID {
			if err := openPathInEditor(ed, cwd, 0); err != nil {
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if ed, ok := a.preferredEditor(); ok {
		if err := openPathInEditor(ed, cwd, 0); err != nil {
			a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return
	}
	if err := mygo.Shell.OpenPath(cwd); err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *app) saveEnvironmentCardPrefs(next envview.Prefs) {
	norm := next.Normalized()
	a.prefs.EnvironmentCard = &norm
	a.savePreferences()
}

func (a *app) environmentHost(c *ui.Context, m locales.Messages, includeDetails bool) envview.Host {
	sessionID := a.currentID
	cwd := a.sessionCWD(sessionID)
	host := envview.Host{
		SessionID:   sessionID,
		CWD:         cwd,
		Running:     a.isRunning(sessionID),
		Reduced:     a.reduceMotion(c),
		Prefs:       a.prefs.environmentCardPrefs(),
		OnSavePrefs: a.saveEnvironmentCardPrefs,
	}
	if !includeDetails {
		return host
	}
	targets, selectedID := a.environmentOpenTargets(m)
	host.OpenTargets = targets
	host.SelectedOpenID = selectedID
	host.OnOpenProject = a.openCWDWithTarget
	host.OnSelectOpenTarget = func(targetID string) {
		a.prefs.PreferredEditor = strings.TrimSpace(targetID)
		a.savePreferences()
		a.notifyPopoutWindows()
	}
	a.populateEnvironmentGitHost(&host, cwd)
	a.populateEnvironmentRefHost(c, &host, a.currentView())
	return host
}

func (a *app) buildEnvironmentToggle(c *ui.Context, p palette) {
	if a.currentID == "" {
		return
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, false)
	sections := envview.BuildSections(c, p.core, m, &a.envCard, host)
	envview.BuildToggle(c, p.core, m, &a.envCard, host, sections)
}

func (a *app) buildEnvironmentCard(c *ui.Context, view *sessionView, width float32, p palette) {
	if a.currentID == "" || view == nil {
		return
	}
	prefs := a.prefs.environmentCardPrefs()
	if !prefs.Open {
		progress, moving, _ := a.envCard.Motion.Sample(c.Now())
		if !moving && progress <= 0.001 {
			a.envCard.ResetForSession(a.currentID, a.sessionCWD(a.currentID))
			return
		}
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, true)
	sections := envview.BuildSections(c, p.core, m, &a.envCard, host)
	envview.BuildCard(c, p.core, m, &a.envCard, host, width, sections)
}

func (a *app) buildEnvironmentOverlays(c *ui.Context, p palette) {
	if a.currentID == "" {
		a.envCard.CloseMenus()
		return
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, true)
	sections := envview.BuildSections(c, p.core, m, &a.envCard, host)
	envview.BuildOverlays(c, p.core, m, &a.envCard, host, sections)
}
