// Plume 插件协议 v2 冻结的 18 个稳定错误码、结构化错误类型及通用基础格式校验。
package pluginapi

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Code 是 Plume 插件协议 v2 冻结的 18 个稳定错误码。
type Code string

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

func isValidPluginID(s string) bool {
	if len(s) < 3 || len(s) > 96 {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	for _, seg := range parts {
		if len(seg) == 0 || seg[0] < 'a' || seg[0] > 'z' {
			return false
		}
		prevHyphen := false
		for i := 1; i < len(seg); i++ {
			c := seg[i]
			switch {
			case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
				prevHyphen = false
			case c == '-':
				if prevHyphen || i == len(seg)-1 {
					return false
				}
				prevHyphen = true
			default:
				return false
			}
		}
	}
	return true
}

func isValidSemverRelease(s string) bool {
	if len(s) == 0 || len(s) > 35 {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if len(p) == 0 || (len(p) > 1 && p[0] == '0') {
			return false
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return false
			}
		}
		if v, err := strconv.ParseUint(p, 10, 64); err != nil || v > math.MaxInt32 {
			return false
		}
	}
	return true
}

func isLowerHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isValidDisplayText(s string, minRunes, maxRunes int) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
		n++
	}
	return n >= minRunes && n <= maxRunes
}

func isValidOpaqueRef(s string) bool {
	return len(s) <= 128 && isValidDisplayText(s, 1, 128)
}
