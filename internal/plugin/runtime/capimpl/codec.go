// codec.go 提供受控能力网关通用的严格载荷编解码、错误映射、标识符安全校验、通用分页与脱敏原语。
// 注意：不修改 router.go 内既有私有 decodePayload 语义，保障 capimpl 工作区 4 MiB 写入等调用方兼容。
package capimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
)

var (
	posixLocalPathRe = regexp.MustCompile(`(^|[\s"'(\[=])(/(?:Users|home|private|var|tmp|etc|opt|Applications|Volumes|root|srv|mnt)/[^\s"'()\[\]{},;<>:]+|~/[^\s"'()\[\]{},;<>:]+)`)
	winLocalPathRe   = regexp.MustCompile(`(?i)(^|[\s"'(\[=])([a-z]:[\\/][^\s"'()\[\]{},;<>]+|\\\\[^\s"'()\[\]{},;<>]+)`)
)

// DecodePayload 校验并解码标准能力请求的 JSON 对象载荷（遵循 pluginapi.MaxPayloadBytes 上限）。
func DecodePayload(raw json.RawMessage, dst any) error {
	return DecodePayloadMax(raw, dst, pluginapi.MaxPayloadBytes)
}

// DecodePayloadMax 校验并解码带自定义字节上限的 JSON 对象载荷（用于大体积媒体保存等场景）。
func DecodePayloadMax(raw json.RawMessage, dst any, maxBytes int) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if maxBytes > 0 && len(trimmed) > maxBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability payload exceeds maximum size")
	}
	if trimmed[0] != '{' {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability payload must be a JSON object")
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid capability payload: "+err.Error())
	}
	return nil
}

// MarshalJSON 将能力处理器响应编码为 JSON 原始字节。
func MarshalJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode capability response")
	}
	return json.RawMessage(b), nil
}

// MarshalResult 统一处理能力操作返回的错误映射与空值回落 JSON 编码。
func MarshalResult(ctx context.Context, res any, empty string, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, MapErr(ctx, err)
	}
	if res == nil {
		return json.RawMessage(empty), nil
	}
	return MarshalJSON(res)
}

// MapErr 将底层会话、文件系统与上下文错误统一映射为结构化脱敏 *pluginapi.Error。
func MapErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var pe *pluginapi.Error
	if errors.As(err, &pe) && pe != nil {
		if redacted := redact.Text(pe.Message); redacted != pe.Message {
			cp := *pe
			cp.Message = redacted
			return &cp
		}
		return pe
	}
	if errors.Is(err, context.DeadlineExceeded) || (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability operation timed out")
	}
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "capability operation cancelled")
	}
	msg := redact.Text(err.Error())
	if errors.Is(err, os.ErrNotExist) {
		return pluginapi.NewError(pluginapi.CodeNotFound, msg)
	}
	if errors.Is(err, os.ErrPermission) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, msg)
	}
	if errors.Is(err, session.ErrNestedChild) ||
		errors.Is(err, session.ErrBadSpawnName) ||
		errors.Is(err, session.ErrBadSpawnCallIn) ||
		errors.Is(err, session.ErrReportNeedsCall) ||
		errors.Is(err, session.ErrArchivedSender) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, msg)
	}
	if strings.Contains(strings.ToLower(msg), "not found") || strings.Contains(msg, "没有会话") {
		return pluginapi.NewError(pluginapi.CodeNotFound, msg)
	}
	return pluginapi.NewError(pluginapi.CodeHandlerError, msg)
}

// SanitizeEngineText 对暴露给外部插件的智能体描述、名称或错误摘要执行凭据脱敏与本地私有路径抹除。
func SanitizeEngineText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = redact.Text(s)
	s = posixLocalPathRe.ReplaceAllString(s, "${1}[path]")
	s = winLocalPathRe.ReplaceAllString(s, "${1}[path]")
	return pluginapi.SanitizeMessage(s)
}

// IsSafeID 校验会话 ID、任务 ID、唤醒 ID、审批 ID 与插件 ID 是否为安全的单段标识符（无控制字符、路径分隔符与目录穿越）。
func IsSafeID(id string) bool {
	if len(id) == 0 || len(id) > 128 || !utf8.ValidString(id) || id == "." || id == ".." {
		return false
	}
	if last := id[len(id)-1]; last == '.' || last == ' ' {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:<>|?*"`, r) {
			return false
		}
	}
	return filepath.Base(id) == id
}

// ClampPage 校验并夹紧分页参数 limit 与 offset，负值返回 CodeInvalidArgument。
func ClampPage(limit, offset, defLimit, maxLimit int) (int, int, error) {
	if limit < 0 || offset < 0 {
		return 0, 0, pluginapi.NewError(pluginapi.CodeInvalidArgument, "limit and offset must be non-negative")
	}
	if limit == 0 {
		limit = defLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	return limit, offset, nil
}

// SlicePage 按 offset 与 limit 安全切片并返回独立副本，越界时返回空非 nil 切片。
func SlicePage[T any](all []T, offset, limit int) []T {
	if offset >= len(all) {
		return []T{}
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	out := make([]T, end-offset)
	copy(out, all[offset:end])
	return out
}
