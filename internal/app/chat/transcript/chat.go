// chat.go 负责对话主窗格装配、流式跟底平滑滚动状态机与回到底部控制。
package transcript

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/chat/composer"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
)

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
	SelectionDoubleClickWait = 320 * time.Millisecond
	// selectionQuoteGap 是划词「引用到输入框」浮条与选区上/下沿之间的呼吸缝。
	selectionQuoteGap float32 = 6
)

const (
	followFlowTauMs = 800.0
	followChaseLag  = 36.0
	followChaseMax  = 200.0
	followTauMinMs  = 12.0
	followTauMaxMs  = 60.0
	followBoost     = 1400.0
	FollowDurMin    = 120 * time.Millisecond
	FollowDurMax    = 440 * time.Millisecond
)

func updateSessionFollowAnimation(v *state.SessionView, now time.Time) *ui.Animation {
	f := &v.FollowFlow
	maxY := v.ScrollState.MaxY
	grew := float64(maxY - f.LastMaxY)
	if f.At.IsZero() {
		f.At = now
		f.Since = now
	}
	dtMs := max(0.0, float64(now.Sub(f.At))/float64(time.Millisecond))
	kept := f.Amount * math.Exp(-dtMs/followFlowTauMs)
	added := 0.0
	if f.LastMaxY > 0 && grew >= 1 && grew <= followChaseMax {
		added = grew
	}
	if added > 0 && kept < 1 {
		f.Since = now
	}
	f.Amount = kept + added
	f.At = now
	f.LastMaxY = maxY

	elapsedMs := max(150.0, float64(now.Sub(f.Since))/float64(time.Millisecond))
	windowMs := followFlowTauMs * (1 - math.Exp(-elapsedMs/followFlowTauMs))
	rate := f.Amount / windowMs // px/ms
	lag := max(0.0, float64(v.ScrollState.MaxY-v.ScrollState.Y))

	omega := min(1.0/followTauMinMs, max(1.0/followTauMaxMs, (3.0*rate)/followChaseLag, (lag-followChaseLag)/followBoost))
	// Electron 为双级弹簧（omega + 2*omega），等效单级临界阻尼周期约为 2π * 1.15 / omega。
	durMs := (2 * math.Pi * 1.15) / omega
	dur := time.Duration(math.Round(durMs)) * time.Millisecond
	dur = min(FollowDurMax, max(FollowDurMin, dur))
	f.Anim = ui.Animation{Spring: ui.SpringOptions{Duration: dur}}
	// 回复正文自己在按第一级弹簧长高：列表这一级照 Electron 的 advance(view, ramp, 2ω) 直接给临界阻尼的刚度和阻尼
	// （MyGo 按秒积分），不再用单级周期近似两级。上一帧没记下（不在输出、刚停）就退回单级。
	if !f.ChaseAt.IsZero() && now.Sub(f.ChaseAt) <= 100*time.Millisecond {
		w := 2 * f.ChaseOmega * 1000
		f.Anim = ui.Animation{Spring: ui.SpringOptions{Stiffness: w * w, Damping: 2 * w}}
	}
	return &f.Anim
}

// 对话区：消息流（含时间分隔线、回合归并、顶部/底部渐隐、左侧放大镜问题导航、划词引用、
// 用户气泡 Markdown+折叠+原地编辑、无框思考流水行、工具组、连接重试/继续行、底部统一运行行）
// 和输入框（含无套娃排队条、多引文签、56px 图片/32px 文件附件条、拖放蒙版、上下文圆环、思考档位）。
// 欢迎页在 welcome.go，工具组与审批/权限在 chat_tools.go。

