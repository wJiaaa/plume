// wait_report.go 实现协作子会话的终态等待（Wait）、汇报组装（Report）、参数归一化、历史分叉与回滚错误聚合。
package subsessions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
	"plume/internal/plugin/runtime/capimpl"
)

// Wait 阻塞等待目标协作任务或子会话收敛至终态或超时；有 TaskLedger 时基于事件订阅零轮询等待。
func (c *DefaultCollabSubsessionCoordinator) Wait(
	ctx context.Context,
	req pluginapi.SubsessionWaitRequest,
) (pluginapi.SubsessionWaitResponse, error) {
	sid := strings.TrimSpace(req.SessionID)
	tid := strings.TrimSpace(req.TaskID)
	if sid == "" && tid == "" {
		return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.subsession wait requires sessionId or taskId")
	}
	if (sid != "" && !capimpl.IsSafeID(sid)) || (tid != "" && !capimpl.IsSafeID(tid)) {
		return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId or taskId")
	}
	if req.TimeoutMs < 0 || req.TimeoutMs > MaxWaitTimeoutMs {
		return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("timeoutMs must be in [0, %d]", MaxWaitTimeoutMs))
	}
	timeout := DefaultWaitTimeout
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if c.cfg.TaskLedger != nil {
		if rec, found := c.lookupTask(tid, sid); found {
			return c.waitOnLedger(ctx, waitCtx, rec.ID)
		}
		if tid != "" {
			return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "task not found")
		}
	}
	if sid != "" && c.cfg.SessionOps != nil {
		res, err := c.cfg.SessionOps.WaitSession(waitCtx, sid, timeout)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return pluginapi.SubsessionWaitResponse{SessionID: sid, TimedOut: true}, nil
			}
			return pluginapi.SubsessionWaitResponse{}, capimpl.MapErr(waitCtx, err)
		}
		raw, mErr := capimpl.MarshalJSON(res)
		if mErr != nil {
			return pluginapi.SubsessionWaitResponse{}, mErr
		}
		return pluginapi.SubsessionWaitResponse{SessionID: sid, Result: raw}, nil
	}
	return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "subsession wait handler is not configured")
}

func (c *DefaultCollabSubsessionCoordinator) waitOnLedger(
	outerCtx, waitCtx context.Context,
	taskID string,
) (pluginapi.SubsessionWaitResponse, error) {
	notifyCh := make(chan struct{}, 1)
	unsub := c.cfg.TaskLedger.Subscribe(func(_ string) {
		select {
		case notifyCh <- struct{}{}:
		default:
		}
	})
	defer unsub()

	for {
		rec, ok := c.cfg.TaskLedger.Get(taskID)
		if !ok {
			return pluginapi.SubsessionWaitResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "task not found")
		}
		if rec.State.IsTerminal() {
			snap := taskRecordToSnapshot(rec)
			return pluginapi.SubsessionWaitResponse{
				SessionID: rec.ChildSessionID, TaskID: rec.ID, State: snap.State, Task: &snap,
			}, nil
		}
		select {
		case <-notifyCh:
		case <-waitCtx.Done():
			if outerCtx.Err() != nil {
				return pluginapi.SubsessionWaitResponse{}, capimpl.MapErr(outerCtx, outerCtx.Err())
			}
			latest, _ := c.cfg.TaskLedger.Get(taskID)
			snap := taskRecordToSnapshot(latest)
			return pluginapi.SubsessionWaitResponse{
				SessionID: latest.ChildSessionID, TaskID: latest.ID, State: snap.State, TimedOut: true, Task: &snap,
			}, nil
		}
	}
}

