// dock_height.go 管理悬浮底栏高度平滑、审批浮层底边冻结、悬浮环境卡宿主与包内共享键/取色辅助。
package viewport

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	// InitialDockHeight 为悬浮输入区尚未完成首帧测量时的默认估算高度。
	InitialDockHeight float32 = 128
	// ApprovalDockGap 为悬浮审批/提问卡与底部输入区之间的垂直净距。
	ApprovalDockGap float32 = 8
	// FloatingComposerGap 为悬浮输入区上方的标准留白净距（不额外制造静止空白）。
	FloatingComposerGap float32 = 34
	// BottomInset 为非悬浮输入态下的对话流底部安全留白（32px 按钮 + 16px 底距 + 12px 净空）。
	BottomInset float32 = 60
	// BackToLatestThreshold 为触发「回到底部」悬浮按钮所需的最小离底像素阈值。
	BackToLatestThreshold float32 = 160
)

// SafeDockWidth 安全读取当前右侧停靠栏占用宽度（空读取器或负值归零）。
func SafeDockWidth(readWidth func() float32) float32 {
	if readWidth == nil {
		return 0
	}
	return max(0, readWidth())
}

// FloatingDockBottom 按是否启用悬浮输入区生成底部偏移样式属性。
func FloatingDockBottom(floating bool, height *ui.Signal[float32], extra, fallback float32) s.Attr {
	if !floating {
		return s.Bottom(fallback)
	}
	return s.Bottom(func() s.Length { return s.Px(max(0, height.Get()) + extra) })
}

// ScrollbarBottomInset 计算对话流滚动条底端避让高度。
func ScrollbarBottomInset(floating bool, measured float32) float32 {
	if !floating {
		return 10
	}
	if measured <= 0.5 {
		measured = InitialDockHeight
	}
	return measured
}

// BottomPadding 计算对话流列表底部内边距，确保最末消息与悬浮输入区保持标准净距且不挤爆矮视口。
func BottomPadding(floating bool, effective, measured, viewport float32) float32 {
	inset := BottomInset
	if floating {
		height := max(effective, measured)
		if height <= 0.5 {
			height = InitialDockHeight
		}
		inset = height + FloatingComposerGap
	}
	if viewport > 0 && inset > viewport-72 {
		return float32(math.Round(float64(max(measured, viewport-72))))
	}
	return float32(math.Round(float64(inset)))
}

// WatchDockGrowth 监听底部输入区增高并在贴底未受阻时保持列表跟底，避免输入区扩张盖住最末回复。
func WatchDockGrowth(
	height ui.Reader[float32],
	list *ui.ListElement[statetranscript.TranscriptItem, string],
	scroll *ui.ScrollState,
	blocked func() bool,
) {
	first := true
	ui.Watch(height.Get, func(next, prev float32) {
		if first {
			first = false
			return
		}
		grew := (prev > 0.5 && next > prev+0.5) || (prev <= 0.5 && next > InitialDockHeight+0.5)
		if !grew || blocked() || (scroll != nil && scroll.Scrolling()) {
			return
		}
		if list.AtEnd() || (scroll.MaxY() > 0 && scroll.MaxY()-scroll.Y() <= max(next-prev, next-InitialDockHeight)+16) {
			list.ScrollToEnd()
		}
	})
}

// watchDockMeasurement 订阅会话切换与首帧测量完成事件；首次 Watch 仅跳过挂载初值。
func watchDockMeasurement(cp *pane.ChatPane, reset, complete func()) {
	firstEpoch := true
	firstDone := true
	ui.Watch(cp.EnsureSessionEpoch().Get, func(_, _ uint64) {
		if firstEpoch {
			firstEpoch = false
			return
		}
		reset()
	})
	ui.Watch(cp.EnsureDockSnapDone().Get, func(_, _ uint64) {
		if firstDone {
			firstDone = false
			return
		}
		complete()
	})
}

func watchApprovalExitDockRestore(
	cp *pane.ChatPane,
	smooth *ui.Animated,
	inlineActive func() bool,
	snapping *bool,
	preSuppressH *float32,
	schedule func(),
) {
	exitingSig := cp.EnsureApprovalExiting()
	firstExit := true
	ui.Watch(exitingSig.Get, func(exiting, wasExiting bool) {
		if firstExit {
			firstExit = false
			return
		}
		if exiting || !wasExiting {
			return
		}
		restoreH := *preSuppressH
		*preSuppressH = 0
		if !*snapping && !inlineActive() && restoreH > smooth.Peek()+0.5 {
			smooth.Jump(restoreH)
			schedule()
		}
	})
}

