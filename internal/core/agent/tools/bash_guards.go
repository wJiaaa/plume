// bash_guards.go 负责 bash 的等待与重复启动检查，以及前台写命令结束后的已读文件提示。
package tools

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

var leadingSleep = regexp.MustCompile(`^sleep\s+(\d+(?:\.\d*)?)\s*$`)

// 同步后台任务查重与启动，防止并发调用在任务登记前都通过检查。
var backgroundLaunchMu sync.Mutex

func checkBlockingSleepCommand(tc *agent.ToolContext, args bashArgs) string {
	if args.RunInBackground || args.Escalate || args.TimeoutMS != 0 || args.TimeoutSec != 0 {
		return ""
	}
	first, _, _ := strings.Cut(args.Command, "&&")
	first, _, _ = strings.Cut(first, ";")
	match := leadingSleep.FindStringSubmatch(strings.TrimSpace(first))
	if match == nil {
		return ""
	}
	seconds, err := strconv.ParseFloat(match[1], 64)
	if err != nil || seconds < 25 {
		return ""
	}
	var choices []string
	if tc != nil && tc.IsTopLevel && tc.HasTool != nil {
		if tc.HasTool("monitor") {
			choices = append(choices, "monitor 等待条件")
		}
		if tc.HasTool("schedule_wakeup") {
			choices = append(choices, "schedule_wakeup 定时醒来")
		}
	}
	choices = append(choices, "bash 的 run_in_background=true 配合 bash_output 查看结果")
	return "前台 sleep 达到 25 秒会阻塞当前回合，请改用" + strings.Join(choices, "，或用") + "。请勿拆成多个短 sleep 绕过限制。"
}

func checkDuplicateBackgroundCommand(tc *agent.ToolContext, args bashArgs) string {
	if tc == nil || tc.BgJobs == nil || tc.SessionID == "" {
		return ""
	}
	if !args.RunInBackground && (args.Escalate || approval.IsReadOnlyCommand(args.Command)) {
		return ""
	}
	cwd := workspace.Canonical(tc.Scope.CWD)
	for _, snap := range tc.BgJobs.List(tc.SessionID) {
		if snap.Kind != bgjobs.KindCommand || (snap.Status != bgjobs.StatusRunning && snap.Status != bgjobs.StatusStopping) {
			continue
		}
		if strings.TrimSpace(snap.Command) != strings.TrimSpace(args.Command) || !workspace.SameFilePath(workspace.Canonical(snap.CWD), cwd) {
			continue
		}
		msg := fmt.Sprintf("相同后台命令已在当前目录运行中（job_id: %s，已运行 %s，日志：%s）。请等待其完成、用 bash_output({ job_id: %q }) 查看输出，或先用 bash_output({ job_id: %q, kill: true }) 停止后再重启。", snap.ID, time.Since(snap.StartedAt).Round(time.Second), snap.LogPath, snap.ID, snap.ID)
		if !args.RunInBackground {
			msg += "确需前台重跑可传 escalate=true 并说明原因。"
		}
		return msg
	}
	return ""
}

func detectStaleReadFilesAfterBash(tc *agent.ToolContext, cmdStartedAt time.Time) string {
	if tc == nil || tc.SessionID == "" {
		return ""
	}
	// 秒级时间戳可能向下取整，仍需用读快照排除未改文件与 touch。
	since := cmdStartedAt.Truncate(time.Second).Add(-time.Second)
	var changed []string
	for canon, rec := range listSessionReadFiles(tc.Scope.DataDir, tc.SessionID) {
		if !rec.IsText || !workspace.SameFilePath(workspace.Canonical(canon), canon) {
			continue
		}
		st, err := os.Stat(canon)
		if err != nil || !st.Mode().IsRegular() || st.ModTime().Before(since) || isCloudPlaceholderFile(st) {
			continue
		}
		if st.ModTime().UnixNano() <= rec.MtimeNs && st.Size() == rec.Size {
			continue
		}
		if rec.ContentHash != "" && st.Size() <= editMaxFileBytes {
			// 一次性的敏感文件读取审批不授权后续命令隐式重读。
			if workspace.CheckRead(tc.Scope, canon).Verdict != workspace.VerdictAllow {
				continue
			}
			raw, err := os.ReadFile(canon)
			if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) == rec.ContentHash {
				continue
			}
		}
		changed = append(changed, filepath.ToSlash(workspace.DisplayPath(tc.Scope.CWD, canon)))
	}
	if len(changed) == 0 {
		return ""
	}
	sort.Strings(changed)
	paths := strings.Join(changed[:min(5, len(changed))], "、")
	if len(changed) > 5 {
		paths += fmt.Sprintf(" and %d more", len(changed)-5)
	}
	return fmt.Sprintf("\n\n[提示] 该命令修改了你此前已读取的 %d 个文件：%s。在对其执行 edit/write 前请先重新 read 获取最新内容。", len(changed), paths)
}
