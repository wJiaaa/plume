// settings_kit.go 提供设置页枚举候选值、派生偏好信号、模型设置布局几何、供应商表单行及跨业务域纯数值、哈希与时间格式化工具。
package kit

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// RunStyleValues 与 ReduceMotionValues 列出设置页枚举控件的合法候选值。
var (
	RunStyleValues     = []string{"breathe", "spinner"}
	ReduceMotionValues = []string{"system", "on", "off"}
)

// WatchDerivedSignal 仅订阅 read 实际访问的细粒度偏好信号，值变化时才差量同步派生控件信号，避免跨控件串扰。
func WatchDerivedSignal[T comparable](read func() T) *ui.Signal[T] {
	sig := ui.NewSignal(ui.Untrack(read))
	firstSync := true
	ui.Watch(read, func(next, _ T) {
		if firstSync {
			firstSync = false
			return
		}
		if sig.Peek() != next {
			sig.Set(next)
		}
	})
	return sig
}

// SettingsModelsLayoutWidths 根据窗口宽度计算模型设置页卡片净宽、右侧编辑器净宽及是否应切为上下主从布局。
// 与 settings.go 弹窗外边距、导航宽度和内容内边距保持唯一事实源一致。
func SettingsModelsLayoutWidths(winW float32) (modelsW, detailW float32, narrow bool) {
	if winW <= 0 {
		return 800, 580, false
	}
	margin, navW, padX := float32(64), float32(240), float32(32)
	switch {
	case winW < 520:
		margin, navW, padX = 16, 56, 16
	case winW < CompactWindowWidth:
		margin, navW, padX = 24, 56, 16
	case winW < 960:
		margin, navW, padX = 24, 168, 16
	}
	dialogW := min(winW-margin, float32(1280))
	if minW := min(winW, float32(360)); dialogW < minW {
		dialogW = minW
	}
	modelsW = max(float32(0), dialogW-navW-padX*2)
	narrow = modelsW < 680
	detailW = modelsW
	if !narrow {
		detailW = max(float32(0), modelsW-220)
	}
	return modelsW, detailW, narrow
}

// BuildProviderFieldRow 渲染供应商与模型弹窗的定宽左标签表单行；窄宽容器下自动换为上下堆叠。
func BuildProviderFieldRow(label, note string, control func()) {
	r := theme.Reader()
	ui.Row().Style(
		s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
		s.GapX(theme.Space12), s.GapY(theme.Space6), s.Align(s.Start),
	).Children(func() {
		ui.Row().Style(s.Width(84), s.MinHeight(theme.HeightForm), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
		})
		ui.Column().Style(s.Grow(1), s.Basis(320), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(theme.HeightForm), s.MinWidth(0), s.Align(s.Center)).Children(control)
			if note != "" {
				noteColor := theme.ColorOf(r, func(cur theme.Palette) s.Color {
					if label == "API Key" {
						return cur.Danger
					}
					return cur.InkFaint
				})
				ui.Text(note).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(noteColor))
			}
		})
	})
}

// FormatInt 将正整数格式化为无千分位十进制文本，非正数返回空串。
func FormatInt(n int) string {
	if n <= 0 {
		return ""
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// FormatWindow 将上下文窗口 token 数格式化为 400K / 1M 等紧凑标签。
func FormatWindow(tokens int) string {
	switch {
	case tokens <= 0:
		return ""
	case tokens >= 1_000_000 && tokens%100_000 == 0:
		return fmt.Sprintf("%gM", float64(tokens)/1_000_000)
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	}
	return fmt.Sprintf("%dK", tokens/1000)
}

// FnvMixUint64 按 FNV-1a 64 位规则混入无符号整数，用于构建零分配 UI 缓存签名。
func FnvMixUint64(h, v uint64) uint64 {
	const prime = 1099511628211
	h ^= v
	return h * prime
}

// FnvMixString 按 FNV-1a 64 位规则混入长度前缀与字符串字节。
func FnvMixString(h uint64, s string) uint64 {
	const prime = 1099511628211
	h = FnvMixUint64(h, uint64(len(s)))
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime
	}
	return h
}

// FnvMixBool 按 FNV-1a 64 位规则混入布尔位。
func FnvMixBool(h uint64, b bool) uint64 {
	if b {
		return FnvMixUint64(h, 1)
	}
	return FnvMixUint64(h, 0)
}

// SameCalendarDay 判断两个时间点是否处于同一本地日历日。
func SameCalendarDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// SessionAge 返回基于当前全局语言的紧凑相对时长文案。
func SessionAge(at, now time.Time) string {
	return SessionAgeFor(locales.In(i18n.Locale()), at, now)
}

// SessionAgeFor 返回指定语言包的紧凑相对时长文案（分钟/小时/天/个月/年）。
func SessionAgeFor(m locales.Messages, at, now time.Time) string {
	minutes := int(math.Round(now.Sub(at).Minutes()))
	if minutes < 1 {
		return m.RelativeTimeJustNow()
	}
	if minutes < 60 {
		return m.RelativeTimeMinutes(minutes)
	}
	hours := int(math.Round(float64(minutes) / 60.0))
	if hours < 24 {
		return m.RelativeTimeHours(hours)
	}
	days := int(math.Round(float64(hours) / 24.0))
	if days < 30 {
		return m.RelativeTimeDays(days)
	}
	months := int(math.Round(float64(days) / 30.0))
	if months < 12 {
		return m.RelativeTimeMonths(months)
	}
	years := int(math.Round(float64(months) / 12.0))
	return m.RelativeTimeYears(years)
}

// SessionAgeIfValid 对有效毫秒时间戳返回紧凑相对时长，无效值返回空串。
func SessionAgeIfValid(m locales.Messages, unixMs int64, now time.Time) string {
	if unixMs <= 0 {
		return ""
	}
	return SessionAgeFor(m, time.UnixMilli(unixMs), now)
}

// FormatSentAtFor 格式化消息发送时间戳：当年省略年份，非当年附年份。
func FormatSentAtFor(m locales.Messages, at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	if at.Year() != now.Year() {
		return m.ChatDateWithYear(at, at.Format("15:04"))
	}
	return m.ChatDateThisYear(at, at.Format("15:04"))
}

// FormatSpan 格式化模型/轮次精细耗时（小于 60s 保留一位小数）。
func FormatSpan(d time.Duration) string {
	seconds := d.Seconds()
	if seconds < 60 {
		return fmt.Sprintf("%.1fs", seconds)
	}
	whole := int(seconds)
	minutes := whole / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dm %02ds", minutes, whole%60)
}

// FormatElapsed 格式化运行态整秒耗时。
func FormatElapsed(d time.Duration) string {
	total := max(0, int(d.Seconds()))
	minutes := total / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm %02ds", minutes, total%60)
	}
	return fmt.Sprintf("%ds", total)
}

// FormatTokens 将 Token 数量格式化为紧凑的 k / M / B 标签。
func FormatTokens(n int) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}