// SmoothDockHeight 平滑追踪底部输入区占高供对话流预留底边距；
// 浮动审批/提问卡作为纯浮层叠在输入区上方不计入对话流底边距，并在内联请求卡退场完毕当帧预还原高度防 1 帧下坠。
func SmoothDockHeight(
	cp *pane.ChatPane,
	floating bool,
	reduced func() bool,
	hasInlineReq ...func() bool,
) ui.Reader[float32] {
	if !floating {
		return ui.NewSignal(float32(0))
	}
	dock := cp.EnsureComposerDockH()
	readHeight := func() float32 { return max(0, dock.Peek()) }
	shrink := ui.Animation{Duration: 180 * time.Millisecond, Ease: anim.EasePlumeOut}
	smooth := ui.NewAnimated(readHeight(), shrink)
	snapping := true
	measured := false
	preSuppressH := float32(0)
	watchDockMeasurement(cp, func() {
		snapping = true
		measured = false
		preSuppressH = 0
	}, func() {
		if !snapping {
			return
		}
		snapping = false
		if height := readHeight(); height > 0 {
			measured = true
			smooth.Jump(height)
		}
	})
	c := ui.Current()
	pending := false
	alive := true
	ui.OnCleanup(func() { alive = false })
	schedule := func() {
		if pending {
			return
		}
		pending = true
		c.Post(func() {
			pending = false
			if !alive {
				return
			}
			target := readHeight()
			instant := snapping || !measured || target >= smooth.Peek()-0.5 || reduced()
			if !snapping && target > 0 {
				measured = true
			}
			theme.JumpOrAnimate(smooth, target, shrink, instant)
		})
	}
	var inlineActive func() bool
	if len(hasInlineReq) > 0 && hasInlineReq[0] != nil {
		inlineActive = hasInlineReq[0]
		watchApprovalExitDockRestore(cp, smooth, inlineActive, &snapping, &preSuppressH, schedule)
	}
	first := true
	ui.Watch(dock.Get, func(cur, prev float32) {
		if first {
			first = false
			return
		}
		if inlineActive != nil && !snapping && measured && cur < prev-0.5 && preSuppressH <= 0 && ui.Untrack(inlineActive) {
			preSuppressH = max(prev, smooth.Peek())
		}
		if snapping {
			if height := readHeight(); height > 0 {
				smooth.Jump(height)
			}
			return
		}
		schedule()
	})
	return smooth
}

// SmoothApprovalBottom 追踪悬浮审批/提问卡距底高度，退场期冻结底边防止随下方容器暴涨反向拽飞。
func SmoothApprovalBottom(cp *pane.ChatPane, reduced func() bool) ui.Reader[float32] {
	dock := cp.EnsureComposerDockH()
	card := cp.EnsureApprovalFloatH()
	exiting := cp.EnsureApprovalExiting()
	move := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut}
	smooth := ui.NewAnimated(max(0, dock.Peek()), move)
	snapping := true
	measured := false
	watchDockMeasurement(cp, func() {
		snapping = true
		measured = false
	}, func() {
		if !snapping {
			return
		}
		snapping = false
		if height := dock.Peek(); height > 0 {
			measured = true
			smooth.Jump(height)
		}
	})
	ui.Watch(exiting.Get, func(active, wasActive bool) {
		if active {
			smooth.Jump(smooth.Peek())
		} else if wasActive {
			height := max(0, dock.Peek())
			measured = measured || height > 0
			smooth.Jump(height)
		}
	})
	ui.Watch(dock.Get, func(next, _ float32) {
		if exiting.Peek() {
			return
		}
		target := max(0, next)
		instant := snapping || !measured || target <= 0 || card.Peek() <= 0.5 || reduced()
		if target > 0 && !snapping {
			measured = true
		}
		theme.JumpOrAnimate(smooth, target, move, instant)
	})
	return ui.NewMemo(func() float32 { return max(0, smooth.Get()) + ApprovalDockGap })
}

// FloatingApprovalOverlaySpec 描述悬浮审批/问答浮层宿主所需的窗格、宽度读取器与内容渲染回调。
type FloatingApprovalOverlaySpec struct {
	Pane         *pane.ChatPane
	ReadDockW    func() float32
	ReadMaxW     func() float32
	Reduced      func() bool
	RenderBanner func()
}

