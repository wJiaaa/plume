// rounds.go 直接复用 delivery.GroupTasksByRound 提供回合任务分组视图投影、独立耗时进度统计、
// 多轮自动展板状态机及任务工具名/角色名规范化辅助（零 GUI、零互斥锁）。
package collabdata

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"plume/internal/core/agent/delivery"
)

// RoundWindow 复用宿主任务账本的对话回合窗口定义（索引、工具调用集合与毫秒起止时间）。
type RoundWindow = delivery.TaskRoundWindow

// GroupStats 描述单回合任务子集的计数、独立耗时与进度比例。
type GroupStats struct {
	Active   int
	Running  int
	Queued   int
	Done     int
	Failed   int
	Stopped  int
	Waiting  int
	Elapsed  string
	Progress float32
}

// RoundTaskGroup 表示单个对话回合的协作任务视图分组投影（由 delivery.GroupTasksByRound 派生）。
type RoundTaskGroup struct {
	RoundIdx int            // 回合序号；< 0 表示未提供回合窗口时的尾区聚合
	GroupKey string         // 稳定分组键（如 "r0"；未分组为空串）
	TaskIDs  []string       // 归属本回合的任务 ID 列表（保序）
	Tasks    []TaskSnapshot // 归属本回合的任务快照列表（保序）
	Stats    GroupStats     // 本回合独立统计、耗时与进度（绝不跨回合混算）
}

// Equal 按值精确比较两个回合任务分组投影。
func (g RoundTaskGroup) Equal(o RoundTaskGroup) bool {
	return g.RoundIdx == o.RoundIdx &&
		g.GroupKey == o.GroupKey &&
		g.Stats == o.Stats &&
		slices.Equal(g.TaskIDs, o.TaskIDs) &&
		slices.EqualFunc(g.Tasks, o.Tasks, TaskSnapshot.Equal)
}

var taskIDInTextPattern = regexp.MustCompile(`\b(?:sa|task)-[A-Za-z0-9_-]+\b`)

// GroupTasksByRound 直接委托 delivery.GroupTasksByRound 将任务快照按三层规则归属到各对话回合。
func GroupTasksByRound(tasks []TaskSnapshot, rounds []RoundWindow) []RoundTaskGroup {
	return ProjectRoundGroups(tasks, rounds, time.Time{})
}

// ProjectRoundGroups 直接委托 delivery.GroupTasksByRound 分组并计算每个回合独立的任务快照切片与耗时进度。
func ProjectRoundGroups(tasks []TaskSnapshot, rounds []RoundWindow, now time.Time) []RoundTaskGroup {
	if len(tasks) == 0 {
		return nil
	}
	records := make([]delivery.TaskRecord, len(tasks))
	byID := make(map[string]TaskSnapshot, len(tasks))
	for i, t := range tasks {
		records[i] = t.ToRecord()
		byID[t.ID] = t
	}

	rawGroups := delivery.GroupTasksByRound(records, rounds)
	if len(rawGroups) == 0 {
		return nil
	}
	out := make([]RoundTaskGroup, 0, len(rawGroups))
	for _, rg := range rawGroups {
		groupTasks := make([]TaskSnapshot, 0, len(rg.TaskIDs))
		for _, id := range rg.TaskIDs {
			if snap, ok := byID[id]; ok {
				groupTasks = append(groupTasks, snap)
			}
		}
		out = append(out, RoundTaskGroup{
			RoundIdx: rg.RoundIdx,
			GroupKey: rg.GroupKey,
			TaskIDs:  slices.Clone(rg.TaskIDs),
			Tasks:    groupTasks,
			Stats:    ComputeGroupStats(groupTasks, now),
		})
	}
	return out
}

