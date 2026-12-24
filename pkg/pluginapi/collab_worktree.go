// collab_worktree.go 定义受管工作树能力（workspace.worktree）与通用闹钟能力（alarms.manage）的动作常量、强类型 DTO 及参数校验。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
)

// CapWorktree 授权插件读取配置、探测状态及执行受管 Git 工作树同步、合并、移除与清理操作（workspace.worktree）。
// 与只读工作区 Git 查询能力 CapWorkspaceGit（"workspace.git"）相互正交，互不放宽权限边界。
const CapWorktree Capability = "workspace.worktree"

// WorktreeActionStatus 等常量定义 workspace.worktree 能力路由支持的全部 9 个动作名。
const (
	WorktreeActionStatus         = "status"
	WorktreeActionList           = "list"
	WorktreeActionGetConfig      = "get_config"
	WorktreeActionSaveConfig     = "save_config"
	WorktreeActionSetProjectPick = "set_project_pick"
	WorktreeActionSync           = "sync"
	WorktreeActionMerge          = "merge"
	WorktreeActionRemove         = "remove"
	WorktreeActionClean          = "clean"
)

// AlarmActionSet 等常量定义通用闹钟能力（alarms.manage）支持的全部动作名。
const (
	AlarmActionSet   = "set"
	AlarmActionGet   = "get"
	AlarmActionList  = "list"
	AlarmActionClear = "clear"
)

// AlarmKind 表示通用闹钟的触发模式（一次性、固定间隔秒或每日本地时刻）。
type AlarmKind string

// AlarmKindOnce 等常量定义通用闹钟支持的 3 种触发模式。
const (
	AlarmKindOnce     AlarmKind = "once"
	AlarmKindInterval AlarmKind = "interval"
	AlarmKindDaily    AlarmKind = "daily"
)

// AlarmMisfirePolicy 表示应用休眠或重启后错过触发时间点时的补发策略。
type AlarmMisfirePolicy string

// AlarmMisfireSkip 与 AlarmMisfireFireOnce 定义错过触发时刻时的跳过或补跑一次策略。
const (
	AlarmMisfireSkip     AlarmMisfirePolicy = "skip"
	AlarmMisfireFireOnce AlarmMisfirePolicy = "fire_once"
)

const (
	// MinAlarmIntervalSeconds 是固定间隔闹钟允许的最小间隔秒数（60 秒）。
	MinAlarmIntervalSeconds = 60
	// MaxAlarmIntervalSeconds 是固定间隔闹钟允许的最大间隔秒数（30 天）。
	MaxAlarmIntervalSeconds = 30 * 24 * 60 * 60
	// MaxAlarmPayloadBytes 是单条闹钟附带不透明业务载荷的最大字节数（16 KiB）。
	MaxAlarmPayloadBytes = 16 * 1024
	// MaxAlarmsPerPlugin 是单个插件可同时登记的持久化闹钟数量上限。
	MaxAlarmsPerPlugin = 256
)

// WorktreeConfig 描述受管工作树的持久化全局配置（与 worktree.json 字段 1:1 对齐）。
type WorktreeConfig struct {
	RootDir    string `json:"rootDir"`
	FetchFirst bool   `json:"fetchFirst"`
	AutoClean  bool   `json:"autoClean"`
	KeepLimit  int    `json:"keepLimit"`
}

