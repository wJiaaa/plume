// Package runtime 提供 Phase 5 后台任务、流式监视与会话唤醒 6 个运行时工具，以及供 bash/monitor 共用的沙箱命令执行原语。
package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/infra/locales"
)

// Deps 为运行时工具注册提供可选的默认管理器依赖（执行时优先使用 ToolContext 注入值）。
type Deps struct {
	BgJobs  *bgjobs.Manager
	Wakeups *wakeups.Manager
}

// Register 向 agent.Registry 一次性注册 6 个运行时工具：
// bash_output、monitor、schedule_wakeup、cron_create、cron_list 与 cron_delete。
func Register(reg *agent.Registry, deps Deps) {
	if reg == nil {
		return
	}
	reg.RegisterTool(bashOutputTool{deps: deps})
	reg.RegisterTool(monitorTool{deps: deps})
	reg.RegisterTool(scheduleWakeupTool{deps: deps})
	reg.RegisterTool(cronCreateTool{deps: deps})
	reg.RegisterTool(cronListTool{deps: deps})
	reg.RegisterTool(cronDeleteTool{deps: deps})
}

// IsTopLevelOnlyTool 报告指定工具名是否仅允许顶层非子会话非独立会话暴露（供工具表冻结/过滤使用）。
func IsTopLevelOnlyTool(name string) bool {
	switch strings.TrimSpace(name) {
	case "monitor", "schedule_wakeup", "cron_create", "cron_list", "cron_delete":
		return true
	default:
		return false
	}
}

func (d Deps) resolveBgJobs(tc *agent.ToolContext) *bgjobs.Manager {
	if tc != nil && tc.BgJobs != nil {
		return tc.BgJobs
	}
	return d.BgJobs
}

func (d Deps) resolveWakeups(tc *agent.ToolContext) *wakeups.Manager {
	if tc != nil && tc.Wakeups != nil {
		return tc.Wakeups
	}
	return d.Wakeups
}

// CommandLabel 生成用于审批卡片与工具摘要的短命令标签。
func CommandLabel(desc, command string) string {
	if trimmed := strings.TrimSpace(desc); trimmed != "" {
		return trimmed
	}
	if r := []rune(command); len(r) > 42 {
		return string(r[:42]) + "…"
	}
	return command
}

// AuthorizeCommand 为 bash 与 monitor 执行统一的审批矩阵判定与人工确认，确保两者共享同一安全防线。
func AuthorizeCommand(ctx context.Context, tc *agent.ToolContext, toolName, command, desc string, escalate bool, reason string) (sandbox.Policy, *agent.ToolOutput) {
	for {
		policy, out, rejudge := authorizeCommandOnce(ctx, tc, toolName, command, desc, escalate, reason)
		// 审批卡挂着时用户切了档：按新档位从头再判，沙箱跟着换（完全访问直接跑，帮我批准日常的跑、风险的拦下）。
		if !rejudge {
			return policy, out
		}
	}
}

// authorizeCommandOnce 按 tc 此刻的档位判一次；第三个返回值为 true 表示审批卡挂着时用户切了档或命中新授权，要按最新状态再判。
func authorizeCommandOnce(ctx context.Context, tc *agent.ToolContext, toolName, command, desc string, escalate bool, reason string) (sandbox.Policy, *agent.ToolOutput, bool) {
	label := CommandLabel(desc, command)
	dec := approval.EvaluateBash(tc.Scope, command, tc.Permission, tc.EffectiveReadOnly, escalate, reason)
	if dec.Denied {
		out := agent.ToolOutput{
			Content: dec.DenyMessage,
			IsError: true,
			Status:  "denied",
			Summary: locales.ToolSummaryDeniedRun(label),
		}
		return sandbox.Policy{}, &out, false
	}
	dec, guard := agent.GuardReadOnlyCommand(ctx, dec, tc.Permission, command, tc.Scope.CWD, tc.Scope.CWD)
	policy := sandbox.Policy{
		Mode:              sandbox.Mode(dec.Sandbox),
		WorkspaceRoot:     tc.Scope.CWD,
		ScratchDirs:       tc.Scope.ScratchDirs,
		DataDir:           tc.Scope.DataDir,
		ChatWorkspace:     tc.Scope.ChatWorkspace,
		ChatWorkspaceRoot: tc.Scope.ChatWorkspaceRoot,
		ReadOnlyGuard:     guard,
	}
	if !dec.NeedAsk {
		return policy, nil, false
	}
	askTitle := locales.ToolAskBashTitle()
	if escalate {
		askTitle = locales.ToolAskBashEscalateTitle()
	}
	res, err := tc.Approve(ctx, agent.ApprovalRequest{
		ToolName:        toolName,
		Title:           askTitle,
		Summary:         label,
		Reason:          dec.Reason,
		Detail:          command,
		Subject:         dec.Subject,
		Plugin:          dec.Plugin,
		AllowAlways:     dec.MaxGrant == approval.GrantAlways,
		IsEscalation:    dec.IsEscalation,
		MustAskHuman:    dec.MustAskHuman,
		BypassNonExempt: dec.BypassNonExempt,
		Rejudge:         true,
	})
	if errors.Is(err, agent.ErrPermissionChanged) && ctx.Err() == nil {
		return sandbox.Policy{}, nil, true
	}
	if err != nil || !res.Approved() {
		out := agent.BuildDeniedToolOutput(ctx, res, dec.Reason, "用户拒绝了执行命令："+command, locales.ToolSummaryDeniedRun(label))
		return sandbox.Policy{}, &out, false
	}
	policy.ReadableSecrets = agent.ApprovedSecretPaths(dec, res, command, tc.Scope)
	return policy, nil, false
}

// StartCommandError 将沙箱或进程启动错误转为面向模型的清晰错误输出。
func StartCommandError(err error, label string) agent.ToolOutput {
	if errors.Is(err, sandbox.ErrUnavailable) {
		return agent.ToolOutput{
			Content: err.Error() + "。如确实需要运行，可带 escalate=true 并说明理由向用户申请提权。",
			IsError: true,
			Summary: locales.ToolSummarySandboxUnavailable(label),
		}
	}
	return agent.ToolOutput{
		Content: err.Error(),
		IsError: true,
		Summary: locales.ToolSummaryStartCmdFailed(),
	}
}

// AppendDirToPathEnv 将指定目录去重后追加到环境变量切片的 PATH 末尾（不抢占用户原优先级）。
func AppendDirToPathEnv(env []string, dir string) []string {
	cleanDir := filepath.Clean(strings.TrimSpace(dir))
	if cleanDir == "" || cleanDir == "." {
		return env
	}
	ci := runtime.GOOS == "windows"
	for i, kv := range env {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		k := kv[:eq]
		if (!ci && k != "PATH") || (ci && !strings.EqualFold(k, "PATH")) {
			continue
		}
		val := kv[eq+1:]
		for _, item := range filepath.SplitList(val) {
			ic := filepath.Clean(strings.TrimSpace(item))
			if (!ci && ic == cleanDir) || (ci && strings.EqualFold(ic, cleanDir)) {
				return env
			}
		}
		sep := string(os.PathListSeparator)
		if val == "" {
			env[i] = k + "=" + cleanDir
		} else {
			env[i] = k + "=" + val + sep + cleanDir
		}
		return env
	}
	return append(env, "PATH="+cleanDir)
}