// FilterTasksByIDs 按任务 ID 集合保序过滤任务快照。
// 当 roundScoped 为 true 且 allowed 为空时返回 nil，防止空回合退化为整会话任务列表。
func FilterTasksByIDs(tasks []TaskSnapshot, allowed []string, roundScoped bool) []TaskSnapshot {
	if len(tasks) == 0 {
		return nil
	}
	if len(allowed) == 0 {
		if roundScoped {
			return nil
		}
		return tasks
	}
	set := make(map[string]struct{}, len(allowed))
	for _, id := range allowed {
		set[id] = struct{}{}
	}
	out := make([]TaskSnapshot, 0, len(allowed))
	for _, t := range tasks {
		if _, ok := set[t.ID]; ok {
			out = append(out, t)
		}
	}
	return out
}

// ComputeGroupStats 计算单个任务子集的独立状态计数、耗时文案与进度比例，绝不跨回合混算耗时。
func ComputeGroupStats(tasks []TaskSnapshot, now time.Time) GroupStats {
	if len(tasks) == 0 {
		return GroupStats{}
	}
	var st GroupStats
	var minStartMs, maxEndMs int64
	for _, t := range tasks {
		accumulateGroupTask(&st, t, &minStartMs, &maxEndMs)
	}
	st.Elapsed = computeGroupElapsed(st.Running, minStartMs, maxEndMs, now)
	st.Progress = computeGroupProgress(st, len(tasks))
	return st
}

func accumulateGroupTask(st *GroupStats, t TaskSnapshot, minStartMs, maxEndMs *int64) {
	switch t.State {
	case TaskRunning:
		st.Running++
		st.Active++
	case TaskQueued:
		st.Queued++
		st.Active++
	case TaskDone:
		st.Done++
	case TaskFailed:
		st.Failed++
	default:
		st.Stopped++
	}
	if t.WaitingApproval {
		st.Waiting++
	}
	startMs := t.StartedAt
	if startMs <= 0 {
		startMs = t.CreatedAt
	}
	if startMs > 0 && (*minStartMs == 0 || startMs < *minStartMs) {
		*minStartMs = startMs
	}
	if t.FinishedAt > *maxEndMs {
		*maxEndMs = t.FinishedAt
	}
}

func computeGroupElapsed(running int, minStartMs, maxEndMs int64, now time.Time) string {
	if minStartMs <= 0 {
		return ""
	}
	if running > 0 {
		if now.IsZero() {
			return ""
		}
		return FormatElapsed(now.Sub(time.UnixMilli(minStartMs)))
	}
	if maxEndMs < minStartMs {
		return ""
	}
	return FormatElapsed(time.UnixMilli(maxEndMs).Sub(time.UnixMilli(minStartMs)))
}

func computeGroupProgress(st GroupStats, total int) float32 {
	if total <= 0 {
		return 0
	}
	progress := float32(st.Done+st.Stopped) / float32(total)
	if st.Running > 0 && progress < 0.94 {
		return min(float32(0.94), progress+0.35*float32(st.Running)/float32(total))
	}
	if st.Running == 0 && st.Queued == 0 && st.Failed == 0 && st.Done > 0 {
		return 1
	}
	return progress
}

// FormatElapsed 将运行时长格式化为紧凑等宽文本（如 15s、4m、4m 31s、1h 05m）。
func FormatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	mins, remSecs := secs/60, secs%60
	if mins < 60 {
		if remSecs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, remSecs)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}

// AutoOpenTracker 管理多轮子智能体任务的自动展板状态机（仅在 UI 主线程使用，零锁）。
// 仅当会话内活跃任务总数由 0 跃迁至 >0 且未被用户手动关闭时返回 true；
// 存在历史已完成回合时刷新必须以整会话活跃数评估，绝不误清手动关闭标记。
type AutoOpenTracker struct {
	observed     map[string]bool
	lastActive   map[string]int
	manualClosed map[string]bool
}

// NewAutoOpenTracker 创建独立的多轮自动展板状态机实例。
func NewAutoOpenTracker() *AutoOpenTracker {
	return &AutoOpenTracker{
		observed:     make(map[string]bool),
		lastActive:   make(map[string]int),
		manualClosed: make(map[string]bool),
	}
}

