// Plume 插件协议 v2.2 外部智能体引擎清单声明、能力契约、模型与斜杠命令元数据、回合流式通道与严格解码器。
package pluginapi

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// MaxEngineDiffBytes 等常量定义外部执行引擎 v2.1 协议的载荷限额与审批模式枚举。
const (
	// MaxEngineDiffBytes 为 engine.turn_event 单侧 Diff 内容（diffOld / diffNew）的最大字节数（256 KiB）。
	MaxEngineDiffBytes = 256 * 1024
	// MaxEngineSlashCommands 为 engine.models 响应允许返回的最大斜杠命令条数。
	MaxEngineSlashCommands = 128
	// MaxEngineExtraRoots 为 engine.turn_start 允许透传的最大额外工作区根目录条数。
	MaxEngineExtraRoots = 32
	// MaxAskHumanActionURLLen 为 human.request 中 actionUrl 的最大字节长度。
	MaxAskHumanActionURLLen = 2048
	// FeatureEngineExtV1 宣告外部引擎插件支持 v2.1 扩展字段（engine.models.cwd、extraRoots、keepTurns、sourceSessionId、revert/fork 与 warning）。
	FeatureEngineExtV1 = "engine.ext.v1"

	// 引擎审批粒度枚举常量（默认 "step"）。
	EngineApprovalStep         = "step"
	EngineApprovalTurnOnly     = "turn_only"
	EngineApprovalReadOnlyOnly = "readonly_only"
)

// EngineDecl 描述插件在清单中声明的外部智能体引擎元数据、能力矩阵与原生工具组。
type EngineDecl struct {
	ID           string             `json:"id"`
	DisplayName  string             `json:"displayName"`
	Description  string             `json:"description,omitempty"`
	Icon         string             `json:"icon,omitempty"`
	ModelMode    EngineModelMode    `json:"modelMode,omitempty"`
	Capabilities EngineCapabilities `json:"capabilities,omitempty"`
	NativeTools  []string           `json:"nativeTools,omitempty"`
}

// EffectiveModelMode 返回缺省补齐为 own_models 的生效模型模式。
func (d EngineDecl) EffectiveModelMode() EngineModelMode {
	if d.ModelMode == "" {
		return EngineModelModeOwnModels
	}
	return d.ModelMode
}

// Equal 报告两个外部引擎声明是否在全部元数据、能力开关与原生工具组上完全一致。
func (d EngineDecl) Equal(o EngineDecl) bool {
	return d.ID == o.ID &&
		d.DisplayName == o.DisplayName &&
		d.Description == o.Description &&
		d.Icon == o.Icon &&
		d.ModelMode == o.ModelMode &&
		d.Capabilities == o.Capabilities &&
		slices.Equal(d.NativeTools, o.NativeTools)
}

// MarshalJSON 确保零值 Capabilities 省略，支持与 ParseManifest 无损往返。
func (d EngineDecl) MarshalJSON() ([]byte, error) {
	type engineDeclAlias EngineDecl
	out := struct {
		engineDeclAlias
		Capabilities *EngineCapabilities `json:"capabilities,omitempty"`
	}{engineDeclAlias: engineDeclAlias(d)}
	if d.Capabilities != (EngineCapabilities{}) {
		cp := d.Capabilities
		out.Capabilities = &cp
	}
	return json.Marshal(out)
}

// EngineThinkingOption 描述引擎模型支持的单档思考强度选项。
type EngineThinkingOption struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"isDefault,omitempty"`
}

// EngineModel 描述外部引擎暴露的单个可用模型及其能力元数据。
type EngineModel struct {
	EngineID         string                 `json:"engineId"`
	ModelID          string                 `json:"modelId"`
	Name             string                 `json:"name"`
	ContextWindow    int                    `json:"contextWindow,omitempty"`
	MaxOutputTokens  int                    `json:"maxOutputTokens,omitempty"`
	SupportsThinking bool                   `json:"supportsThinking,omitempty"`
	SupportsImages   bool                   `json:"supportsImages,omitempty"`
	SupportsTools    bool                   `json:"supportsTools,omitempty"`
	ThinkingOptions  []EngineThinkingOption `json:"thinkingOptions,omitempty"`
}

// EngineSlashCommand 描述外部引擎暴露的单条 `/` 斜杠命令元数据。
type EngineSlashCommand struct {
	EngineID     string `json:"engineId,omitempty"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argumentHint,omitempty"`
}

