// handoff.go 管理等待态运行指示行交接给首段流式正文时的视觉快照与同位错峰交叉淡出。
package running

import (
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// handoffExitDuration 控制离场运行指示行快速淡出时长，在正文主显前及时让位避免叠字。
	handoffExitDuration = 90 * time.Millisecond
	// handoffReplyDelay 让新正文在旧指示器上浮淡出过半后才起笔浮现，兼顾零空屏与零文字黏连。
	handoffReplyDelay = 40 * time.Millisecond
	// handoffReplyInDuration 控制新正文首帧的轻柔上浮入场时长。
	handoffReplyInDuration = 120 * time.Millisecond
	// handoffTotalDuration 是整段交接过渡的总时长（40ms + 120ms = 160ms），结束后彻底停帧回 0fps。
	handoffTotalDuration = handoffReplyDelay + handoffReplyInDuration
	// handoffExitLiftY 与 handoffReplyEnterY 在交叉点拉开约 6pt 纵向分离，消除字符重叠浑浊感。
	handoffExitLiftY   float32 = -5
	handoffReplyEnterY float32 = 3
)

// HandoffSnapshot 记录运行指示行在交接给流式正文前的最后视觉内容（纯值快照，零 UI 句柄）。
type HandoffSnapshot struct {
	TurnKey     int
	ModelID     string
	ModelName   string
	Phrase      string
	ElapsedText string
	TokensText  string
	RateText    string
	ShowTrace   bool
	Arrivals    []anim.TextArrival
	StatusText  string
	StatusWarn  bool
}

// HandoffMotion 暴露同一次交接帧循环驱动的响应式状态，供正文包裹层同步施加错峰淡入与微幅上浮。
type HandoffMotion struct {
	OverlayAlive ui.Reader[bool]
	ReplyAlpha   ui.Reader[float32]
	ReplyPose    ui.Reader[s.Transform]
}

// HandoffState 归属单个对话流视口实例（仅主线程读写），暂存紧跟用户消息后的等待指示行快照，
// 供即将顶替同一位置的流式正文消费一次以实现无空帧平滑过渡。
type HandoffState struct {
	pending HandoffSnapshot
	valid   bool
}

// NewHandoffState 创建一个绑定到当前对话流视图的指示行交接槽。
func NewHandoffState() *HandoffState {
	return &HandoffState{}
}

// Record 更新当前活跃等待指示行的最新视觉快照。
func (h *HandoffState) Record(snap HandoffSnapshot) {
	if h == nil || snap.TurnKey == 0 {
		return
	}
	h.pending = snap
	h.valid = true
}

// Clear 清空尚未消费的交接快照；当回合进入工具/思考/重试或中止时调用，防止旧快照错配后续正文。
func (h *HandoffState) Clear() {
	if h == nil {
		return
	}
	h.pending = HandoffSnapshot{}
	h.valid = false
}

// ClearTurn 仅在暂存快照属于指定回合时清空。
func (h *HandoffState) ClearTurn(turnKey int) {
	if h == nil || !h.valid || h.pending.TurnKey != turnKey {
		return
	}
	h.Clear()
}

// Consume 消费并返回属于 turnKey 的等待态快照；每轮最多消费一次。
func (h *HandoffState) Consume(turnKey int) (HandoffSnapshot, bool) {
	if h == nil || !h.valid || turnKey == 0 || h.pending.TurnKey != turnKey {
		return HandoffSnapshot{}, false
	}
	snap := h.pending
	h.Clear()
	return snap, true
}

