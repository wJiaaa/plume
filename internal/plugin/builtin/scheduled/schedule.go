// Package scheduled 实现 plume.scheduled 定时任务插件的 L1 纯领域模型、原子持久化存储、调度时间计算与运行时调度器。
// 本包仅依赖 Go 标准库，零 GUI 与应用壳层依赖。
//
// schedule.go 定义定时任务数据模型、参数校验规则与 NextRunAt / WasMissedSince 纯时间计算函数。
package scheduled

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// PluginID 是定时任务内置插件的保留标识。
	PluginID = "plume.scheduled"
	// RailPageID 是定时任务在左侧活动栏注册的独立页面标识。
	RailPageID = "scheduled"

	// DefaultTickInterval 是生产模式下调度器定期检查到期任务的默认轮询间隔。
	DefaultTickInterval = 15 * time.Second
	// DefaultStartupCatchupDelay 是应用启动后首次检查并补跑错过任务的等待时长。
	DefaultStartupCatchupDelay = 5 * time.Second

	// DefaultDailyTime 是新建每日定时任务时的默认时刻。
	DefaultDailyTime = "09:00"
	// DefaultIntervalMinutes 是新建间隔定时任务时的默认间隔分钟数。
	DefaultIntervalMinutes = 60
)

// ScheduleKind 标识定时任务的周期调度类型。
type ScheduleKind string

const (
	// ScheduleDaily 表示每天在固定 HH:MM 时刻触发一次。
	ScheduleDaily ScheduleKind = "daily"
	// ScheduleInterval 表示每隔 N（≥ 1）分钟触发一次。
	ScheduleInterval ScheduleKind = "interval"
)

// RunStatus 标识定时任务最近一次执行的状态。
type RunStatus string

const (
	StatusIdle    RunStatus = "idle"
	StatusRunning RunStatus = "running"
	StatusDone    RunStatus = "done"
	StatusFailed  RunStatus = "failed"
)

// Task 描述一条持久化保存的定时任务配置与最近运行快照。
type Task struct {
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	Prompt          string       `json:"prompt"`
	ProjectID       string       `json:"projectId,omitempty"`
	CWD             string       `json:"cwd,omitempty"`
	AgentID         string       `json:"agentId,omitempty"`
	Enabled         bool         `json:"enabled"`
	Kind            ScheduleKind `json:"kind"`
	DailyTime       string       `json:"dailyTime,omitempty"`
	IntervalMinutes int          `json:"intervalMinutes,omitempty"`
	LastRunAt       int64        `json:"lastRunAt,omitempty"`
	LastSessionID   string       `json:"lastSessionId,omitempty"`
	LastStatus      RunStatus    `json:"lastStatus,omitempty"`
	LastError       string       `json:"lastError,omitempty"`
	UnseenFailure   bool         `json:"unseenFailure,omitempty"`
	CreatedAt       int64        `json:"createdAt"`
	UpdatedAt       int64        `json:"updatedAt"`
}

var (
	// ErrEmptyName 表示任务名称为空。
	ErrEmptyName = errors.New("scheduled: task name is required")
	// ErrEmptyPrompt 表示任务提示词为空。
	ErrEmptyPrompt = errors.New("scheduled: task prompt is required")
	// ErrInvalidKind 表示调度类型既不是 daily 也不是 interval。
	ErrInvalidKind = errors.New("scheduled: invalid schedule kind")
	// ErrInvalidDailyTime 表示每日时刻未满足合法的 24 小时制 HH:MM（00:00..23:59）。
	ErrInvalidDailyTime = errors.New("scheduled: daily time must be HH:MM (00:00..23:59)")
	// ErrInvalidInterval 表示间隔分钟数小于 1。
	ErrInvalidInterval = errors.New("scheduled: interval minutes must be >= 1")
	// ErrTaskNotFound 表示目标任务 ID 不存在。
	ErrTaskNotFound = errors.New("scheduled: task not found")
	// ErrDuplicateTask 表示任务 ID 已存在。
	ErrDuplicateTask = errors.New("scheduled: duplicate task id")
	// ErrTaskAlreadyRunning 表示上次触发的会话仍在运行，本轮禁止叠跑。
	ErrTaskAlreadyRunning = errors.New("scheduled: previous run is still active")
	// ErrHostUnavailable 表示宿主执行器未装配。
	ErrHostUnavailable = errors.New("scheduled: host unavailable")
)