// Report 读取目标子会话或协作任务的最新汇报摘要、结果文本与完整任务快照（同时支持无子会话的 provider_native 任务）。
func (c *DefaultCollabSubsessionCoordinator) Report(
	ctx context.Context,
	req pluginapi.SubsessionReportRequest,
) (pluginapi.SubsessionReportResponse, error) {
	sid := strings.TrimSpace(req.SessionID)
	tid := strings.TrimSpace(req.TaskID)
	if sid == "" && tid == "" {
		return pluginapi.SubsessionReportResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.subsession report requires sessionId or taskId")
	}
	if (sid != "" && !capimpl.IsSafeID(sid)) || (tid != "" && !capimpl.IsSafeID(tid)) {
		return pluginapi.SubsessionReportResponse{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId or taskId")
	}
	resp := pluginapi.SubsessionReportResponse{SessionID: sid, TaskID: tid}
	if rec, ok := c.lookupTask(tid, sid); ok {
		snap := taskRecordToSnapshot(rec)
		resp.Task = &snap
		resp.TaskID = rec.ID
		resp.State = snap.State
		resp.ResultText = rec.ResultText
		if sid == "" {
			sid = rec.ChildSessionID
			resp.SessionID = sid
		}
	}
	if sid != "" && c.cfg.SessionOps != nil {
		if rep, err := c.cfg.SessionOps.ReportSession(ctx, sid); err == nil && rep != nil {
			if raw, mErr := capimpl.MarshalJSON(rep); mErr == nil {
				resp.Report = raw
			}
		} else if err != nil && resp.Task == nil {
			return pluginapi.SubsessionReportResponse{}, capimpl.MapErr(ctx, err)
		}
	}
	// 读不到消息时结果照常返回，只是少了兜底的回复正文和改动的文件。
	if sid != "" && c.cfg.Store != nil {
		if msgs, err := c.cfg.Store.Messages(ctx, sid); err == nil {
			if resp.ResultText == "" {
				resp.ResultText = latestAssistantText(msgs)
			}
			resp.ChangedFiles = lastTurnChangedFiles(msgs)
		}
	}
	if resp.Summary == "" && resp.ResultText != "" {
		title := ""
		if resp.Task != nil {
			title = cmp.Or(resp.Task.Description, resp.Task.Agent)
		}
		resp.Summary = delivery.FormatReport(title, resp.ResultText)
	}
	if resp.Task == nil && len(resp.Report) == 0 && resp.ResultText == "" && c.cfg.SessionOps == nil && c.cfg.Store == nil {
		return pluginapi.SubsessionReportResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "subsession report handler is not configured")
	}
	return resp, nil
}

// ReportBackDepsSnapshot 导出协调器当前持有的协作汇报依赖快照，供能力网关在 report_back 路由时复用。
func (c *DefaultCollabSubsessionCoordinator) ReportBackDepsSnapshot() ReportBackDeps {
	if c == nil {
		return ReportBackDeps{}
	}
	return ReportBackDeps{
		Store:          c.cfg.Store,
		Hub:            c.cfg.CollabHub,
		SpawnedReports: c.cfg.SpawnedReports,
		CauseTracker:   c.cfg.CauseTracker,
		LetterLedger:   c.cfg.LetterLedger,
		Now:            c.cfg.Clock,
	}
}

func lastTurnChangedFiles(msgs []llm.Message) []string {
	start := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if m := msgs[i]; m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic && !m.MidTurn && !m.Steered {
			start = i
			break
		}
	}
	var out []string
	add := func(ref *llm.FileChangeRef) {
		if ref == nil {
			return
		}
		for _, path := range ref.Paths {
			if path = strings.TrimSpace(path); path != "" && len(out) < maxReportChangedFiles && !slices.Contains(out, path) {
				out = append(out, path)
			}
		}
	}
	for _, m := range msgs[start:] {
		for _, res := range m.ToolResults() {
			add(res.Changes)
		}
		add(m.FileChanges)
	}
	return out
}

