// entry.go 定义 transcript/cards 原子业务包的最小 Host 契约。
package cards

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义交付卡片、工具媒体条、协作跳转与待办卡片所需的最小跨大域回调契约。
type Host struct {
	BuildMarkdown               func(key, text, docDir string, p theme.Palette)
	CarryOnSession              func(sessionID, prompt string)
	ContinueCurrent             func()
	ContinueSession             func(sessionID string)
	MediaThumbBitmapState       func(relPath string, maxSide int) (bmp *ui.Bitmap, loading bool)
	MediaInlineThumbBitmapState func(relOrAbsPath, dataB64, mediaType string, maxSide int) (ui.ImageSource, bool)
	OpenFilePreview             func(filePath string)
	OpenReviewPanel             func(sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary)
	OpenSession                 func(sessionID string)
	PlumeEditorTheme            func(p theme.Palette, bg s.Color) *editor.Theme
	RequestDeliveryUndo         func(sessionID, cwd, turnKey, singlePath string, changeIDs []string)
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

// BuildTranscriptEdgeFade 渲染对话流顶/底边缘渐隐遮罩（保留兼容入口）。
func BuildTranscriptEdgeFade(key string, atTop bool, show func() bool, height func() float32, angle float32, p theme.Palette) {
	pos := s.Bottom(0)
	if atTop {
		pos = s.Top(0)
	}
	ui.Show(show, func() {
		ui.Box().Key(key).Style(s.Position(s.Absolute), pos, s.Left(0), s.Right(0), s.ZIndex(10), s.Height(func() s.Length { return s.Px(height()) })).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, anim.PlumeEdgeFadeGradient(p.Shell, angle), 0)
		})
	})
}

// BuildTranscriptEdgeFadesWithDock 在不透明 p.Shell 主对话视口上绘制纯 GPU 顶/底渐隐条与输入框底缝防漏字实底条，
// 零 Element.Mask（杜绝 CPU raster.ClipMask 与 Metal waitLast() 停顿）：
// 顶缘最多 20px 渐隐；底部悬浮输入框模式下下方严格以 p.Shell 实底遮盖防圆角漏字，
// 滚至底时渐隐带收敛于 24px（保持末行 100% 清晰），向上回看时平滑抬升至 72px 柔和消融。
func BuildTranscriptEdgeFadesWithDock(keyPrefix string, listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, readDockH func() float32, p theme.Palette) {
	if scrollSt == nil {
		return
	}
	topGrad := anim.PlumeEdgeFadeGradient(p.Shell, 180)
	botGrad := anim.PlumeEdgeFadeGradient(p.Shell, 0)

	topHMemo := ui.NewMemo(func() float32 {
		curY := scrollSt.Y()
		if curY <= 0.5 {
			return 0
		}
		return float32(math.Round(float64(min(float32(20), curY))))
	})
	ui.Show(func() bool { return topHMemo.Get() > 0.5 }, func() {
		ui.Box().Key(keyPrefix+"-edge-fade-top").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(10),
			s.Height(func() s.Length { return s.Px(topHMemo.Get()) }),
		).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, topGrad, 0)
		})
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
				botFade = 24
			}
		} else if !atEnd && maxY-curY > 1 {
			botFade = float32(math.Round(float64(min(float32(26), max(float32(0), maxY-curY)))))
		}
		return [2]float32{botFade, botClear}
	})
	ui.Show(func() bool { m := botMemo.Get(); return m[0]+m[1] > 0.5 }, func() {
		botBox := ui.Box().Key(keyPrefix+"-edge-fade-bot").Style(
			s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(10),
			s.Height(func() s.Length { m := botMemo.Get(); return s.Px(m[0] + m[1]) }),
		).IgnoreInput(true)
		botBox.Draw(func(painter *ui.Painter, r ui.Rect) {
			m := botMemo.Peek()
			fadeH := min(r.H, max(float32(0), m[0]))
			if fadeH > 0.5 {
				painter.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: fadeH}, botGrad, 0)
			}
			if solidH := r.H - fadeH; solidH > 0.5 {
				painter.Fill(ui.Rect{X: r.X, Y: r.Y + fadeH, W: r.W, H: solidH}, p.Shell, 0)
			}
		})
		ui.Watch(botMemo.Get, func(_, _ [2]float32) { botBox.Repaint() })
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

