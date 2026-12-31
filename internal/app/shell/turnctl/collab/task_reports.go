// task_reports.go 把子智能体的任务结果交给统一投递中心，并在启动或会话恢复时按账本补装没送到的结果。
// 合并、去重、排队与唤醒全部由 delivery.CollabHub 决定，本文件只负责把账本记录转成投递条目。
package collab

import (
	"cmp"
	"strings"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
)

// DeliverTaskReport 投递一条已入账的任务结果；父会话空闲时由投递中心合并后唤醒，忙时等下一个步骤边界。
func (s *Service) DeliverTaskReport(rec delivery.TaskRecord) {
	if hub := s.collabHub(); hub != nil {
		hub.EnqueueReport(taskReportItem(rec))
	}
}

// RestorePendingReports 按账本把还没写进父会话的结果装回投递中心，不唤醒会话，等它下次开轮时一并带上。
// parentID 为空时处理全部父会话。
func (s *Service) RestorePendingReports(parentID string) {
	hub, ledger := s.collabHub(), s.taskLedger()
	if hub == nil || ledger == nil {
		return
	}
	pending := ledger.PendingReports(parentID)
	items := make([]delivery.ReportItem, 0, len(pending))
	for _, rec := range pending {
		items = append(items, taskReportItem(rec))
	}
	hub.HoldReports(items)
}

func taskReportItem(rec delivery.TaskRecord) delivery.ReportItem {
	snap := collabdata.TaskSnapshotFromRecord(rec)
	item := delivery.ReportItem{
		ID:         cmp.Or(rec.PendingReportID, delivery.NewTaskReportID(rec.ID)),
		TaskID:     rec.ID,
		ToolCallID: rec.ToolCallID,
		SessionID:  rec.ParentSessionID,
		ChildID:    rec.ChildSessionID,
		Title:      cmp.Or(strings.TrimSpace(rec.Description), "@"+rec.Agent),
		Summary:    collabdata.FormatSubagentResultBlock(snap),
		Kind:       "subagent",
		Agent:      rec.Agent,
		Status:     string(rec.State),
		Durable:    true,
	}
	if snap.IsIncomplete() {
		item.StopReason = strings.TrimSpace(rec.StopReason)
	}
	return item
}
