// jobs_state.go 定义右侧「后台任务」面板的共享状态、筛选视图、输出尾窗/完整日志抽屉缓存、强停二次确认与外部定位高亮。
package diagnostics

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/bgjobs"
)

// JobFilter 控制后台任务面板的任务筛选范围。
type JobFilter int

const (
	// JobFilterAll 同时展示运行中与已结束分组。
	JobFilterAll JobFilter = iota
	// JobFilterRunning 仅展示运行中任务。
	JobFilterRunning
	// JobFilterEnded 仅展示已结束任务。
	JobFilterEnded
)

// SubagentTaskState 表示子 Agent 在后台任务面板中的运行状态。
type SubagentTaskState string

const (
	// SubagentQueued 表示子 Agent 已入队等待调度。
	SubagentQueued SubagentTaskState = "queued"
	// SubagentRunning 表示子 Agent 正在执行中。
	SubagentRunning SubagentTaskState = "running"
	// SubagentDone 表示子 Agent 已正常完成。
	SubagentDone SubagentTaskState = "done"
	// SubagentFailed 表示子 Agent 执行失败退出。
	SubagentFailed SubagentTaskState = "failed"
	// SubagentStopped 表示子 Agent 已被主动停止。
	SubagentStopped SubagentTaskState = "stopped"
)

// SubagentItem 描述可选挂载到后台任务面板中的子 Agent 摘要卡片数据。
type SubagentItem struct {
	ID         string
	Title      string
	State      SubagentTaskState
	StartedAt  *time.Time
	FinishedAt *time.Time
}

// Active 报告该子 Agent 是否处于排队中或运行中。
func (s SubagentItem) Active() bool {
	return s.State == SubagentQueued || s.State == SubagentRunning
}

// JobOutputCache 缓存单条后台任务的 256KiB 尾窗预览读取结果。
type JobOutputCache struct {
	Text      string
	Truncated bool
	Error     string
	Loading   bool
	Loaded    bool
	Done      bool
	UpdatedAt time.Time
	Scroll    *ui.ScrollState

	// LastLine 是收起时标题下那一行最新输出；LastLineAt 是上次读它的时刻（最多每秒读一次）。换成新的一行要做换行动画时
	// LastLineSeq 加一，LastLineSwapAt 记下这次动画的时刻；来得比动画还快就只换字、不加一。
	LastLine       string
	LastLineAt     time.Time
	LastLineSeq    uint64
	LastLineSwapAt time.Time
}

// ForceKillConfirm 保存停止中后台任务再次触发强停前的二次确认上下文。
type ForceKillConfirm struct {
	JobID       string
	Command     string
	Description string
}

// JobsPanelState 维护右侧「后台任务」面板的完整瞬态 UI 状态与缓存。
type JobsPanelState struct {
	SessionID string
	Filter    JobFilter
	// Source 是汇总多个会话的任务时选中的来源键（成员或项目），空串看全部；换会话时清空。
	Source    string
	EndedOpen bool
	endedInit bool

	SelectedJobID string
	ExpandedJobs  map[string]bool
	Outputs       map[string]*JobOutputCache
	// TermOpen 记下用户在汇总的终端卡片上点出来的展开状态（按面板标签 ID）；没点过的跟默认走，见 TerminalExpanded。
	TermOpen map[int]bool

	FullLogDrawerOpen bool
	FullLogJobID      string
	FullLogCommand    string
	FullLogPath       string
	FullLogText       string
	FullLogTruncated  bool
	FullLogError      string
	FullLogLoading    bool
	FullLogScroll     *ui.ScrollState

	Endpoints          map[string][]bgjobs.ServiceEndpoint
	EndpointsSessionID string
	EndpointsLoaded    bool
	endpointsRev       *ui.Signal[uint64]
	DiscoveryError     string
	LastDiscoveredAt   time.Time

	BusyJobID        string
	ConfirmForceKill *ForceKillConfirm
	ActionError      string
	modalRev         *ui.Signal[uint64]

	LocateJobID    string
	HighlightJobID string
	HighlightUntil time.Time
	LocateMissing  string

	Scroll *ui.ScrollState
}

// EnsureInit 惰性初始化内部字典与默认折叠开关（已结束分组默认展开）。
func (s *JobsPanelState) EnsureInit() {
	if s == nil {
		return
	}
	if !s.endedInit {
		s.EndedOpen = true
		s.endedInit = true
	}
	if s.ExpandedJobs == nil {
		s.ExpandedJobs = map[string]bool{}
	}
	if s.Outputs == nil {
		s.Outputs = map[string]*JobOutputCache{}
	}
	if s.Endpoints == nil {
		s.Endpoints = map[string][]bgjobs.ServiceEndpoint{}
	}
	ensureScroll(&s.Scroll)
	ensureScroll(&s.FullLogScroll)
}

