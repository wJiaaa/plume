// session_diag_summary.go 负责诊断包合并时间线排序、协作任务与日志尾部脱敏读取，以及 summary.md 排查摘要渲染。
package sessionctl

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
)

func diagnosticSessionRole(sum session.Summary, rootID string) string {
	if sum.ID == rootID {
		return "main"
	}
	switch strings.TrimSpace(sum.Owner) {
	case "plume.subagents":
		return "subagent"
	case "plume.side-chat":
		return "side-chat"
	default:
		return "child"
	}
}

func buildMergedTimeline(
	sessions []session.ExportedSessionSnapshot,
	rootID string,
) []diagnosticTimelineEntry {
	type indexedEntry struct {
		entry        diagnosticTimelineEntry
		sessionOrder int
		eventOrder   int
	}
	total := 0
	for _, s := range sessions {
		total += len(s.Timeline)
	}
	items := make([]indexedEntry, 0, total)
	for sIdx, s := range sessions {
		role := diagnosticSessionRole(s.Summary, rootID)
		for eIdx, ev := range s.Timeline {
			items = append(items, indexedEntry{
				entry: diagnosticTimelineEntry{
					SessionRole:  role,
					SessionOwner: s.Summary.Owner,
					SessionTitle: s.Summary.Title,
					TraceEvent:   ev,
				},
				sessionOrder: sIdx,
				eventOrder:   eIdx,
			})
		}
	}
	slices.SortStableFunc(items, func(a, b indexedEntry) int {
		if c := cmp.Compare(a.entry.At, b.entry.At); c != 0 {
			return c
		}
		if c := cmp.Compare(a.sessionOrder, b.sessionOrder); c != 0 {
			return c
		}
		if c := cmp.Compare(a.entry.Seq, b.entry.Seq); c != 0 {
			return c
		}
		return cmp.Compare(a.eventOrder, b.eventOrder)
	})
	out := make([]diagnosticTimelineEntry, len(items))
	for i, it := range items {
		out[i] = it.entry
	}
	return out
}

func redactCollabTasks(
	tasks []delivery.TaskRecord,
	rootID string,
	treeIDs map[string]bool,
	homeDir string,
) []delivery.TaskRecord {
	if len(tasks) == 0 {
		return nil
	}
	var out []delivery.TaskRecord
	for _, task := range tasks {
		if task.ParentSessionID != rootID && !treeIDs[task.ParentSessionID] && !treeIDs[task.ChildSessionID] {
			continue
		}
		cp := task.Clone()
		cp.Description = redact.TextWithHome(cp.Description, homeDir)
		cp.Prompt = redact.TextWithHome(cp.Prompt, homeDir)
		cp.CWD = redact.TextWithHome(cp.CWD, homeDir)
		cp.Error = redact.TextWithHome(cp.Error, homeDir)
		cp.ResultText = redact.TextWithHome(cp.ResultText, homeDir)
		cp.CurrentActivity = redact.TextWithHome(cp.CurrentActivity, homeDir)
		for i, line := range cp.ActivityLog {
			cp.ActivityLog[i] = redact.TextWithHome(line, homeDir)
		}
		for i, w := range cp.YieldWarnings {
			cp.YieldWarnings[i] = redact.TextWithHome(w, homeDir)
		}
		if len(cp.Yielded) > 0 {
			redacted := redact.TextWithHome(string(cp.Yielded), homeDir)
			if json.Valid([]byte(redacted)) {
				cp.Yielded = json.RawMessage(redacted)
			} else if encoded, err := json.Marshal(redacted); err == nil {
				cp.Yielded = json.RawMessage(encoded)
			}
		}
		out = append(out, cp)
	}
	return out
}

