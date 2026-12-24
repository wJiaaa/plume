// 线协议出站帧校验、单行 LF-JSON 编码与 v2 各业务通道请求/响应/通知载荷类型定义。
package pluginapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// ToolCall 是宿主发往插件的单次 v2 工具调用载荷。
type ToolCall struct {
	CallID         string          `json:"callId"`
	Tool           string          `json:"tool"`
	SessionID      string          `json:"sessionId,omitempty"`
	CWD            string          `json:"cwd,omitempty"`
	ReadOnly       bool            `json:"readOnly,omitempty"`
	PermissionMode string          `json:"permissionMode,omitempty"`
	Shell          string          `json:"shell,omitempty"`
	Input          json.RawMessage `json:"input"`
	// ApprovalScope 是发起调用的会话所属的批准共享域（见 SubsessionLaunchRequest.ApprovalScope），可选；
	// 同一域里的会话可以共用批准过的东西，空值表示这个会话单独批准。宿主只发给内置插件，旧插件的严格解码不认这个字段。
	// 使用方：浏览器插件共享批准过的网站。
	ApprovalScope string `json:"approvalScope,omitempty"`
}

// ToolProgress 是插件发往宿主的 tool.progress 流式进度通知载荷。
type ToolProgress struct {
	CallID  string  `json:"callId"`
	Message string  `json:"message,omitempty"`
	Stage   string  `json:"stage,omitempty"`
	Percent float64 `json:"percent,omitempty"`
	Stream  string  `json:"stream,omitempty"`
	Chunk   string  `json:"chunk,omitempty"`
}

// ToolsSyncBody 是插件运行期动态同步工具列表的 tools.sync 通知载荷。
type ToolsSyncBody struct {
	Tools []ToolDef `json:"tools"`
}

// MediaRef 表示经外置存储引用的媒体对象（如本地路径或 media://<id>）。
type MediaRef struct {
	URI      string `json:"uri"`
	MediaURI string `json:"mediaUri,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Alt      string `json:"alt,omitempty"`
}

// ToolResult 是 v2 插件返回给宿主的工具执行富结果。
type ToolResult struct {
	Content      string          `json:"content,omitempty"`
	Output       json.RawMessage `json:"output,omitempty"`
	Images       []MediaRef      `json:"images,omitempty"`
	ShownImages  []MediaRef      `json:"shownImages,omitempty"`
	Summary      string          `json:"summary,omitempty"`
	Details      json.RawMessage `json:"details,omitempty"`
	Terminate    string          `json:"terminate,omitempty"`
	Uneventful   bool            `json:"uneventful,omitempty"`
	Instructions string          `json:"instructions,omitempty"`
	IsError      bool            `json:"isError,omitempty"`
}

// CapabilityRequest 是插件发往宿主的受控能力请求载荷。
type CapabilityRequest struct {
	Capability Capability      `json:"capability"`
	Action     string          `json:"action,omitempty"`
	CallID     string          `json:"callId,omitempty"`
	SessionID  string          `json:"sessionId,omitempty"`
	Payload    json.RawMessage `json:"payload"`
}

// CapabilityResult 是宿主对受控能力请求的响应载荷。
type CapabilityResult struct {
	Data json.RawMessage `json:"data"`
}

// MentionQueryRequest 是 mention.query 候选补全请求载荷。
type MentionQueryRequest struct {
	Query     string `json:"query"`
	SessionID string `json:"sessionId,omitempty"`
	CWD       string `json:"cwd,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// MentionCandidate 表示单条 @ 提及候选项。
type MentionCandidate struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	InsertText  string `json:"insertText,omitempty"`
	Kind        string `json:"kind,omitempty"`
}

// MentionQueryResponse 是 mention.query 响应载荷。
type MentionQueryResponse struct {
	Items []MentionCandidate `json:"items"`
}

