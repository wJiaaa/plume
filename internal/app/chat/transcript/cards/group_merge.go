// group_merge.go 实现连续同 job_id bash_output 折叠、后台命令送达并入工作组、后台阻塞任务检测与未完成待办计数。
package cards

import (
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/app/state"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
)

const bgDeliveredHeader = "[Background delivery — automated notification from a finished background task or subagent, not a direct user message.]"

// IsBackgroundCommandDelivery 报告消息是否仅为后台命令结束通知（不含人工正文、附件、同侪信或子 Agent 汇报）。
func IsBackgroundCommandDelivery(m *state.ChatMessage) bool {
	if m == nil || !m.Mine || m.Peer != nil || len(m.Images) > 0 || len(m.FileRefs) > 0 {
		return false
	}
	if m.Delivery != nil {
		k := strings.ToLower(strings.TrimSpace(m.Delivery.Kind))
		return k == "bg_job" || k == "background_job" || k == "background_command" || k == "bgjob" || k == "command"
	}
	raw := strings.TrimSpace(m.Text)
	if raw == "" || !strings.Contains(raw, "<background_job ") {
		return false
	}
	return isOnlyBackgroundJobBlocks(raw)
}

func isOnlyBackgroundJobBlocks(raw string) bool {
	rest := strings.TrimSpace(raw)
	if strings.HasPrefix(rest, bgDeliveredHeader) {
		rest = strings.TrimSpace(strings.TrimPrefix(rest, bgDeliveredHeader))
	}
	count := 0
	for rest != "" {
		if strings.HasPrefix(rest, "- ") {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, "- "))
		}
		if !strings.HasPrefix(rest, "<background_job ") {
			return false
		}
		endIdx := strings.Index(rest, "</background_job>")
		if endIdx < 0 {
			return false
		}
		count++
		rest = strings.TrimSpace(rest[endIdx+len("</background_job>"):])
	}
	return count > 0
}

// CountBackgroundCommandDeliveries 统计单条后台命令送达消息包含的已结束后台命令数量。
func CountBackgroundCommandDeliveries(m *state.ChatMessage) int {
	if m == nil {
		return 0
	}
	if n := strings.Count(m.Text, "<background_job "); n > 0 {
		return n
	}
	if IsBackgroundCommandDelivery(m) {
		return 1
	}
	return 0
}

// BuildBackgroundDeliveryToolCall 将一条或多条连续后台命令送达消息合并为一条可挂入工作组的工具条目。
func BuildBackgroundDeliveryToolCall(msgs []*state.ChatMessage) *state.ToolCallEntry {
	if len(msgs) == 0 {
		return nil
	}
	total, lastStatus := 0, ""
	var commands, bodies []string
	for _, m := range msgs {
		total += CountBackgroundCommandDeliveries(m)
		if m.Delivery != nil && strings.TrimSpace(m.Delivery.Summary) != "" {
			commands = append(commands, strings.TrimSpace(m.Delivery.Summary))
		}
		for _, blk := range parseBackgroundJobBlocks(m.Text) {
			if blk.command != "" {
				commands = append(commands, blk.command)
			}
			if blk.status != "" {
				lastStatus = blk.status
			}
		}
		if txt := strings.TrimSpace(m.Text); txt != "" {
			bodies = append(bodies, txt)
		}
	}
	if total <= 0 {
		total = len(msgs)
	}
	summary := "后台命令结束"
	if total > 1 {
		summary = fmt.Sprintf("%d 个后台命令结束", total)
	} else if len(commands) == 1 && commands[0] != "" {
		summary = fmt.Sprintf("后台命令「%s」结束", truncateOneLine(commands[0], 42))
	}
	det, _ := json.Marshal(map[string]any{
		"kind":     "bg_delivery",
		"count":    total,
		"commands": commands,
		"status":   lastStatus,
	})
	return &state.ToolCallEntry{
		Id:      fmt.Sprintf("bgdeliv-%d-%d", msgs[0].Id, total),
		Name:    "bg_delivery",
		Summary: summary,
		Result:  strings.Join(bodies, "\n\n"),
		Details: det,
		Done:    true,
	}
}

type bgJobBlockInfo struct {
	id      string
	command string
	status  string
}

