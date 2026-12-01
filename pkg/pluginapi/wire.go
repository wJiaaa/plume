package pluginapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"
)

// FrameKind 表示线协议信封的三种类型。
type FrameKind string

const (
	KindRequest  FrameKind = "request"
	KindResponse FrameKind = "response"
	KindNotify   FrameKind = "notify"
)

// Op 表示 v1 线协议定义的操作名。
type Op string

const (
	OpHello             Op = "hello"
	OpToolCall          Op = "tool.call"
	OpHookEvent         Op = "hook.event"
	OpPing              Op = "ping"
	OpShutdown          Op = "shutdown"
	OpCancel            Op = "cancel"
	OpCapabilityRequest Op = "capability.request"
	OpUIPublish         Op = "ui.publish"
	OpUIAction          Op = "ui.action"
)

// Envelope 是 Plume v1 双向 stdio 线协议的单帧信封。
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

// ParseRequestID 解析并校验请求 ID（必须形如 "h:<pos>" 或 "p:<pos>"，无前导零，正十进制 uint64）。
func ParseRequestID(id string) (prefix byte, seq uint64, ok bool) {
	if len(id) < 3 {
		return 0, 0, false
	}
	if (id[0] != 'h' && id[0] != 'p') || id[1] != ':' {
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
// 流在帧边界自然结束时返回 io.EOF；半帧、空行、多行、超限帧（>256 KiB 不含 LF）或格式违规返回 *Error(CodeProtocolError)。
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
				return nil, NewError(CodeProtocolError, "frame exceeds 256 KiB limit")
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
		// 此时 chunk 以 '\n' 结尾。
		if len(chunk) > 0 && chunk[len(chunk)-1] == '\n' {
			chunk = chunk[:len(chunk)-1]
		}
		total := len(buf) + len(chunk)
		if total == 0 {
			return nil, NewError(CodeProtocolError, "empty frame line")
		}
		if total > maxLen {
			return nil, NewError(CodeProtocolError, "frame exceeds 256 KiB limit")
		}
		if len(buf) == 0 {
			out := make([]byte, len(chunk))
			copy(out, chunk)
			return out, nil
		}
		buf = append(buf, chunk...)
		return buf, nil
	}
}

// DecodeFrame 严格解析并校验单帧 UTF-8 JSON 字节（不含末尾 LF）。
func DecodeFrame(line []byte) (Envelope, error) {
	if len(line) == 0 {
		return Envelope{}, NewError(CodeProtocolError, "empty frame")
	}
	if len(line) > MaxFrameBytes {
		return Envelope{}, NewError(CodeProtocolError, "frame exceeds 256 KiB limit")
	}
	if bytes.IndexByte(line, '\n') >= 0 || bytes.IndexByte(line, '\r') >= 0 {
		return Envelope{}, NewError(CodeProtocolError, "frame must be a single LF-terminated line")
	}
	root, err := parseStrictJSON(line, MaxJSONDepth)
	if err != nil {
		return Envelope{}, NewError(CodeProtocolError, err.Error())
	}
	if root.kind != jObject {
		return Envelope{}, NewError(CodeProtocolError, "frame must be a single JSON object")
	}
	return decodeEnvelopeNode(root)
}