// ProviderInfo 描述插件提供的单个模型供应商条目。
type ProviderInfo struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Kind    string          `json:"kind,omitempty"`
	BaseURL string          `json:"baseUrl,omitempty"`
	Models  []string        `json:"models,omitempty"`
	Config  json.RawMessage `json:"config,omitempty"`
}

// ProviderListResponse 是 provider.list 响应载荷。
type ProviderListResponse struct {
	Providers []ProviderInfo `json:"providers"`
}

// ProviderSaveRequest 是 provider.save 请求载荷。
type ProviderSaveRequest struct {
	Provider ProviderInfo `json:"provider"`
}

// ProviderRemoveRequest 是 provider.remove 请求载荷。
type ProviderRemoveRequest struct {
	ProviderID string `json:"providerId"`
}

// ProviderFailedRequest 是 provider.failed 终局失败通知请求载荷。
type ProviderFailedRequest struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model,omitempty"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message"`
}

// ProviderChangedBody 是 provider.changed 通知载荷。
type ProviderChangedBody struct {
	Reason string `json:"reason,omitempty"`
}

// ProviderTokenRequest 是 provider.token 按需取令牌请求载荷。
type ProviderTokenRequest struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model,omitempty"`
	Force      bool   `json:"force,omitempty"`
}

// ProviderTokenResponse 是 provider.token 响应载荷（敏感令牌仅在运行期内存中短暂使用，绝不落盘或透传前端）。
type ProviderTokenResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
}

// ProviderDefaultModelActionGet 等常量定义 v2.7 全局默认模型读写与外部 MCP 托管服务的标准名称。
const (
	ProviderDefaultModelActionGet = "get"
	ProviderDefaultModelActionSet = "set"
	MCPServiceName                = "plume.mcp"
	MCPServiceMethodSync          = "sync"
)

// ProviderDefaultModelPayload 是 provider.default_model 的 get 响应与 set 请求共享载荷。
type ProviderDefaultModelPayload struct {
	ModelID string `json:"modelId"`
}

// MCPServerSpec 描述经 plume.mcp/sync 声明的单台强类型外部托管 MCP 服务器规格。
type MCPServerSpec struct {
	Name          string            `json:"name"`
	Transport     string            `json:"transport"` // "stdio" | "http" | "sse"
	Command       string            `json:"command,omitempty"`
	Args          []string          `json:"args,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	URL           string            `json:"url,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Enabled       *bool             `json:"enabled,omitempty"`
	TrustReadOnly bool              `json:"trustReadOnly,omitempty"`
}

// MCPSyncRequest 是插件调用 plume.mcp 服务 sync 方法批量同步外部只读托管 MCP 连接器的请求载荷。
// 空切片清空该插件托管的连接器；外部源不可读时插件应跳过调用 sync 以保留宿主既有快照与 OAuth 令牌。
type MCPSyncRequest struct {
	SourceLabel string          `json:"sourceLabel"`
	Servers     []MCPServerSpec `json:"servers"`
}

