// manifest.go 定义 plume.sessions 的保留常量、纯标准库状态与统计模型及 v2 清单声明。
package sessions

import (
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	// PluginID 是会话互通内置插件的保留插件标识。
	PluginID = "plume.sessions"

	// ToolListSessions 列出当前会话可见的同级顶层会话。
	ToolListSessions = "list_sessions"
	// ToolReadSession 无打扰分页只读目标可见会话的消息历史。
	ToolReadSession = "read_session"
	// ToolSendMessage 向目标可见会话投递单向互通来信。
	ToolSendMessage = "send_message"
	// ToolDetachSession 将独立工作树派生会话从直属源会话解绑（保留 forkedFrom）。
	ToolDetachSession = "detach_session"
	// ToolSearchSessions 在当前可见同伴会话集合内按关键词搜索历史消息摘要。
	ToolSearchSessions = "search_sessions"
	// ToolStopSession 由直属源会话请求停止运行中且未卡人工审批的派生会话。
	ToolStopSession = "stop_session"

	// CollabSectionID 标识顶层会话跨会话协作与 session:// 正文引用协议的静态指引贡献键，参与稳定前缀缓存。
	CollabSectionID = "sessions.collab"
	// OriginSectionID 标识派生会话的静态来源指引贡献键，参与 S3 稳定前缀缓存。
	OriginSectionID = "sessions.origin"
	// RosterSectionID 标识同源连通组的 Linked sessions 名册贡献键，严禁携带动态运行态以保住 KV Prompt Cache。
	RosterSectionID = "sessions.roster"

	// SettingsSlotID 是会话互通原生设置页槽位与文档标识。
	SettingsSlotID = "settings"
	// InspectStatusCommandName 是 Cmd+K 检查会话互通状态的命令名。
	InspectStatusCommandName = "sessions-inspect-status"

	// DefaultMaxChars 是 read_session 单页默认最大 Unicode 字符预算。
	DefaultMaxChars = 12000
	// MaxReadChars 限制 read_session 单页可读字符预算上限。
	MaxReadChars = 100000
	// FatesKept 复用 pluginapi.PeerFatesKept 权威保留上限常量。
	FatesKept = pluginapi.PeerFatesKept
	// PeerPairLRULimit 是宿主令牌桶限流器维护的定向会话对上限。
	PeerPairLRULimit = 256

	defaultPluginVersion = "1.0.0"
	pluginPriority       = 30
	modelContextOrder    = 30
)

// SessionStatus 标识目标会话对外呈现的精简运行状态（干活 / 等人 / 闲着）。
type SessionStatus string

const (
	// StatusWorking 表示目标会话正在执行模型轮次或后台推进。
	StatusWorking SessionStatus = "working"
	// StatusWaiting 表示目标会话正在等待人工审批或问答确认。
	StatusWaiting SessionStatus = "waiting"
	// StatusIdle 表示目标会话当前空闲。
	StatusIdle SessionStatus = "idle"
)

// LabelCN 返回会话状态的中文语义词（干活 / 等人 / 闲着）。
func (s SessionStatus) LabelCN() string {
	switch s {
	case StatusWorking:
		return "干活"
	case StatusWaiting:
		return "等人"
	default:
		return "闲着"
	}
}

// NormalizeSessionStatus 将宿主返回的运行态字符串归一为标准 SessionStatus 枚举。
func NormalizeSessionStatus(raw string) SessionStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(StatusWorking), "running", "busy":
		return StatusWorking
	case string(StatusWaiting), "waiting_approval", "approval":
		return StatusWaiting
	default:
		return StatusIdle
	}
}

// SentStatus 表示发信回执卡片面向用户的实时状态。
type SentStatus string

const (
	// SentQueued 表示来信已受理入队，等待目标会话消费。
	SentQueued SentStatus = "queued"
	// SentAwaiting 表示来信因权限对等（Mode Parity）升权或 hold 策略暂扣，等待人工审批放行。
	SentAwaiting SentStatus = "awaiting"
	// SentHeld 表示来信因对方已停下、重启保信或达自动唤醒上限而暂存，待用户下次开口读取。
	SentHeld SentStatus = "held"
	// SentDelivered 表示来信已被目标会话读取送达。
	SentDelivered SentStatus = "delivered"
	// SentReplied 表示目标会话已回信或通过自动汇报结清该来信。
	SentReplied SentStatus = "replied"
	// SentRefused 表示来信被策略拒收、用户拒收或因对方收件箱满而被拒。
	SentRefused SentStatus = "refused"
	// SentUndelivered 表示来信未能送达（目标关闭/归档/删除或投递失败）。
	SentUndelivered SentStatus = "undelivered"
)