func redactBgJobs(
	jobs []bgjobs.JobSnapshot,
	treeIDs map[string]bool,
	homeDir string,
) []diagnosticBgJob {
	if len(jobs) == 0 {
		return nil
	}
	var out []diagnosticBgJob
	for _, j := range jobs {
		if !treeIDs[j.SessionID] {
			continue
		}
		var exitCode *int
		if j.ExitCode != nil {
			v := *j.ExitCode
			exitCode = &v
		}
		var startedAt, finishedAt string
		if !j.StartedAt.IsZero() {
			startedAt = j.StartedAt.UTC().Format(time.RFC3339)
		}
		if j.FinishedAt != nil && !j.FinishedAt.IsZero() {
			finishedAt = j.FinishedAt.UTC().Format(time.RFC3339)
		}
		adv := make([]string, 0, len(j.Advertised))
		for _, a := range j.Advertised {
			if u := strings.TrimSpace(a.URL); u != "" {
				adv = append(adv, redact.TextWithHome(u, homeDir))
			}
		}
		out = append(out, diagnosticBgJob{
			ID:          j.ID,
			SessionID:   j.SessionID,
			ToolCallID:  j.ToolCallID,
			Kind:        string(j.Kind),
			Command:     redact.TextWithHome(j.Command, homeDir),
			Description: redact.TextWithHome(j.Description, homeDir),
			CWD:         redact.TextWithHome(j.CWD, homeDir),
			Status:      string(j.Status),
			ExitCode:    exitCode,
			ErrText:     redact.TextWithHome(j.ErrText, homeDir),
			Standing:    j.Standing,
			StartedAt:   startedAt,
			FinishedAt:  finishedAt,
			Advertised:  adv,
		})
	}
	return out
}

func redactPlugins(plugins []DiagnosticPluginInfo, homeDir string) []DiagnosticPluginInfo {
	if len(plugins) == 0 {
		return nil
	}
	out := make([]DiagnosticPluginInfo, len(plugins))
	for i, p := range plugins {
		p.Reason = redact.TextWithHome(p.Reason, homeDir)
		out[i] = p
	}
	return out
}

func readRedactedLogTail(
	logsDir, primaryName, rotatedName string,
	maxBytes, rotatedMaxBytes int64,
	homeDir string,
) (string, bool) {
	dinfo, err := os.Lstat(logsDir)
	if err != nil || !dinfo.IsDir() || dinfo.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	primaryData, primaryTrunc, primaryOK := readRegularFileTail(filepath.Join(logsDir, primaryName), maxBytes)
	var b strings.Builder
	if (!primaryOK || int64(len(primaryData)) < smallPrimaryLogBytes) && rotatedName != "" {
		if rotData, rotTrunc, rotOK := readRegularFileTail(filepath.Join(logsDir, rotatedName), rotatedMaxBytes); rotOK && len(rotData) > 0 {
			b.WriteString("=== " + rotatedName)
			if rotTrunc {
				b.WriteString(" (tail)")
			}
			b.WriteString(" ===\n")
			b.WriteString(redact.TextWithHome(rotData, homeDir))
			if !strings.HasSuffix(rotData, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	if primaryOK && len(primaryData) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n=== " + primaryName)
			if primaryTrunc {
				b.WriteString(" (tail)")
			}
			b.WriteString(" ===\n")
		} else if primaryTrunc {
			b.WriteString("=== " + primaryName + " (tail) ===\n")
		}
		b.WriteString(redact.TextWithHome(primaryData, homeDir))
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", false
	}
	return out + "\n", true
}

func readRegularFileTail(path string, maxBytes int64) (string, bool, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", false, false
	}
	size := info.Size()
	if size <= 0 {
		return "", false, false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false, false
	}
	defer func() { _ = f.Close() }()

	truncated := false
	readLimit := size
	if maxBytes > 0 && size > maxBytes {
		offset := size - maxBytes
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return "", false, false
		}
		readLimit = maxBytes
		truncated = true
	}
	data, err := io.ReadAll(io.LimitReader(f, readLimit))
	if err != nil {
		return "", false, false
	}
	text := string(data)
	if truncated {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 && nl+1 < len(text) {
			text = text[nl+1:]
		}
	}
	return text, truncated, true
}

