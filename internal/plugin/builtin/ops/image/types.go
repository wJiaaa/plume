// types.go 定义 image_generate 进度载荷、结构化错误分类、结果详情及进度行解析与附件标记剥离辅助。
package image

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	imgclient "plume/internal/core/llm/images"
)

const (
	// ErrorHintBilling 表示模型额度用完或触发限流。
	ErrorHintBilling = "check-billing"
	// ErrorHintKey 表示当前 API 密钥无权限使用目标模型。
	ErrorHintKey = "check-key"
	// ErrorHintBlocked 表示请求被内容安全策略拒绝。
	ErrorHintBlocked = "blocked"
)

// RetryInfo 描述生图网络不稳定等待重试时的状态。
type RetryInfo struct {
	Attempt int    `json:"attempt"`
	DelayMs int64  `json:"delayMs"`
	Reason  string `json:"reason,omitempty"`
}

// ErrorInfo 描述需向用户呈现具体处理建议的结构化生图错误。
type ErrorInfo struct {
	Hint         string `json:"hint,omitempty"`
	Summary      string `json:"summary"`
	Detail       string `json:"detail,omitempty"`
	RetryAfterMs int64  `json:"retryAfterMs,omitempty"`
}

// ToolOutputDetails 是通过 ToolOutput.Details 传给 ChatCardContributor 渲染的结构化载荷。
type ToolOutputDetails struct {
	Prompt         string     `json:"prompt"`
	Model          string     `json:"model"`
	ModelName      string     `json:"modelName,omitempty"`
	Protocol       string     `json:"protocol,omitempty"`
	AspectRatio    string     `json:"aspectRatio,omitempty"`
	Quality        string     `json:"quality,omitempty"`
	Background     string     `json:"background,omitempty"`
	Count          int        `json:"count"`
	RequestedCount int        `json:"requestedCount,omitempty"`
	Edit           bool       `json:"edit,omitempty"`
	DurationMs     int64      `json:"durationMs,omitempty"`
	ShapeHint      float64    `json:"shapeHint,omitempty"`
	SourceMedias   []string   `json:"sourceMedias,omitempty"`
	Paths          []string   `json:"paths,omitempty"`
	RevisedPrompt  string     `json:"revisedPrompt,omitempty"`
	Records        []Record   `json:"records,omitempty"`
	Error          string     `json:"error,omitempty"`
	ErrorInfo      *ErrorInfo `json:"errorInfo,omitempty"`
}

// ProgressPayload 是执行期间通过 EmitOutput 按行推送给对话卡片的实时进度元数据。
type ProgressPayload struct {
	Stage       string     `json:"stage"`
	Model       string     `json:"model,omitempty"`
	ModelName   string     `json:"modelName,omitempty"`
	AspectRatio string     `json:"aspectRatio,omitempty"`
	Quality     string     `json:"quality,omitempty"`
	Count       int        `json:"count"`
	Edit        bool       `json:"edit,omitempty"`
	StartedAt   int64      `json:"startedAt,omitempty"`
	ShapeHint   float64    `json:"shapeHint,omitempty"`
	Retry       *RetryInfo `json:"retry,omitempty"`
	Prompt      string     `json:"prompt,omitempty"`
}

// LastProgressPayload 从换行分隔的实时输出日志中提取最后一行合法的 ProgressPayload。
func LastProgressPayload(raw string) (ProgressPayload, bool) {
	if strings.TrimSpace(raw) == "" {
		return ProgressPayload{}, false
	}
	lines := strings.Split(raw, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		var p ProgressPayload
		if json.Unmarshal([]byte(line), &p) == nil && (p.Stage != "" || p.Count > 0 || p.Model != "" || p.StartedAt > 0) {
			return p, true
		}
	}
	return ProgressPayload{}, false
}

