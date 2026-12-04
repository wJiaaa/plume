// tool_bash.go 实现沙盒隔离的 Shell 命令执行工具与流式实时输出缓冲。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/infra/locales"
)

// --- bash ---

type bashTool struct{}

func (bashTool) ReadOnly() bool { return false }

// Meta 返回 bash 命令工具的元数据。
func (bashTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "bash", Kind: prompt.ToolKindCommand, Plugin: "plume.tools", Builtin: true}
}

func (bashTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "bash",
		Description: "在当前工作目录执行 shell 命令（受当前权限模式与沙箱约束）。如需离开沙箱执行，传 escalate=true 并说明 reason。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":     map[string]any{"type": "string", "description": "要执行的 shell 命令"},
				"description": map[string]any{"type": "string", "description": "一句话说明这条命令要做什么"},
				"timeout_sec": map[string]any{"type": "integer", "description": "超时秒数（默认 30，上限 120）"},
				"escalate":    map[string]any{"type": "boolean", "description": "是否申请离开沙箱运行（必须人工批准）"},
				"reason":      map[string]any{"type": "string", "description": "申请提权的理由"},
			},
			"required": []string{"command"},
		},
	}
}

func (bashTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		TimeoutSec  int    `json:"timeout_sec"`
		Escalate    bool   `json:"escalate"`
		Reason      string `json:"reason"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return agent.ToolOutput{Content: "缺少 command 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("bash")}
	}

	desc := strings.TrimSpace(args.Description)
	label := desc
	if label == "" {
		label = args.Command
		if r := []rune(label); len(r) > 42 {
			label = string(r[:42]) + "…"
		}
	}

	// 经统一审批矩阵引擎决定沙箱策略、只读拦截与是否需要人工审批。
	dec := approval.EvaluateBash(tc.Scope, args.Command, approval.PermissionMode(tc.Permission), tc.EffectiveReadOnly, args.Escalate, args.Reason)
	if dec.Denied {
		return agent.ToolOutput{Content: dec.DenyMessage, IsError: true, Status: "denied", Summary: locales.ToolSummaryDeniedRun(label)}
	}
	policy := sandbox.Policy{
		Mode:          sandbox.Mode(dec.Sandbox),
		WorkspaceRoot: tc.Scope.CWD,
		ScratchDirs:   tc.Scope.ScratchDirs,
		DataDir:       tc.Scope.DataDir,
	}
	askTitle := locales.ToolAskBashTitle()
	if args.Escalate {
		askTitle = locales.ToolAskBashEscalateTitle()
	}

	if dec.NeedAsk {
		ok, err := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:    "bash",
			Title:       askTitle,
			Summary:     label,
			Reason:      dec.Reason,
			Detail:      args.Command,
			Subject:     dec.Subject,
			Plugin:      dec.Plugin,
			AllowAlways: dec.AllowAlways,
		})
		if err != nil || !ok {
			status := "denied"
			if ctx.Err() != nil {
				status = "stopped"
			}
			return agent.ToolOutput{Content: "用户拒绝了执行命令：" + args.Command, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedRun(label)}
		}
	}

	timeout := defaultBashTimeout
	if args.TimeoutSec > 0 {
		timeout = min(time.Duration(args.TimeoutSec)*time.Second, maxBashTimeout)
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prep, err := sandbox.PrepareCommand(runCtx, policy, args.Command, tc.Scope.CWD)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnavailable) {
			return agent.ToolOutput{
				Content: err.Error() + "。如确实需要运行，可带 escalate=true 并说明理由向用户申请提权。",
				IsError: true,
				Summary: locales.ToolSummarySandboxUnavailable(label),
			}
		}
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryStartCmdFailed()}
	}
	defer prep.Cleanup()

	var cmdObs *filechanges.CommandObserver
	if tc != nil && tc.FileChanges != nil && !approval.IsReadOnlyCommand(args.Command) {
		var obsErr error
		cmdObs, obsErr = tc.FileChanges.BeginCommandObservation(ctx, tc.SessionID, tc.Scope.CWD, tc.Scope.DataDir)
		if obsErr != nil {
			return agent.ToolOutput{Content: obsErr.Error(), IsError: true, Summary: locales.ToolSummaryDeniedRun(label)}
		}
	}

	streamW := &liveToolWriter{emit: tc.EmitOutput}
	prep.Cmd.Stdout = streamW
	prep.Cmd.Stderr = streamW
	runErr := prep.Run()
	streamW.Flush()
	var changeRef *llm.FileChangeRef
	if cmdObs != nil {
		changeRef = cmdObs.Finish(context.WithoutCancel(ctx))
	}
	rawOut := strings.TrimRight(streamW.String(), "\n")
	output := rawOut
	// 注入 ArtifactStore 时交由上层 compaction.FreshView（32 KiB 溢出落盘 artifact://），否则保留 24 KiB 硬截断。
	if tc == nil || tc.Artifacts == nil {
		output = truncateOutput(rawOut)
	}
	if output == "" {
		output = "（没有输出）"
	}

	if runErr != nil {
		if ctx.Err() != nil {
			return agent.ToolOutput{
				Content: output,
				IsError: true,
				Status:  "stopped",
				Summary: locales.ToolSummaryStoppedCmd(label),
				Changes: changeRef,
			}
		}
		if runCtx.Err() == context.DeadlineExceeded {
			return agent.ToolOutput{
				Content: fmt.Sprintf("命令超时（%s）：\n%s", timeout, output),
				IsError: true,
				Summary: locales.ToolSummaryTimeoutCmd(label),
				Changes: changeRef,
			}
		}
		if policy.Mode != sandbox.ModeFullAccess && sandbox.LooksDenied(output) {
			output += "\n\n[提示] 命令可能被沙箱拦截；如确需访问工作区外或受限系统服务，可向用户说明原因后带 escalate=true 重新申请。"
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf("命令退出失败（%v）：\n%s", runErr, output),
			IsError: true,
			Summary: locales.ToolSummaryFailedCmd(label),
			Changes: changeRef,
		}
	}
	summary := locales.ToolSummaryRanCmd(label)
	if desc != "" {
		summary = desc
	}
	return agent.ToolOutput{
		Content: output,
		Summary: summary,
		Changes: changeRef,
	}
}

const maxBashCaptureBytes = 256 * 1024

type liveToolWriter struct {
	mu           sync.Mutex
	buf          bytes.Buffer
	pending      bytes.Buffer
	last         time.Time
	emit         func(string)
	droppedBytes int
}

func (w *liveToolWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if remain := maxBashCaptureBytes - w.buf.Len(); remain > 0 {
		if len(p) > remain {
			w.buf.Write(p[:remain])
			w.droppedBytes += len(p) - remain
		} else {
			w.buf.Write(p)
		}
	} else {
		w.droppedBytes += len(p)
	}
	var flush string
	if w.emit != nil && w.droppedBytes == 0 {
		w.pending.Write(p)
		now := time.Now()
		if now.Sub(w.last) >= 80*time.Millisecond || w.pending.Len() >= 1024 {
			flush = w.pending.String()
			w.pending.Reset()
			w.last = now
		}
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
	return len(p), nil
}

func (w *liveToolWriter) Flush() {
	w.mu.Lock()
	var flush string
	if w.emit != nil && w.pending.Len() > 0 {
		flush = w.pending.String()
		w.pending.Reset()
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
}

func (w *liveToolWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := trimUTF8Prefix(w.buf.String(), w.buf.Len())
	if w.droppedBytes > 0 {
		return s + fmt.Sprintf("\n\n…（输出超过 256 KiB 上限，已丢弃后续 %d 字节）", w.droppedBytes)
	}
	return s
}

func canAllowAlwaysCommand(cmd string) bool {
	return approval.CanAllowAlwaysCommand(cmd)
}