// ResetForSession 在切换会话时幂等清理失效的展开态、端口发现缓存、完整日志抽屉与强停确认框。
func (s *JobsPanelState) ResetForSession(sessionID string) {
	s.ResetForSessionDeferred(sessionID, nil)
}

// ResetForSessionDeferred 与 ResetForSession 语义相同；当在视图构建体内调用时由调用方显式传入 c.Post 延迟写信号防 OwnedWrites。
func (s *JobsPanelState) ResetForSessionDeferred(sessionID string, post func(func())) {
	if s == nil {
		return
	}
	s.EnsureInit()
	if s.SessionID == sessionID {
		return
	}
	s.SessionID = sessionID
	s.Source = ""
	s.SelectedJobID = ""
	s.ExpandedJobs = map[string]bool{}
	s.TermOpen = nil
	s.Outputs = map[string]*JobOutputCache{}
	hadModal := s.FullLogDrawerOpen || s.ConfirmForceKill != nil
	s.closeFullLogState()
	hadEndpoints := len(s.Endpoints) > 0
	s.Endpoints = map[string][]bgjobs.ServiceEndpoint{}
	s.EndpointsSessionID = ""
	s.EndpointsLoaded = false
	if hadEndpoints {
		if post != nil {
			post(s.bumpEndpointsRev)
		} else {
			s.bumpEndpointsRev()
		}
	}
	s.DiscoveryError = ""
	s.LastDiscoveredAt = time.Time{}
	s.BusyJobID = ""
	s.ConfirmForceKill = nil
	if hadModal {
		if post != nil {
			post(s.bumpModalRev)
		} else {
			s.bumpModalRev()
		}
	}
	s.ActionError = ""
	s.LocateJobID = ""
	s.HighlightJobID = ""
	s.HighlightUntil = time.Time{}
	s.LocateMissing = ""
	resetScroll(&s.Scroll)
}

// ToggleExpanded 切换指定任务卡片的展开状态，展开时同步设为选中任务。
func (s *JobsPanelState) ToggleExpanded(jobID string) bool {
	if s == nil || jobID == "" {
		return false
	}
	s.EnsureInit()
	if s.ExpandedJobs[jobID] {
		delete(s.ExpandedJobs, jobID)
		return false
	}
	s.ExpandedJobs[jobID] = true
	s.SelectedJobID = jobID
	return true
}

// IsExpanded 报告指定任务卡片当前是否展开显示输出区。
func (s *JobsPanelState) IsExpanded(jobID string) bool {
	if s == nil || s.ExpandedJobs == nil {
		return false
	}
	return s.ExpandedJobs[jobID]
}

// TerminalExpanded 报告汇总里面板标签 tabID 的终端卡片此刻是否展开：用户点过就按点的；没点过时前台有进程在跑才展开，
// 跑着的终端直接看得到输出，空闲的收起来不占地方。
func (s *JobsPanelState) TerminalExpanded(tabID int, running bool) bool {
	if s != nil {
		if open, ok := s.TermOpen[tabID]; ok {
			return open
		}
	}
	return running
}

// ToggleTerminal 把终端卡片 tabID 切到和此刻相反的展开状态并记住，返回切换后是否展开。
func (s *JobsPanelState) ToggleTerminal(tabID int, running bool) bool {
	if s == nil || tabID <= 0 {
		return false
	}
	open := !s.TerminalExpanded(tabID, running)
	if s.TermOpen == nil {
		s.TermOpen = map[int]bool{}
	}
	s.TermOpen[tabID] = open
	return open
}

// OutputCacheFor 返回指定任务的输出缓存槽位，不存在时自动创建。
func (s *JobsPanelState) OutputCacheFor(jobID string) *JobOutputCache {
	if s == nil || jobID == "" {
		return &JobOutputCache{Scroll: ui.NewScrollState()}
	}
	s.EnsureInit()
	c, ok := s.Outputs[jobID]
	if !ok {
		c = &JobOutputCache{Scroll: ui.NewScrollState()}
		s.Outputs[jobID] = c
	}
	return c
}