// ResourceEntry 描述插件暴露的单条自定义资源元信息。
type ResourceEntry struct {
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourceListRequest 是 resource.list 请求载荷。
type ResourceListRequest struct {
	Scheme    string `json:"scheme,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// ResourceListResponse 是 resource.list 响应载荷。
type ResourceListResponse struct {
	Resources []ResourceEntry `json:"resources"`
}

// ResourceReadRequest 是 resource.read 请求载荷。
type ResourceReadRequest struct {
	URI       string `json:"uri"`
	SessionID string `json:"sessionId,omitempty"`
}

// ResourceReadResponse 是 resource.read 响应载荷。
type ResourceReadResponse struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	MediaURI string `json:"mediaUri,omitempty"`
}

// ServiceCallRequest 是双向跨插件命名服务调用 service.call 请求载荷。
type ServiceCallRequest struct {
	Service   string          `json:"service"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId,omitempty"`
	Payload   json.RawMessage `json:"payload"`
}

// ServiceCallResponse 是 service.call 响应载荷。
type ServiceCallResponse struct {
	Data json.RawMessage `json:"data"`
}

// FeatureUIMountSeq 宣告插件支持 ui.mount / ui.unmount 载荷中的实例级单调序号 mountSeq，
// 用于在异步替换与延迟卸载竞态下过滤过期的挂载或卸载消息。
const FeatureUIMountSeq = "ui.mount_seq"

// UIMountRequest 是宿主挂载 HTML 视图或原生槽位时发送的 ui.mount 载荷。
type UIMountRequest struct {
	SurfaceID string          `json:"surfaceId"`
	SlotID    string          `json:"slotId"`
	Kind      UISlotKind      `json:"kind"`
	SessionID string          `json:"sessionId,omitempty"`
	Context   json.RawMessage `json:"context,omitempty"`
	MountSeq  uint64          `json:"mountSeq,omitempty"`
}

// UIUnmountBody 是宿主销毁视图时发送的 ui.unmount 通知载荷。
type UIUnmountBody struct {
	SurfaceID string `json:"surfaceId"`
	Reason    string `json:"reason,omitempty"`
	MountSeq  uint64 `json:"mountSeq,omitempty"`
}

// UIRPCRequest 是 HTML 前端经 Bridge 发起并由宿主转发到插件后端的 ui.rpc 请求载荷。
type UIRPCRequest struct {
	SurfaceID string          `json:"surfaceId"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId,omitempty"`
	Args      json.RawMessage `json:"args,omitempty"`
}

// UIRPCResponse 是 ui.rpc 响应载荷。
type UIRPCResponse struct {
	Result json.RawMessage `json:"result"`
}

// UIPublishBody 是插件发往宿主的 ui.publish 通知载荷（支持原生轻槽位快照与 HTML/原生视图增量事件）。
type UIPublishBody struct {
	SurfaceID string          `json:"surfaceId"`
	SlotID    string          `json:"slotId,omitempty"`
	MountSeq  uint64          `json:"mountSeq,omitempty"`
	Revision  uint64          `json:"revision,omitempty"`
	Document  json.RawMessage `json:"document,omitempty"`
	Event     string          `json:"event,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// UIActionRequest 是原生轻槽位交互、菜单项点击或关闭守卫发往插件的 ui.action 请求载荷。
type UIActionRequest struct {
	SurfaceID string          `json:"surfaceId"`
	SlotID    string          `json:"slotId,omitempty"`
	ActionID  string          `json:"actionId"`
	SessionID string          `json:"sessionId,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// UIHostActionRequest 是插件请求触发宿主界面动作的 ui.host_action 请求载荷。
type UIHostActionRequest struct {
	Action       string          `json:"action"`
	SurfaceID    string          `json:"surfaceId,omitempty"`
	SessionID    string          `json:"sessionId,omitempty"`
	GestureToken string          `json:"gestureToken,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
}

// EncodeFrame 校验信封并编码为单行紧凑 UTF-8 JSON（不含末尾 LF）。
func EncodeFrame(env Envelope) ([]byte, error) {
	if err := validateOutgoingEnvelope(env); err != nil {
		return nil, err
	}
	if len(env.Body) > 0 {
		if len(env.Body) > MaxFrameBytes {
			return nil, NewError(CodeProtocolError, "envelope body exceeds 32 MiB limit")
		}
		node, err := strictjson.Parse(env.Body, MaxJSONDepth-1)
		if err != nil {
			return nil, NewError(CodeProtocolError, "invalid envelope body: "+err.Error())
		}
		if node.Kind != strictjson.KindObject {
			return nil, NewError(CodeProtocolError, "envelope body must be a JSON object")
		}
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, env.Body); err != nil {
			return nil, NewError(CodeProtocolError, "failed to compact envelope body")
		}
		env.Body = compacted.Bytes()
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return nil, NewError(CodeProtocolError, "failed to encode envelope")
	}
	if len(raw) > MaxFrameBytes {
		return nil, NewError(CodeProtocolError, "encoded frame exceeds 32 MiB limit")
	}
	if bytes.IndexByte(raw, '\n') >= 0 || bytes.IndexByte(raw, '\r') >= 0 || !utf8.Valid(raw) {
		return nil, NewError(CodeProtocolError, "encoded frame is not a valid single-line UTF-8 frame")
	}
	return raw, nil
}

// WriteFrame 校验信封并以单行 UTF-8 JSON + LF 写入 w。
func WriteFrame(w io.Writer, env Envelope) error {
	if w == nil {
		return NewError(CodeProtocolError, "nil writer")
	}
	raw, err := EncodeFrame(env)
	if err != nil {
		return err
	}
	frame := make([]byte, len(raw)+1)
	copy(frame, raw)
	frame[len(raw)] = '\n'
	n, err := w.Write(frame)
	if err != nil {
		return err
	}
	if n != len(frame) {
		return io.ErrShortWrite
	}
	return nil
}

func validateOutgoingEnvelope(env Envelope) error {
	if env.V != ProtocolVersion {
		return NewError(CodeProtocolError, "envelope v must be 2")
	}
	switch env.Kind {
	case KindRequest:
		if _, _, ok := ParseRequestID(env.ID); !ok || !isValidOpName(string(env.Op)) {
			return NewError(CodeProtocolError, "invalid request id or op")
		}
		if env.Op == OpHookEvent || env.Op == OpSessionLive {
			return NewError(CodeProtocolError, fmt.Sprintf("%s is notify-only and cannot be sent as request", env.Op))
		}
		if env.TimeoutMs < MinTimeoutMs || env.TimeoutMs > MaxTimeoutMs {
			return NewError(CodeProtocolError, fmt.Sprintf("request timeoutMs out of range %d..%d", MinTimeoutMs, MaxTimeoutMs))
		}
		if env.OK != nil || env.Error != nil || len(env.Body) == 0 {
			return NewError(CodeProtocolError, "request requires body and forbids ok/error")
		}
		return nil
	case KindResponse:
		if _, _, ok := ParseRequestID(env.ID); !ok || env.Op != "" || env.TimeoutMs != 0 || env.OK == nil {
			return NewError(CodeProtocolError, "invalid response envelope fields")
		}
		if *env.OK {
			if env.Error != nil || len(env.Body) == 0 {
				return NewError(CodeProtocolError, "ok=true response requires body and forbids error")
			}
			return nil
		}
		if len(env.Body) != 0 || env.Error == nil {
			return NewError(CodeProtocolError, "ok=false response requires error and forbids body")
		}
		return env.Error.Validate()
	case KindNotify:
		if env.ID != "" || env.TimeoutMs != 0 || env.OK != nil || env.Error != nil {
			return NewError(CodeProtocolError, "notify must not set id, timeoutMs, ok, or error")
		}
		if !IsNotifyOp(env.Op) {
			return NewError(CodeProtocolError, fmt.Sprintf("unsupported notify op %q", env.Op))
		}
		if len(env.Body) == 0 {
			return NewError(CodeProtocolError, "notify requires body object")
		}
		return nil
	default:
		return NewError(CodeProtocolError, "invalid envelope kind")
	}
}

func isValidOpName(s string) bool {
	if len(s) == 0 || len(s) > 64 || !utf8.ValidString(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

const maxLifecyclePathBytes = 4096

// TurnFinishedPayload 描述 turn.finished 事件的可选结构化终态附加信息（仅披露标准停机原因，不泄露目录或权限档位）。
type TurnFinishedPayload struct {
	StopReason string `json:"stopReason,omitempty"`
}

// Validate 校验 turn.finished 附加停机原因格式合法。
func (p TurnFinishedPayload) Validate() error {
	if p.StopReason != "" && !manifestcheck.IsOptDisplayText(p.StopReason, 64) {
		return NewError(CodeInvalidArgument, "turn.finished stopReason invalid")
	}
	return nil
}

// DecodeTurnFinishedPayload 从 turn.finished 事件中解码可选 TurnFinishedPayload；载荷为空时返回零值且无错。
func DecodeTurnFinishedPayload(ev HookEvent) (TurnFinishedPayload, error) {
	if ev.Name != EventTurnFinished {
		return TurnFinishedPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q event, got %q", EventTurnFinished, ev.Name))
	}
	if len(ev.Payload) == 0 {
		return TurnFinishedPayload{}, nil
	}
	root, err := parseWireObject(ev.Payload, CodeInvalidArgument, "turn.finished payload", nil, []string{"stopReason"})
	if err != nil {
		return TurnFinishedPayload{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := TurnFinishedPayload{StopReason: strings.TrimSpace(r.OptStr("stopReason"))}
	if r.Err != nil {
		return TurnFinishedPayload{}, NewError(CodeInvalidArgument, "turn.finished payload: "+r.Err.Error())
	}
	if err := out.Validate(); err != nil {
		return TurnFinishedPayload{}, err
	}
	return out, nil
}

// TurnRecoveredPayload 描述宿主启动后向具备 sessions.read 能力的订阅者可靠投递的崩溃中断回合恢复快照。
type TurnRecoveredPayload struct {
	StopReason     string `json:"stopReason"`
	CWD            string `json:"cwd,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
}

// Validate 校验崩溃恢复载荷的停机原因、可选路径长度与权限档位格式。
func (p TurnRecoveredPayload) Validate() error {
	if !manifestcheck.IsValidDisplayText(p.StopReason, 1, 64) {
		return NewError(CodeInvalidArgument, "turn.recovered requires valid stopReason")
	}
	if len(p.CWD) > maxLifecyclePathBytes || strings.ContainsRune(p.CWD, '\x00') {
		return NewError(CodeInvalidArgument, "turn.recovered cwd invalid")
	}
	if p.PermissionMode != "" && !manifestcheck.IsOptDisplayText(p.PermissionMode, 32) {
		return NewError(CodeInvalidArgument, "turn.recovered permissionMode invalid")
	}
	return nil
}

// DecodeTurnRecoveredPayload 从 turn.recovered 宿主回调请求中解码并校验 TurnRecoveredPayload。
func DecodeTurnRecoveredPayload(req HostCallbackRequest) (TurnRecoveredPayload, error) {
	if req.Name != CallbackTurnRecovered {
		return TurnRecoveredPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q callback, got %q", CallbackTurnRecovered, req.Name))
	}
	if len(req.Payload) == 0 || len(req.Payload) > MaxPayloadBytes {
		return TurnRecoveredPayload{}, NewError(CodeInvalidArgument, "turn.recovered requires non-empty payload within 256 KiB")
	}
	root, err := parseWireObject(req.Payload, CodeInvalidArgument, "turn.recovered payload", []string{"stopReason"}, []string{"cwd", "permissionMode"})
	if err != nil {
		return TurnRecoveredPayload{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := TurnRecoveredPayload{
		StopReason:     strings.TrimSpace(r.ReqStr("stopReason")),
		CWD:            strings.TrimSpace(r.OptStr("cwd")),
		PermissionMode: strings.TrimSpace(r.OptStr("permissionMode")),
	}
	if r.Err != nil {
		return TurnRecoveredPayload{}, NewError(CodeInvalidArgument, "turn.recovered payload: "+r.Err.Error())
	}
	if err := out.Validate(); err != nil {
		return TurnRecoveredPayload{}, err
	}
	return out, nil
}

// SessionWorkspaceChangedPayload 描述已持久化提交的会话工作目录变更前后路径（仅投递给具备 sessions.read 的订阅者）。
type SessionWorkspaceChangedPayload struct {
	PreviousCWD string `json:"previousCwd,omitempty"`
	CWD         string `json:"cwd"`
}

// Validate 校验会话工作目录变更载荷的路径有效性。
func (p SessionWorkspaceChangedPayload) Validate() error {
	if strings.TrimSpace(p.CWD) == "" || len(p.CWD) > maxLifecyclePathBytes || strings.ContainsRune(p.CWD, '\x00') {
		return NewError(CodeInvalidArgument, "session.workspace_changed requires valid cwd")
	}
	if len(p.PreviousCWD) > maxLifecyclePathBytes || strings.ContainsRune(p.PreviousCWD, '\x00') {
		return NewError(CodeInvalidArgument, "session.workspace_changed previousCwd invalid")
	}
	return nil
}

// DecodeSessionWorkspaceChangedPayload 从 session.workspace_changed 事件中解码并校验路径变更载荷。
func DecodeSessionWorkspaceChangedPayload(ev HookEvent) (SessionWorkspaceChangedPayload, error) {
	if ev.Name != EventSessionWorkspaceChanged {
		return SessionWorkspaceChangedPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q event, got %q", EventSessionWorkspaceChanged, ev.Name))
	}
	if len(ev.Payload) == 0 || len(ev.Payload) > MaxPayloadBytes {
		return SessionWorkspaceChangedPayload{}, NewError(CodeInvalidArgument, "session.workspace_changed requires non-empty payload within 256 KiB")
	}
	root, err := parseWireObject(ev.Payload, CodeInvalidArgument, "session.workspace_changed payload", []string{"cwd"}, []string{"previousCwd"})
	if err != nil {
		return SessionWorkspaceChangedPayload{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := SessionWorkspaceChangedPayload{
		PreviousCWD: strings.TrimSpace(r.OptStr("previousCwd")),
		CWD:         strings.TrimSpace(r.ReqStr("cwd")),
	}
	if r.Err != nil {
		return SessionWorkspaceChangedPayload{}, NewError(CodeInvalidArgument, "session.workspace_changed payload: "+r.Err.Error())
	}
	if err := out.Validate(); err != nil {
		return SessionWorkspaceChangedPayload{}, err
	}
	return out, nil
}

// SessionPathPayload 描述 session.opened / session.deleted 事件在打开或删除前捕获的受控工作目录快照。
// 宿主仅向具备当前会话路径读取权的订阅者透传该载荷，无权限订阅者收到空载荷（session.archived 统一改用 SessionArchivedPayload）。
type SessionPathPayload struct {
	CWD string `json:"cwd,omitempty"`
}

// Validate 校验受控会话目录快照路径合法性。
func (p SessionPathPayload) Validate() error {
	if len(p.CWD) > maxLifecyclePathBytes || strings.ContainsRune(p.CWD, '\x00') {
		return NewError(CodeInvalidArgument, "session path payload cwd invalid")
	}
	return nil
}

// DecodeSessionPathPayload 从 session.opened 或 session.deleted 生命周期事件中解码可选 SessionPathPayload；载荷为空时返回零值且无错。
func DecodeSessionPathPayload(ev HookEvent) (SessionPathPayload, error) {
	switch ev.Name {
	case EventSessionOpened, EventSessionDeleted:
	default:
		return SessionPathPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("unexpected event %q for session path payload", ev.Name))
	}
	if len(ev.Payload) == 0 {
		return SessionPathPayload{}, nil
	}
	root, err := parseWireObject(ev.Payload, CodeInvalidArgument, "session path payload", nil, []string{"cwd"})
	if err != nil {
		return SessionPathPayload{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := SessionPathPayload{CWD: strings.TrimSpace(r.OptStr("cwd"))}
	if r.Err != nil {
		return SessionPathPayload{}, NewError(CodeInvalidArgument, "session path payload: "+r.Err.Error())
	}
	if err := out.Validate(); err != nil {
		return SessionPathPayload{}, err
	}
	return out, nil
}
