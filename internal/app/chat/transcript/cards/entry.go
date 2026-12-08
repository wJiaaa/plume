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
		var topFade, botFade float32
		if curY > 0.5 {
			topFade = quantizeEdgeFade(min(float32(20), curY))
		}
		atEnd := listEl != nil && listEl.AtEnd()
		if !atEnd && maxY-curY > 1 {
			botFade = quantizeEdgeFade(min(float32(26), max(float32(0), maxY-curY)))
		}
		anim.ApplyStickyFadeMask(host, &maskKey, viewH, 0, topFade, botFade)
	}
	ui.Effect(syncMask)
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