// RequestLocate 记录外部请求定位到某条后台任务（例如点击对话中的后台送达行）。
func (s *JobsPanelState) RequestLocate(jobID string) {
	if s == nil {
		return
	}
	s.EnsureInit()
	s.LocateJobID = strings.TrimSpace(jobID)
	s.LocateMissing = ""
}

// ConsumeLocate 消费待定位任务：若命中则自动展开该卡片与对应分组、点亮高亮并返回 true；未命中返回 false。
func (s *JobsPanelState) ConsumeLocate(jobs []bgjobs.JobSnapshot, now time.Time) (found bool, targetID string) {
	if s == nil || s.LocateJobID == "" {
		return false, ""
	}
	s.EnsureInit()
	want := s.LocateJobID
	s.LocateJobID = ""
	for _, job := range jobs {
		if job.ID != want {
			continue
		}
		s.SelectedJobID = job.ID
		s.ExpandedJobs[job.ID] = true
		s.Source = ""
		if job.FinishedAt != nil {
			s.EndedOpen = true
			if s.Filter == JobFilterRunning {
				s.Filter = JobFilterAll
			}
		} else if s.Filter == JobFilterEnded {
			s.Filter = JobFilterAll
		}
		s.HighlightJobID = job.ID
		if !now.IsZero() {
			s.HighlightUntil = now.Add(HighlightDuration)
		}
		s.LocateMissing = ""
		return true, job.ID
	}
	s.LocateMissing = want
	return false, ""
}

// IsHighlighted 报告指定任务是否处于外部定位高亮窗口内，并返回剩余时长供调度刷新。
func (s *JobsPanelState) IsHighlighted(jobID string, now time.Time) (bool, time.Duration) {
	if s == nil || jobID == "" || s.HighlightJobID != jobID {
		return false, 0
	}
	if s.HighlightUntil.IsZero() {
		return true, 0
	}
	rem := s.HighlightUntil.Sub(now)
	if rem <= 0 {
		s.HighlightJobID = ""
		s.HighlightUntil = time.Time{}
		return false, 0
	}
	return true, rem
}

// OpenFullLog 打开完整日志抽屉并复位滚动与错误状态。
func (s *JobsPanelState) OpenFullLog(job bgjobs.JobSnapshot) {
	if s == nil {
		return
	}
	s.FullLogDrawerOpen = true
	s.FullLogJobID = job.ID
	s.FullLogCommand = job.Command
	s.FullLogPath = job.LogPath
	s.FullLogText = ""
	s.FullLogTruncated = false
	s.FullLogError = ""
	s.FullLogLoading = true
	resetScroll(&s.FullLogScroll)
	s.bumpModalRev()
}

// SetFullLogResult 写入 ≤2MiB 完整日志读取结果。
func (s *JobsPanelState) SetFullLogResult(jobID, text string, truncated bool, errText string) {
	if s == nil || s.FullLogJobID != jobID {
		return
	}
	s.FullLogLoading = false
	s.FullLogText = text
	s.FullLogTruncated = truncated
	s.FullLogError = errText
}

func (s *JobsPanelState) closeFullLogState() {
	s.FullLogDrawerOpen = false
	s.FullLogJobID = ""
	s.FullLogCommand = ""
	s.FullLogPath = ""
	s.FullLogText = ""
	s.FullLogTruncated = false
	s.FullLogError = ""
	s.FullLogLoading = false
	resetScroll(&s.FullLogScroll)
}

// CloseFullLog 关闭完整日志抽屉。
func (s *JobsPanelState) CloseFullLog() {
	if s == nil {
		return
	}
	wasOpen := s.FullLogDrawerOpen
	s.closeFullLogState()
	if wasOpen {
		s.bumpModalRev()
	}
}

// RequestForceKill 在任务处于 StatusStopping 时进入强停二次确认态；非停止中任务拒绝直接弹窗。
func (s *JobsPanelState) RequestForceKill(job bgjobs.JobSnapshot) bool {
	if s == nil || job.ID == "" || job.FinishedAt != nil || job.Status != bgjobs.StatusStopping {
		return false
	}
	s.ConfirmForceKill = &ForceKillConfirm{
		JobID:       job.ID,
		Command:     job.Command,
		Description: job.Description,
	}
	s.bumpModalRev()
	return true
}

// CancelForceKill 取消强停二次确认弹窗。
func (s *JobsPanelState) CancelForceKill() {
	if s == nil {
		return
	}
	hadConfirm := s.ConfirmForceKill != nil
	s.ConfirmForceKill = nil
	if hadConfirm {
		s.bumpModalRev()
	}
}