func decodeEnvelopeNode(root *jsonNode) (Envelope, error) {
	allowedAll := map[string]bool{
		"v": true, "kind": true, "id": true, "op": true,
		"timeoutMs": true, "ok": true, "body": true, "error": true,
	}
	for _, f := range root.fields {
		if !allowedAll[f.key] {
			return Envelope{}, NewError(CodeProtocolError, fmt.Sprintf("unknown envelope field %q", f.key))
		}
		if f.val.kind == jNull {
			return Envelope{}, NewError(CodeProtocolError, fmt.Sprintf("envelope field %q must not be null", f.key))
		}
	}

	vNode := root.get("v")
	if vNode == nil {
		return Envelope{}, NewError(CodeProtocolError, "missing envelope field \"v\"")
	}
	vInt, err := vNode.asExactInt64()
	if err != nil || vInt != ProtocolVersion {
		return Envelope{}, NewError(CodeProtocolError, "envelope v must be integer 1")
	}

	kindNode := root.get("kind")
	if kindNode == nil {
		return Envelope{}, NewError(CodeProtocolError, "missing envelope field \"kind\"")
	}
	kindStr, err := kindNode.asString()
	if err != nil {
		return Envelope{}, NewError(CodeProtocolError, "envelope kind must be a string")
	}

	env := Envelope{
		V:    ProtocolVersion,
		Kind: FrameKind(kindStr),
	}

	switch env.Kind {
	case KindRequest:
		if root.get("ok") != nil || root.get("error") != nil {
			return Envelope{}, NewError(CodeProtocolError, "request envelope must not contain ok or error")
		}
		id, err := root.get("id").asString()
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "request envelope requires string id")
		}
		if _, _, ok := ParseRequestID(id); !ok {
			return Envelope{}, NewError(CodeProtocolError, "invalid request id format")
		}
		opStr, err := root.get("op").asString()
		if err != nil || !isValidOpName(opStr) {
			return Envelope{}, NewError(CodeProtocolError, "request envelope requires valid op")
		}
		tmNode := root.get("timeoutMs")
		if tmNode == nil {
			return Envelope{}, NewError(CodeProtocolError, "request envelope requires timeoutMs")
		}
		tm, err := tmNode.asExactInt64()
		if err != nil || tm < MinTimeoutMs || tm > MaxTimeoutMs {
			return Envelope{}, NewError(CodeProtocolError, "request timeoutMs must be integer 1..30000")
		}
		bodyNode := root.get("body")
		if bodyNode == nil || bodyNode.kind != jObject {
			return Envelope{}, NewError(CodeProtocolError, "request envelope requires JSON object body")
		}
		env.ID = id
		env.Op = Op(opStr)
		env.TimeoutMs = int(tm)
		env.Body = cloneBytes(bodyNode.raw)
		return env, nil

	case KindResponse:
		if root.get("op") != nil || root.get("timeoutMs") != nil {
			return Envelope{}, NewError(CodeProtocolError, "response envelope must not contain op or timeoutMs")
		}
		id, err := root.get("id").asString()
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "response envelope requires string id")
		}
		if _, _, ok := ParseRequestID(id); !ok {
			return Envelope{}, NewError(CodeProtocolError, "invalid response id format")
		}
		okNode := root.get("ok")
		if okNode == nil {
			return Envelope{}, NewError(CodeProtocolError, "response envelope requires boolean ok")
		}
		okVal, err := okNode.asBool()
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "response ok must be boolean")
		}
		env.ID = id
		env.OK = BoolPtr(okVal)
		if okVal {
			if root.get("error") != nil {
				return Envelope{}, NewError(CodeProtocolError, "ok=true response must not contain error")
			}
			bodyNode := root.get("body")
			if bodyNode == nil || bodyNode.kind != jObject {
				return Envelope{}, NewError(CodeProtocolError, "ok=true response requires JSON object body")
			}
			env.Body = cloneBytes(bodyNode.raw)
		} else {
			if root.get("body") != nil {
				return Envelope{}, NewError(CodeProtocolError, "ok=false response must not contain body")
			}
			errNode := root.get("error")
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
		if root.get("id") != nil || root.get("timeoutMs") != nil || root.get("ok") != nil || root.get("error") != nil {
			return Envelope{}, NewError(CodeProtocolError, "notify envelope must not contain id, timeoutMs, ok, or error")
		}
		opStr, err := root.get("op").asString()
		if err != nil {
			return Envelope{}, NewError(CodeProtocolError, "notify envelope requires string op")
		}
		op := Op(opStr)
		if op != OpCancel && op != OpUIPublish {
			return Envelope{}, NewError(CodeProtocolError, "notify op must be cancel or ui.publish")
		}
		bodyNode := root.get("body")
		if bodyNode == nil || bodyNode.kind != jObject {
			return Envelope{}, NewError(CodeProtocolError, "notify envelope requires JSON object body")
		}
		env.Op = op
		env.Body = cloneBytes(bodyNode.raw)
		return env, nil

	default:
		return Envelope{}, NewError(CodeProtocolError, fmt.Sprintf("unknown envelope kind %q", kindStr))
	}
}

