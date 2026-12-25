// Plume v2 受控「插件代管会话（Steward）」作用域、强类型实时运行态帧（session.live）与生命周期载荷定义。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// StewardObserveScope 描述插件对会话的观察范围（""、"owned" 或 "all"）。
type StewardObserveScope string

// StewardObserveNone、StewardObserveOwned 与 StewardObserveAll 定义插件可观察的会话可见范围。
const (
	StewardObserveNone  StewardObserveScope = ""
	StewardObserveOwned StewardObserveScope = "owned"
	StewardObserveAll   StewardObserveScope = "all"
)

// ValidStewardObserveScope 报告 s 是否为合法的 v2 会话观察范围。
func ValidStewardObserveScope(s StewardObserveScope) bool {
	return s == StewardObserveNone || s == StewardObserveOwned || s == StewardObserveAll
}

// StewardManageScope 描述插件对会话的独占管理范围（"" 或 "sessions"）。
type StewardManageScope string

// StewardManageNone 与 StewardManageSessions 定义守护插件可托管的会话控制范围。
const (
	StewardManageNone     StewardManageScope = ""
	StewardManageSessions StewardManageScope = "sessions"
)

// ValidStewardManageScope 报告 s 是否为合法的 v2 会话代管范围。
func ValidStewardManageScope(s StewardManageScope) bool {
	return s == StewardManageNone || s == StewardManageSessions
}

// StewardControlState 描述宿主当前独占的插件代管会话状态快照（不可变纯值）。
type StewardControlState struct {
	Active         bool                `json:"active"`
	PluginID       string              `json:"pluginId,omitempty"`
	DisplayName    string              `json:"displayName,omitempty"`
	ObserveScope   StewardObserveScope `json:"observeScope,omitempty"`
	ManageScope    StewardManageScope  `json:"manageScope,omitempty"`
	StartedAtUnix  int64               `json:"startedAtUnix,omitempty"`
	ForbidAlwaysOK bool                `json:"forbidAlwaysOk"`
}

// RelayNotice 返回代管插件转话时的明确未核实来源声明。
func (s StewardControlState) RelayNotice() string {
	if !s.Active {
		return ""
	}
	name := strings.TrimSpace(s.DisplayName)
	if name == "" {
		name = strings.TrimSpace(s.PluginID)
	}
	if name == "" {
		name = "外部插件"
	}
	return "由「" + name + "」代管转话（来源未经本机用户核实；已禁止「以后不再问」）"
}

// StewardTurnNotice 描述由代管插件发起或转话的单回合归属元数据。
type StewardTurnNotice struct {
	SessionRef  string `json:"sessionRef"`
	PluginID    string `json:"pluginId"`
	DisplayName string `json:"displayName"`
	RelayOrigin string `json:"relayOrigin,omitempty"`
	Unverified  bool   `json:"unverified"`
}

// Validate 校验代管回合通知的字段合法性；代管转话必须显式保留 Unverified=true 语义并过滤控制字符。
func (n StewardTurnNotice) Validate() error {
	if !manifestcheck.IsValidOpaqueRef(n.SessionRef) {
		return NewError(CodeInvalidArgument, "invalid steward sessionRef")
	}
	if !manifestcheck.IsValidPluginID(n.PluginID) {
		return NewError(CodeInvalidArgument, "invalid steward pluginId")
	}
	if n.DisplayName != "" && !manifestcheck.IsValidDisplayText(n.DisplayName, 1, 80) {
		return NewError(CodeInvalidArgument, "invalid steward displayName")
	}
	if n.RelayOrigin != "" && !manifestcheck.IsValidDisplayText(n.RelayOrigin, 1, 128) {
		return NewError(CodeInvalidArgument, "invalid steward relayOrigin")
	}
	if !n.Unverified {
		return NewError(CodeInvalidArgument, "steward relayed turn must remain marked unverified")
	}
	return nil
}

