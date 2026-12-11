// tool_bash_output.go 实现 bash_output 工具：支持 job_id/id、wait_seconds 与 30s 退避双缓冲增量读取、停止任务及运行/结束/日志指针区分。
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

const maxBashOutputWaitSeconds = 300

type bashOutputTool struct {
	deps Deps
}

// ReadOnly 返回 false，bash_output 支持可选终止运行中的后台作业。
func (bashOutputTool) ReadOnly() bool { return false }

// Meta 返回 bash_output 工具的系统提示词元信息。
func (bashOutputTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "bash_output", Kind: prompt.ToolKindJob, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 bash_output 工具的 JSON Schema 定义。
func (bashOutputTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name: "bash_output",
		Description: "Read a background job's new output since the previous read (the first call returns output accumulated so far), or stop it with kill=true. " +
			"While running, consecutive reads within 30s automatically back off until the job finishes or 30s pass; pass wait_seconds to cap how long this call waits.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"job_id":       map[string]any{"type": "string", "description": "Background job ID returned by bash or monitor (alias: id)."},
				"id":           map[string]any{"type": "string", "description": "Alias for job_id."},
				"wait_seconds": map[string]any{"type": "integer", "description": "Optional max seconds to wait for new output or completion (1..300)."},
				"kill":         map[string]any{"type": "boolean", "description": "Set true to terminate the background job."},
			},
		},
	}
}

// Execute 读取或等待后台命令作业的增量输出，并支持按请求停止作业。
func (t bashOutputTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		JobID       string `json:"job_id"`
		ID          string `json:"id"`
		WaitSeconds int    `json:"wait_seconds"`
		Kill        bool   `json:"kill"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "bash_output 参数无效：" + err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidArgs("bash_output")}
	}
	jobID := strings.TrimSpace(args.JobID)
	if jobID == "" {
		jobID = strings.TrimSpace(args.ID)
	}
	if jobID == "" {
		return agent.ToolOutput{Content: "缺少 job_id 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("bash_output")}
	}

	mgr := t.deps.resolveBgJobs(tc)
	if mgr == nil {
		return agent.ToolOutput{Content: "后台任务管理器不可用。", IsError: true, Summary: "后台任务不可用"}
	}
	sessionID := ""
	if tc != nil {
		sessionID = tc.SessionID
	}

	var (
		res bgjobs.ReadResult
		err error
	)
	if args.Kill || args.WaitSeconds <= 0 {
		res, err = mgr.ReadOutput(ctx, sessionID, jobID, args.Kill)
	} else {
		waitSec := min(args.WaitSeconds, maxBashOutputWaitSeconds)
		waitCtx, cancel := context.WithTimeout(ctx, time.Duration(waitSec)*time.Second)
		res, err = mgr.ReadOutput(waitCtx, sessionID, jobID, false)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			// 仅 wait_seconds 到期而外层未取消：若任务此时已结束则立即补读终态，否则返回运行中快照与日志指针。
			if snap, ok := findJobSnapshot(mgr, sessionID, jobID); ok {
				if snap.FinishedAt != nil {
					res, err = mgr.ReadOutput(ctx, sessionID, jobID, false)
				} else {
					return formatRunningWaitTimeout(snap, waitSec)
				}
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return agent.ToolOutput{Content: "已停止等待后台输出。", IsError: true, Status: "stopped", Summary: locales.ToolStatusStopped()}
		}
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "读取后台输出失败"}
	}

	if res.Killed || res.Snapshot.FinishedAt != nil {
		releaseTrackedBackgroundMutation(res.Snapshot.ID)
	}
	return formatReadOutputResult(res)
}

func findJobSnapshot(mgr *bgjobs.Manager, sessionID, jobID string) (bgjobs.JobSnapshot, bool) {
	for _, snap := range mgr.List(sessionID) {
		if snap.ID == jobID {
			return snap, true
		}
	}
	return bgjobs.JobSnapshot{}, false
}

func formatRunningWaitTimeout(snap bgjobs.JobSnapshot, waitSec int) agent.ToolOutput {
	var b strings.Builder
	fmt.Fprintf(&b, "[job %s running — still running after waiting %ds]\n(no new output)", snap.ID, waitSec)
	if snap.LogPath != "" {
		fmt.Fprintf(&b, "\n\n[log file: %s (%s)]", snap.LogPath, snap.LogAddress)
	}
	det, _ := json.Marshal(buildJobDetails(snap, jobDetailsFlags{}))
	return agent.ToolOutput{
		Content: b.String(),
		Summary: fmt.Sprintf("后台运行中：%s", snap.ID),
		Details: det,
	}
}

func formatReadOutputResult(res bgjobs.ReadResult) agent.ToolOutput {
	snap := res.Snapshot
	statusText := describeJobStatus(snap, res.Killed)
	body := strings.TrimRight(res.Output, "\n")
	if body == "" {
		if res.Killed {
			body = "(job terminated)"
		} else {
			body = "(no new output)"
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "[job %s %s]\n%s", snap.ID, statusText, body)
	if !res.Truncated && snap.LogPath != "" {
		fmt.Fprintf(&out, "\n\n[log file: %s (%s)]", snap.LogPath, snap.LogAddress)
	}
	det, _ := json.Marshal(buildJobDetails(snap, jobDetailsFlags{truncated: res.Truncated, killed: res.Killed}))
	summary := fmt.Sprintf("后台输出 %s（%s）", snap.ID, statusText)
	if res.Killed {
		summary = fmt.Sprintf("已停止后台任务 %s", snap.ID)
	}
	return agent.ToolOutput{
		Content: out.String(),
		Summary: summary,
		Details: det,
	}
}

func describeJobStatus(snap bgjobs.JobSnapshot, killed bool) string {
	if killed || snap.Status == bgjobs.StatusStopped {
		return "stopped"
	}
	if snap.FinishedAt == nil {
		if snap.Status == bgjobs.StatusStopping {
			return "stopping"
		}
		return "running"
	}
	if snap.ExitCode != nil {
		if snap.Status == bgjobs.StatusFailed {
			return fmt.Sprintf("failed (exit code %d)", *snap.ExitCode)
		}
		return fmt.Sprintf("exited (code %d)", *snap.ExitCode)
	}
	if snap.ErrText != "" {
		return "failed: " + snap.ErrText
	}
	return string(snap.Status)
}

type jobDetailsFlags struct {
	truncated bool
	killed    bool
}

func buildJobDetails(snap bgjobs.JobSnapshot, flags jobDetailsFlags) map[string]any {
	m := map[string]any{
		"kind":      "bash_output",
		"id":        snap.ID,
		"jobId":     snap.ID,
		"command":   snap.Command,
		"status":    string(snap.Status),
		"running":   snap.FinishedAt == nil,
		"truncated": flags.truncated,
		"killed":    flags.killed,
	}
	if snap.ExitCode != nil {
		m["exitCode"] = *snap.ExitCode
	}
	if snap.LogPath != "" {
		m["outputPath"] = snap.LogPath
		m["logAddress"] = snap.LogAddress
	}
	return m
}