func decodeErrorNode(n *jsonNode) (Error, error) {
	if n.kind != jObject {
		return Error{}, NewError(CodeProtocolError, "error field must be an object")
	}
	allowed := map[string]bool{
		"code":         false,
		"message":      false,
		"retryable":    false,
		"retryAfterMs": false,
	}
	for _, f := range n.fields {
		if _, ok := allowed[f.key]; !ok {
			return Error{}, NewError(CodeProtocolError, fmt.Sprintf("unknown error field %q", f.key))
		}
		if f.val.kind == jNull {
			return Error{}, NewError(CodeProtocolError, fmt.Sprintf("error field %q must not be null", f.key))
		}
		allowed[f.key] = true
	}
	for _, k := range []string{"code", "message", "retryable"} {
		if !allowed[k] {
			return Error{}, NewError(CodeProtocolError, fmt.Sprintf("missing required error field %q", k))
		}
	}
	codeStr, err := n.get("code").asString()
	if err != nil {
		return Error{}, NewError(CodeProtocolError, "error.code must be a string")
	}
	msgStr, err := n.get("message").asString()
	if err != nil {
		return Error{}, NewError(CodeProtocolError, "error.message must be a string")
	}
	retryable, err := n.get("retryable").asBool()
	if err != nil {
		return Error{}, NewError(CodeProtocolError, "error.retryable must be a boolean")
	}
	retryAfter := 0
	if rn := n.get("retryAfterMs"); rn != nil {
		v, err := rn.asExactInt64()
		if err != nil || v < 0 || v > 1<<30 {
			return Error{}, NewError(CodeProtocolError, "error.retryAfterMs must be a non-negative integer")
		}
		retryAfter = int(v)
	}
	e := Error{
		Code:         Code(codeStr),
		Message:      msgStr,
		Retryable:    retryable,
		RetryAfterMs: retryAfter,
	}
	if err := e.Validate(); err != nil {
		return Error{}, err
	}
	return e, nil
}