// ObserveBaseline 无副作用记录会话首次观测到的活跃基线，避免切入已有任务的会话时抢开面板。
func (tr *AutoOpenTracker) ObserveBaseline(parentID string, sessionTasks []TaskSnapshot) {
	pid := strings.TrimSpace(parentID)
	if tr == nil || pid == "" || tr.observed[pid] {
		return
	}
	tr.observed[pid] = true
	tr.lastActive[pid] = countActiveTasks(sessionTasks)
}

// MarkManualClosed 记录用户在当前活跃波次中手动关闭了面板。
func (tr *AutoOpenTracker) MarkManualClosed(parentID string) {
	if pid := strings.TrimSpace(parentID); tr != nil && pid != "" {
		tr.manualClosed[pid] = true
	}
}

// IsManualClosed 报告目标父会话当前是否处于用户手动关闭保护态。
func (tr *AutoOpenTracker) IsManualClosed(parentID string) bool {
	return tr != nil && tr.manualClosed[strings.TrimSpace(parentID)]
}

// ForgetSession 清理已删除会话的状态记录。
func (tr *AutoOpenTracker) ForgetSession(parentID string) {
	if pid := strings.TrimSpace(parentID); tr != nil && pid != "" {
		delete(tr.observed, pid)
		delete(tr.lastActive, pid)
		delete(tr.manualClosed, pid)
	}
}

// Evaluate 根据整会话最新任务列表判定本次刷新是否应自动打开面板，返回应聚焦的首个活跃任务 ID。
func (tr *AutoOpenTracker) Evaluate(parentID string, sessionTasks []TaskSnapshot) (bool, string) {
	pid := strings.TrimSpace(parentID)
	if tr == nil || pid == "" {
		return false, ""
	}
	cur := countActiveTasks(sessionTasks)
	if !tr.observed[pid] {
		tr.observed[pid] = true
		tr.lastActive[pid] = cur
		return false, ""
	}
	prev := tr.lastActive[pid]
	tr.lastActive[pid] = cur
	if cur == 0 {
		// 仅整会话全部活跃任务归零时复位手动关闭保护，使后续新一波 0→>0 恢复自动展板。
		delete(tr.manualClosed, pid)
		return false, ""
	}
	if prev == 0 && cur > 0 && !tr.manualClosed[pid] {
		for _, t := range sessionTasks {
			if t.State.IsActive() {
				return true, t.ID
			}
		}
	}
	return false, ""
}

func countActiveTasks(tasks []TaskSnapshot) int {
	n := 0
	for _, t := range tasks {
		if t.State.IsActive() {
			n++
		}
	}
	return n
}

// MatchesTaskCardTool 判断工具名是否归属子智能体任务卡（含原生 task 与外部引擎 subagent/Agent）。
func MatchesTaskCardTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	// 因为存量 sessions.db 历史会话已落盘（及读入归一）tool_use 名称 "plume.subagents/task"，所以此处保留该历史值匹配。
	case "task", "plume.subagents/task", "subagent", "Agent":
		return true
	default:
		return false
	}
}

// IsNativeSubagentTool 报告工具名是否为外部执行引擎原生子智能体工具。
func IsNativeSubagentTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "subagent", "Agent":
		return true
	default:
		return false
	}
}

// ExtractTaskIDFromResult 从无结构化详情的文本输出中提取 sa-* / task-* 任务标识。
func ExtractTaskIDFromResult(result string) string {
	return taskIDInTextPattern.FindString(strings.TrimSpace(result))
}

// NormalizeAgentName 去除前导 @ 并小写化角色名；空值回退为 "general"。
func NormalizeAgentName(raw string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if trimmed == "" {
		return "general"
	}
	return strings.ToLower(trimmed)
}

// HumanizeProviderSlug 将小写连字符/下划线引擎标识转为可读展示名称（已含大写或空格时保持原样）。
func HumanizeProviderSlug(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, r := range trimmed {
		if unicode.IsUpper(r) || unicode.IsSpace(r) {
			return trimmed
		}
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '-' || r == '_' || r == '/'
	})
	if len(parts) == 0 {
		return trimmed
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if runes := []rune(part); len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			out = append(out, string(runes))
		}
	}
	return strings.Join(out, " ")
}