// BuildHandoffOverlay 在首段流式正文顶部原位渲染刚离场的运行指示行，并与正文共享同一帧循环完成
// 「旧指示行 0–90ms 上浮淡尽 + 新正文 40–160ms 错峰浮入」的纯 GPU 过渡。
func BuildHandoffOverlay(
	cp *state.ChatPane,
	msgID int,
	snap HandoffSnapshot,
	hasVisibleReply func() bool,
	readRed func() bool,
) HandoffMotion {
	// 减弱动效下直接瞬切，不在视图构建体内做任何 Signal.Set。
	initReduced := (readRed != nil && ui.Untrack(readRed)) || theme.Peek().Reduced
	aliveSig := ui.NewSignal(!initReduced)
	initReplyAlpha := float32(0)
	initReplyPose := s.Transform{Y: handoffReplyEnterY}
	if initReduced {
		initReplyAlpha = 1
		initReplyPose = s.Transform{}
	}
	replyAlphaSig := ui.NewSignal(initReplyAlpha)
	replyPoseSig := ui.NewSignal(initReplyPose)
	if initReduced {
		return HandoffMotion{OverlayAlive: aliveSig, ReplyAlpha: replyAlphaSig, ReplyPose: replyPoseSig}
	}

	c := ui.Current()
	pal := theme.Reader()
	exitAlphaSig := ui.NewSignal(float32(1))
	exitPoseSig := ui.NewSignal(s.Transform{})

	var startAt time.Time
	running := false
	finished := false
	snapFinish := func() {
		finished = true
		exitAlphaSig.Set(0)
		aliveSig.Set(false)
		replyAlphaSig.Set(1)
		replyPoseSig.Set(s.Transform{})
	}
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if finished {
			return false
		}
		if (readRed != nil && ui.Untrack(readRed)) || theme.Peek().Reduced {
			snapFinish()
			return false
		}
		if !running {
			if hasVisibleReply != nil && !ui.Untrack(hasVisibleReply) {
				return false
			}
			running = true
			startAt = f.Now
			return true
		}
		elapsed := max(time.Duration(0), f.Now.Sub(startAt))
		if elapsed >= handoffExitDuration {
			if aliveSig.Peek() {
				exitAlphaSig.Set(0)
				aliveSig.Set(false)
			}
		} else {
			u := float32(elapsed) / float32(handoffExitDuration)
			eased := motion.EaseOut(u)
			exitAlphaSig.Set(max(float32(0), 1-eased))
			exitPoseSig.Set(s.Transform{Y: handoffExitLiftY * eased})
		}

		if elapsed <= handoffReplyDelay {
			replyAlphaSig.Set(0)
			replyPoseSig.Set(s.Transform{Y: handoffReplyEnterY})
		} else if elapsed >= handoffTotalDuration {
			snapFinish()
			return false
		} else {
			v := float32(elapsed-handoffReplyDelay) / float32(handoffReplyInDuration)
			eased := motion.EaseOutStrong(v)
			replyAlphaSig.Set(eased)
			replyPoseSig.Set(s.Transform{Y: handoffReplyEnterY * (1 - eased)})
		}
		return true
	})
	loop.Stop()
	ui.OnCleanup(loop.Stop)

	beginTransition := func() {
		if finished {
			return
		}
		if (readRed != nil && ui.Untrack(readRed)) || theme.Peek().Reduced {
			loop.Stop()
			c.Post(snapFinish)
			return
		}
		if !running {
			running = true
			startAt = c.Now()
		}
		if !loop.Running() {
			loop.Start()
		}
	}

	if hasVisibleReply != nil {
		ui.Watch(hasVisibleReply, func(visible, _ bool) {
			if visible {
				beginTransition()
			}
		})
	} else {
		beginTransition()
	}

	inkFaintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	stageCol := func() s.Color {
		cur := pal.Get()
		if snap.StatusWarn {
			return cur.Warning
		}
		return cur.InkFaint
	}
	curAccent := pal.Peek().Accent
	idStr := strconv.Itoa(msgID)

	ui.Show(aliveSig.Get, func() {
		rowKey := paneScopedKey(cp, "run-handoff-"+idStr)
		row := ui.Row().Key(rowKey).Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Left(0),
			s.Right(0),
			s.MinHeight(28),
			s.NoShrink(true),
			s.Wrap(true),
			s.Align(s.Center),
			ui.LiveOpacity(exitAlphaSig),
			ui.LivePose(exitPoseSig),
		).IgnoreInput(true)
		// 交接浮层只承担纯视觉平滑过渡，无条件退出无障碍树，避免正文已到达后仍向辅助技术重复播报旧运行态。
		row.AccessHidden(true)

		row.Children(func() {
			hasPhrase := strings.TrimSpace(snap.Phrase) != ""
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.MaxWidth(s.Percent(100))).Children(func() {
				kit.DrawModelBrandMark(
					paneScopedKey(cp, "run-handoff-brand-"+idStr),
					snap.ModelID,
					snap.ModelName,
					20,
					false,
					false,
					true,
				)
				if hasPhrase {
					ui.Box().Style(s.Width(6), s.NoShrink(true))
					// 补齐 2pt 右边距对齐 PlumeSwapContent 的 targetW = textW + 2，确保交接首帧零横跳。
					ui.Box().Style(s.Padding(0, 2, 0, 0), s.NoShrink(true)).Children(func() {
						ui.Text(snap.Phrase).Style(
							s.FontSize(13),
							s.TextColor(inkFaintCol),
							s.FontFeatures("tnum"),
							s.SingleLine(true),
							s.NoShrink(true),
						)
					})
				}
			})
			if snap.ElapsedText != "" {
				renderHandoffReadout(hasPhrase, inkFaintCol, snap.ElapsedText)
			}
			if snap.TokensText != "" {
				renderHandoffReadout(true, inkFaintCol, snap.TokensText)
			}
			if snap.RateText != "" {
				renderHandoffReadout(true, inkFaintCol, snap.RateText)
			}
			if snap.ShowTrace && len(snap.Arrivals) > 0 {
				ui.Row().Style(s.NoShrink(true), s.Gap(8), s.Padding(0, 0, 0, 8), s.Align(s.Center)).Children(func() {
					anim.PlumeReadoutSeparator()()
					anim.DrawStreamTrace(snap.Arrivals, curAccent, true)
				})
			}
			if snap.StatusText != "" {
				renderHandoffReadout(true, stageCol, snap.StatusText)
			}
		})
	})

	return HandoffMotion{OverlayAlive: aliveSig, ReplyAlpha: replyAlphaSig, ReplyPose: replyPoseSig}
}

func renderHandoffReadout(separated bool, col func() s.Color, text string) {
	ui.Row().Style(s.NoShrink(true), s.Gap(8), s.Padding(0, 0, 0, 8), s.Align(s.Center)).Children(func() {
		if separated {
			anim.PlumeReadoutSeparator()()
		}
		ui.Text(text).Style(
			s.FontSize(13),
			s.TextColor(col),
			s.FontFeatures("tnum"),
			s.SingleLine(true),
			s.NoShrink(true),
		)
	})
}