// EncodeFrame 校验信封并编码为单行紧凑 UTF-8 JSON（不含末尾 LF）。
func EncodeFrame(env Envelope) ([]byte, error) {
	if err := validateOutgoingEnvelope(env); err != nil {
		return nil, err
	}
	if len(env.Body) > 0 {
		// 压缩 body 去除任何空白或换行，并严格核查其为合法单对象。
		if len(env.Body) > MaxFrameBytes {
			return nil, NewError(CodeProtocolError, "envelope body exceeds 256 KiB limit")
		}
		node, err := parseStrictJSON(env.Body, MaxJSONDepth-1)
		if err != nil {
			return nil, NewError(CodeProtocolError, "invalid envelope body: "+err.Error())
		}
		if node.kind != jObject {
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
		return nil, NewError(CodeProtocolError, "encoded frame exceeds 256 KiB limit")
	}
	if bytes.IndexByte(raw, '\n') >= 0 || bytes.IndexByte(raw, '\r') >= 0 {
		return nil, NewError(CodeProtocolError, "encoded frame contains raw newline")
	}
	if !utf8.Valid(raw) {
		return nil, NewError(CodeProtocolError, "encoded frame is not valid UTF-8")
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
		return NewError(CodeProtocolError, "envelope v must be 1")
	}
	switch env.Kind {
	case KindRequest:
		if _, _, ok := ParseRequestID(env.ID); !ok {
			return NewError(CodeProtocolError, "invalid request id")
		}
		if !isValidOpName(string(env.Op)) {
			return NewError(CodeProtocolError, "invalid request op")
		}
		if env.TimeoutMs < MinTimeoutMs || env.TimeoutMs > MaxTimeoutMs {
			return NewError(CodeProtocolError, "request timeoutMs out of range 1..30000")
		}
		if env.OK != nil || env.Error != nil {
			return NewError(CodeProtocolError, "request must not set ok or error")
		}
		if len(env.Body) == 0 {
			return NewError(CodeProtocolError, "request requires body object")
		}
		return nil
	case KindResponse:
		if _, _, ok := ParseRequestID(env.ID); !ok {
			return NewError(CodeProtocolError, "invalid response id")
		}
		if env.Op != "" || env.TimeoutMs != 0 {
			return NewError(CodeProtocolError, "response must not set op or timeoutMs")
		}
		if env.OK == nil {
			return NewError(CodeProtocolError, "response requires ok")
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
		if env.Op != OpCancel && env.Op != OpUIPublish {
			return NewError(CodeProtocolError, "notify op must be cancel or ui.publish")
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
		c := s[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// --- 线协议 Body 严格解码辅助函数，供宿主与 SDK 共享一致边界校验 ---

// DecodeEmptyObject 确认 raw 是严格空 JSON 对象 {}。
func DecodeEmptyObject(raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return NewError(CodeProtocolError, "invalid empty object payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject || len(root.fields) != 0 {
		return NewError(CodeProtocolError, "expected empty JSON object {}")
	}
	return nil
}

// DecodeHelloRequest 严格解码并校验 hello 请求载荷。
func DecodeHelloRequest(raw json.RawMessage) (HelloRequest, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello request payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return HelloRequest{}, NewError(CodeProtocolError, "hello request must be a JSON object")
	}
	req := map[string]bool{
		"pluginId": false, "pluginVersion": false, "manifestSha256": false,
		"api": false, "nonce": false,
	}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return HelloRequest{}, NewError(CodeProtocolError, fmt.Sprintf("invalid hello request field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return HelloRequest{}, NewError(CodeProtocolError, fmt.Sprintf("missing hello request field %q", k))
		}
	}
	pid, err := root.get("pluginId").asString()
	if err != nil || !isValidPluginID(pid) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello pluginId")
	}
	pver, err := root.get("pluginVersion").asString()
	if err != nil || !isValidSemverRelease(pver) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello pluginVersion")
	}
	sha, err := root.get("manifestSha256").asString()
	if err != nil || !isLowerHex(sha, 64) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello manifestSha256")
	}
	apiRange, err := decodeVersionRangeNode(root.get("api"))
	if err != nil {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello api: "+err.Error())
	}
	nonce, err := root.get("nonce").asString()
	if err != nil || !isLowerHex(nonce, 32) {
		return HelloRequest{}, NewError(CodeProtocolError, "invalid hello nonce")
	}
	return HelloRequest{
		PluginID:       pid,
		PluginVersion:  pver,
		ManifestSHA256: sha,
		API:            apiRange,
		Nonce:          nonce,
	}, nil
}

// DecodeHelloResponse 严格解码并校验 hello 应答载荷。
func DecodeHelloResponse(raw json.RawMessage) (HelloResponse, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return HelloResponse{}, NewError(CodeProtocolError, "hello response must be a JSON object")
	}
	req := map[string]bool{
		"pluginId": false, "pluginVersion": false, "manifestSha256": false,
		"selected": false, "nonce": false,
	}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return HelloResponse{}, NewError(CodeProtocolError, fmt.Sprintf("invalid hello response field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return HelloResponse{}, NewError(CodeProtocolError, fmt.Sprintf("missing hello response field %q", k))
		}
	}
	pid, err := root.get("pluginId").asString()
	if err != nil || !isValidPluginID(pid) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response pluginId")
	}
	pver, err := root.get("pluginVersion").asString()
	if err != nil || !isValidSemverRelease(pver) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response pluginVersion")
	}
	sha, err := root.get("manifestSha256").asString()
	if err != nil || !isLowerHex(sha, 64) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response manifestSha256")
	}
	sel, err := decodeVersionNode(root.get("selected"))
	if err != nil {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response selected: "+err.Error())
	}
	nonce, err := root.get("nonce").asString()
	if err != nil || !isLowerHex(nonce, 32) {
		return HelloResponse{}, NewError(CodeProtocolError, "invalid hello response nonce")
	}
	return HelloResponse{
		PluginID:       pid,
		PluginVersion:  pver,
		ManifestSHA256: sha,
		Selected:       sel,
		Nonce:          nonce,
	}, nil
}

// DecodeToolCall 严格解码 tool.call 请求载荷。
func DecodeToolCall(raw json.RawMessage) (ToolCall, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return ToolCall{}, NewError(CodeProtocolError, "invalid tool.call payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return ToolCall{}, NewError(CodeProtocolError, "tool.call body must be a JSON object")
	}
	req := map[string]bool{"callId": false, "tool": false, "input": false}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return ToolCall{}, NewError(CodeProtocolError, fmt.Sprintf("invalid tool.call field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return ToolCall{}, NewError(CodeProtocolError, fmt.Sprintf("missing tool.call field %q", k))
		}
	}
	callID, err := root.get("callId").asString()
	if err != nil {
		return ToolCall{}, NewError(CodeProtocolError, "tool.call callId must be a string")
	}
	if _, _, ok := ParseRequestID(callID); !ok {
		return ToolCall{}, NewError(CodeProtocolError, "invalid tool.call callId")
	}
	tool, err := root.get("tool").asString()
	if err != nil || !IsValidLocalName(tool) {
		return ToolCall{}, NewError(CodeInvalidArgument, "invalid tool local name")
	}
	inNode := root.get("input")
	if inNode.kind != jObject {
		return ToolCall{}, NewError(CodeInvalidArgument, "tool.call input must be a JSON object")
	}
	if len(inNode.raw) > MaxToolPayloadBytes {
		return ToolCall{}, NewError(CodeInvalidArgument, "tool.call input exceeds 64 KiB limit")
	}
	return ToolCall{
		CallID: callID,
		Tool:   tool,
		Input:  cloneBytes(inNode.raw),
	}, nil
}

