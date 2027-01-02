// wire.go 定义宿主与外部插件双向 LF-JSON stdio v2 线协议帧类型、全部 v2 Op 常量、
// 冻结的 18 个稳定错误码与入站读取解码。
package pluginapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// FrameKind 表示线协议信封的三种类型。
type FrameKind string

// KindRequest、KindResponse 与 KindNotify 定义 JSON-RPC 线协议帧方向类型。
const (
	KindRequest  FrameKind = "request"
	KindResponse FrameKind = "response"
	KindNotify   FrameKind = "notify"
)

// Op 表示 Plume v2 线协议定义的全部 39 个操作名（含 v2.1 引擎、运行中热切权限、受控子进程流、v2.4 供应商取令牌与 v2.12 宿主定向回调）。
type Op string

// OpHello 等常量定义宿主与插件进程间全部双向线协议操作码（Op）。
const (
	OpHello                Op = "hello"
	OpPing                 Op = "ping"
	OpShutdown             Op = "shutdown"
	OpCancel               Op = "cancel"
	OpStateSync            Op = "state.sync"
	OpToolCall             Op = "tool.call"
	OpToolProgress         Op = "tool.progress"
	OpToolsSync            Op = "tools.sync"
	OpHookEvent            Op = "hook.event"
	OpHostCallback         Op = "host.callback"
	OpHookIntercept        Op = "hook.intercept"
	OpCapabilityRequest    Op = "capability.request"
	OpCommandList          Op = "command.list"
	OpCommandExec          Op = "command.exec"
	OpMentionQuery         Op = "mention.query"
	OpProviderList         Op = "provider.list"
	OpProviderSave         Op = "provider.save"
	OpProviderRemove       Op = "provider.remove"
	OpProviderFailed       Op = "provider.failed"
	OpProviderChanged      Op = "provider.changed"
	OpProviderToken        Op = "provider.token"
	OpResourceList         Op = "resource.list"
	OpResourceRead         Op = "resource.read"
	OpServiceCall          Op = "service.call"
	OpSessionLive          Op = "session.live"
	OpUIMount              Op = "ui.mount"
	OpUIUnmount            Op = "ui.unmount"
	OpUIRPC                Op = "ui.rpc"
	OpUIPublish            Op = "ui.publish"
	OpUIAction             Op = "ui.action"
	OpUIHostAction         Op = "ui.host_action"
	OpEngineModels         Op = "engine.models"
	OpEngineTurnStart      Op = "engine.turn_start"
	OpEngineTurnSteer      Op = "engine.turn_steer"
	OpEngineTurnPermission Op = "engine.turn_permission"
	OpEngineTurnCancel     Op = "engine.turn_cancel"
	OpEngineTurnEvent      Op = "engine.turn_event"
	OpProcessStdioEvent    Op = "process.stdio_event"
	OpTerminalStreamEvent  Op = "terminal.stream_event"
	OpAudioIOEvent         Op = "audio.io_event"
)

// IsNotifyOp 报告 op 是否允许作为 notify 帧发送。
func IsNotifyOp(op Op) bool {
	switch op {
	case OpCancel, OpStateSync, OpToolProgress, OpToolsSync, OpHookEvent,
		OpProviderChanged, OpSessionLive, OpUIMount, OpUIUnmount, OpUIPublish,
		OpEngineTurnCancel, OpEngineTurnEvent, OpProcessStdioEvent, OpTerminalStreamEvent, OpAudioIOEvent:
		return true
	default:
		return false
	}
}

// ValidOp 报告 op 是否属于 v2 线协议支持的操作之一。
func ValidOp(op Op) bool {
	switch op {
	case OpHello, OpPing, OpShutdown, OpCancel, OpStateSync,
		OpToolCall, OpToolProgress, OpToolsSync,
		OpHookEvent, OpHostCallback, OpHookIntercept, OpCapabilityRequest,
		OpCommandList, OpCommandExec, OpMentionQuery,
		OpProviderList, OpProviderSave, OpProviderRemove, OpProviderFailed, OpProviderChanged, OpProviderToken,
		OpResourceList, OpResourceRead, OpServiceCall, OpSessionLive,
		OpUIMount, OpUIUnmount, OpUIRPC, OpUIPublish, OpUIAction, OpUIHostAction,
		OpEngineModels, OpEngineTurnStart, OpEngineTurnSteer, OpEngineTurnPermission,
		OpEngineTurnCancel, OpEngineTurnEvent, OpProcessStdioEvent, OpTerminalStreamEvent, OpAudioIOEvent:
		return true
	default:
		return false
	}
}