// ParseDailyTime 严格解析 24 小时制 HH:MM（00:00..23:59），返回时、分与规范化文本。
func ParseDailyTime(raw string) (hour, minute int, normalized string, err error) {
	s := strings.TrimSpace(raw)
	if len(s) != 5 || s[2] != ':' {
		return 0, 0, "", fmt.Errorf("%w: %q", ErrInvalidDailyTime, raw)
	}
	for _, idx := range []int{0, 1, 3, 4} {
		if s[idx] < '0' || s[idx] > '9' {
			return 0, 0, "", fmt.Errorf("%w: %q", ErrInvalidDailyTime, raw)
		}
	}
	h, err := strconv.Atoi(s[:2])
	if err != nil || h < 0 || h > 23 {
		return 0, 0, "", fmt.Errorf("%w: %q", ErrInvalidDailyTime, raw)
	}
	m, err := strconv.Atoi(s[3:])
	if err != nil || m < 0 || m > 59 {
		return 0, 0, "", fmt.Errorf("%w: %q", ErrInvalidDailyTime, raw)
	}
	return h, m, fmt.Sprintf("%02d:%02d", h, m), nil
}

// ValidateTask 归一化并严格校验定时任务的必填字段与调度参数。
func ValidateTask(task *Task) error {
	if task == nil {
		return ErrEmptyName
	}
	task.ID = strings.TrimSpace(task.ID)
	task.Name = strings.TrimSpace(task.Name)
	task.Prompt = strings.TrimSpace(task.Prompt)
	task.ProjectID = strings.TrimSpace(task.ProjectID)
	task.CWD = strings.TrimSpace(task.CWD)
	task.AgentID = strings.TrimSpace(task.AgentID)
	task.DailyTime = strings.TrimSpace(task.DailyTime)
	task.LastSessionID = strings.TrimSpace(task.LastSessionID)
	task.LastError = strings.TrimSpace(task.LastError)

	if task.Name == "" {
		return ErrEmptyName
	}
	if task.Prompt == "" {
		return ErrEmptyPrompt
	}
	switch task.Kind {
	case ScheduleDaily:
		_, _, norm, err := ParseDailyTime(task.DailyTime)
		if err != nil {
			return err
		}
		task.DailyTime = norm
	case ScheduleInterval:
		if task.IntervalMinutes < 1 {
			return fmt.Errorf("%w: %d", ErrInvalidInterval, task.IntervalMinutes)
		}
	default:
		return fmt.Errorf("%w: %q", ErrInvalidKind, task.Kind)
	}
	if !isValidRunStatus(task.LastStatus) {
		task.LastStatus = StatusIdle
	}
	return nil
}

func isValidRunStatus(st RunStatus) bool {
	switch st {
	case StatusIdle, StatusRunning, StatusDone, StatusFailed:
		return true
	default:
		return false
	}
}

// NextRunAt 计算任务在参考时刻 from 之后严格到来的下一次触发时间（沿用 from 的时区）。
// 当任务的调度配置非法时返回零值时间与 false。
func NextRunAt(task Task, from time.Time) (time.Time, bool) {
	if from.IsZero() {
		return time.Time{}, false
	}
	switch task.Kind {
	case ScheduleDaily:
		hour, minute, _, err := ParseDailyTime(task.DailyTime)
		if err != nil {
			return time.Time{}, false
		}
		loc := from.Location()
		cand := time.Date(from.Year(), from.Month(), from.Day(), hour, minute, 0, 0, loc)
		if !cand.After(from) {
			cand = time.Date(from.Year(), from.Month(), from.Day()+1, hour, minute, 0, 0, loc)
		}
		return cand, true
	case ScheduleInterval:
		if task.IntervalMinutes < 1 {
			return time.Time{}, false
		}
		return from.Add(time.Duration(task.IntervalMinutes) * time.Minute), true
	default:
		return time.Time{}, false
	}
}

// WasMissedSince 判断启用中的任务在当前时刻 now 是否已到达或错过了应触发周期。
// 基准时刻取 LastRunAt（若从未运行则取 CreatedAt）；停用或缺少基准时刻的任务始终返回 false。
func WasMissedSince(task Task, now time.Time) bool {
	if !task.Enabled || now.IsZero() {
		return false
	}
	anchor, ok := taskScheduleAnchor(task, now.Location())
	if !ok {
		return false
	}
	due, ok := NextRunAt(task, anchor)
	if !ok {
		return false
	}
	return !now.Before(due)
}

// ScheduledNextRunAt 返回启用任务相对当前时刻 now 的下一次计划运行时间，供界面展示。
func ScheduledNextRunAt(task Task, now time.Time) (time.Time, bool) {
	if !task.Enabled || now.IsZero() {
		return time.Time{}, false
	}
	if anchor, ok := taskScheduleAnchor(task, now.Location()); ok {
		if due, ok := NextRunAt(task, anchor); ok && due.After(now) {
			return due, true
		}
	}
	return NextRunAt(task, now)
}

func taskScheduleAnchor(task Task, loc *time.Location) (time.Time, bool) {
	if loc == nil {
		loc = time.Local
	}
	if task.LastRunAt > 0 {
		return time.UnixMilli(task.LastRunAt).In(loc), true
	}
	if task.CreatedAt > 0 {
		return time.UnixMilli(task.CreatedAt).In(loc), true
	}
	return time.Time{}, false
}