const (
	// MaxLiveActiveTools 限制单帧 SessionLiveFrame 携带的活跃工具槽位最大数量（超出时由 ActiveToolsTotal 体现总数）。
	MaxLiveActiveTools = 16
	// MaxLiveToolSummaryRunes 限制单个 LiveToolSlot.Summary 的最大 Unicode 码点数。
	MaxLiveToolSummaryRunes = 256
	// MaxLiveRetryReasonRunes 限制 LiveRetryState.Reason 的最大 Unicode 码点数。
	MaxLiveRetryReasonRunes = 256
)

// SessionLivePhase 表示 session.live 实时运行态帧的主展示阶段。
// 主阶段冲突裁决优先级固定为：waiting_approval > compacting > tools > streaming > thinking > idle。
type SessionLivePhase string

// LivePhaseIdle 等常量定义 session.live 支持的 6 种主阶段枚举。
const (
	LivePhaseIdle            SessionLivePhase = "idle"
	LivePhaseThinking        SessionLivePhase = "thinking"
	LivePhaseStreaming       SessionLivePhase = "streaming"
	LivePhaseTools           SessionLivePhase = "tools"
	LivePhaseWaitingApproval SessionLivePhase = "waiting_approval"
	LivePhaseCompacting      SessionLivePhase = "compacting"
)

// ValidSessionLivePhase 报告 p 是否为合法的 session.live 主阶段枚举。
func ValidSessionLivePhase(p SessionLivePhase) bool {
	return SessionLivePhasePriority(p) >= 0
}

// SessionLivePhasePriority 返回主阶段冲突裁决优先级（值越大优先级越高，非法阶段返回 -1）。
// 固定顺序：waiting_approval(5) > compacting(4) > tools(3) > streaming(2) > thinking(1) > idle(0)。
func SessionLivePhasePriority(p SessionLivePhase) int {
	switch p {
	case LivePhaseWaitingApproval:
		return 5
	case LivePhaseCompacting:
		return 4
	case LivePhaseTools:
		return 3
	case LivePhaseStreaming:
		return 2
	case LivePhaseThinking:
		return 1
	case LivePhaseIdle:
		return 0
	default:
		return -1
	}
}

// LiveToolSlot 描述 session.live 帧中单个正在执行或刚结束的工具槽位状态。
type LiveToolSlot struct {
	CallID  string `json:"callId"`
	Name    string `json:"name"`
	Status  string `json:"status"` // "pending" | "running" | "done" | "error"
	Summary string `json:"summary,omitempty"`
}

// ValidLiveToolStatus 报告 s 是否为合法的实时工具槽位状态（pending / running / done / error）。
func ValidLiveToolStatus(s string) bool {
	return s == "pending" || s == "running" || s == "done" || s == "error"
}

