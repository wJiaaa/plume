// entry.go 定义 transcript/cards 原子业务包的最小 Host 契约。
package cards

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/ui/tokens/theme"
)

// Host 定义交付卡片、工具媒体条、协作跳转与待办卡片所需的最小跨大域回调契约。
type Host struct {
	BuildMarkdown               func(key, text, docDir string)
	CarryOnSession              func(sessionID, prompt string)
	ContinueCurrent             func()
	ContinueSession             func(sessionID string)
	MediaThumbBitmapState       func(relPath string, maxSide int) (bmp *ui.Bitmap, loading bool)
	MediaInlineThumbBitmapState func(relOrAbsPath, dataB64, mediaType string, maxSide int) (ui.ImageSource, bool)
	OpenFilePreview             func(filePath string)
	OpenPlanPanel               func(sessionID, reqID, title, filePath, md string)
	OpenReviewPanel             func(sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary)
	OpenSession                 func(sessionID string)
	PlumeEditorTheme            func(p theme.Palette, bg s.Color) *editor.Theme
	RequestDeliveryUndo         func(sessionID, cwd, turnKey, singlePath string, changeIDs []string)
	ResolvePlanApproval         func(id string, reply statewf.PlanReply)
	RetryTurnFromTodo           func()
	StopCurrent                 func()
	StopSession                 func(sessionID string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// BuildTranscriptEdgeFadesWithDock 在不透明 p.Shell 主对话视口上绘制纯 GPU 顶/底渐隐条与输入框底缝防漏字实底条，
// 零 Element.Mask（杜绝 CPU raster.ClipMask 与 Metal waitLast() 停顿）：
// 顶缘最多 20px 渐隐；底部悬浮输入框模式下下方严格以 p.Shell 实底遮盖防圆角漏字，
// 滚至底时渐隐带收敛于 24px（保持末行 100% 清晰），向上回看时平滑抬升至 72px 柔和消融。
func BuildTranscriptEdgeFadesWithDock(keyPrefix string, listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, readDockH func() float32) {
	if scrollSt == nil {
		return
	}
	pal := theme.Reader()

	topHMemo := ui.NewMemo(func() float32 {
		curY := scrollSt.Y()
		if curY <= 0.5 {
			return 0
		}
		return float32(math.Round(float64(min(float32(20), curY))))
	})
	ui.Show(func() bool { return topHMemo.Get() > 0.5 }, func() {
		topBox := ui.Box().Key(keyPrefix+"-edge-fade-top").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(10),
			s.Height(func() s.Length { return s.Px(topHMemo.Get()) }),
		).IgnoreInput(true)
		topBox.Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, anim.PlumeEdgeFadeGradient(pal.Peek().Shell, 180), 0)
		})
		theme.RepaintOn(topBox, pal)
	})

	botMemo := ui.NewMemo(func() [2]float32 {
		curY, maxY := scrollSt.Y(), scrollSt.MaxY()
		dockH := float32(0)
		if readDockH != nil {
			dockH = max(float32(0), readDockH())
		}
		atEnd := listEl != nil && listEl.AtEnd()
		var botFade, botClear float32
		if dockH > 24 {
			botClear = float32(math.Round(float64(max(float32(0), dockH-6))))
			dist := max(float32(0), maxY-curY)
			if !atEnd && dist > 1 {
				botFade = float32(math.Round(float64(min(float32(72), 24+dist*0.75))))
			} else {
				botFade = 12
			}
		} else if !atEnd && maxY-curY > 1 {
			botFade = float32(math.Round(float64(min(float32(26), max(float32(0), maxY-curY)))))
		}
		return [2]float32{botFade, botClear}
	})
	botTotalH := func() float32 {
		m := botMemo.Get()
		return m[0] + m[1]
	}
	ui.Show(func() bool { return botTotalH() > 0.5 }, func() {
		botBox := ui.Box().Key(keyPrefix+"-edge-fade-bot").Style(
			s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(10),
			s.Height(func() s.Length { return s.Px(botTotalH()) }),
		).IgnoreInput(true)
		botBox.Draw(func(painter *ui.Painter, r ui.Rect) {
			shell := pal.Peek().Shell
			m := botMemo.Peek()
			fadeH := min(r.H, max(float32(0), m[0]))
			if fadeH > 0.5 {
				painter.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: fadeH}, anim.PlumeEdgeFadeGradient(shell, 0), 0)
			}
			if solidH := r.H - fadeH; solidH > 0.5 {
				painter.Fill(ui.Rect{X: r.X, Y: r.Y + fadeH, W: r.W, H: solidH}, shell, 0)
			}
		})
		ui.Watch(botMemo.Get, func(_, _ [2]float32) { botBox.Repaint() })
		theme.RepaintOn(botBox, pal)
	})
}