func parseBackgroundJobBlocks(text string) []bgJobBlockInfo {
	var out []bgJobBlockInfo
	rem := text
	for {
		start := strings.Index(rem, "<background_job ")
		if start < 0 {
			break
		}
		rem = rem[start+len("<background_job "):]
		gt := strings.IndexByte(rem, '>')
		if gt < 0 {
			break
		}
		attrs := rem[:gt]
		out = append(out, bgJobBlockInfo{
			id:      extractAttrValue(attrs, "id"),
			command: extractAttrValue(attrs, "command"),
			status:  extractAttrValue(attrs, "status"),
		})
		rem = rem[gt+1:]
	}
	return out
}

func extractAttrValue(attrs, key string) string {
	needle := key + `="`
	idx := strings.Index(attrs, needle)
	if idx < 0 {
		return ""
	}
	rest := attrs[idx+len(needle):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// CollectJobDescriptions 从会话消息中收集各后台任务 ID 对应的人类可读说明（优先 description，其次命令首行）。
func CollectJobDescriptions(messages []*state.ChatMessage) map[string]string {
	descs := map[string]string{}
	for _, m := range messages {
		if m == nil || m.Mine {
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc == nil {
				continue
			}
			if tc.Name != "bash" && tc.Name != "monitor" && tc.Name != "bash_output" {
				continue
			}
			jobID := extractJobIDFromToolCall(tc)
			if jobID == "" {
				continue
			}
			desc := extractJobDescFromToolCall(tc)
			if desc != "" && (descs[jobID] == "" || tc.Name != "bash_output") {
				descs[jobID] = desc
			}
		}
	}
	return descs
}

// MergeConsecutiveBashOutputs 将同一工作组内连续查看同一 job_id 的 bash_output 折叠为单条「查看『说明』的输出（N 次）」。
func MergeConsecutiveBashOutputs(members []state.ToolGroupMember, jobDescs map[string]string) []state.ToolGroupMember {
	if len(members) < 2 {
		return members
	}
	out := make([]state.ToolGroupMember, 0, len(members))
	for i := 0; i < len(members); {
		cur := members[i]
		if cur.Call == nil || cur.Call.Name != "bash_output" || isBashOutputKill(cur.Call) {
			out = append(out, cur)
			i++
			continue
		}
		jobID := extractJobIDFromToolCall(cur.Call)
		if jobID == "" {
			out = append(out, cur)
			i++
			continue
		}
		j := i + 1
		for j < len(members) &&
			members[j].Call != nil &&
			members[j].Call.Name == "bash_output" &&
			!isBashOutputKill(members[j].Call) &&
			extractJobIDFromToolCall(members[j].Call) == jobID {
			j++
		}
		count := j - i
		if count == 1 {
			out = append(out, cur)
			i = j
			continue
		}
		last := members[j-1].Call
		merged := *last
		var totalDur int64
		for k := i; k < j; k++ {
			totalDur += members[k].Call.DurationMs
		}
		merged.DurationMs = totalDur
		desc := jobDescs[jobID]
		if desc == "" {
			desc = extractJobDescFromToolCall(last)
		}
		if desc == "" {
			desc = jobID
		}
		merged.Summary = fmt.Sprintf("查看「%s」的输出（%d 次）", truncateOneLine(desc, 40), count)
		merged.Details = mergeBashOutputDetails(last.Details, jobID, desc, count)
		out = append(out, state.ToolGroupMember{Call: &merged})
		i = j
	}
	return out
}

func extractJobIDFromToolCall(tc *state.ToolCallEntry) string {
	if tc == nil {
		return ""
	}
	for _, raw := range []json.RawMessage{tc.Details, tc.EffectiveInput()} {
		if len(raw) == 0 {
			continue
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		for _, k := range []string{"job_id", "jobId", "id"} {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func extractJobDescFromToolCall(tc *state.ToolCallEntry) string {
	if tc == nil {
		return ""
	}
	args := tc.EnsureParsedArgs()
	if d := strings.TrimSpace(args.Description); d != "" {
		return d
	}
	if cmd := strings.TrimSpace(args.Command); cmd != "" {
		return truncateOneLine(cmd, 48)
	}
	if len(tc.Details) > 0 {
		var m map[string]any
		if json.Unmarshal(tc.Details, &m) == nil {
			for _, k := range []string{"description", "command"} {
				if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
					return truncateOneLine(strings.TrimSpace(s), 48)
				}
			}
		}
	}
	return ""
}

func isBashOutputKill(tc *state.ToolCallEntry) bool {
	if tc == nil {
		return false
	}
	raw := tc.EffectiveInput()
	if len(raw) == 0 {
		return false
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	if b, ok := m["kill"].(bool); ok {
		return b
	}
	return false
}

func mergeBashOutputDetails(orig json.RawMessage, jobID, desc string, count int) json.RawMessage {
	m := map[string]any{}
	if len(orig) > 0 {
		_ = json.Unmarshal(orig, &m)
	}
	m["kind"] = "bash_output"
	m["jobId"] = jobID
	m["jobDescription"] = desc
	m["mergedCount"] = count
	raw, _ := json.Marshal(m)
	return raw
}

func truncateOneLine(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if nl := strings.IndexAny(s, "\r\n"); nl >= 0 {
		s = strings.TrimSpace(s[:nl])
	}
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

// HasBlockingBackgroundWork 报告指定会话是否存在未返回的子 Agent 或运行中的一次性后台命令
// （显式排除开发服务器 Standing/Advertised、monitor 与 schedule_wakeup）。
func HasBlockingBackgroundWork(a *state.App, sid string) bool {
	cleanID := strings.TrimSpace(sid)
	if a == nil || cleanID == "" {
		return false
	}
	if a.RT != nil && a.RT.ChildTasks != nil {
		if cnt, _ := a.RT.ChildTasks.PendingSummary(cleanID); cnt > 0 {
			return true
		}
	}
	if a.RT != nil && a.RT.Waiters != nil {
		if cnt, _ := a.RT.Waiters.PendingSummary(cleanID); cnt > 0 {
			return true
		}
	}
	for _, s := range a.Sessions {
		if s.ParentSessionID == cleanID && isSubagentSummary(s) && a.IsRunning(s.ID) {
			return true
		}
	}
	if a.RT != nil && a.RT.BgJobs != nil {
		for _, job := range a.RT.BgJobs.List(cleanID) {
			if job.FinishedAt != nil {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(string(job.Status)))
			if st != "running" && st != "stopping" {
				continue
			}
			if job.Standing || strings.EqualFold(strings.TrimSpace(string(job.Kind)), "monitor") || len(job.Advertised) > 0 {
				continue
			}
			if strings.Contains(strings.ToLower(job.Command), "schedule_wakeup") {
				continue
			}
			return true
		}
	}
	return false
}

func isSubagentSummary(s session.Summary) bool {
	return strings.TrimSpace(s.Owner) == "plume.subagents"
}

// CountIncompleteTodos 返回会话最新待办清单中尚未完结（非 completed/skipped）的条目数。
func CountIncompleteTodos(view *state.SessionView) (n int) {
	for _, it := range ExtractSessionTodos(view) {
		if !workflow.IsTodoSettled(it.Status) {
			n++
		}
	}
	return n
}

// HasRightDockedPlan 报告指定会话是否存在适合落位在宽屏右侧独立栏（环境卡片正下方）的执行/暂停态计划或待办。
// 草案审核态（Draft/Reviewing）、用户显式选择会话末尾嵌入态及已全部完成的计划不进入右侧独立栏。
func HasRightDockedPlan(a *state.App, view *state.SessionView, sid string) bool {
	if a == nil || view == nil || ShouldEmbedPlanInTranscript(a, view, sid) {
		return false
	}
	if HasActiveUnifiedPlan(a, view, sid) {
		if plans := a.AgentRuntime.Workflow.Plans; plans != nil {
			if isUnifiedPlanDone(plans.Get(planSessionKey(view, sid))) {
				return false
			}
		}
		return true
	}
	return workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// HasDockedComposerPlan 报告是否应在底部输入框正上方专属停靠区挂载执行/暂停/收起态统一计划卡片（完成后自动隐藏）。
// 当宽屏右侧独立栏已承接计划卡（RightPlanDocked）时自动让位，确保同屏严格仅展示 1 张计划卡。
func HasDockedComposerPlan(a *state.App, view *state.SessionView, sid string) bool {
	if a == nil || view == nil || !HasActiveUnifiedPlan(a, view, sid) || ShouldEmbedPlanInTranscript(a, view, sid) {
		return false
	}
	if envState := a.EnvCardStateFor(a.Overlays.RenderPane); envState != nil && envState.RightPlanDocked {
		return false
	}
	if plans := a.AgentRuntime.Workflow.Plans; plans != nil {
		if isUnifiedPlanDone(plans.Get(planSessionKey(view, sid))) {
			return false
		}
	}
	return true
}