func formatDiagnosticSummaryMarkdown(
	manifest diagnosticManifest,
	timeline []diagnosticTimelineEntry,
	plumeLog string,
	crashLog string,
) string {
	var b strings.Builder
	b.WriteString("# Plume 会话诊断摘要\n\n")
	fmt.Fprintf(&b, "- **导出时间 (UTC)**：%s\n", manifest.ExportedAt)
	fmt.Fprintf(&b, "- **Plume 版本**：%s（渠道：%s，Schema v%d）\n",
		cmp.Or(manifest.App.Version, "unknown"),
		cmp.Or(manifest.App.Channel, "default"),
		manifest.App.SchemaVersion,
	)
	fmt.Fprintf(&b, "- **运行环境**：%s/%s（%s）\n", manifest.App.OS, manifest.App.Arch, manifest.App.GoVersion)
	fmt.Fprintf(&b, "- **根会话 ID**：`%s`（触发入口会话：`%s`）\n", manifest.RootSessionID, manifest.RequestedSessionID)
	fmt.Fprintf(&b, "- **会话树规模**：共 %d 个会话（1 主会话 + %d 子智能体 + %d 侧边聊天 + %d 其他子会话）\n",
		manifest.Counts.TotalSessions, manifest.Counts.Subagents, manifest.Counts.SideChats, manifest.Counts.OtherChildren)
	fmt.Fprintf(&b, "- **明细统计**：消息记录 %d 条，遥测事件 %d 条，合并时间线 %d 条，协作任务 %d 条，后台作业 %d 条\n",
		manifest.Counts.Records, manifest.Counts.TraceEvents, manifest.Counts.TimelineEntries,
		manifest.Counts.CollabTasks, manifest.Counts.BgJobs)
	fmt.Fprintf(&b, "- **日志附带**：`plume.log`=%v，`crash.log`=%v\n", manifest.Counts.HasPlumeLog, manifest.Counts.HasCrashLog)
	b.WriteString("- **脱敏说明**：密钥凭据已替换为 `[secret]`，本机家目录已匿名化为 `<HOME>`，未附带原始图片大文件。\n\n")

	writeSummarySessionsSection(&b, manifest.Sessions)
	writeSummaryRelatedSection(&b, manifest.RelatedSessions)
	writeSummaryCollabTasksSection(&b, manifest.Runtime.CollabTasks)
	writeSummaryErrorsSection(&b, timeline, plumeLog, crashLog)
	return b.String()
}

func writeSummarySessionsSection(b *strings.Builder, sessions []diagnosticSessionMeta) {
	b.WriteString("## 会话树状态\n\n")
	b.WriteString("| 角色 | 会话 ID | 标题 | 模型 / 引擎 | 消息 | 轨迹 | 停机原因 / 报错 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | ---: | ---: | :--- |\n")
	for _, s := range sessions {
		modelLabel := cmp.Or(s.Model, "-")
		if s.HarnessID != "" {
			modelLabel += " (" + s.HarnessID + ")"
		}
		stopLabel := "done"
		if s.Stop != nil && s.Stop.Reason != "" {
			stopLabel = string(s.Stop.Reason)
			if s.Stop.Error != "" {
				stopLabel += ": " + singleLineExcerpt(s.Stop.Error, 120)
			}
		}
		fmt.Fprintf(b, "| %s | `%s` | %s | %s | %d | %d | %s |\n",
			s.Role,
			s.ID,
			escapeMarkdownTableCell(singleLineExcerpt(cmp.Or(s.Title, "(未命名)"), 60)),
			escapeMarkdownTableCell(modelLabel),
			s.RecordsCount,
			s.TraceCount,
			escapeMarkdownTableCell(stopLabel),
		)
	}
	b.WriteByte('\n')
}