// WorktreeStatusRequest 描述查询单个会话或项目工作树状态与勾选态的请求载荷（workspace.worktree/status）。
type WorktreeStatusRequest struct {
	SessionID string `json:"sessionId,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	Refresh   bool   `json:"refresh,omitempty"`
}

// WorktreeStatusResponse 描述单个会话或项目的工作树映射记录、项目勾选态与实时 Git 探测结果（workspace.worktree/status）。
type WorktreeStatusResponse struct {
	SessionID         string   `json:"sessionId,omitempty"`
	ProjectID         string   `json:"projectId,omitempty"`
	ProjectPicked     bool     `json:"projectPicked,omitempty"`
	HasActiveWorktree bool     `json:"hasActiveWorktree,omitempty"`
	Branch            string   `json:"branch,omitempty"`
	Base              string   `json:"base,omitempty"`
	Root              string   `json:"root,omitempty"`
	CWD               string   `json:"cwd,omitempty"`
	RepoRoot          string   `json:"repoRoot,omitempty"`
	SubDir            string   `json:"subDir,omitempty"`
	Detached          bool     `json:"detached,omitempty"`
	Error             string   `json:"error,omitempty"`
	Exists            bool     `json:"exists,omitempty"`
	Dirty             bool     `json:"dirty,omitempty"`
	Uncommitted       []string `json:"uncommitted,omitempty"`
	UnmergedCount     int      `json:"unmergedCount,omitempty"`
	BehindCount       int      `json:"behindCount,omitempty"`
	Conflicted        bool     `json:"conflicted,omitempty"`
	ConflictFiles     []string `json:"conflictFiles,omitempty"`
	CurrentBranch     string   `json:"currentBranch,omitempty"`
	BranchExists      bool     `json:"branchExists,omitempty"`
	BaseExists        bool     `json:"baseExists,omitempty"`
	Running           bool     `json:"running,omitempty"`
	Archived          bool     `json:"archived,omitempty"`
	CreatedAt         int64    `json:"createdAt,omitempty"`
	UpdatedAt         int64    `json:"updatedAt,omitempty"`
}

// WorktreeManagedItem 描述受管工作树清单中的单条会话记录、实时探测状态与会话活跃标记。
type WorktreeManagedItem struct {
	SessionID         string   `json:"sessionId"`
	ProjectID         string   `json:"projectId,omitempty"`
	ProjectName       string   `json:"projectName,omitempty"`
	HasActiveWorktree bool     `json:"hasActiveWorktree,omitempty"`
	Branch            string   `json:"branch,omitempty"`
	Base              string   `json:"base,omitempty"`
	Root              string   `json:"root,omitempty"`
	CWD               string   `json:"cwd,omitempty"`
	RepoRoot          string   `json:"repoRoot,omitempty"`
	SubDir            string   `json:"subDir,omitempty"`
	Detached          bool     `json:"detached,omitempty"`
	Error             string   `json:"error,omitempty"`
	Exists            bool     `json:"exists,omitempty"`
	Dirty             bool     `json:"dirty,omitempty"`
	Uncommitted       []string `json:"uncommitted,omitempty"`
	UnmergedCount     int      `json:"unmergedCount,omitempty"`
	BehindCount       int      `json:"behindCount,omitempty"`
	Conflicted        bool     `json:"conflicted,omitempty"`
	ConflictFiles     []string `json:"conflictFiles,omitempty"`
	CurrentBranch     string   `json:"currentBranch,omitempty"`
	BranchExists      bool     `json:"branchExists,omitempty"`
	BaseExists        bool     `json:"baseExists,omitempty"`
	CreatedAt         int64    `json:"createdAt,omitempty"`
	UpdatedAt         int64    `json:"updatedAt,omitempty"`
	Active            bool     `json:"active,omitempty"`
}

// WorktreeListRequest 描述列举全部受管工作树的请求载荷（workspace.worktree/list）。
type WorktreeListRequest struct {
	Refresh bool `json:"refresh,omitempty"`
}

// WorktreeListResponse 描述全部受管工作树清单、当前配置与解析后根目录的响应载荷（workspace.worktree/list）。
type WorktreeListResponse struct {
	Items           []WorktreeManagedItem `json:"items"`
	Config          WorktreeConfig        `json:"config"`
	ResolvedRootDir string                `json:"resolvedRootDir,omitempty"`
}

// WorktreeGetConfigRequest 描述读取受管工作树全局配置的空请求载荷（workspace.worktree/get_config）。
type WorktreeGetConfigRequest struct{}

// WorktreeSaveConfigRequest 描述保存受管工作树全局配置的请求载荷（workspace.worktree/save_config）。
type WorktreeSaveConfigRequest struct {
	Config WorktreeConfig `json:"config"`
}

// WorktreeConfigResponse 描述受管工作树全局配置与宿主机解析后存放根目录的响应载荷。
type WorktreeConfigResponse struct {
	Config          WorktreeConfig `json:"config"`
	ResolvedRootDir string         `json:"resolvedRootDir,omitempty"`
}

// WorktreeSetProjectPickRequest 描述设置项目新会话默认勾选独立工作树状态的请求载荷（workspace.worktree/set_project_pick）。
type WorktreeSetProjectPickRequest struct {
	ProjectID string `json:"projectId"`
	Enabled   bool   `json:"enabled"`
}

// WorktreeSetProjectPickResponse 描述项目工作树勾选状态更新后的确认响应（workspace.worktree/set_project_pick）。
type WorktreeSetProjectPickResponse struct {
	ProjectID string `json:"projectId"`
	Enabled   bool   `json:"enabled"`
}

// WorktreeSyncRequest 描述从基分支同步或中止同步冲突的请求载荷（workspace.worktree/sync）。
type WorktreeSyncRequest struct {
	SessionID string `json:"sessionId"`
	Abort     bool   `json:"abort,omitempty"`
}

// WorktreeSyncResponse 描述从基分支同步或中止冲突后的执行结果（workspace.worktree/sync）。
type WorktreeSyncResponse struct {
	AlreadyUpToDate  bool     `json:"alreadyUpToDate,omitempty"`
	Commits          int      `json:"commits,omitempty"`
	UncommittedCount int      `json:"uncommittedCount,omitempty"`
	Conflicted       bool     `json:"conflicted,omitempty"`
	ConflictFiles    []string `json:"conflictFiles,omitempty"`
	BaseBranch       string   `json:"baseBranch,omitempty"`
	Aborted          bool     `json:"aborted,omitempty"`
}

// WorktreeMergeRequest 描述将指定会话工作树分支合并回基分支的请求载荷（workspace.worktree/merge）。
type WorktreeMergeRequest struct {
	SessionID string `json:"sessionId"`
}

// WorktreeMergeResponse 描述将工作树分支合并回基分支的执行结果与冲突诊断细节（workspace.worktree/merge）。
type WorktreeMergeResponse struct {
	AlreadyUpToDate  bool     `json:"alreadyUpToDate,omitempty"`
	Commits          int      `json:"commits,omitempty"`
	UncommittedCount int      `json:"uncommittedCount,omitempty"`
	ConflictFiles    []string `json:"conflictFiles,omitempty"`
	ElsewherePath    string   `json:"elsewherePath,omitempty"`
	MergedCommit     string   `json:"mergedCommit,omitempty"`
	Method           string   `json:"method,omitempty"`
	BaseBranch       string   `json:"baseBranch,omitempty"`
	SourceBranch     string   `json:"sourceBranch,omitempty"`
}

// WorktreeRemoveRequest 描述安全移除工作树、强制移除或仅清除建树错误记录的请求载荷（workspace.worktree/remove）。
type WorktreeRemoveRequest struct {
	SessionID      string `json:"sessionId"`
	Force          bool   `json:"force,omitempty"`
	ClearErrorOnly bool   `json:"clearErrorOnly,omitempty"`
}

// WorktreeRemoveResponse 描述工作树移除或错误记录清理完成后的响应载荷（workspace.worktree/remove）。
type WorktreeRemoveResponse struct {
	OK        bool   `json:"ok"`
	SessionID string `json:"sessionId"`
	Branch    string `json:"branch,omitempty"`
}

// WorktreeCleanRequest 描述触发闲置干净工作树清理的请求载荷（workspace.worktree/clean）。
type WorktreeCleanRequest struct {
	IgnoreAutoCleanFlag bool `json:"ignoreAutoCleanFlag,omitempty"`
}

// WorktreeCleanResponse 描述清理闲置干净工作树后的统计与已回收会话列表（workspace.worktree/clean）。
type WorktreeCleanResponse struct {
	CleanedSessionIDs []string `json:"cleanedSessionIds,omitempty"`
	SkippedDirty      int      `json:"skippedDirty,omitempty"`
	SkippedActive     int      `json:"skippedActive,omitempty"`
}

// AlarmSpec 描述插件通过 alarms.manage/set 注册的一条通用定时唤醒规则（与具体业务零耦合）。
type AlarmSpec struct {
	ID              string             `json:"id"`
	Kind            AlarmKind          `json:"kind"`
	AtUnixMs        int64              `json:"atUnixMs,omitempty"`
	IntervalSeconds int                `json:"intervalSeconds,omitempty"`
	DailyTime       string             `json:"dailyTime,omitempty"`
	MisfirePolicy   AlarmMisfirePolicy `json:"misfirePolicy,omitempty"`
	Payload         json.RawMessage    `json:"payload,omitempty"`
}

// ValidateAlarmSpec 规范化并严格校验通用闹钟规格。
func ValidateAlarmSpec(spec *AlarmSpec) error {
	if spec == nil {
		return NewError(CodeInvalidArgument, "alarm spec is required")
	}
	spec.ID = strings.TrimSpace(spec.ID)
	if !manifestcheck.IsValidOpaqueRef(spec.ID) {
		return NewError(CodeInvalidArgument, "invalid alarm id")
	}
	spec.Kind = AlarmKind(strings.ToLower(strings.TrimSpace(string(spec.Kind))))
	switch spec.Kind {
	case AlarmKindOnce:
		if spec.AtUnixMs <= 0 {
			return NewError(CodeInvalidArgument, "once alarm requires positive atUnixMs")
		}
		spec.IntervalSeconds = 0
		spec.DailyTime = ""
	case AlarmKindInterval:
		if spec.IntervalSeconds < MinAlarmIntervalSeconds || spec.IntervalSeconds > MaxAlarmIntervalSeconds {
			return NewError(CodeInvalidArgument, fmt.Sprintf("intervalSeconds must be between %d and %d", MinAlarmIntervalSeconds, MaxAlarmIntervalSeconds))
		}
		spec.AtUnixMs = 0
		spec.DailyTime = ""
	case AlarmKindDaily:
		norm, ok := normalizeDailyHHMM(spec.DailyTime)
		if !ok {
			return NewError(CodeInvalidArgument, "daily alarm requires 24-hour HH:MM dailyTime")
		}
		spec.DailyTime = norm
		spec.AtUnixMs = 0
		spec.IntervalSeconds = 0
	default:
		return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported alarm kind %q", spec.Kind))
	}
	spec.MisfirePolicy = AlarmMisfirePolicy(strings.ToLower(strings.TrimSpace(string(spec.MisfirePolicy))))
	if spec.MisfirePolicy == "" {
		spec.MisfirePolicy = AlarmMisfireSkip
	}
	if spec.MisfirePolicy != AlarmMisfireSkip && spec.MisfirePolicy != AlarmMisfireFireOnce {
		return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported alarm misfirePolicy %q", spec.MisfirePolicy))
	}
	if len(spec.Payload) > MaxAlarmPayloadBytes {
		return NewError(CodeInvalidArgument, "alarm payload exceeds 16 KiB limit")
	}
	if len(spec.Payload) > 0 && !json.Valid(spec.Payload) {
		return NewError(CodeInvalidArgument, "alarm payload must be valid JSON")
	}
	return nil
}

func normalizeDailyHHMM(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if len(s) != 5 || s[2] != ':' {
		return "", false
	}
	for _, idx := range []int{0, 1, 3, 4} {
		if s[idx] < '0' || s[idx] > '9' {
			return "", false
		}
	}
	h, errH := strconv.Atoi(s[:2])
	m, errM := strconv.Atoi(s[3:])
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return "", false
	}
	return fmt.Sprintf("%02d:%02d", h, m), true
}

// AlarmRecord 描述宿主持久化并维护下次触发时刻的单条通用闹钟快照。
type AlarmRecord struct {
	AlarmSpec
	NextRunAtUnixMs int64 `json:"nextRunAtUnixMs,omitempty"`
	LastFiredAtMs   int64 `json:"lastFiredAtUnixMs,omitempty"`
	UpdatedAtUnixMs int64 `json:"updatedAtUnixMs,omitempty"`
}

// AlarmSetRequest 描述创建或覆写单条闹钟的请求载荷（alarms.manage/set）。
type AlarmSetRequest struct {
	Alarm AlarmSpec `json:"alarm"`
}

// AlarmSetResponse 描述设置闹钟后的持久化快照（alarms.manage/set）。
type AlarmSetResponse struct {
	Alarm           AlarmRecord `json:"alarm"`
	ServerNowUnixMs int64       `json:"serverNowUnixMs"`
}

// AlarmGetRequest 描述查询单条闹钟的请求载荷（alarms.manage/get）。
type AlarmGetRequest struct {
	ID string `json:"id"`
}

// AlarmGetResponse 描述查询单条闹钟的结果（alarms.manage/get）。
type AlarmGetResponse struct {
	Found           bool         `json:"found"`
	Alarm           *AlarmRecord `json:"alarm,omitempty"`
	ServerNowUnixMs int64        `json:"serverNowUnixMs"`
}

// AlarmListRequest 描述列举当前插件全部闹钟的空请求载荷（alarms.manage/list）。
type AlarmListRequest struct{}

// AlarmListResponse 描述当前插件全部持久化闹钟与宿主时钟（alarms.manage/list）。
type AlarmListResponse struct {
	Alarms          []AlarmRecord `json:"alarms"`
	ServerNowUnixMs int64         `json:"serverNowUnixMs"`
}

// AlarmClearRequest 描述清除单条或全部闹钟的请求载荷（alarms.manage/clear）。
// 当 All 为 true 时清空调用插件的全部闹钟；否则按 ID 精准删除。
type AlarmClearRequest struct {
	ID  string `json:"id,omitempty"`
	All bool   `json:"all,omitempty"`
}

// AlarmClearResponse 描述清除闹钟后的确认载荷（alarms.manage/clear）。
type AlarmClearResponse struct {
	OK      bool `json:"ok"`
	Removed int  `json:"removed"`
}

// AlarmFiredPayload 是宿主通过 host.callback("alarm.fired") 唤醒插件时携带在 HostCallbackRequest.Payload 中的触发上下文。
type AlarmFiredPayload struct {
	AlarmID            string          `json:"alarmId"`
	ScheduledForUnixMs int64           `json:"scheduledForUnixMs"`
	FiredAtUnixMs      int64           `json:"firedAtUnixMs"`
	CatchUp            bool            `json:"catchUp,omitempty"`
	Payload            json.RawMessage `json:"payload,omitempty"`
}

// PeerStatsResponse 描述 sessions.peer/stats 返回的脱敏聚合回执计数与定向限流对统计（绝不暴露第三方会话或预览）。
type PeerStatsResponse struct {
	Total       int `json:"total"`
	Queued      int `json:"queued"`
	Awaiting    int `json:"awaiting"`
	Held        int `json:"held"`
	Delivered   int `json:"delivered"`
	Replied     int `json:"replied"`
	Refused     int `json:"refused"`
	Undelivered int `json:"undelivered"`
	ActivePairs int `json:"activePairs"`
	MaxPairs    int `json:"maxPairs"`
}

// PeerDetachRequest 描述将独立工作树派生会话从直属源会话解绑的请求载荷（sessions.peer/detach）。
// To 可传目标会话引用或 "self"（由派生会话自行解绑）。
type PeerDetachRequest struct {
	To string `json:"to"`
}

// PeerDetachResponse 描述解绑派生会话后的确认响应（sessions.peer/detach）；解绑仅清除 spawnedFrom 并严格保留 forkedFrom。
type PeerDetachResponse struct {
	OK                  bool   `json:"ok"`
	SessionID           string `json:"sessionId"`
	Address             string `json:"address,omitempty"`
	DetachedFrom        string `json:"detachedFrom,omitempty"`
	ForkedFromPreserved bool   `json:"forkedFromPreserved,omitempty"`
}

// PeerSearchRequest 描述在调用方当前可见同伴会话集合内搜索历史消息的请求载荷（sessions.peer/search）。
type PeerSearchRequest struct {
	Query  string `json:"query"`
	Limit  int    `json:"limit,omitempty"`
	Linked bool   `json:"linked,omitempty"`
}

// PeerSearchHit 描述 sessions.peer/search 命中的单条脱敏与反注入清洗后的会话消息摘录。
type PeerSearchHit struct {
	SessionID     string `json:"sessionId"`
	Address       string `json:"address,omitempty"`
	Title         string `json:"title,omitempty"`
	Seq           int    `json:"seq"`
	Role          string `json:"role"`
	Snippet       string `json:"snippet"`
	CreatedAtUnix int64  `json:"createdAtUnix,omitempty"`
	Linked        bool   `json:"linked,omitempty"`
}

// PeerSearchResponse 描述跨可见同伴会话关键词搜索的汇总响应（sessions.peer/search）。
type PeerSearchResponse struct {
	Query           string          `json:"query"`
	ScannedSessions int             `json:"scannedSessions"`
	Hits            []PeerSearchHit `json:"hits"`
	Truncated       bool            `json:"truncated,omitempty"`
}

// PeerStopRequest 描述直属源会话请求停止正在运行的派生会话当前轮次的请求载荷（sessions.peer/stop）。
type PeerStopRequest struct {
	To     string `json:"to"`
	TurnID string `json:"turnId,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// PeerStopResponse 描述请求停止派生会话后的结果快照（sessions.peer/stop）。
type PeerStopResponse struct {
	OK          bool   `json:"ok"`
	SessionID   string `json:"sessionId"`
	Address     string `json:"address,omitempty"`
	Stopped     bool   `json:"stopped"`
	AlreadyIdle bool   `json:"alreadyIdle,omitempty"`
	TurnID      string `json:"turnId,omitempty"`
	Reason      string `json:"reason,omitempty"`
}