// EngineModelsRequest 是宿主查询引擎模型列表的 engine.models 请求载荷。
type EngineModelsRequest struct {
	EngineID string `json:"engineId,omitempty"`
	CWD      string `json:"cwd,omitempty"`
	Force    bool   `json:"force,omitempty"`
}

// EngineModelsResponse 是插件返回可用引擎模型与斜杠命令列表的 engine.models 响应载荷。
type EngineModelsResponse struct {
	Models   []EngineModel        `json:"models"`
	Commands []EngineSlashCommand `json:"commands,omitempty"`
}

// EngineMCPServer 描述宿主向外部引擎透传的单条 HTTP MCP 服务器配置。
type EngineMCPServer struct {
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
}

// EngineTurnRequest 是宿主发起外部引擎单回合执行的 engine.turn_start 请求载荷。
type EngineTurnRequest struct {
	TurnID             string            `json:"turnId"`
	SessionID          string            `json:"sessionId"`
	EngineID           string            `json:"engineId"`
	ModelID            string            `json:"modelId,omitempty"`
	Text               string            `json:"text,omitempty"`
	DisplayText        string            `json:"displayText,omitempty"`
	CWD                string            `json:"cwd,omitempty"`
	ExtraRoots         []string          `json:"extraRoots,omitempty"`
	PermissionMode     string            `json:"permissionMode,omitempty"`
	ThinkingEffort     string            `json:"thinkingEffort,omitempty"`
	ReadOnly           bool              `json:"readOnly,omitempty"`
	Continue           bool              `json:"continue,omitempty"`
	Action             string            `json:"action,omitempty"`
	ResetSession       bool              `json:"resetSession,omitempty"`
	KeepTurns          int               `json:"keepTurns,omitempty"`
	SourceSessionID    string            `json:"sourceSessionId,omitempty"`
	Attachments        []MediaRef        `json:"attachments,omitempty"`
	SystemPromptAppend string            `json:"systemPromptAppend,omitempty"`
	Briefing           string            `json:"briefing,omitempty"`
	MCPServers         []EngineMCPServer `json:"mcpServers,omitempty"`
}

// EngineTurnEvent 是外部引擎在回合执行期间发往宿主的 engine.turn_event 流式事件通知载荷。
type EngineTurnEvent struct {
	TurnID        string                  `json:"turnId"`
	SessionID     string                  `json:"sessionId"`
	Kind          string                  `json:"kind"`
	Text          string                  `json:"text,omitempty"`
	ToolCallID    string                  `json:"toolCallId,omitempty"`
	ToolName      string                  `json:"toolName,omitempty"`
	ToolInput     json.RawMessage         `json:"toolInput,omitempty"`
	ToolOutput    string                  `json:"toolOutput,omitempty"`
	DiffPath      string                  `json:"diffPath,omitempty"`
	DiffOld       string                  `json:"diffOld,omitempty"`
	DiffNew       string                  `json:"diffNew,omitempty"`
	PreImageState EngineFilePreImageState `json:"preImageState,omitempty"`
	IsError       bool                    `json:"isError,omitempty"`
	Attempt       int                     `json:"attempt,omitempty"`
	MaxAttempts   int                     `json:"maxAttempts,omitempty"`
	RetryAfterMs  int                     `json:"retryAfterMs,omitempty"`
	UsedTokens    int                     `json:"usedTokens,omitempty"`
	WindowTokens  int                     `json:"windowTokens,omitempty"`
}