// ClassifyToolError 将上游生图错误映射为结构化 ErrorInfo；仅对用户可采取动作或明确上游错误返回非空值。
func ClassifyToolError(err error) *ErrorInfo {
	if err == nil {
		return nil
	}
	var apiErr *imgclient.APIError
	if !errors.As(err, &apiErr) || apiErr == nil {
		return nil
	}
	detail := strings.TrimSpace(apiErr.Message)
	if len(detail) > 400 {
		detail = detail[:400]
	}
	switch apiErr.Kind {
	case imgclient.ErrQuota:
		return &ErrorInfo{
			Hint:         ErrorHintBilling,
			Summary:      detail,
			Detail:       detail,
			RetryAfterMs: apiErr.RetryAfterMs,
		}
	case imgclient.ErrAuth:
		return &ErrorInfo{
			Hint:    ErrorHintKey,
			Summary: detail,
			Detail:  detail,
		}
	case imgclient.ErrPolicy:
		return &ErrorInfo{
			Hint:    ErrorHintBlocked,
			Summary: detail,
			Detail:  detail,
		}
	default:
		if detail == "" {
			detail = err.Error()
		}
		return &ErrorInfo{
			Summary: detail,
			Detail:  detail,
		}
	}
}

// StripAttachmentMarkers 从用户原话中去除【图片 1】等与附件对应的标记，保留普通中文方括号。
func StripAttachmentMarkers(text string, attachmentNames []string) string {
	s := strings.TrimSpace(text)
	if s == "" || len(attachmentNames) == 0 || !strings.Contains(s, "【") {
		return s
	}
	taken := make([]bool, len(attachmentNames))
	var out strings.Builder
	at := 0
	for at < len(s) {
		openRel := strings.Index(s[at:], "【")
		if openRel < 0 {
			break
		}
		open := at + openRel
		closeRel := strings.Index(s[open+len("【"):], "】")
		if closeRel < 0 {
			break
		}
		closeIdx := open + len("【") + closeRel
		name := s[open+len("【") : closeIdx]
		matched := -1
		for i, cand := range attachmentNames {
			if !taken[i] && cand != "" && cand == name {
				matched = i
				break
			}
		}
		if matched < 0 {
			out.WriteString(s[at : open+len("【")])
			at = open + len("【")
			continue
		}
		taken[matched] = true
		out.WriteString(s[at:open])
		at = closeIdx + len("】")
	}
	out.WriteString(s[at:])
	cleaned := strings.TrimSpace(out.String())
	for strings.Contains(cleaned, "  ") {
		cleaned = strings.ReplaceAll(cleaned, "  ", " ")
	}
	for strings.Contains(cleaned, "\n\n\n") {
		cleaned = strings.ReplaceAll(cleaned, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(cleaned)
}

func isDrawnKind(kind string) bool {
	return kind == "" || kind == RecordKindDrawn
}

func normalizeMediaName(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	base := filepath.Base(trimmed)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return ""
	}
	return base
}

// EnsureGiven 按 MediaPath 幂等写入参考输入图或标注副本节点。
func (s *Store) EnsureGiven(rec Record) error {
	if s == nil {
		return nil
	}
	media := normalizeMediaName(rec.MediaPath)
	if media == "" {
		return nil
	}
	from := normalizeMediaName(rec.FromMedia)
	if from == media {
		from = ""
	}
	ask := strings.TrimSpace(rec.AskText)
	s.mu.Lock()
	defer s.mu.Unlock()
	givenIdx := -1
	for i, existing := range s.records {
		if normalizeMediaName(existing.MediaPath) != media {
			continue
		}
		if isDrawnKind(existing.Kind) {
			return nil
		}
		if givenIdx == -1 {
			givenIdx = i
		}
	}
	if givenIdx >= 0 {
		changed := false
		if s.records[givenIdx].FromMedia == "" && from != "" {
			s.records[givenIdx].FromMedia = from
			changed = true
		}
		if s.records[givenIdx].AskText == "" && ask != "" {
			s.records[givenIdx].AskText = ask
			changed = true
		}
		if !changed {
			return nil
		}
		return s.saveLocked()
	}
	cp := cloneRecord(rec)
	cp.Kind, cp.MediaPath, cp.FromMedia, cp.AskText = RecordKindGiven, media, from, ask
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newImageRecordID()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now()
	}
	s.records = append(s.records, cp)
	return s.saveLocked()
}

// ListTopLevelRecords 返回全部非子会话记录（含 drawn 与 given）的副本。
func (s *Store) ListTopLevelRecords() []Record {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Record, 0, len(s.records))
	for _, r := range s.records {
		if strings.TrimSpace(r.ParentSessionID) != "" {
			continue
		}
		out = append(out, cloneRecord(r))
	}
	return out
}
