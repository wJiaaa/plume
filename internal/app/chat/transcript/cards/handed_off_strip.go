// handed_off_strip.go 提供工具卡片底行「由 X 代答」归属注脚与对话回合引用提取辅助。
package cards

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	statetranscript "plume/internal/app/state/interaction/transcript"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildAnsweredBy 在工具卡片底部渲染轻量的「由 X 代答」归属注脚行。
func BuildAnsweredBy(byLabel string) {
	who := strings.TrimSpace(byLabel)
	if who == "" {
		return
	}
	c, pal := ui.Current(), theme.Reader()
	textFn := func() string {
		return locales.In(c.Locale()).CollabAnsweredBy(who)
	}
	ui.Row().Key("answered-by-"+who).Style(
		s.Width(s.Fill), s.Padding(5, 10), s.Gap(5), s.Align(s.Center),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(pal)),
	).Children(func() {
		ui.Icon(icons.CornerDownLeft).Style(s.Width(11), s.Height(11), s.TextColor(palFaint(pal)), s.Shrink(0))
		ui.Text(textFn).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	})
}

// CollectTranscriptRoundRefs 按与对话流切轮一致的规则提取每个回合的工具调用集合与起止时间窗。
func CollectTranscriptRoundRefs(messages []*statetranscript.ChatMessage) []delivery.TaskRoundWindow {
	return stateplugins.BuildTranscriptRoundRefs(len(messages), func(i int) (bool, int64, []string) {
		m := messages[i]
		if m == nil {
			return false, 0, nil
		}
		reg, startMs := m.Mine && !m.Steered && m.Delivery == nil && !IsBackgroundCommandDelivery(m) && !IsSpawnedReportDelivery(m), todoMsgStartMs(m)
		var ids []string
		for _, tc := range m.ToolCalls {
			if tc != nil && strings.TrimSpace(tc.Id) != "" {
				ids = append(ids, strings.TrimSpace(tc.Id))
			}
		}
		return reg, startMs, ids
	})
}
