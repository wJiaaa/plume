// Package tools 提供 Plume 的 7 个基础内置工具：read、write、edit、ls、glob、grep、bash。
// 所有工具都通过 internal/agent 的 Tool 接口注册，并统一遵守 internal/workspace 的路径边界与 internal/sandbox 的命令沙箱。
// 文件组织：tools.go（注册与审批公共逻辑）、tool_file.go（read/write/edit）、tool_search.go（ls/glob/grep）、tool_bash.go（bash）。
package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"plume/internal/agent"
	"plume/internal/workspace"
)

const (
	maxToolOutputBytes = 24 * 1024
	defaultReadLines   = 250
	maxReadLines       = 1000
	defaultBashTimeout = 30 * time.Second
	maxBashTimeout     = 120 * time.Second
)

// RegisterBuiltins 向 agent.Registry 注册全部 7 个基础内置工具。
func RegisterBuiltins(reg *agent.Registry) {
	reg.RegisterTool(readTool{})
	reg.RegisterTool(writeTool{})
	reg.RegisterTool(editTool{})
	reg.RegisterTool(lsTool{})
	reg.RegisterTool(globTool{})
	reg.RegisterTool(grepTool{})
	reg.RegisterTool(bashTool{})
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
		Title:       "允许读取文件？",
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
		return "", &agent.ToolOutput{Content: "用户拒绝了读取：" + shown, IsError: true, Status: status, Summary: "已拒绝读取 " + filepath.Base(shown)}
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
		reason = "当前为「请求批准」模式，修改文件前需要确认"
	}
	allowAlways := dec.AllowAlways && !dec.MustAskHuman
	subj := ""
	if allowAlways {
		if dec.Verdict == workspace.VerdictAllow {
			subj = "write:workspace"
		} else {
			subj = "write:" + filepath.Dir(dec.Path)
		}
	}
	ok, err := tc.Approve(ctx, agent.ApprovalRequest{
		ToolName:    toolName,
		Title:       fmt.Sprintf("允许%s文件？", map[string]string{"write": "写入", "edit": "修改"}[toolName]),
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
		return "", &agent.ToolOutput{Content: "用户拒绝了写入：" + shown, IsError: true, Status: status, Summary: "已拒绝修改 " + filepath.Base(shown)}
	}
	return dec.Path, nil
}