// DecodeToolResult 严格解码 tool.call 响应载荷。
func DecodeToolResult(raw json.RawMessage) (ToolResult, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return ToolResult{}, NewError(CodeInvalidResult, "invalid tool result payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return ToolResult{}, NewError(CodeInvalidResult, "tool result body must be a JSON object")
	}
	if len(root.fields) != 1 || root.fields[0].key != "output" || root.fields[0].val.kind != jObject {
		return ToolResult{}, NewError(CodeInvalidResult, "tool result must contain only object field \"output\"")
	}
	outRaw := root.fields[0].val.raw
	if len(outRaw) > MaxToolPayloadBytes {
		return ToolResult{}, NewError(CodeInvalidResult, "tool output exceeds 64 KiB limit")
	}
	return ToolResult{Output: cloneBytes(outRaw)}, nil
}

// DecodeHookEvent 严格解码并校验 hook.event 载荷。
func DecodeHookEvent(raw json.RawMessage) (HookEvent, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return HookEvent{}, NewError(CodeInvalidArgument, "invalid hook.event payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event body must be a JSON object")
	}
	allowed := map[string]bool{
		"name": false, "eventId": false, "sessionRef": false,
		"turnRef": false, "outcome": false,
	}
	for _, f := range root.fields {
		if _, ok := allowed[f.key]; !ok || f.val.kind == jNull {
			return HookEvent{}, NewError(CodeInvalidArgument, fmt.Sprintf("invalid hook.event field %q", f.key))
		}
		allowed[f.key] = true
	}
	for _, k := range []string{"name", "eventId", "sessionRef"} {
		if !allowed[k] {
			return HookEvent{}, NewError(CodeInvalidArgument, fmt.Sprintf("missing hook.event field %q", k))
		}
	}
	var ev HookEvent
	name, err := root.get("name").asString()
	if err != nil {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event name must be a string")
	}
	ev.Name = Hook(name)
	ev.EventID, err = root.get("eventId").asString()
	if err != nil {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event eventId must be a string")
	}
	ev.SessionRef, err = root.get("sessionRef").asString()
	if err != nil {
		return HookEvent{}, NewError(CodeInvalidArgument, "hook.event sessionRef must be a string")
	}
	if tn := root.get("turnRef"); tn != nil {
		ev.TurnRef, err = tn.asString()
		if err != nil {
			return HookEvent{}, NewError(CodeInvalidArgument, "hook.event turnRef must be a string")
		}
	}
	if on := root.get("outcome"); on != nil {
		oc, err := on.asString()
		if err != nil {
			return HookEvent{}, NewError(CodeInvalidArgument, "hook.event outcome must be a string")
		}
		ev.Outcome = HookOutcome(oc)
	}
	if err := ev.Validate(); err != nil {
		return HookEvent{}, err
	}
	return ev, nil
}

// DecodeCancelBody 严格解码 cancel 通知载荷。
func DecodeCancelBody(raw json.RawMessage) (CancelBody, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return CancelBody{}, NewError(CodeProtocolError, "invalid cancel payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return CancelBody{}, NewError(CodeProtocolError, "cancel body must be a JSON object")
	}
	if len(root.fields) != 1 || root.fields[0].key != "requestId" {
		return CancelBody{}, NewError(CodeProtocolError, "cancel body must contain only requestId")
	}
	reqID, err := root.fields[0].val.asString()
	if err != nil {
		return CancelBody{}, NewError(CodeProtocolError, "cancel requestId must be a string")
	}
	if _, _, ok := ParseRequestID(reqID); !ok {
		return CancelBody{}, NewError(CodeProtocolError, "invalid cancel requestId format")
	}
	return CancelBody{RequestID: reqID}, nil
}