// LiveRetryState 描述 session.live 帧中的重试退避状态。
type LiveRetryState struct {
	Attempt     int    `json:"attempt"`
	MaxAttempts int    `json:"maxAttempts,omitempty"`
	DelayMs     int64  `json:"delayMs,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// SessionLiveFrame 是宿主经 session.live（仅 notify）向观察者推送的强类型会话实时运行态与节流增量帧。
type SessionLiveFrame struct {
	SessionID        string           `json:"sessionId"`
	Seq              uint64           `json:"seq"`
	TurnID           string           `json:"turnId,omitempty"`
	StepIndex        int              `json:"stepIndex,omitempty"`
	StreamGen        uint64           `json:"streamGen,omitempty"`
	Reset            bool             `json:"reset,omitempty"`
	Gap              bool             `json:"gap,omitempty"`
	Phase            SessionLivePhase `json:"phase"`
	Running          bool             `json:"running"`
	Done             bool             `json:"done"`
	Active           bool             `json:"active"`
	WaitingCount     int              `json:"waitingCount,omitempty"`
	ActiveTools      []LiveToolSlot   `json:"activeTools,omitempty"`
	ActiveToolsTotal int              `json:"activeToolsTotal,omitempty"`
	Retry            *LiveRetryState  `json:"retry,omitempty"`
	StartedAtMs      int64            `json:"startedAtMs,omitempty"`
	FinishedAtMs     int64            `json:"finishedAtMs,omitempty"`
	ObservedAtMs     int64            `json:"observedAtMs,omitempty"`
	TextDelta        string           `json:"textDelta,omitempty"`
}

// Validate 校验 SessionLiveFrame 的会话标识、主阶段、槽位上限、UTF-8 文本与 256 KiB 整帧预算。
func (f SessionLiveFrame) Validate() error {
	if !manifestcheck.IsValidOpaqueRef(f.SessionID) {
		return NewError(CodeInvalidArgument, "session.live requires valid sessionId")
	}
	if f.Seq > uint64(MaxSafeInt) || f.StreamGen > uint64(MaxSafeInt) {
		return NewError(CodeInvalidArgument, "session.live seq or streamGen out of safe range")
	}
	if f.TurnID != "" && !manifestcheck.IsValidOpaqueRef(f.TurnID) {
		return NewError(CodeInvalidArgument, "session.live has invalid turnId")
	}
	if f.StepIndex < 0 || f.WaitingCount < 0 {
		return NewError(CodeInvalidArgument, "session.live stepIndex and waitingCount must be non-negative")
	}
	if !ValidSessionLivePhase(f.Phase) {
		return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported session.live phase %q", f.Phase))
	}
	if len(f.ActiveTools) > MaxLiveActiveTools {
		return NewError(CodeInvalidArgument, fmt.Sprintf("session.live activeTools exceeds %d items", MaxLiveActiveTools))
	}
	if f.ActiveToolsTotal < 0 || (f.ActiveToolsTotal > 0 && f.ActiveToolsTotal < len(f.ActiveTools)) {
		return NewError(CodeInvalidArgument, "session.live activeToolsTotal invalid")
	}
	for _, slot := range f.ActiveTools {
		if !manifestcheck.IsValidOpaqueRef(slot.CallID) || !manifestcheck.IsValidDisplayText(slot.Name, 1, 128) || !ValidLiveToolStatus(slot.Status) {
			return NewError(CodeInvalidArgument, "session.live activeTool has invalid callId, name, or status")
		}
		if !utf8.ValidString(slot.Summary) || strings.ContainsRune(slot.Summary, '\x00') || utf8.RuneCountInString(slot.Summary) > MaxLiveToolSummaryRunes {
			return NewError(CodeInvalidArgument, "session.live activeTool summary invalid or exceeds 256 runes")
		}
	}
	if f.Retry != nil {
		if f.Retry.Attempt < 0 || f.Retry.MaxAttempts < 0 || !manifestcheck.IsSafeNonNegInt64(f.Retry.DelayMs, MaxSafeInt) {
			return NewError(CodeInvalidArgument, "session.live retry counters or delayMs invalid")
		}
		if !utf8.ValidString(f.Retry.Reason) || strings.ContainsRune(f.Retry.Reason, '\x00') || utf8.RuneCountInString(f.Retry.Reason) > MaxLiveRetryReasonRunes {
			return NewError(CodeInvalidArgument, "session.live retry reason invalid or exceeds 256 runes")
		}
	}
	if !manifestcheck.IsSafeNonNegInt64(f.StartedAtMs, MaxSafeInt) ||
		!manifestcheck.IsSafeNonNegInt64(f.FinishedAtMs, MaxSafeInt) ||
		!manifestcheck.IsSafeNonNegInt64(f.ObservedAtMs, MaxSafeInt) {
		return NewError(CodeInvalidArgument, "session.live timestamps out of safe range")
	}
	if !utf8.ValidString(f.TextDelta) || len(f.TextDelta) > MaxPayloadBytes {
		return NewError(CodeInvalidArgument, "session.live textDelta invalid or exceeds 256 KiB limit")
	}
	// 因为 encoding/json 会将 '<'/'>'/'&' 与控制字符 6 倍转义为 \u00XX，且 16 个工具槽位可额外占用数十 KiB，
	// 所以 TextDelta 超过 32 KiB 或同时携带工具槽位时执行精确序列化体积校验，避免 256 KiB 线帧上限被转义膨胀绕过。
	if len(f.TextDelta) > 32*1024 || (len(f.ActiveTools) > 0 && len(f.TextDelta) > 0) {
		if encoded, err := json.Marshal(f); err != nil || len(encoded) > MaxPayloadBytes {
			return NewError(CodeInvalidArgument, "session.live frame exceeds 256 KiB limit")
		}
	}
	return nil
}

// NavSlot 表示侧栏两大自定义导航入口槽位：顶部横向胶囊栏与新对话下方快捷列表。
type NavSlot string

const (
	NavSlotTopBar       NavSlot = "top_bar"       // 入口一：顶部横向胶囊导航栏
	NavSlotShortcutList NavSlot = "shortcut_list" // 入口二：新对话下方快捷列表
)

// NavPlacement 表示 page 槽位允许挂载的侧栏导航入口位置策略（空值等同 any）。
type NavPlacement string

const (
	NavPlacementAny          NavPlacement = "any"           // 自由分配到入口一或入口二（全局互斥）
	NavPlacementTopBar       NavPlacement = "top_bar"       // 锁定入口一（顶部横向胶囊导航栏）
	NavPlacementShortcutList NavPlacement = "shortcut_list" // 锁定入口二（新对话下方快捷列表）
)

// ValidNavSlot 报告 slot 是否为合法的侧栏导航槽位枚举。
func ValidNavSlot(slot NavSlot) bool {
	return slot == NavSlotTopBar || slot == NavSlotShortcutList
}

// ValidNavPlacement 报告 p 是否为合法的导航入口位置声明枚举。
func ValidNavPlacement(p NavPlacement) bool {
	return p == NavPlacementAny || p == NavPlacementTopBar || p == NavPlacementShortcutList
}

// 通用桌面交互、全局快捷键、屏幕采集/贴图、剪贴板与受控导出能力枚举。
const (
	CapGlobalShortcut Capability = "global.shortcut"
	CapScreenCapture  Capability = "screen.capture"
	CapScreenPin      Capability = "screen.pin"
	CapClipboardWrite Capability = "clipboard.write"
	CapFilesExport    Capability = "files.export"
)

// ShortcutTriggeredEvent 是宿主在用户按下全局快捷键后经 host.callback("shortcut.triggered") 下发的载荷。
type ShortcutTriggeredEvent struct {
	ID           string `json:"id"`
	Accelerator  string `json:"accelerator,omitempty"`
	GestureToken string `json:"gestureToken,omitempty"`
}

// TurnStartedPayload 描述 turn.started 事件的结构化载荷（回合标识、可选父会话标识与毫秒时间戳）。
type TurnStartedPayload struct {
	TurnID      string `json:"turnId,omitempty"`
	ParentID    string `json:"parentId,omitempty"`
	TimestampMs int64  `json:"timestampMs,omitempty"`
}

// Validate 校验 turn.started 载荷的标识与时间戳安全区间。
func (p TurnStartedPayload) Validate() error {
	if p.TurnID != "" && !manifestcheck.IsValidOpaqueRef(p.TurnID) {
		return NewError(CodeInvalidArgument, "turn.started payload turnId invalid")
	}
	if p.ParentID != "" && !manifestcheck.IsValidOpaqueRef(p.ParentID) {
		return NewError(CodeInvalidArgument, "turn.started payload parentId invalid")
	}
	if !manifestcheck.IsSafeNonNegInt64(p.TimestampMs, MaxSafeInt) {
		return NewError(CodeInvalidArgument, "turn.started payload timestampMs out of safe range")
	}
	return nil
}

// DecodeTurnStartedPayload 从 turn.started 事件中解码并校验 TurnStartedPayload；载荷省略 turnId 时自动回填 ev.TurnID。
func DecodeTurnStartedPayload(ev HookEvent) (TurnStartedPayload, error) {
	if ev.Name != EventTurnStarted {
		return TurnStartedPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q event, got %q", EventTurnStarted, ev.Name))
	}
	if len(ev.Payload) == 0 {
		out := TurnStartedPayload{TurnID: ev.TurnID}
		return out, out.Validate()
	}
	if len(ev.Payload) > MaxPayloadBytes {
		return TurnStartedPayload{}, NewError(CodeInvalidArgument, "turn.started payload exceeds 256 KiB limit")
	}
	root, err := parseWireObject(ev.Payload, CodeInvalidArgument, "turn.started payload", nil, []string{"turnId", "parentId", "timestampMs"})
	if err != nil {
		return TurnStartedPayload{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := TurnStartedPayload{
		TurnID:   strings.TrimSpace(r.OptStr("turnId")),
		ParentID: strings.TrimSpace(r.OptStr("parentId")),
	}
	if r.Err != nil {
		return TurnStartedPayload{}, NewError(CodeInvalidArgument, "turn.started payload: "+r.Err.Error())
	}
	if ts, ok, err := root.OptInt64("timestampMs"); err != nil {
		return TurnStartedPayload{}, NewError(CodeInvalidArgument, "turn.started payload: "+err.Error())
	} else if ok {
		out.TimestampMs = ts
	}
	if out.TurnID == "" {
		out.TurnID = ev.TurnID
	} else if ev.TurnID != "" && out.TurnID != ev.TurnID {
		return TurnStartedPayload{}, NewError(CodeInvalidArgument, "turn.started payload turnId mismatches hook event turnId")
	}
	if err := out.Validate(); err != nil {
		return TurnStartedPayload{}, err
	}
	return out, nil
}

// SessionFocusChangedPayload 描述 session.focus_changed 事件的结构化载荷（仅携带窗格标识，不披露工作目录路径）。
type SessionFocusChangedPayload struct {
	PaneID string `json:"paneId,omitempty"`
}

// Validate 校验窗格焦点变更载荷中的窗格标识合法性。
func (p SessionFocusChangedPayload) Validate() error {
	if p.PaneID != "" && !manifestcheck.IsValidOpaqueRef(p.PaneID) {
		return NewError(CodeInvalidArgument, "session.focus_changed paneId invalid")
	}
	return nil
}

// DecodeSessionFocusChangedPayload 从 session.focus_changed 事件中解码并校验 SessionFocusChangedPayload；载荷为空时返回零值且无错。
func DecodeSessionFocusChangedPayload(ev HookEvent) (SessionFocusChangedPayload, error) {
	if ev.Name != EventSessionFocusChanged {
		return SessionFocusChangedPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q event, got %q", EventSessionFocusChanged, ev.Name))
	}
	if len(ev.Payload) == 0 {
		return SessionFocusChangedPayload{}, nil
	}
	if len(ev.Payload) > MaxPayloadBytes {
		return SessionFocusChangedPayload{}, NewError(CodeInvalidArgument, "session.focus_changed payload exceeds 256 KiB limit")
	}
	root, err := parseWireObject(ev.Payload, CodeInvalidArgument, "session.focus_changed payload", nil, []string{"paneId"})
	if err != nil {
		return SessionFocusChangedPayload{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := SessionFocusChangedPayload{PaneID: strings.TrimSpace(r.OptStr("paneId"))}
	if r.Err != nil {
		return SessionFocusChangedPayload{}, NewError(CodeInvalidArgument, "session.focus_changed payload: "+r.Err.Error())
	}
	if err := out.Validate(); err != nil {
		return SessionFocusChangedPayload{}, err
	}
	return out, nil
}

// SessionArchivedPayload 描述 session.archived 事件的结构化载荷，显式区分归档（archived=true）与取消归档（archived=false）。
// 宿主向无当前会话路径读取权的订阅者投递时仅清零 CWD、完整保留 Archived 布尔值。
type SessionArchivedPayload struct {
	Archived bool   `json:"archived"`
	CWD      string `json:"cwd,omitempty"`
}

// Validate 校验归档事件载荷的可选受控目录快照合法性。
func (p SessionArchivedPayload) Validate() error {
	if len(p.CWD) > maxLifecyclePathBytes || strings.ContainsRune(p.CWD, '\x00') {
		return NewError(CodeInvalidArgument, "session.archived payload cwd invalid")
	}
	return nil
}

// DecodeSessionArchivedPayload 从 session.archived 事件中严格解码并校验 SessionArchivedPayload（要求显式包含布尔 archived 字段）。
func DecodeSessionArchivedPayload(ev HookEvent) (SessionArchivedPayload, error) {
	if ev.Name != EventSessionArchived {
		return SessionArchivedPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q event, got %q", EventSessionArchived, ev.Name))
	}
	if len(ev.Payload) == 0 || len(ev.Payload) > MaxPayloadBytes {
		return SessionArchivedPayload{}, NewError(CodeInvalidArgument, "session.archived requires non-empty payload within 256 KiB")
	}
	root, err := parseWireObject(ev.Payload, CodeInvalidArgument, "session.archived payload", []string{"archived"}, []string{"cwd"})
	if err != nil {
		return SessionArchivedPayload{}, err
	}
	archived, err := root.Get("archived").AsBool()
	if err != nil {
		return SessionArchivedPayload{}, NewError(CodeInvalidArgument, "session.archived payload: archived must be a boolean")
	}
	r := strictjson.FieldReader{Node: root}
	out := SessionArchivedPayload{
		Archived: archived,
		CWD:      strings.TrimSpace(r.OptStr("cwd")),
	}
	if r.Err != nil {
		return SessionArchivedPayload{}, NewError(CodeInvalidArgument, "session.archived payload: "+r.Err.Error())
	}
	if err := out.Validate(); err != nil {
		return SessionArchivedPayload{}, err
	}
	return out, nil
}

// SettingsNavGroup 表示插件设置页在宿主设置弹窗左侧导航栏中的分组位置。
type SettingsNavGroup string

// SettingsNavBasic 等常量定义插件设置页在宿主导航栏中的归属分组。
const (
	SettingsNavBasic SettingsNavGroup = "basic"
	SettingsNavAgent SettingsNavGroup = "agent"
	SettingsNavVCS   SettingsNavGroup = "vcs"
	SettingsNavData  SettingsNavGroup = "data"
	SettingsNavAbout SettingsNavGroup = "about"
)

// ValidSettingsNavGroup 报告 g 是否为合法的设置弹窗左侧导航分组枚举。
func ValidSettingsNavGroup(g SettingsNavGroup) bool {
	switch g {
	case SettingsNavBasic, SettingsNavAgent, SettingsNavVCS, SettingsNavData, SettingsNavAbout:
		return true
	default:
		return false
	}
}

const (
	// EnvPluginLocale 是宿主向外部插件子进程传递初始解析后界面语言的环境变量名。
	EnvPluginLocale = "PLUME_LOCALE"
	// LocaleZhHans 表示简体中文界面语言。
	LocaleZhHans = "zh-Hans"
	// LocaleEn 表示英文界面语言。
	LocaleEn = "en"
	// StateScopeLocale 是 state.sync 用于广播宿主界面语言变更的作用域标识。
	StateScopeLocale = "locale"
)

// NormalizeLocale 将任意 BCP-47 语言标签收敛为 Plume 支持的两种界面语言（zh-Hans 或 en）；
// 空字符串回落为 zh-Hans，中文变体收敛为 zh-Hans，其余非中文标签统一收敛为 en。
func NormalizeLocale(raw string) string {
	s := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "_", "-")))
	if s == "" || s == "zh" || strings.HasPrefix(s, "zh-") {
		return LocaleZhHans
	}
	return LocaleEn
}

// DecodeStateSyncBody 严格解码 state.sync 通知载荷。
func DecodeStateSyncBody(raw json.RawMessage) (StateSyncBody, error) {
	root, err := parseWireObject(raw, CodeProtocolError, "state.sync", []string{"scope", "data"}, []string{"sessionId", "revision"})
	if err != nil {
		return StateSyncBody{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := StateSyncBody{
		Scope:     r.ReqStr("scope"),
		SessionID: r.OptStr("sessionId"),
		Data:      r.RawMax("data", true, false, MaxPayloadBytes),
	}
	if r.Err != nil {
		return StateSyncBody{}, NewError(CodeInvalidArgument, "state.sync: "+r.Err.Error())
	}
	if !isValidStateSyncScope(out.Scope) ||
		(out.SessionID != "" && !manifestcheck.IsValidOpaqueRef(out.SessionID)) {
		return StateSyncBody{}, NewError(CodeInvalidArgument, "invalid state.sync scope or sessionId")
	}
	if rn := root.Get("revision"); rn != nil {
		rev, err := rn.AsUint64()
		if err != nil || rev > uint64(MaxSafeInt) {
			return StateSyncBody{}, NewError(CodeInvalidArgument, "invalid state.sync revision")
		}
		out.Revision = rev
	}
	return out, nil
}

func isValidStateSyncScope(scope string) bool {
	switch scope {
	case "settings", "store", "sessionStore", StateScopeLocale:
		return true
	default:
		return false
	}
}

// EngineModelMode 表示外部引擎所使用的模型目录来源模式。
type EngineModelMode string

const (
	// EngineModelModeOwnModels 表示引擎自带模型目录（缺省）。
	EngineModelModeOwnModels EngineModelMode = "own_models"
	// EngineModelModeHostModels 表示引擎复用宿主模型目录。
	EngineModelModeHostModels EngineModelMode = "host_models"
)

// ValidEngineModelMode 报告 m 是否为合法的外部引擎模型模式枚举。
func ValidEngineModelMode(m EngineModelMode) bool {
	return manifestcheck.IsValidEngineModelMode(string(m))
}

// ValidEngineApprovalGranularity 报告 g 是否为合法的引擎审批粒度枚举。
func ValidEngineApprovalGranularity(g string) bool {
	return manifestcheck.IsValidEngineApprovalGranularity(g)
}

// ValidEngineNativeToolGroup 报告 g 是否属于 8 组原生工具白名单之一。
func ValidEngineNativeToolGroup(g string) bool {
	return manifestcheck.IsValidEngineNativeToolGroup(g)
}

// EngineCapabilities 描述外部智能体引擎显式声明的 14 项能力开关与审批粒度。
type EngineCapabilities struct {
	Compact              bool   `json:"compact,omitempty"`
	AutoTitle            bool   `json:"autoTitle,omitempty"`
	OneshotText          bool   `json:"oneshotText,omitempty"`
	Revert               bool   `json:"revert,omitempty"`
	Fork                 bool   `json:"fork,omitempty"`
	Steer                bool   `json:"steer,omitempty"`
	CWDCommands          bool   `json:"cwdCommands,omitempty"`
	MCPBridge            bool   `json:"mcpBridge,omitempty"`
	NativeSubagents      bool   `json:"nativeSubagents,omitempty"`
	ContextEstimate      bool   `json:"contextEstimate,omitempty"`
	IdleCompaction       bool   `json:"idleCompaction,omitempty"`
	SessionLock          bool   `json:"sessionLock,omitempty"`
	LivePermissionSwitch bool   `json:"livePermissionSwitch,omitempty"`
	ApprovalGranularity  string `json:"approvalGranularity,omitempty"`
}

// EffectiveApprovalGranularity 返回缺省补齐为 "step" 的生效审批粒度。
func (c EngineCapabilities) EffectiveApprovalGranularity() string {
	if c.ApprovalGranularity == "" {
		return EngineApprovalStep
	}
	return c.ApprovalGranularity
}

// EngineFilePreImageState 描述文件变更事件写前/删除状态，区分新建空文件、清空/删除与未知前像语义。
type EngineFilePreImageState string

// EngineFilePreImagePresent 等常量描述外部引擎修改文件前的基线快照存在状态。
const (
	EngineFilePreImagePresent EngineFilePreImageState = "present"
	EngineFilePreImageMissing EngineFilePreImageState = "missing"
	EngineFilePreImageEmpty   EngineFilePreImageState = "empty"
	EngineFilePreImageDeleted EngineFilePreImageState = "deleted"
	EngineFilePreImageUnknown EngineFilePreImageState = "unknown"
)

// ValidEngineFilePreImageState 报告 s 是否为合法的文件前像状态枚举值。
func ValidEngineFilePreImageState(s EngineFilePreImageState) bool {
	switch s {
	case EngineFilePreImagePresent, EngineFilePreImageMissing, EngineFilePreImageEmpty,
		EngineFilePreImageDeleted, EngineFilePreImageUnknown:
		return true
	}
	return false
}

func decodeEngineCapabilitiesNode(n *strictjson.Node) (EngineCapabilities, error) {
	opt := []string{
		"compact", "autoTitle", "oneshotText", "revert", "fork", "steer",
		"cwdCommands", "mcpBridge", "nativeSubagents", "contextEstimate",
		"idleCompaction", "sessionLock", "livePermissionSwitch", "approvalGranularity",
	}
	if err := n.CheckObjectFields(nil, opt); err != nil {
		return EngineCapabilities{}, err
	}
	r := strictjson.FieldReader{Node: n}
	caps := EngineCapabilities{
		Compact: r.OptBool("compact"), AutoTitle: r.OptBool("autoTitle"),
		OneshotText: r.OptBool("oneshotText"), Revert: r.OptBool("revert"),
		Fork: r.OptBool("fork"), Steer: r.OptBool("steer"),
		CWDCommands: r.OptBool("cwdCommands"), MCPBridge: r.OptBool("mcpBridge"),
		NativeSubagents: r.OptBool("nativeSubagents"), ContextEstimate: r.OptBool("contextEstimate"),
		IdleCompaction: r.OptBool("idleCompaction"), SessionLock: r.OptBool("sessionLock"),
		LivePermissionSwitch: r.OptBool("livePermissionSwitch"),
		ApprovalGranularity:  r.OptStr("approvalGranularity"),
	}
	if r.Err != nil {
		return EngineCapabilities{}, r.Err
	}
	if n.Get("approvalGranularity") != nil && caps.ApprovalGranularity == "" {
		return EngineCapabilities{}, fmt.Errorf("approvalGranularity must not be empty")
	}
	return caps, nil
}

func decodeBinarySearchHintNode(n *strictjson.Node) (BinarySearchHint, error) {
	if err := n.CheckObjectFields([]string{"root"}, []string{"subpath", "glob", "os"}); err != nil {
		return BinarySearchHint{}, err
	}
	r := strictjson.FieldReader{Node: n}
	h := BinarySearchHint{
		Root: SearchHintRoot(r.ReqStr("root")), Subpath: r.OptStr("subpath"),
		Glob: r.OptStr("glob"), OS: r.OptStr("os"),
	}
	if r.Err != nil {
		return BinarySearchHint{}, r.Err
	}
	if (n.Get("subpath") != nil && h.Subpath == "") ||
		(n.Get("glob") != nil && h.Glob == "") ||
		(n.Get("os") != nil && h.OS == "") {
		return BinarySearchHint{}, fmt.Errorf("searchHint subpath, glob, and os must not be empty when present")
	}
	return h, nil
}
