// collab_worktree.go 定义通用闹钟（alarms.manage）、同伴会话扩展 DTO、插件隔离数据目录净化路径
// 及只读上下文查询（projects.list / models.list / permissions.read）强类型契约。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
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

const (
	// EnvPluginDataDir 是宿主向外部插件子进程传递隔离数据目录（<DataDir>/plugin-data/<pluginID>）的环境变量名。
	EnvPluginDataDir = "PLUME_PLUGIN_DATA_DIR"
	// PluginDataRootDirName 是宿主数据目录下存放各插件隔离数据目录的子目录名。
	PluginDataRootDirName = "plugin-data"
	// PluginWorkSubdirName 是插件隔离数据目录下允许该插件归属会话免审批读写的受控工作子目录名。
	PluginWorkSubdirName = "work"
)

// PluginDataDir 校验合法插件 ID 并返回宿主隔离数据目录 <hostDataDir>/plugin-data/<pluginID>，
// 严防空路径、路径穿越或越界逃逸出 <hostDataDir>/plugin-data。
func PluginDataDir(hostDataDir, pluginID string) (string, error) {
	base := strings.TrimSpace(hostDataDir)
	pid := strings.TrimSpace(pluginID)
	if base == "" {
		return "", NewError(CodeInvalidArgument, "host dataDir must not be empty")
	}
	if !manifestcheck.IsValidPluginID(pid) {
		return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid plugin id %q", pluginID))
	}
	root := filepath.Clean(filepath.Join(base, PluginDataRootDirName))
	target := filepath.Clean(filepath.Join(root, pid))
	rel, err := filepath.Rel(root, target)
	if err != nil || rel != pid || strings.ContainsAny(rel, `/\`) {
		return "", NewError(CodeInvalidArgument, "plugin data dir escapes isolated root")
	}
	return target, nil
}

// PluginWorkDir 返回指定插件的受控工作子目录 <hostDataDir>/plugin-data/<pluginID>/work。
func PluginWorkDir(hostDataDir, pluginID string) (string, error) {
	dir, err := PluginDataDir(hostDataDir, pluginID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, PluginWorkSubdirName), nil
}

// ProjectInfo 描述 projects.list 返回的单条只读脱敏工作区项目摘要（不含任何凭据或私有配置）。
type ProjectInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	IsDefault bool   `json:"isDefault,omitempty"`
}

// ProjectsListResponse 描述 projects.list 能力返回的只读项目目录快照。
type ProjectsListResponse struct {
	Projects []ProjectInfo `json:"projects"`
	Total    int           `json:"total"`
}

// ModelInfo 描述 models.list 返回的单条只读脱敏模型摘要（严禁暴露 API Key、Token、Header 或 BaseURL）。
type ModelInfo struct {
	ID               string `json:"id"`
	ProviderID       string `json:"providerId,omitempty"`
	ModelID          string `json:"modelId,omitempty"`
	Name             string `json:"name"`
	Provider         string `json:"provider,omitempty"`
	ContextTokens    int    `json:"contextTokens,omitempty"`
	SupportsThinking bool   `json:"supportsThinking,omitempty"`
	SupportsImages   bool   `json:"supportsImages,omitempty"`
	SupportsTools    bool   `json:"supportsTools,omitempty"`
	ImageOutput      bool   `json:"imageOutput,omitempty"`
	ExternalEngine   bool   `json:"externalEngine,omitempty"`
	HarnessID        string `json:"harnessId,omitempty"`
}

// ModelsListResponse 描述 models.list 能力返回的只读模型目录与默认模型摘要。
// Models 仅包含对话模型；ImageModels 独立承载只读脱敏生图模型列表，避免纯生图模型污染对话模型下拉框。
type ModelsListResponse struct {
	Models            []ModelInfo `json:"models"`
	DefaultModel      string      `json:"defaultModel,omitempty"`
	ImageModels       []ModelInfo `json:"imageModels,omitempty"`
	DefaultImageModel string      `json:"defaultImageModel,omitempty"`
	Total             int         `json:"total"`
}

// PermissionProfile 描述 permissions.read 返回的全局只读权限档位快照（"ask" / "auto" / "bypass"）。
type PermissionProfile struct {
	Mode string `json:"mode"`
}