// TranscriptBottomInsetWithDock 计算全高对话滚动区在底部悬浮输入区模式下的安全底内边距，
// 保证滚至最底时末行消息与交付卡完整高于悬浮输入框及羽化带，同时向上浏览时正文可平滑流入输入框背后渐隐。
func TranscriptBottomInsetWithDock(a *state.App, isChild bool, sessionID string, floating bool, dockH, base, floatingBase, agentsBarExtra float32) float32 {
	if floating {
		return max(float32(0), dockH) + TranscriptBottomInset(a, isChild, sessionID, floatingBase, agentsBarExtra)
	}
	return TranscriptBottomInset(a, isChild, sessionID, base, agentsBarExtra)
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
func SmoothEffectiveFloatingDockHeight(floating bool, dockHSig, floatHSig *ui.Signal[float32], reduced func() bool, expandFloorSig *ui.Signal[float32], exitingSigs ...*ui.Signal[bool]) ui.Reader[float32] {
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
	measured, pending, alive := initH > 0, false, true
	ui.OnCleanup(func() { alive = false })
	applyTarget := func() {
		pending = false
		if !alive {
			return
		}
		target, cur := readRaw(), smooth.Peek()
		instant := !measured || target >= cur-0.5 || (reduced != nil && reduced())
		if target > 0 {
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
	ui.Watch(func() [2]float32 { return [2]float32{getDim(dockHSig), getDim(floatHSig)} }, func(_, _ [2]float32) { schedule() })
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
	if sig == nil {
		return ui.NewSignal(extra)
	}
	moveAnim := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}
	initH := max(float32(0), ui.Untrack(sig.Get))
	smooth := ui.NewAnimated(initH, moveAnim)
	measured := initH > 0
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
		instant := !measured || target <= 0 || slotEmpty || (reduced != nil && reduced())
		if target > 0 {
			measured = true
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

// WatchTranscriptDockGrowth 在底部联合占高增大（如审批卡折叠→展开）且列表已贴底时即时贴齐底部，消除跟底弹簧滞后压盖末行。
func WatchTranscriptDockGrowth(effDockH ui.Reader[float32], listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, blocked func() bool) {
	ui.Watch(effDockH.Get, func(next, prev float32) {
		if next > prev+0.5 && (blocked == nil || !blocked()) && (listEl.AtEnd() || scrollSt.MaxY()-scrollSt.Y() <= 12) {
			listEl.ScrollToEnd()
		}
	})
}

// TranscriptBottomInset 计算对话流底部安全留白：主会话挂有活跃子任务 AgentsBar 时自动追加缓冲，避免回底按钮或底栏压住末行。
func TranscriptBottomInset(a *state.App, isChild bool, sessionID string, base, agentsBarExtra float32) float32 {
	if !isChild && a != nil && a.RT != nil && a.RT.ChildTasks != nil && sessionID != "" {
		_ = a.Signals.Watch(kit.DomainPlugins)
		if pending, _ := a.RT.ChildTasks.PendingSummary(sessionID); pending > 0 {
			return base + agentsBarExtra
		}
	}
	return base
}

// FormatTurnStatsBadge 按当前默认语言格式化轮次耗时与吞吐角标。
func FormatTurnStatsBadge(stats *state.TurnFooterStats) (badge, tip string) {
	return FormatTurnStatsBadgeFor(locales.In(i18n.Locale()), stats)
}

// FormatTurnStatsBadgeFor 按指定语言格式化轮次耗时、吞吐与悬停明细。
func FormatTurnStatsBadgeFor(m locales.Messages, stats *state.TurnFooterStats) (badge, tip string) {
	if stats == nil || stats.TotalDuration <= 0 {
		return "", ""
	}
	decode := stats.DecodeDuration
	if decode <= 0 {
		decode = stats.TotalDuration
	}
	if stats.OutputTokens > 0 && decode > 0 {
		badge = fmt.Sprintf("%s · %.1f tok/s", kit.FormatSpan(stats.TotalDuration), float64(stats.OutputTokens)/decode.Seconds())
	} else {
		badge = kit.FormatSpan(stats.TotalDuration)
	}
	var lines []string
	if stats.ModelDuration > 0 && stats.RequestCount > 0 {
		lines = append(lines, m.ChatTurnMetaSummary(kit.FormatSpan(stats.TotalDuration), kit.FormatSpan(stats.ModelDuration), stats.RequestCount))
	}
	if stats.OutputTokens > 0 && decode > 0 {
		lines = append(lines, m.ChatTurnMetaDecode(stats.OutputTokens, kit.FormatSpan(decode)))
	}
	return badge, strings.Join(lines, "\n")
}

// HoverColor 返回随悬停信号动态切换的响应式颜色函数。
func HoverColor(hovered *ui.Signal[bool], idle, hover s.Color) func() s.Color {
	return func() s.Color {
		if hovered.Get() {
			return hover
		}
		return idle
	}
}