// SafeDockWidth 读取非负右侧停靠保留宽，空回调安全返回 0。
func SafeDockWidth(fn func() float32) float32 {
	if fn == nil {
		return 0
	}
	return max(float32(0), fn())
}

// FloatingDockReader 在启用悬浮底部输入区时返回其高度读取器，否则返回 nil。
func FloatingDockReader(floating bool, sig *ui.Signal[float32]) func() float32 {
	if floating && sig != nil {
		return sig.Get
	}
	return nil
}

// FloatingDockBottomAttr 返回锚定于底部悬浮输入区之上的响应式 Bottom 样式属性。
func FloatingDockBottomAttr(floating bool, sig *ui.Signal[float32], extra, fallback float32) s.Attr {
	if floating && sig != nil {
		return s.Bottom(func() s.Length { return s.Px(max(float32(0), sig.Get()) + extra) })
	}
	return s.Bottom(fallback)
}

// FloatingStageHeight 计算扣除底部悬浮输入区后的可用舞台高度（供窄屏悬浮环境卡与待办卡限定可视上限）。
func FloatingStageHeight(baseH float32, floating bool, sig *ui.Signal[float32]) float32 {
	if floating && sig != nil {
		return max(float32(0), baseH-max(float32(0), sig.Get()))
	}
	return baseH
}

// ResolveTranscriptStageH 优先读取实时包裹高度，未完成首帧测量时依次回退窗格句柄与旧主窗格句柄高度。
func ResolveTranscriptStageH(wrapSize ui.Reader[ui.Size], cp *state.ChatPane, isLegacy bool, legacyPane ui.Element) float32 {
	if h := wrapSize.Get().Height; h > 0 {
		return h
	}
	if cp != nil && cp.PaneHandle.Valid() {
		return cp.PaneHandle.Bounds().H
	}
	if isLegacy && legacyPane.Valid() {
		return legacyPane.Bounds().H
	}
	return 0
}

// TranscriptBottomInsetWithDock 计算悬浮输入区模式下的安全底内边距；首帧未测得 dockH 时以单行默认高度（128px）占位防跳变。
func TranscriptBottomInsetWithDock(a *state.App, isChild bool, sessionID string, floating bool, dockH, base, floatingBase, agentsBarExtra float32) float32 {
	if !floating {
		return TranscriptBottomInset(a, isChild, sessionID, base, agentsBarExtra)
	}
	if dockH <= 0.5 {
		dockH = 128
	}
	return dockH + TranscriptBottomInset(a, isChild, sessionID, floatingBase, agentsBarExtra)
}

// EffectiveFloatingDockHeight 合成底部悬浮输入区与浮动审批/提问卡的联合占高，
// 确保浮动卡弹出时对话流底部留白同步抬高，不压盖最末消息与工具胶囊。
func EffectiveFloatingDockHeight(dockH, floatCardH float32) float32 {
	base := max(float32(0), dockH)
	if floatCardH > 0.5 {
		return base + floatCardH + 8
	}
	return base
}

// ClampTranscriptBottomInset 在极端矮视口下保留至少 72px 内容露出高度，防止浮动卡占满整屏时列表高度归零。
func ClampTranscriptBottomInset(inset, minSafe, viewH float32) float32 {
	if viewH > 0 && inset > viewH-72 {
		return max(minSafe, viewH-72)
	}
	return inset
}

func peekDim(sig *ui.Signal[float32]) float32 {
	if sig == nil {
		return 0
	}
	return max(float32(0), sig.Peek())
}
func getDim(sig *ui.Signal[float32]) float32 {
	if sig == nil {
		return 0
	}
	return max(float32(0), sig.Get())
}