// MapFateToSentStatus 将底层信件命运枚举归一为面向用户的发信状态。
func MapFateToSentStatus(fate string) SentStatus {
	switch strings.ToLower(strings.TrimSpace(fate)) {
	case pluginapi.PeerFateReplied:
		return SentReplied
	case pluginapi.PeerFateRead, "delivered":
		return SentDelivered
	case pluginapi.PeerFateAwaiting:
		return SentAwaiting
	case pluginapi.PeerFateHeld:
		return SentHeld
	case pluginapi.PeerFateRefused:
		return SentRefused
	case pluginapi.PeerFateClosed, "undelivered", "failed":
		return SentUndelivered
	default:
		return SentQueued
	}
}

// IsSessionTool 报告 toolName 是否属于 plume.sessions 注册的会话互通与治理工具之一。
func IsSessionTool(toolName string) bool {
	switch toolName {
	case ToolListSessions, ToolReadSession, ToolSendMessage, ToolDetachSession, ToolSearchSessions, ToolStopSession:
		return true
	default:
		return false
	}
}

// ListedSession 描述 list_sessions 返回的单条可见会话快照（含地址、状态与当前 todo 步）。
type ListedSession struct {
	Address       string        `json:"address"`
	ID            string        `json:"id"`
	Name          string        `json:"name,omitempty"`
	Title         string        `json:"title,omitempty"`
	Linked        bool          `json:"linked,omitempty"`
	Status        SessionStatus `json:"status"`
	StatusLabel   string        `json:"statusLabel"`
	WaitingReason string        `json:"waitingReason,omitempty"`
	CurrentTodo   string        `json:"currentTodo,omitempty"`
}