// buildChatPane 画右边的对话卡片：没有消息时是欢迎页，有了是消息流加底部输入框，整区支持文件拖放蒙版。
func (a *view) buildChatPane(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	view := a.CurrentView()
	pane := ui.Column(c.Key("chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.Shell).Bind(&a.ChatPaneHandle)
	if files := pane.DroppedFiles(); len(files) > 0 {
		a.Bus.AttachFilePaths(files)
	}
	dragOver := pane.FileDragOver()

	pane.Children(func() {
		if a.ErrorText != "" {
			p.Motion(
				ui.Row(c.Key("error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.Danger.Alpha(0.10)),
				motion.Collapse(),
			).Children(func() {
				ui.Text(c, a.ErrorText).FontSize(12.5).TextColor(p.Danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(c.Key("error-dismiss")).Size(22, 22).Radius(p.RSM).Center().Cursor(ui.CursorPointer).Label(m.CommonDismissToast())
				dismiss.Children(func() {
					ui.Icon(c, icons.Close).Size(12, 12).TextColor(p.Danger)
				})
				dismiss.OnClick(func() { a.ErrorText = "" })
			})
		}
		if a.AgentRuntime.Steward.Active {
			notice := a.AgentRuntime.Steward.RelayNotice
			if notice == "" {
				notice = "当前会话由插件「" + a.AgentRuntime.Steward.DisplayName + "」代管/代答（已禁用「以后不再问」）"
			}
			p.Motion(
				ui.Row(c.Key("steward-active-banner")).FillWidth().Padding(8, 16).Gap(8).
					AlignItems(ui.Center).Background(p.Accent.Alpha(0.11)).BorderWidth(0, 0, 1, 0).BorderColor(p.Accent.Alpha(0.28)),
				motion.Collapse(),
			).Children(func() {
				ui.Icon(c, icons.ShieldCheck).Size(14, 14).TextColor(p.Accent).Shrink(0)
				ui.Text(c, notice).FontSize(12.5).TextColor(p.Ink).Grow(1).MinWidth(0)
				stopBtn := ui.ButtonBase(c.Key("steward-stop-btn")).Height(24).Padding(0, 10).Radius(p.RSM).
					Cursor(ui.CursorPointer).Label("停止代管")
				stopBg := p.Card
				if stopBtn.Hovered() {
					stopBg = p.CardHover
				}
				p.Hover(stopBtn.Background(stopBg).Border(1, p.Line))
				stopBtn.OnClick(func() {
					if a.Bus.StopSteward != nil {
						a.Bus.StopSteward()
					}
				})
				stopBtn.Children(func() {
					ui.Text(c, "停止代管").FontSize(12).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				})
			})
		}
		switch {
		case view != nil && view.Loading:
			// 冷会话加载记录期间保留消息区占位与底部输入框，避免从欢迎页切入时整页空白闪一下。
			ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
			composer.BuildComposer(a.App, c, p, false)
		case view == nil || len(view.Messages) == 0:
			chatrun.BuildWelcome(a.App, c, p)
		default:
			a.buildTranscript(c, view, p)
			composer.BuildComposer(a.App, c, p, false)
		}

		// 拖放文件悬停在整个对话区上时的柔和蒙版（对齐旧 Plume .plume-drop-overlay）。
		if dragOver {
			overlayBg := ui.RGBA(0, 0, 0, 0.36).Mix(p.Accent.Alpha(0.28), 0.22)
			pillBg := p.Accent.Mix(ui.RGB(0, 0, 0), 0.28)
			p.Motion(
				ui.Box(c.Key("chat-drop-overlay")).Absolute().Fill().ZIndex(50).Center().
					Background(overlayBg).IgnoreInput(true),
				motion.BackdropFade(),
			).Children(func() {
				ui.Box(c).Padding(7, 16).Radius(p.RBtn).Background(pillBg).
					Border(1, p.Accent.Alpha(0.60)).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, 0.35)).Children(func() {
					ui.Text(c, m.ChatDropToAttach()).FontSize(14).FontWeight(500).TextColor(ui.RGB(255, 255, 255))
				})
			})
		}
	})
}

// transcriptHoldDuration 对齐旧 Plume useFollowBottom HOLD_MS：盖住 300ms 的展开动画再加上图片落位，
// 又不长到把后面一次无关的长高也按住。
const TranscriptHoldDuration = 900 * time.Millisecond

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func (a *view) returnToBottom(view *state.SessionView, now time.Time, reduced bool) {
	// 贴底收起留下的空白垫先撤掉：回去要落在真正的末尾，不然刚发的话停在视口中间、下面一块空。
	view.Slack = 0
	view.HoldUntil = time.Time{}
	if reduced || view.ListState.AtEnd() || view.ScrollState.MaxY-view.ScrollState.Y <= 1 {
		view.Returning = false
		view.ListState.ScrollToEnd()
		return
	}
	view.Returning = true
	view.ReturnEndAt = now.Add(anim.ReturnGlideDuration)
	view.ReturnGoal = view.ScrollState.MaxY
	view.ScrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: anim.ReturnGlideDuration,
		Ease:     anim.EaseOutCubic,
	})
}

// syncReturnToBottom 在每帧构建列表前同步回底滑行。
func (a *view) syncReturnToBottom(view *state.SessionView, now time.Time) {
	if !view.Returning {
		return
	}
	if !view.ScrollState.Scrolling() {
		if !now.Before(view.ReturnEndAt) || view.ListState.AtEnd() {
			view.ListState.ScrollToEnd()
		}
		view.Returning = false
		return
	}
	if math.Abs(float64(view.ScrollState.MaxY-view.ReturnGoal)) <= 1 {
		return
	}
	remaining := view.ReturnEndAt.Sub(now)
	if remaining <= 16*time.Millisecond {
		return
	}
	view.ReturnGoal = view.ScrollState.MaxY
	view.ScrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: remaining,
		Ease:     anim.EaseOutCubic,
	})
}

// spliceTranscriptPlanItem 当当前会话队首为计划审批卡时，将其插入消息流末尾并置于运行行（ItemTail）之前。
func spliceTranscriptPlanItem(items []state.TranscriptItem, pa *state.PendingApproval) []state.TranscriptItem {
	if pa == nil {
		return items
	}
	planItem := state.TranscriptItem{
		Kind: state.ItemPlanApproval,
		Key:  "plan-approval-" + pa.Req.ID,
	}
	out := make([]state.TranscriptItem, 0, len(items)+2)
	out = append(out, items...)
	if len(out) > 0 {
		last := &out[len(out)-1]
		if last.Kind == state.ItemTail {
			tail := *last
			out[len(out)-1] = planItem
			return append(out, tail)
		}
		if last.HasTail {
			tail := state.TranscriptItem{
				Kind:          state.ItemTail,
				Key:           "transcript-tail",
				TopGap:        6,
				TurnMessages:  last.TurnMessages,
				LastReplyMsg:  last.LastReplyMsg,
				SessionActive: last.SessionActive,
			}
			last.HasTail = false
			return append(out, planItem, tail)
		}
	}
	return append(out, planItem)
}