// SmoothEffectiveFloatingDockHeight 将底部悬浮输入区与浮动审批/提问卡合并为单一联合占高平滑源：
// 同一帧内的 dockH/floatH 变更经 c.Post 原子合并，退场期严禁将新增长的 dockH 与退场中 floatH 叠加计费；
// 联合占高增大或 expandFloorSig 预推展开高度时实时瞬切防压盖，缩小时以 180ms EasePlumeOut 平滑回落。
func SmoothEffectiveFloatingDockHeight(
	floating bool,
	dockHSig, floatHSig *ui.Signal[float32],
	reduced func() bool,
	expandFloorSig *ui.Signal[float32],
	exitingSigs ...*ui.Signal[bool],
) ui.Reader[float32] {
	return SmoothEffectiveFloatingDockHeightWithEpoch(floating, dockHSig, floatHSig, reduced, expandFloorSig, nil, nil, exitingSigs...)
}

// SmoothEffectiveFloatingDockHeightWithEpoch 在 SmoothEffectiveFloatingDockHeight 基础上感知跨会话测量世代 epochSig：
// 会话切换后首次测量无论增高还是变矮一律同步 Jump 瞬切到位，直到首帧布局完成（snapDoneSig）才退出瞬切窗口，
// 根除 180ms 跨会话底栏留白与实底遮罩滑落。
func SmoothEffectiveFloatingDockHeightWithEpoch(
	floating bool,
	dockHSig, floatHSig *ui.Signal[float32],
	reduced func() bool,
	expandFloorSig *ui.Signal[float32],
	epochSig, snapDoneSig *ui.Signal[uint64],
	exitingSigs ...*ui.Signal[bool],
) ui.Reader[float32] {
	if !floating || (dockHSig == nil && floatHSig == nil) {
		return ui.NewSignal(float32(0))
	}
	var exitingSig *ui.Signal[bool]
	if len(exitingSigs) > 0 {
		exitingSig = exitingSigs[0]
	}
	c, frozenExitH := ui.Current(), float32(0)
	readRaw := func() float32 {
		dh := peekDim(dockHSig)
		if exitingSig != nil && exitingSig.Peek() {
			return max(dh, frozenExitH)
		}
		return EffectiveFloatingDockHeight(dh, max(peekDim(floatHSig), peekDim(expandFloorSig)))
	}
	shrinkAnim := ui.Animation{Duration: 180 * time.Millisecond, Ease: anim.EasePlumeOut, NonMotion: true}
	initH := readRaw()
	smooth := ui.NewAnimated(initH, shrinkAnim)
	measured := initH > 0 && epochSig == nil
	snapEpoch := epochSig != nil
	pending, alive := false, true
	ui.OnCleanup(func() { alive = false })
	applyTarget := func() {
		pending = false
		if !alive {
			return
		}
		target, cur := readRaw(), smooth.Peek()
		instant := snapEpoch || !measured || target >= cur-0.5 || (reduced != nil && reduced())
		if !snapEpoch && target > 0 {
			measured = true
		}
		anim.JumpOrAnimate(smooth, target, shrinkAnim, instant)
	}
	schedule := func() {
		if !pending {
			pending = true
			c.Post(applyTarget)
		}
	}
	if epochSig != nil {
		firstEpoch := true
		ui.Watch(epochSig.Get, func(_, _ uint64) {
			if firstEpoch {
				firstEpoch = false
				return
			}
			frozenExitH = 0
			measured = false
			snapEpoch = true
		})
	}
	if snapDoneSig != nil {
		firstDone := true
		ui.Watch(snapDoneSig.Get, func(_, _ uint64) {
			if firstDone {
				firstDone = false
				return
			}
			if !alive || !snapEpoch {
				return
			}
			target := readRaw()
			snapEpoch = false
			if target > 0 {
				measured = true
				smooth.Jump(target)
			}
		})
	}
	if exitingSig != nil {
		ui.Watch(exitingSig.Get, func(exiting, _ bool) {
			if exiting {
				frozenExitH = max(smooth.Peek(), EffectiveFloatingDockHeight(peekDim(dockHSig), peekDim(floatHSig)))
				return
			}
			frozenExitH = 0
			schedule()
		})
	}
	if expandFloorSig != nil {
		ui.Watch(expandFloorSig.Get, func(fl, _ float32) {
			if fl > 0.5 && alive {
				if target := readRaw(); target > smooth.Peek()+0.5 {
					measured = true
					smooth.Jump(target)
				}
			}
		})
	}
	firstDimWatch := true
	ui.Watch(func() [2]float32 { return [2]float32{getDim(dockHSig), getDim(floatHSig)} }, func(_, _ [2]float32) {
		if firstDimWatch {
			firstDimWatch = false
			return
		}
		if snapEpoch && alive {
			if target := readRaw(); target > 0 {
				smooth.Jump(target)
			}
			if snapDoneSig == nil {
				snapEpoch = false
				measured = true
			}
			return
		}
		schedule()
	})
	return smooth
}