// WatchModalRev 响应式读取并订阅后台任务面板强停确认框与完整日志抽屉的开关修订号。
func (s *JobsPanelState) WatchModalRev() uint64 {
	if s == nil {
		return 0
	}
	if s.modalRev == nil {
		s.modalRev = ui.NewSignal(uint64(0))
	}
	return s.modalRev.Get()
}

func (s *JobsPanelState) bumpModalRev() {
	if s == nil {
		return
	}
	if s.modalRev == nil {
		s.modalRev = ui.NewSignal(uint64(0))
	}
	s.modalRev.Set(s.modalRev.Peek() + 1)
}

// EndpointsRev 响应式读取并订阅已发现端口快照的修订号。
func (s *JobsPanelState) EndpointsRev() uint64 {
	if s == nil {
		return 0
	}
	if s.endpointsRev == nil {
		s.endpointsRev = ui.NewSignal(uint64(0))
	}
	return s.endpointsRev.Get()
}

func (s *JobsPanelState) bumpEndpointsRev() {
	if s == nil {
		return
	}
	if s.endpointsRev == nil {
		s.endpointsRev = ui.NewSignal(uint64(0))
	}
	s.endpointsRev.Set(s.endpointsRev.Peek() + 1)
}

func endpointsMapEqual(a, b map[string][]bgjobs.ServiceEndpoint) bool {
	if len(a) != len(b) {
		return false
	}
	for id, listA := range a {
		listB, ok := b[id]
		if !ok || !slices.Equal(listA, listB) {
			return false
		}
	}
	return true
}

// SetEndpoints 更新按需发现的端口列表快照，仅在端口映射实际变化时推进 EndpointsRev。
func (s *JobsPanelState) SetEndpoints(sessionID string, eps map[string][]bgjobs.ServiceEndpoint, errText string, now time.Time) {
	if s == nil {
		return
	}
	s.EnsureInit()
	copied := make(map[string][]bgjobs.ServiceEndpoint, len(eps))
	for id, list := range eps {
		if len(list) > 0 {
			copied[id] = append([]bgjobs.ServiceEndpoint(nil), list...)
		}
	}
	changed := !endpointsMapEqual(s.Endpoints, copied)
	s.Endpoints = copied
	s.EndpointsSessionID = sessionID
	s.EndpointsLoaded = true
	s.DiscoveryError = strings.TrimSpace(errText)
	s.LastDiscoveredAt = now
	if changed {
		s.bumpEndpointsRev()
	}
}

// EndpointsFor 返回某条任务已发现的监听端口列表（优先取按需发现结果，回落任务自身声明的 Advertised URL）。
func (s *JobsPanelState) EndpointsFor(job bgjobs.JobSnapshot) []bgjobs.ServiceEndpoint {
	if s != nil && s.Endpoints != nil {
		if eps := s.Endpoints[job.ID]; len(eps) > 0 {
			return eps
		}
	}
	if len(job.Advertised) == 0 {
		return nil
	}
	out := make([]bgjobs.ServiceEndpoint, 0, len(job.Advertised))
	for _, adv := range job.Advertised {
		out = append(out, bgjobs.ServiceEndpoint{
			Host:   adv.Host,
			Port:   adv.Port,
			URL:    adv.URL,
			IsHTTP: true,
		})
	}
	return out
}

// PartitionJobs 按启动时间降序将任务分为运行中与已结束两组，并结合当前 Filter 裁剪展示切片。
func (s *JobsPanelState) PartitionJobs(jobs []bgjobs.JobSnapshot) (running, ended []bgjobs.JobSnapshot) {
	filter := JobFilterAll
	if s != nil {
		filter = s.Filter
	}
	return PartitionJobsBy(jobs, filter)
}

// PartitionJobsBy 按启动时间降序将任务分为运行中与已结束两组，并按 filter 裁剪展示切片。
func PartitionJobsBy(jobs []bgjobs.JobSnapshot, filter JobFilter) (running, ended []bgjobs.JobSnapshot) {
	for _, job := range jobs {
		if job.FinishedAt == nil {
			running = append(running, job)
		} else {
			ended = append(ended, job)
		}
	}
	sort.SliceStable(running, func(i, j int) bool {
		return running[i].StartedAt.After(running[j].StartedAt)
	})
	sort.SliceStable(ended, func(i, j int) bool {
		return ended[i].StartedAt.After(ended[j].StartedAt)
	})
	switch filter {
	case JobFilterRunning:
		return running, nil
	case JobFilterEnded:
		return nil, ended
	default:
		return running, ended
	}
}
