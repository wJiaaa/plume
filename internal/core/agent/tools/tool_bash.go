// tool_bash.go 实现沙盒隔离的 Shell 命令执行工具与流式实时输出缓冲。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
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

	// 决定沙箱策略与是否需要审批。
	risk := agent.AssessCommandFor(args.Command, tc.Scope, tc.Permission)
	policy := sandbox.Policy{WorkspaceRoot: tc.Scope.CWD}
	needAsk := false
	askTitle := locales.ToolAskBashTitle()
	askReason := risk.Reason
	allowAlways := risk.AllowAlways
	subject := "bash:" + firstCommandWord(args.Command)

	switch {
	case args.Escalate:
		// 提权离开沙箱：任何档位都必须人点头且不允许「以后不再问」。
		policy.Mode = sandbox.ModeFullAccess
		needAsk = true
		askTitle = locales.ToolAskBashEscalateTitle()
		askReason = strings.TrimSpace(args.Reason)
		if askReason == "" {
			askReason = locales.ToolAskBashEscalateReason()
		}
		allowAlways = false
		subject = ""
	case risk.MustAskHuman:
		policy.Mode = sandbox.ModeWorkspaceWrite
		if tc.Permission == agent.PermissionFull {
			policy.Mode = sandbox.ModeFullAccess
		}
		needAsk = true
		allowAlways = false
		subject = ""
	case tc.Permission == agent.PermissionFull:
		policy.Mode = sandbox.ModeFullAccess
	case tc.Permission == agent.PermissionAsk:
		policy.Mode = sandbox.ModeReadOnly
		if !agent.IsReadOnlyCommand(args.Command) {
			needAsk = true
			policy.Mode = sandbox.ModeWorkspaceWrite
			if askReason == "" {
				askReason = locales.ToolAskBashReasonModeAsk()
			}
			allowAlways = !risk.Risky || risk.AllowAlways
		}
	default: // PermissionAuto
		policy.Mode = sandbox.ModeWorkspaceWrite
		if risk.Risky {
			needAsk = true
		}
	}

	if needAsk {
		// 复合命令、高危命令及带环境变量赋值/命令包装器前缀（如 A=1 / env / command）禁止按首词「以后不再问」。
		if risk.Risky || agent.IsCompoundCommand(args.Command) || !canAllowAlwaysCommand(args.Command) {
			allowAlways = false
			subject = ""
		}
		ok, err := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:    "bash",
			Title:       askTitle,
			Summary:     label,
			Reason:      askReason,
			Detail:      args.Command,
			Subject:     subject,
			AllowAlways: allowAlways,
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

	cmd, err := sandbox.Command(runCtx, policy, args.Command, tc.Scope.CWD)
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

	streamW := &liveToolWriter{emit: tc.EmitOutput}
	cmd.Stdout = streamW
	cmd.Stderr = streamW
	runErr := cmd.Run()
	streamW.Flush()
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
			}
		}
		if runCtx.Err() == context.DeadlineExceeded {
			return agent.ToolOutput{
				Content: fmt.Sprintf("命令超时（%s）：\n%s", timeout, output),
				IsError: true,
				Summary: locales.ToolSummaryTimeoutCmd(label),
			}
		}
		if policy.Mode != sandbox.ModeFullAccess && sandbox.LooksDenied(output) {
			output += "\n\n[提示] 命令可能被沙箱拦截；如确需访问工作区外或受限系统服务，可向用户说明原因后带 escalate=true 重新申请。"
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf("命令退出失败（%v）：\n%s", runErr, output),
			IsError: true,
			Summary: locales.ToolSummaryFailedCmd(label),
		}
	}
	summary := locales.ToolSummaryRanCmd(label)
	if desc != "" {
		summary = desc
	}
	return agent.ToolOutput{
		Content: output,
		Summary: summary,
	}
}

type liveToolWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	pending bytes.Buffer
	last    time.Time
	emit    func(string)
}

func (w *liveToolWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	var flush string
	if w.emit != nil {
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
	return w.buf.String()
}

func firstCommandWord(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return filepath.Base(fields[0])
}

// commandWrapperWords 列出可转发执行任意后续命令的包装器与 shell，禁止按首词授予「以后不再问」。
var commandWrapperWords = map[string]bool{
	"env": true, "command": true, "time": true, "nohup": true,
	"exec": true, "xargs": true, "nice": true, "timeout": true,
	"stdbuf": true, "builtin": true, "sh": true, "bash": true,
	"zsh": true, "dash": true, "fish": true,
}

func canAllowAlwaysCommand(cmd string) bool {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return false
	}
	first := fields[0]
	if strings.Contains(first, "=") {
		return false
	}
	word := strings.ToLower(filepath.Base(first))
	return word != "" && !commandWrapperWords[word]
}