// SmoothFloatingCardHeight 将浮动交互卡实时渲染高度平滑过渡（兼容入口；主对话流已统一改用 SmoothEffectiveFloatingDockHeight）。
func SmoothFloatingCardHeight(floating bool, sig *ui.Signal[float32], reduced func() bool) ui.Reader[float32] {
	if !floating || sig == nil {
		return ui.NewSignal(float32(0))
	}
	return anim.AnimateToOrJump(func() float32 {
		return max(float32(0), sig.Get())
	}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}, reduced)
}

// SmoothFloatingDockBottom 平滑跟随底部悬浮输入区高度变化（无退场冻结兼容入口）。
func SmoothFloatingDockBottom(sig *ui.Signal[float32], extra float32, reduced func() bool) ui.Reader[float32] {
	return SmoothFloatingDockBottomWithFreeze(sig, nil, nil, extra, reduced)
}

// SmoothFloatingDockBottomWithFreeze 平滑跟随底部悬浮输入区高度变化并支持审批卡退场期冻结：
// - frozen 为 true（审批卡轻落淡出中）时定格 Bottom 基准值，严禁随下方待办卡片恢复反向拽飞幽灵卡；
// - 退场结束解冻、首帧未测量、或槽内无卡片（含待办卡刚被抑制弹出新审批卡）时瞬切对齐最新 dockH；
// - 稳态展示审批卡期间，输入框增高/缩矮按 200ms EasePlumeOut 平滑跟移。
func SmoothFloatingDockBottomWithFreeze(sig, floatHSig *ui.Signal[float32], frozen *ui.Signal[bool], extra float32, reduced func() bool) ui.Reader[float32] {
	return SmoothFloatingDockBottomWithEpoch(sig, floatHSig, frozen, nil, nil, extra, reduced)
}

// SmoothFloatingDockBottomWithEpoch 在 SmoothFloatingDockBottomWithFreeze 基础上感知跨会话世代 epochSig 与首帧完成信号 snapDoneSig：
// 切会话后首次测量无论增高还是变矮一律 Jump 瞬切，避免浮动审批槽残留跨会话滑移。
func SmoothFloatingDockBottomWithEpoch(
	sig, floatHSig *ui.Signal[float32],
	frozen *ui.Signal[bool],
	epochSig, snapDoneSig *ui.Signal[uint64],
	extra float32,
	reduced func() bool,
) ui.Reader[float32] {
	if sig == nil {
		return ui.NewSignal(extra)
	}
	moveAnim := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}
	initH := max(float32(0), ui.Untrack(sig.Get))
	smooth := ui.NewAnimated(initH, moveAnim)
	measured := initH > 0 && epochSig == nil
	snapEpoch := epochSig != nil
	alive := true
	ui.OnCleanup(func() { alive = false })
	if epochSig != nil {
		firstEpoch := true
		ui.Watch(epochSig.Get, func(_, _ uint64) {
			if firstEpoch {
				firstEpoch = false
				return
			}
			measured = false
			snapEpoch = true
		})
	}
	if snapDoneSig != nil {
		firstDone := true
		ui.Watch(snapDoneSig.Get, func(_, _ uint64) {
			if firstDone {
				firstDone = false
				return
			}
			if !alive || !snapEpoch {
				return
			}
			snapEpoch = false
			if target := max(float32(0), sig.Peek()); target > 0 {
				measured = true
				smooth.Jump(target)
			}
		})
	}
	if frozen != nil {
		ui.Watch(frozen.Get, func(isFrozen, wasFrozen bool) {
			if isFrozen {
				smooth.Jump(smooth.Peek())
				return
			}
			if wasFrozen {
				target := max(float32(0), sig.Peek())
				if target > 0 {
					measured = true
				}
				smooth.Jump(target)
			}
		})
	}
	ui.Watch(sig.Get, func(next, _ float32) {
		if frozen != nil && frozen.Peek() {
			return
		}
		target := max(float32(0), next)
		slotEmpty := floatHSig != nil && floatHSig.Peek() <= 0.5
		instant := snapEpoch || !measured || target <= 0 || slotEmpty || (reduced != nil && reduced())
		if target > 0 && (!snapEpoch || snapDoneSig == nil) {
			measured = true
			if snapDoneSig == nil {
				snapEpoch = false
			}
		}
		anim.JumpOrAnimate(smooth, target, moveAnim, instant)
	})
	return ui.NewMemo(func() float32 { return max(float32(0), smooth.Get()) + extra })
}