func combineLaunchRollbackErr(ctx context.Context, cause error, rollbackErrs []error) error {
	mapped := capimpl.MapErr(ctx, cause)
	if len(rollbackErrs) == 0 {
		return mapped
	}
	rbErr := errors.Join(rollbackErrs...)
	var pe *pluginapi.Error
	if errors.As(mapped, &pe) && pe != nil {
		cp := *pe
		rbMsg := pluginapi.SanitizeMessage(redact.Text(rbErr.Error()))
		if cp.Message == "" {
			cp.Message = "rollback failed: " + rbMsg
		} else {
			cp.Message = pluginapi.SanitizeMessage(cp.Message + "; rollback failed: " + rbMsg)
		}
		return errors.Join(&cp, rbErr)
	}
	return errors.Join(mapped, rbErr)
}

func normalizeLaunchRequest(req pluginapi.SubsessionLaunchRequest) (pluginapi.SubsessionLaunchRequest, error) {
	for _, f := range []*string{
		&req.ParentSessionID, &req.ProjectID, &req.CWD, &req.Owner, &req.Kind, &req.Title, &req.Name,
		&req.Prompt, &req.Model, &req.ThinkingEffort, &req.ForkFromSessionID, &req.WorktreeBranch,
		&req.WorktreeBase, &req.OriginLabel, &req.CallIn, &req.Role, &req.SystemPromptAppend,
		&req.TaskID, &req.ToolCallID, &req.Description, &req.Steward, &req.ApprovalScope,
	} {
		*f = strings.TrimSpace(*f)
	}
	req.PermissionMode = NormalizePermissionMode(req.PermissionMode)
	for _, pair := range [][2]string{
		{"parentSessionId", req.ParentSessionID}, {"projectId", req.ProjectID},
		{"forkFromSessionId", req.ForkFromSessionID}, {"callIn", req.CallIn},
		{"taskId", req.TaskID}, {"toolCallId", req.ToolCallID},
	} {
		if pair[1] != "" && !capimpl.IsSafeID(pair[1]) {
			return req, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid "+pair[0])
		}
	}
	if req.ForkUpToSeq < 0 {
		return req, pluginapi.NewError(pluginapi.CodeInvalidArgument, "forkUpToSeq must be non-negative")
	}
	if req.StartTurn && req.Prompt == "" {
		return req, pluginapi.NewError(pluginapi.CodeInvalidArgument, "launch with startTurn requires non-empty prompt")
	}
	return req, nil
}

func forkRecordsIntoSession(ctx context.Context, store *session.Store, srcID, dstID string, upToSeq int, excludeToolCallID string) error {
	if _, err := store.Get(ctx, srcID); err != nil {
		return err
	}
	recs, err := store.Records(ctx, srcID)
	if err != nil {
		return err
	}
	copied := make([]session.Record, 0, len(recs))
	if upToSeq > 0 {
		for _, r := range recs {
			if r.Seq > upToSeq {
				break
			}
			copied = append(copied, r)
		}
	} else {
		limit := len(recs)
		if excludeToolCallID != "" {
			for i, r := range recs {
				if messageHasToolUseID(r.Message, excludeToolCallID) {
					limit = i
					break
				}
			}
		}
		copied = append(copied, recs[:limit]...)
	}
	// 剥离末尾悬空的 assistant tool_use，避免新会话缺少配对 tool_result 触发模型 API 校验失败。
	for len(copied) > 0 && hasUnmatchedToolUse(copied) {
		copied = copied[:len(copied)-1]
	}
	if len(copied) > 0 {
		if _, err := store.AppendRecords(ctx, dstID, copied); err != nil {
			return err
		}
	}
	if srcCtx, err := store.Context(ctx, srcID); err == nil && !srcCtx.IsEmpty() {
		kept := session.KeptContextRecordForRecords(srcCtx, copied, true)
		kept.Views = nil
		kept.ViewsAt = 0
		if !kept.IsEmpty() {
			if err := store.SaveContext(ctx, dstID, kept); err != nil {
				return err
			}
		}
	}
	return nil
}

func latestAssistantText(msgs []llm.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == llm.RoleAssistant {
			if txt := strings.TrimSpace(msgs[i].Text()); txt != "" {
				return txt
			}
		}
	}
	return ""
}
