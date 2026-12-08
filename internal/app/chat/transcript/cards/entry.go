// entry.go 定义 transcript/cards 原子业务包的最小 Host 契约。
package cards

import (
	"fmt"
	"strings"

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

func quantizeEdgeFade(v float32) float32 {
	if v <= 0.5 {
		return 0
	}
	return float32(int((v+3)/4) * 4)
}

// BindTranscriptEdgeFadeMask 为对话流视口挂载基于 GPU 单梯度 Alpha 的上下边缘真羽化遮罩，
// 让滚过顶/底边缘的灰底卡片、气泡与代码块平滑透明融入背景，彻底消除实色渐变的「白色切层」；
// 结合 4px 步进量化键防抖，稳态滚动零重复重建 ClipMask。
func BindTranscriptEdgeFadeMask(host ui.Element, listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, lastViewH *float32) {
	BindTranscriptEdgeFadeMaskWithDock(host, listEl, scrollSt, lastViewH, nil)
}

// BindTranscriptEdgeFadeMaskWithDock 供全高对话滚动区配合底部悬浮输入框使用：
// 正文向上回看时在悬浮输入框顶缘柔和淡出融入，同时彻底挖空输入框下方底缝防止圆角外露漏字。
func BindTranscriptEdgeFadeMaskWithDock(host ui.Element, listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, lastViewH *float32, readDockH func() float32) {
	if !host.Valid() || scrollSt == nil {
		return
	}
	hostSize := host.Size()
	var maskKey anim.StickyMaskKey
	syncMask := func() {
		viewH := hostSize.Get().Height
		if viewH > 1 && lastViewH != nil {
			*lastViewH = viewH
		} else if viewH <= 1 && lastViewH != nil {
			viewH = *lastViewH
		}
		if viewH <= 1 {
			return
		}
		curY, maxY := scrollSt.Y(), scrollSt.MaxY()
		var topFade, botFade, botClear float32
		if curY > 0.5 {
			topFade = quantizeEdgeFade(min(float32(20), curY))
		}
		dockH := float32(0)
		if readDockH != nil {
			dockH = max(float32(0), readDockH())
		}
		atEnd := listEl != nil && listEl.AtEnd()
		if dockH > 24 {
			// 输入框顶部圆角内侧至底边严格 Alpha 归零防漏字；向上离底时渐隐带平滑抬升至回底按钮上方，
			// 避免 ↓ 按钮生硬压盖锐利黑字；停稳最底态时渐隐带收敛在末行安全留白之下，保持末行 100% 清晰。
			botClear = quantizeEdgeFade(max(float32(0), dockH-6))
			dist := max(float32(0), maxY-curY)
			if !atEnd && dist > 1 {
				botFade = quantizeEdgeFade(min(float32(72), 24+dist*0.75))
			} else {
				botFade = 24
			}
		} else if !atEnd && maxY-curY > 1 {
			botFade = quantizeEdgeFade(min(float32(26), max(float32(0), maxY-curY)))
		}
		anim.ApplyStickyFadeMaskWithBottomCutout(host, &maskKey, viewH, 0, topFade, botFade, botClear)
	}
	ui.Effect(syncMask)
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
