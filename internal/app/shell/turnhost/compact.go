// compact.go 负责手动 /compact（及 @compact）命令校验与后台异步压缩执行，及时更新转录压缩行与上下文多色估算。
package turnhost

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// IsCompactCommandInput 判断输入是否为 `/compact` 或 `@compact` 压缩命令。
func IsCompactCommandInput(trimmed string) bool {
	if inv, ok := commands.ParseInvocation(trimmed); ok && inv.Trigger == '/' && inv.Name == "compact" {
		return true
	}
	_, ok := ParseAtCompactCommand(trimmed)
	return ok
}

// ParseAtCompactCommand 解析 `@compact [说明]` 快捷别名。
func ParseAtCompactCommand(trimmed string) (string, bool) {
	if trimmed == "@compact" {
		return "", true
	}
	if strings.HasPrefix(trimmed, "@compact ") || strings.HasPrefix(trimmed, "@compact\t") || strings.HasPrefix(trimmed, "@compact\n") {
		return strings.TrimSpace(trimmed[len("@compact"):]), true
	}
	return "", false
}

// ManualCompactDeps 汇集手动压缩所需的宿主视图、模型与异步刷新回调。
type ManualCompactDeps struct {
	App            *state.App
	View           *state.SessionView
	Agent          *agent.Agent
	Model          agent.Model
	WindowTokens   int
	Note           string
	HasAttachments bool
	ClearDraft     func()
	Update         func(func())
}

// RunManualCompaction 校验运行态、并发压缩互斥与附件/引文限制，并执行手动上下文压缩。
func RunManualCompaction(d ManualCompactDeps) bool {
	if d.View == nil || d.View.Id == "" || d.Agent == nil {
		return false
	}
	if d.View.Cancel != nil || d.View.Compacting {
		d.App.PushToast(ui.Toast{Title: locales.CompactBusyError(), Type: "error"})
		return false
	}
	hasAtt := d.HasAttachments || (d.App != nil && d.View.Id == d.App.CurrentID && (len(d.App.Attachments) > 0 || len(d.App.Quotes) > 0))
	if hasAtt {
		d.App.PushToast(ui.Toast{Title: locales.CompactHasAttachmentError(), Type: "error"})
		return false
	}
	if d.ClearDraft != nil {
		d.ClearDraft()
	}
	windowTokens := d.WindowTokens
	if windowTokens <= 0 {
		windowTokens = 128_000
	}
	sid := d.View.Id
	runID := fmt.Sprintf("cmp-manual-%d", time.Now().UnixNano())
	afterSeq := -1
	var lastReqAt time.Time
	for i := len(d.View.Messages) - 1; i >= 0; i-- {
		msg := d.View.Messages[i]
		if afterSeq < 0 {
			afterSeq = msg.Seq
		}
		if !msg.Mine && !msg.FinishedAt.IsZero() {
			lastReqAt = msg.FinishedAt
			break
		}
	}
	d.View.Compacting = true
	d.View.CompactionRuns = append(d.View.CompactionRuns, session.CompactionRun{
		ID:       runID,
		At:       time.Now().UnixMilli(),
		AfterSeq: afterSeq,
		Manual:   true,
		Note:     strings.TrimSpace(d.Note),
		Status:   "running",
	})
	parentCtx := d.App.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	apply := func(compacted bool, run session.CompactionRun, est *session.ContextEstimate, err error) {
		d.View.Compacting = false
		if d.View.Disposed || d.App.Views[sid] != d.View {
			return
		}
		filtered := d.View.CompactionRuns[:0]
		for _, r := range d.View.CompactionRuns {
			if r.ID != runID {
				filtered = append(filtered, r)
			}
		}
		d.View.CompactionRuns = filtered
		if err != nil {
			d.App.PushToast(ui.Toast{Title: locales.CompactFailed(err.Error()), Type: "error"})
		} else if compacted {
			d.View.CompactionRuns = append(d.View.CompactionRuns, run)
			if est != nil {
				cp := *est
				d.View.ContextEstimate = &cp
			}
		} else {
			d.App.PushToast(ui.Toast{Title: locales.CompactNothingToCompact()})
		}
		if d.App.Bus.NotifyPopoutWindows != nil {
			d.App.Bus.NotifyPopoutWindows()
		}
	}
	if d.Update == nil {
		res, err := d.Agent.CompactSession(parentCtx, d.Model, sid, windowTokens, true, false, d.Note, lastReqAt, nil)
		apply(res.Compacted, res.Run, res.Record.Estimate, err)
		return true
	}
	d.App.TurnWG.Add(1)
	go func() {
		defer d.App.TurnWG.Done()
		res, err := d.Agent.CompactSession(parentCtx, d.Model, sid, windowTokens, true, false, d.Note, lastReqAt, nil)
		d.Update(func() { apply(res.Compacted, res.Run, res.Record.Estimate, err) })
	}()
	return true
}
