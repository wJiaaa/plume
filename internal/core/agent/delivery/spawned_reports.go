// spawned_reports.go 管理派生会话回传报告的格式化、唤醒判定、未归子任务 Linger 补交与兄弟聚批等待状态查询。
// 核心入口：FormatReport、ShouldWakeOrigin、FormatApprovalTail、SpawnedReportTracker。
package delivery

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// ReportMaxChars 派生会话汇报正文截取上限（按 Unicode 字符数计）。
	ReportMaxChars = 400
	// ReportSettleDelay 兄弟汇报齐备后等待稳定再合批投递的防抖延迟。
	ReportSettleDelay = 1 * time.Second
	// SpawnedWaitMax 等待同源兄弟会话完成汇报的最长上限，超时后不再继续阻塞已就绪报告。
	SpawnedWaitMax = 60 * time.Second
)

// FormatReport 截取正文前 ReportMaxChars（400）个 Unicode 字符并包入 <session-report> 标签。
func FormatReport(title, body string) string {
	cleanTitle := sanitizeReportAttr(title)
	cleanBody := truncateRunes(strings.TrimSpace(body), ReportMaxChars)
	if cleanTitle != "" {
		return fmt.Sprintf("<session-report title=%q>\n%s\n</session-report>", cleanTitle, cleanBody)
	}
	return fmt.Sprintf("<session-report>\n%s\n</session-report>", cleanBody)
}

// ShouldWakeOrigin 判定派生会话结束本轮后是否应唤醒来源会话：
// 仅当 stopReason == "done" 且（为 CauseLaunch 首轮 或 本轮读过来自来源会话的来信）时返回 true。
func ShouldWakeOrigin(cause TurnCause, peerReadOrigin bool, stopReason string) bool {
	if strings.TrimSpace(stopReason) != "done" {
		return false
	}
	return cause.By == CauseLaunch || peerReadOrigin
}

// FormatApprovalTail 为仍卡在人工审批中的同源兄弟会话生成点名尾注；无卡审批项时返回空串。
func FormatApprovalTail(waitingLabels []string) string {
	seen := make(map[string]bool, len(waitingLabels))
	clean := make([]string, 0, len(waitingLabels))
	for _, raw := range waitingLabels {
		label := strings.TrimSpace(raw)
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		clean = append(clean, label)
	}
	if len(clean) == 0 {
		return ""
	}
	return fmt.Sprintf("[Note: sibling session(s) still waiting for approval: %s.]", strings.Join(clean, ", "))
}

// LingeringReport 表示因本轮结束仍有后台子任务未归而暂挂、等待会话空闲后静默补交（Wake 恒为 false）的报告。
type LingeringReport struct {
	OriginID  string
	SpawnedID string
	Title     string
	Body      string
	Wake      bool
	QueuedAt  time.Time
}

// SiblingInfo 描述同一个来源会话下处于活跃 reportBack 集合中的单个兄弟会话状态。
type SiblingInfo struct {
	SessionID       string
	Label           string
	WaitingApproval bool
	StartedAt       time.Time
}

// SiblingWaitStatus 汇总某来源会话下兄弟聚批等待的实时状态与卡审批点名尾注。
type SiblingWaitStatus struct {
	OriginID        string
	Active          []SiblingInfo
	WaitingApproval []SiblingInfo
	ShouldWait      bool
	TimedOut        bool
	ApprovalTail    string
}

type originSiblingGroup struct {
	order          []string
	siblings       map[string]*SiblingInfo
	batchWaitSince time.Time
}

// SpawnedReportTracker 线程安全地追踪派生会话 Linger 补交报告与同源兄弟 reportBack 聚批等待集合。
type SpawnedReportTracker struct {
	mu      sync.RWMutex
	clock   func() time.Time
	lingers map[string]LingeringReport
	origins map[string]*originSiblingGroup
	byChild map[string]string // spawnedID -> originID
}

// NewSpawnedReportTracker 创建新的派生会话汇报追踪器。
func NewSpawnedReportTracker() *SpawnedReportTracker {
	return &SpawnedReportTracker{
		clock:   time.Now,
		lingers: map[string]LingeringReport{},
		origins: map[string]*originSiblingGroup{},
		byChild: map[string]string{},
	}
}

// SetClock 注入自定义时钟（用于确定性测试 SpawnedWaitMax 超时逻辑，无需 time.Sleep）。
func (t *SpawnedReportTracker) SetClock(fn func() time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if fn == nil {
		t.clock = time.Now
	} else {
		t.clock = fn
	}
	t.mu.Unlock()
}