// BuildFloatingApprovalOverlay 常驻挂载审批/问答浮动宿主，退场期冻结 Bottom 与槽高防下坠和反向拽飞。
func BuildFloatingApprovalOverlay(spec FloatingApprovalOverlaySpec) {
	cp := spec.Pane
	if cp == nil {
		return
	}
	floatHSig := cp.EnsureApprovalFloatH()
	exitingSig := cp.EnsureApprovalExiting()
	colWFn := cp.MainColWidthReader(nil)
	maxWMemo := ui.NewMemo(spec.ReadMaxW)
	isCompactPad := cp.Mode == pane.ModeChild || cp.IsPopout()
	bottomReader := SmoothApprovalBottom(cp, spec.Reduced)
	padAttr := s.Padding(0, 16)
	if !isCompactPad {
		stageWSig := cp.EnsureStageW()
		padAttr = s.Dynamic(func() s.Attr {
			_ = stageWSig.Get()
			pl, pr := kit.ChatColumnInsets(colWFn(), maxWMemo.Get())
			return s.Padding(0, pr, 0, pl)
		})
	}
	ui.Row().Key(paneScopedKey(cp, "approval-float-slot")).Style(
		s.Position(s.Absolute), s.Left(0), s.ZIndex(35), s.Justify(s.Center),
		s.Right(func() s.Length { return s.Px(SafeDockWidth(spec.ReadDockW)) }),
		s.Bottom(func() s.Length { return s.Px(bottomReader.Get()) }),
		padAttr,
	).PassThrough(true).Children(func() {
		cardCol := ui.Column().Key(paneScopedKey(cp, "approval-float-col")).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MaxWidth(func() s.Length { return s.Px(maxWMemo.Get()) }),
		).PassThrough(true)
		colSize := cardCol.Size()
		minH := ui.NewSignal(float32(0))
		ui.Watch(exitingSig.Get, func(exiting, _ bool) {
			if exiting {
				minH.Set(max(0, floatHSig.Peek(), colSize.Peek().Height))
			} else {
				minH.Set(0)
			}
		})
		cardCol.Style(s.MinHeight(func() s.Length { return s.Px(minH.Get()) })).Children(func() {
			if spec.RenderBanner != nil {
				spec.RenderBanner()
			}
		})
		ui.Watch(colSize.Get, func(sz, _ ui.Size) { cp.SetApprovalFloatH(sz.Height) })
		ui.OnCleanup(func() {
			cp.SetApprovalFloatH(0)
			cp.SetApprovalExiting(false)
		})
	})
}

// FloatEnvCardSpec 描述窄窗非停靠态下悬浮环境卡宿主所需的参数与渲染回调。
type FloatEnvCardSpec struct {
	App                  *state.App
	View                 *state.SessionView
	Pane                 *pane.ChatPane
	FloatingComposer     bool
	DockHSig             *ui.Signal[float32]
	ListW                *ui.Signal[float32]
	PaneInitialWidth     func(*pane.ChatPane, float32) float32
	BuildEnvironmentCard func(*state.SessionView, float32)
}

// BuildFloatEnvCard 在未触发右侧停靠栏时以悬浮浮层承载当前窗格的环境卡。
func BuildFloatEnvCard(spec FloatEnvCardSpec) {
	cp := spec.Pane
	envState := spec.App.EnvCardStateFor(cp)
	ui.Box().Key(paneScopedKey(cp, "transcript-float-cards")).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
		FloatingDockBottom(spec.FloatingComposer, spec.DockHSig, 0, 0), s.ZIndex(25),
	).PassThrough(true).Children(func() {
		ui.DynamicOn(func() [3]bool {
			_ = spec.App.WatchStageNav()
			if envState != nil {
				_ = envState.Version()
			}
			ap := spec.App.ActivePane()
			owns := envState != nil && (cp.IsPopout() || !spec.App.Composer.Panes.IsSplit() || ap == nil || ap.ID == cp.ID)
			return [3]bool{owns, owns && envState.IsDockedActive(), owns && envState.OverlayOpen}
		}, func(st [3]bool) {
			if st[1] {
				return
			}
			curWin := spec.App.CurrentWindow()
			prev := curWin.RenderPane
			curWin.RenderPane = cp
			if st[0] && spec.BuildEnvironmentCard != nil {
				w := spec.PaneInitialWidth(cp, 0)
				if w <= 0 {
					w = spec.ListW.Peek()
				}
				spec.BuildEnvironmentCard(spec.View, w)
			}
			curWin.RenderPane = prev
		})
	})
}

func paneScopedKey(cp *pane.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}

func paneSessionID(cp *pane.ChatPane, sv *state.SessionView) string {
	if cp != nil && cp.SessionID != "" {
		return cp.SessionID
	}
	if sv != nil && sv.Id != "" {
		return sv.Id
	}
	return ""
}

func boolFloat(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func palFaint(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.InkFaint })
}

func palAccent(r ui.Reader[theme.Palette]) func() s.Color {
	return theme.ColorOf(r, func(p theme.Palette) s.Color { return p.Accent })
}

func localeMsgsReader() func() locales.Messages {
	c := ui.Current()
	return func() locales.Messages { return locales.In(c.Locale()) }
}