// EngineTurnUsage 描述外部引擎单回合消耗的 Token 统计。
type EngineTurnUsage struct {
	InputTokens      int `json:"inputTokens,omitempty"`
	OutputTokens     int `json:"outputTokens,omitempty"`
	CacheReadTokens  int `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
}

// EngineTurnResult 是外部引擎在 engine.turn_start 结束时返回的终态结果载荷。
type EngineTurnResult struct {
	StopReason       string `json:"stopReason"`
	ErrorMessage     string `json:"errorMessage,omitempty"`
	Text             string `json:"text,omitempty"`
	Thinking         string `json:"thinking,omitempty"`
	InputTokens      int    `json:"inputTokens,omitempty"`
	OutputTokens     int    `json:"outputTokens,omitempty"`
	CacheReadTokens  int    `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int    `json:"cacheWriteTokens,omitempty"`
}

// Usage 返回本回合结果的 Token 用量快照。
func (r EngineTurnResult) Usage() EngineTurnUsage {
	return EngineTurnUsage{
		InputTokens:      r.InputTokens,
		OutputTokens:     r.OutputTokens,
		CacheReadTokens:  r.CacheReadTokens,
		CacheWriteTokens: r.CacheWriteTokens,
	}
}

// ValidEngineTurnEventKind 报告 kind 是否为 v2.2 支持的引擎回合事件类型。
func ValidEngineTurnEventKind(kind string) bool {
	switch kind {
	case "thinking", "text", "tool_use_start", "tool_use_delta", "tool_start",
		"tool_output_delta", "tool_done", "retry", "context_estimate", "step_start",
		"compaction", "session_title", "warning", "file_will_write", "file_changed":
		return true
	}
	return false
}

// ValidEngineTurnAction 报告 action 是否为 v2.2 支持的引擎回合动作枚举。
func ValidEngineTurnAction(action string) bool {
	switch action {
	case "", "compact", "title", "revert", "fork", "oneshot":
		return true
	}
	return false
}

// ValidEngineStopReason 报告 reason 是否为支持的引擎回合结束原因。
func ValidEngineStopReason(reason string) bool {
	switch reason {
	case "done", "aborted", "error", "max_turns", "stalled":
		return true
	}
	return false
}

// DecodeEngineModelsRequest 严格解码 v2.2 engine.models 请求载荷（含 force 强刷标志）。
func DecodeEngineModelsRequest(raw json.RawMessage) (EngineModelsRequest, error) {
	root, err := parseWireObject(raw, CodeInvalidArgument, "engine.models", nil, []string{"engineId", "cwd", "force"})
	if err != nil {
		return EngineModelsRequest{}, err
	}
	engineID, err := root.OptString("engineId")
	if err != nil || (engineID != "" && !manifestcheck.IsValidTagName(engineID)) {
		return EngineModelsRequest{}, NewError(CodeInvalidArgument, "invalid engine.models engineId")
	}
	cwd, err := root.OptString("cwd")
	if err != nil || len(cwd) > 4096 || strings.IndexByte(cwd, 0) >= 0 {
		return EngineModelsRequest{}, NewError(CodeInvalidArgument, "invalid engine.models cwd")
	}
	force, err := root.OptBool("force")
	if err != nil {
		return EngineModelsRequest{}, NewError(CodeInvalidArgument, "invalid engine.models force")
	}
	return EngineModelsRequest{EngineID: engineID, CWD: cwd, Force: force}, nil
}

// DecodeEngineModelsResponse 严格解码 engine.models 响应载荷。
func DecodeEngineModelsResponse(raw json.RawMessage) (EngineModelsResponse, error) {
	root, err := parseWireObject(raw, CodeInvalidResult, "engine.models response", []string{"models"}, []string{"commands"})
	if err != nil {
		return EngineModelsResponse{}, err
	}
	models, err := strictjson.DecodeArrayField(root, "models", decodeEngineModelNode)
	if err != nil || len(models) > 256 {
		return EngineModelsResponse{}, NewError(CodeInvalidResult, "invalid engine.models response models")
	}
	commands, err := strictjson.DecodeArrayField(root, "commands", decodeEngineSlashCommandNode)
	if err != nil || len(commands) > MaxEngineSlashCommands {
		return EngineModelsResponse{}, NewError(CodeInvalidResult, "invalid engine.models response commands")
	}
	return EngineModelsResponse{Models: models, Commands: commands}, nil
}