// DecodeCapabilityRequest 严格解码 capability.request 载荷。
func DecodeCapabilityRequest(raw json.RawMessage) (CapabilityRequest, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return CapabilityRequest{}, NewError(CodeProtocolError, "invalid capability.request payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return CapabilityRequest{}, NewError(CodeProtocolError, "capability.request body must be a JSON object")
	}
	req := map[string]bool{"parentId": false, "capability": false, "arguments": false}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return CapabilityRequest{}, NewError(CodeProtocolError, fmt.Sprintf("invalid capability.request field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return CapabilityRequest{}, NewError(CodeProtocolError, fmt.Sprintf("missing capability.request field %q", k))
		}
	}
	parentID, err := root.get("parentId").asString()
	if err != nil {
		return CapabilityRequest{}, NewError(CodeProtocolError, "capability.request parentId must be a string")
	}
	if _, _, ok := ParseRequestID(parentID); !ok {
		return CapabilityRequest{}, NewError(CodeProtocolError, "invalid capability.request parentId")
	}
	capStr, err := root.get("capability").asString()
	if err != nil {
		return CapabilityRequest{}, NewError(CodeInvalidArgument, "capability must be a string")
	}
	argsNode := root.get("arguments")
	if argsNode.kind != jObject {
		return CapabilityRequest{}, NewError(CodeInvalidArgument, "capability arguments must be a JSON object")
	}
	if len(argsNode.raw) > MaxToolPayloadBytes {
		return CapabilityRequest{}, NewError(CodeInvalidArgument, "capability arguments exceeds 64 KiB limit")
	}
	return CapabilityRequest{
		ParentID:   parentID,
		Capability: Capability(capStr),
		Arguments:  cloneBytes(argsNode.raw),
	}, nil
}

// DecodeCapabilityResult 严格解码 capability.request 响应载荷。
func DecodeCapabilityResult(raw json.RawMessage) (CapabilityResult, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return CapabilityResult{}, NewError(CodeProtocolError, "invalid capability result payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return CapabilityResult{}, NewError(CodeProtocolError, "capability result body must be a JSON object")
	}
	if len(root.fields) != 1 || root.fields[0].key != "value" || root.fields[0].val.kind != jObject {
		return CapabilityResult{}, NewError(CodeProtocolError, "capability result must contain only object field \"value\"")
	}
	valRaw := root.fields[0].val.raw
	if len(valRaw) > MaxToolPayloadBytes {
		return CapabilityResult{}, NewError(CodeProtocolError, "capability result value exceeds 64 KiB limit")
	}
	return CapabilityResult{Value: cloneBytes(valRaw)}, nil
}

// DecodeUIPublishBody 严格解码 ui.publish 通知载荷。
func DecodeUIPublishBody(raw json.RawMessage) (UIPublishBody, error) {
	if len(raw) == 0 || len(raw) > MaxFrameBytes {
		return UIPublishBody{}, NewError(CodeProtocolError, "invalid ui.publish payload")
	}
	root, err := parseStrictJSON(raw, MaxJSONDepth)
	if err != nil || root.kind != jObject {
		return UIPublishBody{}, NewError(CodeProtocolError, "ui.publish body must be a JSON object")
	}
	req := map[string]bool{"parentId": false, "revision": false, "document": false}
	for _, f := range root.fields {
		if _, ok := req[f.key]; !ok || f.val.kind == jNull {
			return UIPublishBody{}, NewError(CodeProtocolError, fmt.Sprintf("invalid ui.publish field %q", f.key))
		}
		req[f.key] = true
	}
	for k, seen := range req {
		if !seen {
			return UIPublishBody{}, NewError(CodeProtocolError, fmt.Sprintf("missing ui.publish field %q", k))
		}
	}
	parentID, err := root.get("parentId").asString()
	if err != nil {
		return UIPublishBody{}, NewError(CodeProtocolError, "ui.publish parentId must be a string")
	}
	if _, _, ok := ParseRequestID(parentID); !ok {
		return UIPublishBody{}, NewError(CodeProtocolError, "invalid ui.publish parentId")
	}
	rev, err := root.get("revision").asExactUint64()
	if err != nil || rev < 1 || rev > uint64(MaxSafeInt) {
		return UIPublishBody{}, NewError(CodeInvalidArgument, "ui.publish revision must be integer 1..2^53-1")
	}
	docNode := root.get("document")
	if docNode.kind != jObject {
		return UIPublishBody{}, NewError(CodeInvalidArgument, "ui.publish document must be a JSON object")
	}
	if len(docNode.raw) > MaxManifestBytes {
		return UIPublishBody{}, NewError(CodeInvalidArgument, "ui.publish document exceeds 64 KiB limit")
	}
	return UIPublishBody{
		ParentID: parentID,
		Revision: rev,
		Document: cloneBytes(docNode.raw),
	}, nil
}
