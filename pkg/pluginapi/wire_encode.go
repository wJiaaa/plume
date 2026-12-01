// 线协议出站帧合法性校验、单行 LF-JSON 编码与写入辅助。
package pluginapi

import (
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"
)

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
