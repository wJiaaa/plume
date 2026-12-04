// tools.go 负责注册内置工具集并提供统一输出截断与读写权限审批校验。
package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

const (
	maxToolOutputBytes = 24 * 1024
	defaultReadLines   = 250
	maxReadLines       = 1000
	defaultBashTimeout = 30 * time.Second
	maxBashTimeout     = 120 * time.Second
)

// RegisterBuiltins 向 agent.Registry 注册全部 8 个基础内置工具（含 recall 历史检索）。
func RegisterBuiltins(reg *agent.Registry) {
	reg.RegisterTool(readTool{})
	reg.RegisterTool(writeTool{})
	reg.RegisterTool(editTool{})
	reg.RegisterTool(lsTool{})
	reg.RegisterTool(globTool{})
	reg.RegisterTool(grepTool{})
	reg.RegisterTool(bashTool{})
	reg.RegisterTool(recallTool{})
}

func truncateOutput(s string) string {
	if len(s) <= maxToolOutputBytes {
		return s
	}
	head := maxToolOutputBytes * 2 / 3
	tail := maxToolOutputBytes / 3
	return s[:head] + fmt.Sprintf("\n\n…（输出过长，中间已省略 %d 字节）…\n\n", len(s)-head-tail) + s[len(s)-tail:]
}

func checkReadApproval(ctx context.Context, tc *agent.ToolContext, toolName, rawPath string) (string, *agent.ToolOutput) {
	dec := workspace.CheckRead(tc.Scope, rawPath)
	if dec.Verdict == workspace.VerdictAllow {
		return dec.Path, nil
	}
	// 完全访问档仅对 MustAskHuman（密钥）请求确认。
	if tc.Permission == agent.PermissionFull && !dec.MustAskHuman {
		return dec.Path, nil
	}
	shown := workspace.DisplayPath(tc.Scope.CWD, dec.Path)
	subj := ""
	if dec.AllowAlways {
		subj = "read:" + filepath.Dir(dec.Path)
	}
	ok, err := tc.Approve(ctx, agent.ApprovalRequest{
		ToolName:    toolName,
		Title:       locales.ToolAskReadTitle(),
		Summary:     shown,
		Reason:      dec.Reason,
		Detail:      dec.Path,
		Subject:     subj,
		AllowAlways: dec.AllowAlways,
	})
	if err != nil || !ok {
		status := "denied"
		if ctx.Err() != nil {
			status = "stopped"
		}
		return "", &agent.ToolOutput{Content: "用户拒绝了读取：" + shown, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedRead(filepath.Base(shown))}
	}
	return dec.Path, nil
}

func checkWriteApproval(ctx context.Context, tc *agent.ToolContext, toolName, rawPath, oldText, newText string) (string, *agent.ToolOutput) {
	dec := workspace.CheckWrite(tc.Scope, rawPath)
	shown := workspace.DisplayPath(tc.Scope.CWD, dec.Path)
	needAsk := dec.Verdict == workspace.VerdictAsk || tc.Permission == agent.PermissionAsk
	if tc.Permission == agent.PermissionFull && !dec.MustAskHuman {
		needAsk = false
	}
	if !needAsk {
		return dec.Path, nil
	}
	reason := dec.Reason
	if reason == "" {
		reason = locales.ToolAskWriteReasonModeAsk()
	}
	allowAlways := dec.AllowAlways && !dec.MustAskHuman
	subj := ""
	if allowAlways {
		if dec.Verdict == workspace.VerdictAllow && tc.Scope.CWD != "" {
			subj = "write:" + filepath.Clean(tc.Scope.CWD)
		} else {
			subj = "write:" + filepath.Dir(dec.Path)
		}
	}
	title := locales.ToolAskEditTitle()
	if toolName == "write" {
		title = locales.ToolAskWriteTitle()
	}
	ok, err := tc.Approve(ctx, agent.ApprovalRequest{
		ToolName:    toolName,
		Title:       title,
		Summary:     shown,
		Reason:      reason,
		Detail:      dec.Path,
		DiffPath:    shown,
		DiffOld:     oldText,
		DiffNew:     newText,
		Subject:     subj,
		AllowAlways: allowAlways,
	})
	if err != nil || !ok {
		status := "denied"
		if ctx.Err() != nil {
			status = "stopped"
		}
		return "", &agent.ToolOutput{Content: "用户拒绝了写入：" + shown, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedEdit(filepath.Base(shown))}
	}
	return dec.Path, nil
}
