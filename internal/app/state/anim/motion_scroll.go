// motion_scroll.go 提供换句防闪保持原语 PlumeHeldKey。
package anim

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// PlumeHeldKey 对齐旧 Plume useHeldKey：短语变化后至少保持 hold（650ms）再切，避免连续快工具引起运行行/组标题频闪。
// 返回响应式 Reader[string]，在组件卸载时自动取消挂起定时器。
func PlumeHeldKey[T ui.StringValue](current T, hold time.Duration, reduced bool) ui.Reader[string] {
	readCurrent, staticCurrent, isStatic := motion.StringValueReader(current)
	if isStatic || hold <= 0 {
		if isStatic {
			return ui.NewSignal(staticCurrent)
		}
		return ui.NewMemo(readCurrent)
	}
	c := ui.Current()
	initVal := ui.Untrack(readCurrent)
	shown := ui.NewSignal(initVal)
	since := c.Now()
	pending := ""
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stopTimer)

	ui.Watch(readCurrent, func(next, _ string) {
		now := c.Now()
		cur := shown.Peek()
		if reduced || theme.Peek().Reduced || cur == "" || next == "" {
			stopTimer()
			pending = ""
			since = now
			shown.Set(next)
			return
		}
		if next == cur {
			stopTimer()
			pending = ""
			return
		}
		elapsed := now.Sub(since)
		if elapsed >= hold {
			stopTimer()
			pending = ""
			since = now
			shown.Set(next)
			return
		}
		pending = next
		stopTimer()
		cancel = c.After(hold-elapsed, func() {
			cancel = nil
			since = c.Now()
			shown.Set(pending)
			pending = ""
		})
	})
	return shown
}