// FrozenFloatMinHeight 在审批浮动卡受控退场期间锁定父列最小高度，兜底防止任何子插件提前清零引发父槽坍塌下坠。
func FrozenFloatMinHeight(exitingSig *ui.Signal[bool], colSize ui.Reader[ui.Size], floatHSig *ui.Signal[float32]) ui.Reader[float32] {
	minHSig := ui.NewSignal(float32(0))
	if exitingSig == nil {
		return minHSig
	}
	ui.Watch(exitingSig.Get, func(exiting, _ bool) {
		if !exiting {
			minHSig.Set(0)
			return
		}
		h := peekDim(floatHSig)
		if colSize != nil {
			h = max(h, colSize.Peek().Height)
		}
		minHSig.Set(h)
	})
	return minHSig
}

// WatchTranscriptDockGrowth 在底部联合占高增大且列表处于跟底态时即时贴齐底部，兼顾首帧实测高度高于默认值并尊重 HoldPlace。
func WatchTranscriptDockGrowth(effDockH ui.Reader[float32], listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, blocked func() bool) {
	ui.Watch(effDockH.Get, func(next, prev float32) {
		grew := (prev > 0.5 && next > prev+0.5) || (prev <= 0.5 && next > 128.5)
		if !grew || (blocked != nil && blocked()) {
			return
		}
		if listEl.AtEnd() || (scrollSt != nil && scrollSt.MaxY() > 0 && scrollSt.MaxY()-scrollSt.Y() <= max(next-prev, next-128)+16) {
			listEl.ScrollToEnd()
		}
	})
}

// TranscriptBottomInset 计算对话流底部安全留白（子智能体状态胶囊已迁入对话流上下文尾部，不再在悬浮底栏追加额外缓冲）。
func TranscriptBottomInset(_ *state.App, _ bool, _ string, base, _ float32) float32 {
	return base
}

// TranscriptItemsEqual 判断虚拟列表渲染项结构是否未变，避免无关信号触发 ui.List 重置离屏行高估算。
func TranscriptItemsEqual(a, b []state.TranscriptItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.Kind != y.Kind || x.Key != y.Key || x.TopGap != y.TopGap ||
			x.Turn != y.Turn || x.RoundIdx != y.RoundIdx ||
			x.WindowHiddenCount != y.WindowHiddenCount || x.WindowStepCount != y.WindowStepCount ||
			x.Msg != y.Msg || x.ReplyDoc != y.ReplyDoc || x.ReplyChunkIdx != y.ReplyChunkIdx ||
			x.ShowTimeSep != y.ShowTimeSep || x.GroupKey != y.GroupKey ||
			x.Compaction != y.Compaction || x.FromModel != y.FromModel || x.ToModel != y.ToModel ||
			!slices.Equal(x.TurnMessages, y.TurnMessages) {
			return false
		}
	}
	return true
}