// Envelope 是 Plume v2 双向 stdio 线协议的单帧信封。
type Envelope struct {
	V         int             `json:"v"`
	Kind      FrameKind       `json:"kind"`
	ID        string          `json:"id,omitempty"`
	Op        Op              `json:"op,omitempty"`
	TimeoutMs int             `json:"timeoutMs,omitempty"`
	OK        *bool           `json:"ok,omitempty"`
	Body      json.RawMessage `json:"body,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

// HelloRequest 是宿主向刚启动的插件发送的 v2 首请求载荷。
type HelloRequest struct {
	PluginID       string       `json:"pluginId"`
	PluginVersion  string       `json:"pluginVersion"`
	ManifestSHA256 string       `json:"manifestSha256"`
	API            VersionRange `json:"api"`
	Nonce          string       `json:"nonce"`
	Concurrency    int          `json:"concurrency,omitempty"`
	Features       []string     `json:"features,omitempty"`
	DataDir        string       `json:"dataDir,omitempty"`
}

// HelloResponse 是插件对 hello 请求的握手应答载荷。
type HelloResponse struct {
	PluginID       string   `json:"pluginId"`
	PluginVersion  string   `json:"pluginVersion"`
	ManifestSHA256 string   `json:"manifestSha256"`
	Selected       Version  `json:"selected"`
	Nonce          string   `json:"nonce"`
	Concurrency    int      `json:"concurrency,omitempty"`
	Features       []string `json:"features,omitempty"`
}

// CancelBody 是双向 cancel 通知的载荷。
type CancelBody struct {
	RequestID string `json:"requestId"`
}

// StateSyncBody 是双向 state.sync 状态同步通知载荷。
type StateSyncBody struct {
	Scope     string          `json:"scope"`
	SessionID string          `json:"sessionId,omitempty"`
	Revision  uint64          `json:"revision,omitempty"`
	Data      json.RawMessage `json:"data"`
}

// ParseRequestID 解析并校验请求 ID（必须形如 "h:<pos>" 或 "p:<pos>"，无前导零，正十进制 uint64）。
func ParseRequestID(id string) (prefix byte, seq uint64, ok bool) {
	if len(id) < 3 || (id[0] != 'h' && id[0] != 'p') || id[1] != ':' {
		return 0, 0, false
	}
	num := id[2:]
	if num[0] < '1' || num[0] > '9' {
		return 0, 0, false
	}
	for i := 1; i < len(num); i++ {
		if num[i] < '0' || num[i] > '9' {
			return 0, 0, false
		}
	}
	v, err := strconv.ParseUint(num, 10, 64)
	if err != nil || v == 0 {
		return 0, 0, false
	}
	return id[0], v, true
}

// FormatRequestID 构造规范请求 ID（prefix 只能是 'h' 或 'p'，seq 必须 >= 1）。
func FormatRequestID(prefix byte, seq uint64) string {
	return string([]byte{prefix, ':'}) + strconv.FormatUint(seq, 10)
}

// BoolPtr 返回指向布尔值的指针，用于构造响应信封的 OK 字段。
func BoolPtr(v bool) *bool { return &v }

// ReadFrame 从 bufio.Reader 中有界读取并严格校验单条 LF 终止的 UTF-8 JSON 帧。
func ReadFrame(r *bufio.Reader) (Envelope, error) {
	if r == nil {
		return Envelope{}, NewError(CodeProtocolError, "nil reader")
	}
	line, err := readBoundedLine(r, MaxFrameBytes)
	if err != nil {
		return Envelope{}, err
	}
	return DecodeFrame(line)
}

func readBoundedLine(r *bufio.Reader, maxLen int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(buf)+len(chunk) > maxLen {
				return nil, NewError(CodeProtocolError, "frame exceeds 32 MiB limit")
			}
			buf = append(buf, chunk...)
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(buf) == 0 && len(chunk) == 0 {
					return nil, io.EOF
				}
				return nil, NewError(CodeProtocolError, "unexpected EOF before LF frame terminator")
			}
			return nil, err
		}
		if len(chunk) > 0 && chunk[len(chunk)-1] == '\n' {
			chunk = chunk[:len(chunk)-1]
		}
		total := len(buf) + len(chunk)
		if total == 0 {
			return nil, NewError(CodeProtocolError, "empty frame line")
		}
		if total > maxLen {
			return nil, NewError(CodeProtocolError, "frame exceeds 32 MiB limit")
		}
		if len(buf) == 0 {
			out := make([]byte, len(chunk))
			copy(out, chunk)
			return out, nil
		}
		return append(buf, chunk...), nil
	}
}

// DecodeFrame 严格解析并校验单帧 UTF-8 JSON 字节（不含末尾 LF）。
func DecodeFrame(line []byte) (Envelope, error) {
	if len(line) == 0 {
		return Envelope{}, NewError(CodeProtocolError, "empty frame")
	}
	if len(line) > MaxFrameBytes {
		return Envelope{}, NewError(CodeProtocolError, "frame exceeds 32 MiB limit")
	}
	if bytes.IndexByte(line, '\n') >= 0 || bytes.IndexByte(line, '\r') >= 0 {
		return Envelope{}, NewError(CodeProtocolError, "frame must be a single LF-terminated line")
	}
	root, err := strictjson.Parse(line, MaxJSONDepth)
	if err != nil {
		return Envelope{}, NewError(CodeProtocolError, err.Error())
	}
	if root.Kind != strictjson.KindObject {
		return Envelope{}, NewError(CodeProtocolError, "frame must be a single JSON object")
	}
	return decodeEnvelopeNode(root)
}

var (
	envelopeRequired = []string{"v", "kind"}
	envelopeOptional = []string{"id", "op", "timeoutMs", "ok", "body", "error"}
)

func decodeEnvelopeNode(root *strictjson.Node) (Envelope, error) {
	if err := root.CheckObjectFields(envelopeRequired, envelopeOptional); err != nil {
		return Envelope{}, NewError(CodeProtocolError, err.Error())
	}
	if vInt, err := root.Get("v").AsInt64(); err != nil || vInt != ProtocolVersion {
		return Envelope{}, NewError(CodeProtocolError, "envelope v must be integer 2")
	}
	kindStr, err := root.ReqString("kind")
	if err != nil {
		return Envelope{}, NewError(CodeProtocolError, "envelope kind must be a string")
	}
	env := Envelope{V: ProtocolVersion, Kind: FrameKind(kindStr)}

	switch env.Kind {
	case KindRequest:
		if root.Get("ok") != nil || root.Get("error") != nil {
			return Envelope{}, NewError(CodeProtocolError, "request envelope must not contain ok or error")
		}
		id, err := root.ReqString("id")
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "request envelope requires string id")
		}
		if _, _, ok := ParseRequestID(id); !ok {
			return Envelope{}, NewError(CodeProtocolError, "invalid request id format")
		}
		opStr, err := root.ReqString("op")
		if err != nil || !isValidOpName(opStr) {
			return Envelope{}, NewError(CodeProtocolError, "request envelope requires valid op")
		}
		if op := Op(opStr); op == OpHookEvent || op == OpSessionLive {
			return Envelope{}, NewError(CodeProtocolError, fmt.Sprintf("%s is notify-only and cannot be sent as request", op))
		}
		tm, ok, err := root.OptInt64("timeoutMs")
		if err != nil || !ok || tm < MinTimeoutMs || tm > MaxTimeoutMs {
			return Envelope{}, NewError(CodeProtocolError, fmt.Sprintf("request timeoutMs must be integer %d..%d", MinTimeoutMs, MaxTimeoutMs))
		}
		bodyNode := root.Get("body")
		if bodyNode == nil || bodyNode.Kind != strictjson.KindObject {
			return Envelope{}, NewError(CodeProtocolError, "request envelope requires JSON object body")
		}
		env.ID, env.Op, env.TimeoutMs, env.Body = id, Op(opStr), int(tm), bodyNode.CloneRaw()
		return env, nil

	case KindResponse:
		if root.Get("op") != nil || root.Get("timeoutMs") != nil {
			return Envelope{}, NewError(CodeProtocolError, "response envelope must not contain op or timeoutMs")
		}
		id, err := root.ReqString("id")
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "response envelope requires string id")
		}
		if _, _, ok := ParseRequestID(id); !ok {
			return Envelope{}, NewError(CodeProtocolError, "invalid response id format")
		}
		okNode := root.Get("ok")
		if okNode == nil {
			return Envelope{}, NewError(CodeProtocolError, "response envelope requires boolean ok")
		}
		okVal, err := okNode.AsBool()
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "response ok must be boolean")
		}
		env.ID, env.OK = id, BoolPtr(okVal)
		if okVal {
			if root.Get("error") != nil {
				return Envelope{}, NewError(CodeProtocolError, "ok=true response must not contain error")
			}
			bodyNode := root.Get("body")
			if bodyNode == nil || bodyNode.Kind != strictjson.KindObject {
				return Envelope{}, NewError(CodeProtocolError, "ok=true response requires JSON object body")
			}
			env.Body = bodyNode.CloneRaw()
		} else {
			if root.Get("body") != nil {
				return Envelope{}, NewError(CodeProtocolError, "ok=false response must not contain body")
			}
			errNode := root.Get("error")
			if errNode == nil {
				return Envelope{}, NewError(CodeProtocolError, "ok=false response requires error object")
			}
			parsedErr, err := decodeErrorNode(errNode)
			if err != nil {
				return Envelope{}, err
			}
			env.Error = &parsedErr
		}
		return env, nil

	case KindNotify:
		if root.Get("id") != nil || root.Get("timeoutMs") != nil || root.Get("ok") != nil || root.Get("error") != nil {
			return Envelope{}, NewError(CodeProtocolError, "notify envelope must not contain id, timeoutMs, ok, or error")
		}
		opStr, err := root.ReqString("op")
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "notify envelope requires string op")
		}
		op := Op(opStr)
		if !IsNotifyOp(op) {
			return Envelope{}, NewError(CodeProtocolError, fmt.Sprintf("unsupported notify op %q", op))
		}
		bodyNode := root.Get("body")
		if bodyNode == nil || bodyNode.Kind != strictjson.KindObject {
			return Envelope{}, NewError(CodeProtocolError, "notify envelope requires JSON object body")
		}
		env.Op, env.Body = op, bodyNode.CloneRaw()
		return env, nil

	default:
		return Envelope{}, NewError(CodeProtocolError, fmt.Sprintf("unknown envelope kind %q", kindStr))
	}
}

// Code 是 Plume 插件协议 v2 冻结的 18 个稳定错误码。
type Code string

// CodeInvalidManifest 等常量定义插件线协议与宿主加载期的稳定错误码枚举。
const (
	CodeInvalidManifest      Code = "invalid_manifest"
	CodeIncompatible         Code = "incompatible"
	CodeUntrusted            Code = "untrusted"
	CodeIsolationUnavailable Code = "isolation_unavailable"
	CodePermissionDenied     Code = "permission_denied"
	CodeNotFound             Code = "not_found"
	CodeInvalidArgument      Code = "invalid_argument"
	CodeInvalidResult        Code = "invalid_result"
	CodeProtocolError        Code = "protocol_error"
	CodeUnsupported          Code = "unsupported"
	CodeHandlerError         Code = "handler_error"
	CodeCancelled            Code = "cancelled"
	CodeDeadlineExceeded     Code = "deadline_exceeded"
	CodeProcessExited        Code = "process_exited"
	CodeBusy                 Code = "busy"
	CodeCircuitOpen          Code = "circuit_open"
	CodeDependencyMissing    Code = "dependency_missing"
	CodeQuotaExceeded        Code = "quota_exceeded"
)

// ValidCode 报告 c 是否属于 v2 冻结的 18 个稳定错误码之一。
func ValidCode(c Code) bool {
	switch c {
	case CodeInvalidManifest, CodeIncompatible, CodeUntrusted, CodeIsolationUnavailable,
		CodePermissionDenied, CodeNotFound, CodeInvalidArgument, CodeInvalidResult,
		CodeProtocolError, CodeUnsupported, CodeHandlerError, CodeCancelled,
		CodeDeadlineExceeded, CodeProcessExited, CodeBusy, CodeCircuitOpen,
		CodeDependencyMissing, CodeQuotaExceeded:
		return true
	default:
		return false
	}
}

// IsRetryableCode 报告错误码在 v2 协议中是否允许重试。
// 仅有 busy、circuit_open 与 quota_exceeded 为 true；其余 15 个错误码均为 false。
func IsRetryableCode(c Code) bool {
	return c == CodeBusy || c == CodeCircuitOpen || c == CodeQuotaExceeded
}

// Error 是跨线协议与宿主 API 共用的结构化错误。
type Error struct {
	Code         Code   `json:"code"`
	Message      string `json:"message"`
	Retryable    bool   `json:"retryable"`
	RetryAfterMs int    `json:"retryAfterMs,omitempty"`
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// SanitizeMessage 将错误文案清理为受控纯文本，去除控制字符与无效 UTF-8，并截断至最多 256 个 Unicode 码点。
func SanitizeMessage(msg string) string {
	if msg == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(minInt(len(msg), MaxErrorMessageRunes*2))
	count := 0
	for len(msg) > 0 && count < MaxErrorMessageRunes {
		r, size := utf8.DecodeRuneInString(msg)
		msg = msg[size:]
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if r < 0x20 || r == 0x7f {
			if r == '\n' || r == '\r' || r == '\t' {
				b.WriteByte(' ')
				count++
			}
			continue
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

// NewError 构造符合 v2 重试语义的结构化错误。
// 对于 CodeBusy，自动附带默认 retryAfterMs=100。
func NewError(code Code, message string) *Error {
	if !ValidCode(code) {
		code = CodeHandlerError
	}
	retryable := IsRetryableCode(code)
	retryAfter := 0
	if code == CodeBusy {
		retryAfter = DefaultBusyRetryAfterMs
	}
	return &Error{
		Code:         code,
		Message:      SanitizeMessage(message),
		Retryable:    retryable,
		RetryAfterMs: retryAfter,
	}
}

// NewRetryableError 构造携带明确建议退避毫秒数的可重试错误（仅 busy、circuit_open、quota_exceeded 生效）。
func NewRetryableError(code Code, message string, retryAfterMs int) *Error {
	err := NewError(code, message)
	if err.Retryable {
		if retryAfterMs < 0 {
			retryAfterMs = 0
		}
		err.RetryAfterMs = retryAfterMs
	} else {
		err.RetryAfterMs = 0
	}
	return err
}

// Validate 校验结构化错误是否满足 v2 线协议约束。
func (e Error) Validate() error {
	if !ValidCode(e.Code) {
		return NewError(CodeProtocolError, "unknown error code")
	}
	if !utf8.ValidString(e.Message) {
		return NewError(CodeProtocolError, "error message is not valid UTF-8")
	}
	if utf8.RuneCountInString(e.Message) > MaxErrorMessageRunes {
		return NewError(CodeProtocolError, "error message exceeds 256 runes")
	}
	for _, r := range e.Message {
		if r < 0x20 || r == 0x7f {
			return NewError(CodeProtocolError, "error message contains control character")
		}
	}
	wantRetryable := IsRetryableCode(e.Code)
	if e.Retryable != wantRetryable {
		return NewError(CodeProtocolError, "error retryable flag violates v2 semantics")
	}
	if e.RetryAfterMs < 0 {
		return NewError(CodeProtocolError, "retryAfterMs must be non-negative")
	}
	if !wantRetryable && e.RetryAfterMs != 0 {
		return NewError(CodeProtocolError, "non-retryable error must not set retryAfterMs")
	}
	return nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func decodeErrorNode(n *strictjson.Node) (Error, error) {
	if err := n.CheckObjectFields([]string{"code", "message", "retryable"}, []string{"retryAfterMs"}); err != nil {
		return Error{}, NewError(CodeProtocolError, "error: "+err.Error())
	}
	r := strictjson.FieldReader{Node: n}
	e := Error{
		Code:      Code(r.ReqStr("code")),
		Message:   r.ReqStr("message"),
		Retryable: r.OptBool("retryable"),
	}
	if r.Err != nil {
		return Error{}, NewError(CodeProtocolError, "error."+r.Err.Error())
	}
	if v, ok, err := n.OptInt64("retryAfterMs"); err != nil || (ok && (v < 0 || v > 1<<30)) {
		return Error{}, NewError(CodeProtocolError, "error.retryAfterMs must be a non-negative integer")
	} else if ok {
		e.RetryAfterMs = int(v)
	}
	if err := e.Validate(); err != nil {
		return Error{}, err
	}
	return e, nil
}

func readOptNonNegInts(n *strictjson.Node, keys []string, dsts ...*int) error {
	for i, key := range keys {
		if v, ok, err := n.OptInt64(key); err != nil {
			return err
		} else if ok {
			if v < 0 || v > 1<<30 {
				return fmt.Errorf("%s must be in 0..%d", key, 1<<30)
			}
			*dsts[i] = int(v)
		}
	}
	return nil
}
