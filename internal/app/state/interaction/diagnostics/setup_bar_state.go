// setup_bar_state.go 定义工作树初始化同步屏障期间输入框上方的等待条状态 SetupStatusBar。
package diagnostics

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/project/scripts"
)

// SetupStatusBar 描述工作树初始化同步屏障期间输入框上方的等待条状态。
type SetupStatusBar struct {
	Active         bool
	SessionID      string
	ScriptName     string
	TabID          string
	StartedAt      time.Time
	OnOpenTerminal func(sessionID, tabID string)
	rev            *ui.Signal[uint64]
}

// WatchRev 响应式订阅工作树初始化等待条状态变更修订号。
func (b *SetupStatusBar) WatchRev() uint64 {
	if b == nil {
		return 0
	}
	if b.rev == nil {
		b.rev = ui.NewSignal(uint64(0))
	}
	return b.rev.Get()
}

func (b *SetupStatusBar) bumpRev() {
	if b == nil {
		return
	}
	if b.rev == nil {
		b.rev = ui.NewSignal(uint64(0))
	}
	b.rev.Set(b.rev.Peek() + 1)
}

// ApplyFromCore 根据 core/scripts.SetupBarState 同步等待条显示状态与开始时间戳。
func (b *SetupStatusBar) ApplyFromCore(bar scripts.SetupBarState, now time.Time) {
	if b == nil {
		return
	}
	if !bar.Active {
		b.Active = false
		b.SessionID = bar.SessionID
		b.ScriptName = ""
		b.TabID = ""
		b.StartedAt = time.Time{}
		b.bumpRev()
		return
	}
	if !b.Active || b.SessionID != bar.SessionID || b.TabID != bar.TabID || b.ScriptName != bar.ScriptName {
		if now.IsZero() {
			now = time.Now()
		}
		b.StartedAt = now
	}
	b.Active = true
	b.SessionID = bar.SessionID
	b.ScriptName = bar.ScriptName
	b.TabID = bar.TabID
	b.bumpRev()
}

// ElapsedSeconds 返回等待条已运行的整秒数（下限为 0）。
func (b *SetupStatusBar) ElapsedSeconds(now time.Time) int {
	if b == nil || !b.Active || b.StartedAt.IsZero() {
		return 0
	}
	sec := int(now.Sub(b.StartedAt) / time.Second)
	if sec < 0 {
		return 0
	}
	return sec
}

// TriggerOpenTerminal 调用打开对应终端标签的回调（若已配置且有 TabID）。
func (b *SetupStatusBar) TriggerOpenTerminal() bool {
	if b == nil || !b.Active || b.OnOpenTerminal == nil {
		return false
	}
	b.OnOpenTerminal(b.SessionID, b.TabID)
	return true
}