func writeSummaryRelatedSection(b *strings.Builder, related []session.RelatedSessionRef) {
	if len(related) == 0 {
		return
	}
	b.WriteString("## 关联顶层会话索引（未打包正文）\n\n")
	for _, r := range related {
		fmt.Fprintf(b, "- [%s] `%s` %s\n", r.Relation, r.ID, singleLineExcerpt(cmp.Or(r.Title, "(未命名)"), 80))
	}
	b.WriteByte('\n')
}

func writeSummaryCollabTasksSection(b *strings.Builder, tasks []delivery.TaskRecord) {
	if len(tasks) == 0 {
		return
	}
	b.WriteString("## 协作任务账本（tasks.db）\n\n")
	b.WriteString("| 任务 ID | 来源 | 角色 | 状态 | 子会话 ID | 终止/报错 |\n")
	b.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, t := range tasks {
		detail := t.StopReason
		if t.Error != "" {
			if detail != "" {
				detail += ": "
			}
			detail += singleLineExcerpt(t.Error, 120)
		}
		fmt.Fprintf(b, "| `%s` | %s | %s | %s | `%s` | %s |\n",
			t.ID,
			cmp.Or(string(t.Origin), "-"),
			cmp.Or(t.Agent, "-"),
			string(t.State),
			cmp.Or(t.ChildSessionID, "-"),
			escapeMarkdownTableCell(cmp.Or(detail, "-")),
		)
	}
	b.WriteByte('\n')
}

func writeSummaryErrorsSection(
	b *strings.Builder,
	timeline []diagnosticTimelineEntry,
	plumeLog string,
	crashLog string,
) {
	var errEvents []diagnosticTimelineEntry
	for _, ev := range timeline {
		st := strings.ToLower(strings.TrimSpace(ev.Status))
		if st == "error" || st == "interrupted" || ev.Source == "retry" {
			errEvents = append(errEvents, ev)
		}
	}
	if len(errEvents) > 0 {
		b.WriteString("## 轨迹异常与重试摘录\n\n")
		start := max(0, len(errEvents)-20)
		for _, ev := range errEvents[start:] {
			ts := time.UnixMilli(ev.At).UTC().Format("15:04:05")
			detail := singleLineExcerpt(cmp.Or(ev.Detail, ev.Summary), 160)
			fmt.Fprintf(b, "- `%s` [%s/`%s`] `%s` (%s): %s\n",
				ts, ev.SessionRole, ev.SessionID, ev.Source, cmp.Or(ev.Status, "-"), detail)
		}
		b.WriteByte('\n')
	}

	if crashLog != "" {
		b.WriteString("## 崩溃日志摘录（logs/crash.log）\n\n```\n")
		b.WriteString(tailLines(crashLog, 30))
		b.WriteString("\n```\n\n")
	}

	if logErrs := extractLogErrorLines(plumeLog, 25); len(logErrs) > 0 {
		b.WriteString("## 宿主日志异常摘录（logs/plume.log）\n\n```\n")
		b.WriteString(strings.Join(logErrs, "\n"))
		b.WriteString("\n```\n")
	}
}

func extractLogErrorLines(logText string, limit int) []string {
	if logText == "" || limit <= 0 {
		return nil
	}
	var matched []string
	for _, line := range strings.Split(logText, "\n") {
		low := strings.ToLower(line)
		if strings.Contains(low, "error") || strings.Contains(low, "failed") ||
			strings.Contains(low, "panic") || strings.Contains(low, "fatal") ||
			strings.Contains(low, "timeout") {
			matched = append(matched, line)
		}
	}
	if len(matched) > limit {
		return matched[len(matched)-limit:]
	}
	return matched
}

func tailLines(text string, limit int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return strings.Join(lines, "\n")
}

func singleLineExcerpt(s string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(s), " ")
	runes := []rune(cleaned)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "..."
	}
	return cleaned
}

func escapeMarkdownTableCell(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}