// ReceiptStats 汇总当前回执账本中的脱敏聚合回执计数与活跃限流定向会话对计数。
type ReceiptStats struct {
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

var (
	listSessionsSchema = json.RawMessage(`{
		"type": "object",
		"properties": {
			"linked": {
				"type": "boolean",
				"description": "When true, only list sessions in the same spawnedFrom linked group."
			},
			"offset": {
				"type": "integer",
				"minimum": 0,
				"description": "0-based pagination offset."
			},
			"limit": {
				"type": "integer",
				"minimum": 1,
				"description": "Maximum number of sessions to return (default 50, max 200)."
			},
			"query": {
				"type": "string",
				"description": "Optional case-insensitive filter on address, title, or short name."
			}
		}
	}`)

	readSessionSchema = json.RawMessage(`{
		"type": "object",
		"properties": {
			"to": {
				"type": "string",
				"description": "Target session ID, short name, or unique title prefix."
			},
			"start": {
				"type": "string",
				"enum": ["head", "tail"],
				"description": "Pagination origin: head (oldest) or tail (newest)."
			},
			"offset": {
				"type": "integer",
				"minimum": 0,
				"description": "0-based offset from start."
			},
			"limit": {
				"type": "integer",
				"minimum": 1,
				"description": "Maximum number of messages to return."
			},
			"maxChars": {
				"type": "integer",
				"minimum": 1,
				"description": "Maximum Unicode character budget per page (default 12000)."
			},
			"query": {
				"type": "string",
				"description": "Case-insensitive keyword filter (space-separated AND terms)."
			}
		},
		"required": ["to"]
	}`)

	sendMessageSchema = json.RawMessage(`{
		"type": "object",
		"properties": {
			"to": {"type": "string", "description": "Target session ID, short name, or unique title prefix."},
			"message": {"type": "string", "description": "Message body (max 20000 Unicode chars)."}
		},
		"required": ["to", "message"]
	}`)

	detachSessionSchema = json.RawMessage(`{
		"type": "object",
		"properties": {
			"to": {"type": "string", "description": "Spawned session reference (or \"self\") to detach from its direct origin. Only isolated worktree AI-spawned sessions may be detached."}
		},
		"required": ["to"]
	}`)

	searchSessionsSchema = json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {"type": "string", "description": "Case-insensitive space-separated AND keywords to search across visible peer sessions."},
			"limit": {"type": "integer", "minimum": 1, "maximum": 20, "description": "Maximum number of hits to return (default 20, max 20)."},
			"linked": {"type": "boolean", "description": "When true, search only sessions in the same linked spawn group."}
		},
		"required": ["query"]
	}`)

	stopSessionSchema = json.RawMessage(`{
		"type": "object",
		"properties": {
			"to": {"type": "string", "description": "Direct spawned session reference to stop."},
			"turnId": {"type": "string", "description": "Optional active turnId guard to avoid stopping a newer turn."},
			"reason": {"type": "string", "description": "Optional brief reason for stopping the spawned session."}
		},
		"required": ["to"]
	}`)

	listSessionsToolLineJSON = json.RawMessage(`{
		"tool": "list_sessions",
		"verb": "List sessions",
		"verbByLang": {"zh": "列出同级会话"},
		"targetExpr": "args.query"
	}`)

	readSessionToolLineJSON = json.RawMessage(`{
		"tool": "read_session",
		"verb": "Read session",
		"verbByLang": {"zh": "读取会话"},
		"targetExpr": "details.label",
		"pathExpr": "args.to"
	}`)

	sendMessageToolLineJSON = json.RawMessage(`{
		"tool": "send_message",
		"verb": "Send message",
		"verbByLang": {"zh": "发送消息"},
		"targetExpr": "details.toLabel",
		"pathExpr": "args.to",
		"detailExpr": "details.statusLabel"
	}`)

	searchSessionsToolLineJSON = json.RawMessage(`{
		"tool": "search_sessions",
		"verb": "Search sessions",
		"verbByLang": {"zh": "搜索会话"},
		"targetExpr": "args.query"
	}`)

	stopSessionToolLineJSON = json.RawMessage(`{
		"tool": "stop_session",
		"verb": "Stop session",
		"verbByLang": {"zh": "停止派生会话"},
		"targetExpr": "details.address",
		"pathExpr": "args.to"
	}`)

	detachSessionToolLineJSON = json.RawMessage(`{
		"tool": "detach_session",
		"verb": "Detach session",
		"verbByLang": {"zh": "解绑派生会话"},
		"targetExpr": "details.address",
		"pathExpr": "args.to"
	}`)
)

func normalizeIdentity(id pluginapi.Identity) pluginapi.Identity {
	id.ID = strings.TrimSpace(id.ID)
	if id.ID == "" {
		id.ID = PluginID
	}
	id.Version = strings.TrimSpace(id.Version)
	if id.Version == "" {
		id.Version = defaultPluginVersion
	}
	if id.API == (pluginapi.VersionRange{}) {
		id.API = pluginapi.V2_14Range
	}
	return id
}

func buildToolDecls() []pluginapi.ToolDef {
	return []pluginapi.ToolDef{
		{
			Name:         ToolListSessions,
			Description:  "List visible peer top-level sessions (same project, same Git repository/worktree, or linked spawn group) with address `name [ref]`, status, and current todo step.",
			Kind:         "list",
			ReadOnly:     true,
			TopLevelOnly: true,
			InputSchema:  listSessionsSchema,
		},
		{
			Name:         ToolReadSession,
			Description:  "Read another visible session's transcript without interrupting it (paginated, default 12000 chars/page, optional keyword query).",
			Kind:         "view",
			ReadOnly:     true,
			TopLevelOnly: true,
			InputSchema:  readSessionSchema,
		},
		{
			Name:         ToolSendMessage,
			Description:  "Send a one-way message to another visible top-level session and immediately return a delivery receipt.",
			ReadOnly:     false,
			TopLevelOnly: true,
			InputSchema:  sendMessageSchema,
		},
		{
			Name:         ToolDetachSession,
			Description:  "Detach an isolated-worktree AI-spawned session from its direct origin (clearing spawnedFrom while preserving forkedFrom).",
			ReadOnly:     false,
			TopLevelOnly: true,
			InputSchema:  detachSessionSchema,
		},
		{
			Name:         ToolSearchSessions,
			Description:  "Search recent history across visible peer sessions (up to 30 sessions, 20 sanitized hits) without interrupting them.",
			Kind:         "search",
			ReadOnly:     true,
			TopLevelOnly: true,
			InputSchema:  searchSessionsSchema,
		},
		{
			Name:         ToolStopSession,
			Description:  "Stop a running direct spawned session (refused if waiting for human approval or if the active turnId changed).",
			ReadOnly:     false,
			TopLevelOnly: true,
			InputSchema:  stopSessionSchema,
		},
	}
}

func buildManifest(id pluginapi.Identity) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id.ID,
		Version:         id.Version,
		DisplayName:     zhTexts.pluginName,
		Description:     zhTexts.pluginDesc,
		Category:        pluginapi.CategoryCollaboration,
		Icon:            "messages-square",
		API:             id.API,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation: pluginapi.ActivationSpec{
			Mode:   pluginapi.ActivationOnStartup,
			Reason: "Inject peer session prompt context and publish settings statistics",
		},
		Capabilities: []pluginapi.CapabilityGrant{
			{
				Name:   pluginapi.CapSessionPeer,
				Reason: "List, read, message, and query delivery statistics for visible peer sessions",
			},
			{
				Name:   pluginapi.CapUIPublish,
				Reason: "Publish native settings statistics",
			},
			{
				Name:   pluginapi.CapStoreRead,
				Reason: "Read persisted session messaging plugin state",
			},
			{
				Name:   pluginapi.CapStoreWrite,
				Reason: "Persist session messaging plugin state",
			},
		},
		Tools:    buildToolDecls(),
		Commands: buildCommandDecls(pluginapi.LocaleZhHans),
		Interceptors: []pluginapi.InterceptorDecl{
			{
				Hook:  pluginapi.InterceptModelContext,
				Phase: pluginapi.PhaseBefore,
				Order: modelContextOrder,
			},
		},
		Events: []pluginapi.EventHook{
			pluginapi.EventTurnFinished,
			pluginapi.EventSessionDeleted,
			pluginapi.EventSessionArchived,
		},
		UISlots: []pluginapi.UISlotDecl{
			{
				Kind:  pluginapi.UISlotToolLine,
				ID:    "list-sessions-line",
				Title: "列出同级会话",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "List sessions"},
				},
				Tools:    []string{ToolListSessions},
				ToolLine: append(json.RawMessage(nil), listSessionsToolLineJSON...),
			},
			{
				Kind:  pluginapi.UISlotToolLine,
				ID:    "read-session-line",
				Title: "读取会话",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Read session"},
				},
				Tools:    []string{ToolReadSession},
				ToolLine: append(json.RawMessage(nil), readSessionToolLineJSON...),
			},
			{
				Kind:  pluginapi.UISlotToolLine,
				ID:    "send-message-line",
				Title: "发送消息",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Send message"},
				},
				Tools:    []string{ToolSendMessage},
				ToolLine: append(json.RawMessage(nil), sendMessageToolLineJSON...),
			},
			{
				Kind:  pluginapi.UISlotToolLine,
				ID:    "search-sessions-line",
				Title: "搜索会话",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Search sessions"},
				},
				Tools:    []string{ToolSearchSessions},
				ToolLine: append(json.RawMessage(nil), searchSessionsToolLineJSON...),
			},
			{
				Kind:  pluginapi.UISlotToolLine,
				ID:    "stop-session-line",
				Title: "停止派生会话",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Stop session"},
				},
				Tools:    []string{ToolStopSession},
				ToolLine: append(json.RawMessage(nil), stopSessionToolLineJSON...),
			},
			{
				Kind:  pluginapi.UISlotToolLine,
				ID:    "detach-session-line",
				Title: "解绑派生会话",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Detach session"},
				},
				Tools:    []string{ToolDetachSession},
				ToolLine: append(json.RawMessage(nil), detachSessionToolLineJSON...),
			},
			{
				Kind:  pluginapi.UISlotNativeSettings,
				ID:    SettingsSlotID,
				Title: zhTexts.pluginName,
				Icon:  "messages-square",
				Order: pluginPriority,
			},
		},
	}
}

func buildCommandDecls(locale string) []pluginapi.CommandDecl {
	txt := textsForLocale(locale)
	return []pluginapi.CommandDecl{
		{
			Name:        InspectStatusCommandName,
			Prefix:      "",
			Title:       txt.inspectCmdTitle,
			Description: txt.inspectCmdDesc,
		},
	}
}