// DecodeEngineTurnRequest 严格解码 v2.2 engine.turn_start 请求载荷。
func DecodeEngineTurnRequest(raw json.RawMessage) (EngineTurnRequest, error) {
	opt := []string{
		"modelId", "text", "displayText", "cwd", "extraRoots", "permissionMode", "thinkingEffort",
		"readOnly", "continue", "action", "resetSession", "keepTurns", "sourceSessionId",
		"attachments", "systemPromptAppend", "briefing", "mcpServers",
	}
	root, err := parseWireObject(raw, CodeInvalidArgument, "engine.turn_start", []string{"turnId", "sessionId", "engineId"}, opt)
	if err != nil {
		return EngineTurnRequest{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := EngineTurnRequest{
		TurnID: r.ReqStr("turnId"), SessionID: r.ReqStr("sessionId"), EngineID: r.ReqStr("engineId"),
		ModelID: r.OptStr("modelId"), Text: r.OptStr("text"), DisplayText: r.OptStr("displayText"),
		CWD: r.OptStr("cwd"), ExtraRoots: r.OptStrs("extraRoots"),
		PermissionMode: r.OptStr("permissionMode"), ThinkingEffort: r.OptStr("thinkingEffort"),
		ReadOnly: r.OptBool("readOnly"), Continue: r.OptBool("continue"),
		Action: r.OptStr("action"), ResetSession: r.OptBool("resetSession"),
		SourceSessionID:    r.OptStr("sourceSessionId"),
		SystemPromptAppend: r.OptStr("systemPromptAppend"), Briefing: r.OptStr("briefing"),
	}
	if err := readOptNonNegInts(root, []string{"keepTurns"}, &out.KeepTurns); err != nil {
		return EngineTurnRequest{}, NewError(CodeInvalidArgument, "engine.turn_start: "+err.Error())
	}
	if r.Err != nil || !manifestcheck.IsValidOpaqueRef(out.TurnID) || !manifestcheck.IsValidOpaqueRef(out.SessionID) || !manifestcheck.IsValidTagName(out.EngineID) ||
		!ValidEngineTurnAction(out.Action) ||
		(out.ModelID != "" && !manifestcheck.IsValidOpaqueRef(out.ModelID)) ||
		(out.SourceSessionID != "" && !manifestcheck.IsValidOpaqueRef(out.SourceSessionID)) ||
		(out.PermissionMode != "" && !manifestcheck.IsValidDisplayText(out.PermissionMode, 1, 64)) ||
		(out.ThinkingEffort != "" && !manifestcheck.IsValidDisplayText(out.ThinkingEffort, 1, 64)) ||
		len(out.Text) > MaxPayloadBytes || len(out.DisplayText) > MaxPayloadBytes ||
		len(out.CWD) > 4096 || strings.IndexByte(out.CWD, 0) >= 0 || len(out.ExtraRoots) > MaxEngineExtraRoots ||
		len(out.SystemPromptAppend) > MaxEngineSystemPromptBytes || len(out.Briefing) > MaxEngineBriefingBytes {
		return EngineTurnRequest{}, NewError(CodeInvalidArgument, "invalid engine.turn_start request")
	}
	if (out.Action == "fork" && (out.SourceSessionID == "" || out.SourceSessionID == out.SessionID)) ||
		(out.Action != "fork" && out.SourceSessionID != "") ||
		(out.Action != "revert" && out.Action != "fork" && out.KeepTurns > 0) {
		return EngineTurnRequest{}, NewError(CodeInvalidArgument, "invalid engine.turn_start action fields")
	}
	for _, rootPath := range out.ExtraRoots {
		if strings.TrimSpace(rootPath) == "" || len(rootPath) > 4096 || strings.IndexByte(rootPath, 0) >= 0 {
			return EngineTurnRequest{}, NewError(CodeInvalidArgument, "invalid engine.turn_start extraRoots")
		}
	}
	if out.Attachments, err = strictjson.DecodeArrayField(root, "attachments", decodeMediaRefNode); err != nil || len(out.Attachments) > 16 {
		return EngineTurnRequest{}, NewError(CodeInvalidArgument, "invalid engine.turn_start attachments")
	}
	if out.MCPServers, err = strictjson.DecodeArrayField(root, "mcpServers", decodeEngineMCPServerNode); err != nil || len(out.MCPServers) > MaxEngineMCPServers {
		return EngineTurnRequest{}, NewError(CodeInvalidArgument, "invalid engine.turn_start mcpServers")
	}
	return out, nil
}

// DecodeEngineTurnEvent 严格解码 v2.2 engine.turn_event 流式通知载荷（含异步文件变更事件与前像状态校验）。
func DecodeEngineTurnEvent(raw json.RawMessage) (EngineTurnEvent, error) {
	opt := []string{
		"text", "toolCallId", "toolName", "toolInput", "toolOutput",
		"diffPath", "diffOld", "diffNew", "preImageState",
		"isError", "attempt", "maxAttempts", "retryAfterMs", "usedTokens", "windowTokens",
	}
	root, err := parseWireObject(raw, CodeInvalidArgument, "engine.turn_event", []string{"turnId", "sessionId", "kind"}, opt)
	if err != nil {
		return EngineTurnEvent{}, err
	}
	r := strictjson.FieldReader{Node: root}
	ev := EngineTurnEvent{
		TurnID: r.ReqStr("turnId"), SessionID: r.ReqStr("sessionId"), Kind: r.ReqStr("kind"),
		Text: r.OptStr("text"), ToolCallID: r.OptStr("toolCallId"), ToolName: r.OptStr("toolName"),
		ToolInput: r.RawMax("toolInput", false, false, MaxPayloadBytes), ToolOutput: r.OptStr("toolOutput"),
		DiffPath: r.OptStr("diffPath"), DiffOld: r.OptStr("diffOld"), DiffNew: r.OptStr("diffNew"),
		PreImageState: EngineFilePreImageState(r.OptStr("preImageState")), IsError: r.OptBool("isError"),
	}
	if r.Err != nil || !manifestcheck.IsValidOpaqueRef(ev.TurnID) || !manifestcheck.IsValidOpaqueRef(ev.SessionID) || !ValidEngineTurnEventKind(ev.Kind) ||
		(ev.ToolCallID != "" && !manifestcheck.IsValidOpaqueRef(ev.ToolCallID)) ||
		(ev.ToolName != "" && !manifestcheck.IsValidDisplayText(ev.ToolName, 1, 128)) ||
		len(ev.Text) > MaxPayloadBytes || len(ev.ToolOutput) > MaxPayloadBytes ||
		len(ev.DiffPath) > 4096 || strings.IndexByte(ev.DiffPath, 0) >= 0 ||
		len(ev.DiffOld) > MaxEngineDiffBytes || len(ev.DiffNew) > MaxEngineDiffBytes ||
		((ev.Kind == "file_will_write" || ev.Kind == "file_changed") && strings.TrimSpace(ev.DiffPath) == "") ||
		(root.Get("preImageState") != nil && ev.PreImageState == "") ||
		(ev.PreImageState != "" && (!ValidEngineFilePreImageState(ev.PreImageState) || strings.TrimSpace(ev.DiffPath) == "")) {
		return EngineTurnEvent{}, NewError(CodeInvalidArgument, "invalid engine.turn_event fields")
	}
	intKeys := []string{"attempt", "maxAttempts", "retryAfterMs", "usedTokens", "windowTokens"}
	if err := readOptNonNegInts(root, intKeys, &ev.Attempt, &ev.MaxAttempts, &ev.RetryAfterMs, &ev.UsedTokens, &ev.WindowTokens); err != nil {
		return EngineTurnEvent{}, NewError(CodeInvalidArgument, "engine.turn_event: "+err.Error())
	}
	return ev, nil
}

// DefaultHarnessCapabilities 返回内置默认代理（host_models）的标准完整能力矩阵单一事实源。
func DefaultHarnessCapabilities() EngineCapabilities {
	return EngineCapabilities{
		Compact:             true,
		AutoTitle:           true,
		OneshotText:         true,
		Revert:              true,
		Fork:                true,
		Steer:               true,
		CWDCommands:         true,
		MCPBridge:           false,
		NativeSubagents:     true,
		ContextEstimate:     true,
		IdleCompaction:      true,
		SessionLock:         false,
		ApprovalGranularity: EngineApprovalStep,
	}
}
