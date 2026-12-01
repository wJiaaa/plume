// 宿主与外部插件双向 LF-JSON stdio 线协议帧类型、ID 解析与入站读取解码。
package pluginapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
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