func (t *SpawnedReportTracker) nowLocked() time.Time {
	if t.clock != nil {
		return t.clock()
	}
	return time.Now()
}

// FormatReport 截取正文前 400 Unicode 字符并包入 <session-report>。
func (t *SpawnedReportTracker) FormatReport(title, body string) string {
	return FormatReport(title, body)
}

// ShouldWakeOrigin 校验唤醒来源会话的条件。
func (t *SpawnedReportTracker) ShouldWakeOrigin(cause TurnCause, peerReadOrigin bool, stopReason string) bool {
	return ShouldWakeOrigin(cause, peerReadOrigin, stopReason)
}

// FormatApprovalTail 为卡审批兄弟生成点名尾注。
func (t *SpawnedReportTracker) FormatApprovalTail(waitingLabels []string) string {
	return FormatApprovalTail(waitingLabels)
}

// Linger 暂挂一条派生会话报告（用于本轮结束时仍有后台子任务未归），强制设置 Wake=false 以便空闲补交时不唤醒。
func (t *SpawnedReportTracker) Linger(report LingeringReport) LingeringReport {
	if t == nil || strings.TrimSpace(report.SpawnedID) == "" {
		return LingeringReport{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	report.Wake = false
	if report.QueuedAt.IsZero() {
		report.QueuedAt = t.nowLocked()
	}
	t.lingers[report.SpawnedID] = report
	return report
}

// UpdateLinger 在空闲补交触发前刷新已暂挂报告的标题与正文，并始终维持 Wake=false。
func (t *SpawnedReportTracker) UpdateLinger(spawnedID, title, body string) bool {
	if t == nil || spawnedID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rep, ok := t.lingers[spawnedID]
	if !ok {
		return false
	}
	if title != "" {
		rep.Title = title
	}
	rep.Body = body
	rep.Wake = false
	t.lingers[spawnedID] = rep
	return true
}

// HasLinger 报告指定派生会话当前是否存在待补交的 Linger 报告。
func (t *SpawnedReportTracker) HasLinger(spawnedID string) bool {
	if t == nil || spawnedID == "" {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	_, ok := t.lingers[spawnedID]
	return ok
}

// TakeLinger 取出并清除指定派生会话的暂挂报告（Wake 恒为 false）。
func (t *SpawnedReportTracker) TakeLinger(spawnedID string) (LingeringReport, bool) {
	if t == nil || spawnedID == "" {
		return LingeringReport{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	rep, ok := t.lingers[spawnedID]
	if !ok {
		return LingeringReport{}, false
	}
	delete(t.lingers, spawnedID)
	rep.Wake = false
	return rep, true
}

// CancelLinger 取消并丢弃指定派生会话的暂挂报告。
func (t *SpawnedReportTracker) CancelLinger(spawnedID string) bool {
	_, ok := t.TakeLinger(spawnedID)
	return ok
}

// LingerUntilIdle 将暂挂报告登记到追踪器，并绑定到投递总线的 OnIdle 钩子；
// 当派生会话回归空闲时自动取出并以 Wake=false 触发 deliver 补交。
func (t *SpawnedReportTracker) LingerUntilIdle(bus *Bus, report LingeringReport, deliver func(LingeringReport)) {
	if t == nil || strings.TrimSpace(report.SpawnedID) == "" {
		return
	}
	saved := t.Linger(report)
	if bus == nil {
		return
	}
	sid := saved.SpawnedID
	bus.OnIdle(sid, func() {
		if rep, ok := t.TakeLinger(sid); ok && deliver != nil {
			deliver(rep)
		}
	})
}

// RegisterSibling 登记一个活跃的 reportBack 兄弟会话归属于指定来源会话。
func (t *SpawnedReportTracker) RegisterSibling(originID, spawnedID, label string) {
	if t == nil || originID == "" || spawnedID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if prevOrigin, exists := t.byChild[spawnedID]; exists && prevOrigin != originID {
		t.removeSiblingLocked(prevOrigin, spawnedID)
	}
	grp := t.origins[originID]
	if grp == nil {
		grp = &originSiblingGroup{siblings: map[string]*SiblingInfo{}}
		t.origins[originID] = grp
	}
	if _, exists := grp.siblings[spawnedID]; !exists {
		grp.order = append(grp.order, spawnedID)
	}
	if strings.TrimSpace(label) == "" {
		label = spawnedID
	}
	grp.siblings[spawnedID] = &SiblingInfo{
		SessionID: spawnedID,
		Label:     strings.TrimSpace(label),
		StartedAt: t.nowLocked(),
	}
	t.byChild[spawnedID] = originID
}

// SetSiblingWaitingApproval 标记指定兄弟会话是否正卡在人工审批中（卡审批兄弟不阻塞其他兄弟的汇报交付，而是追加尾注）。
func (t *SpawnedReportTracker) SetSiblingWaitingApproval(spawnedID string, waiting bool) bool {
	if t == nil || spawnedID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	originID, ok := t.byChild[spawnedID]
	if !ok || t.origins[originID] == nil || t.origins[originID].siblings[spawnedID] == nil {
		return false
	}
	t.origins[originID].siblings[spawnedID].WaitingApproval = waiting
	return true
}

// MarkSiblingFinished 将已完成/失败/取消的兄弟会话移出活跃 reportBack 集合；
// 若同源下仍有其他运行中的兄弟，记录首次聚批等待起点以计算 SpawnedWaitMax 超时。
func (t *SpawnedReportTracker) MarkSiblingFinished(spawnedID string) SiblingWaitStatus {
	if t == nil || spawnedID == "" {
		return SiblingWaitStatus{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	originID, ok := t.byChild[spawnedID]
	if !ok {
		return SiblingWaitStatus{}
	}
	t.removeSiblingLocked(originID, spawnedID)
	grp := t.origins[originID]
	if grp != nil && grp.batchWaitSince.IsZero() && len(grp.siblings) > 0 {
		grp.batchWaitSince = t.nowLocked()
	}
	return t.siblingStatusLocked(originID)
}

// SiblingWaitState 查询指定来源会话当前的兄弟聚批等待状态及卡审批兄弟点名尾注。
func (t *SpawnedReportTracker) SiblingWaitState(originID string) SiblingWaitStatus {
	if t == nil || originID == "" {
		return SiblingWaitStatus{}
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.siblingStatusLocked(originID)
}

func (t *SpawnedReportTracker) siblingStatusLocked(originID string) SiblingWaitStatus {
	st := SiblingWaitStatus{OriginID: originID}
	grp := t.origins[originID]
	if grp == nil || len(grp.siblings) == 0 {
		return st
	}
	var waitingLabels []string
	for _, id := range grp.order {
		info := grp.siblings[id]
		if info == nil {
			continue
		}
		if info.WaitingApproval {
			st.WaitingApproval = append(st.WaitingApproval, *info)
			waitingLabels = append(waitingLabels, info.Label)
		} else {
			st.Active = append(st.Active, *info)
		}
	}
	st.ApprovalTail = FormatApprovalTail(waitingLabels)
	if !grp.batchWaitSince.IsZero() && t.nowLocked().Sub(grp.batchWaitSince) >= SpawnedWaitMax {
		st.TimedOut = true
	}
	// 仅当存在未被审批阻塞的活跃兄弟且未超过 SpawnedWaitMax 时继续等待聚批。
	st.ShouldWait = len(st.Active) > 0 && !st.TimedOut
	return st
}

func (t *SpawnedReportTracker) removeSiblingLocked(originID, spawnedID string) {
	delete(t.byChild, spawnedID)
	grp := t.origins[originID]
	if grp == nil {
		return
	}
	delete(grp.siblings, spawnedID)
	for i, id := range grp.order {
		if id == spawnedID {
			grp.order = append(grp.order[:i], grp.order[i+1:]...)
			break
		}
	}
	if len(grp.siblings) == 0 {
		delete(t.origins, originID)
	}
}

// ForgetSession 清理指定会话作为来源会话或派生会话的全部 Linger 与兄弟集合记录。
func (t *SpawnedReportTracker) ForgetSession(sessionID string) {
	if t == nil || sessionID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.lingers, sessionID)
	for spawnedID, rep := range t.lingers {
		if rep.OriginID == sessionID {
			delete(t.lingers, spawnedID)
		}
	}
	if originID, ok := t.byChild[sessionID]; ok {
		t.removeSiblingLocked(originID, sessionID)
	}
	if grp := t.origins[sessionID]; grp != nil {
		for childID := range grp.siblings {
			delete(t.byChild, childID)
		}
		delete(t.origins, sessionID)
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	if runes := []rune(s); len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return s
}

func sanitizeReportAttr(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
