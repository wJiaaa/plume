// background.go 实现后台任务通知的 400ms 聚合窗口、按 sourceID 幂等去重/撤回、批量格式化与防伪造安全边界头（DeliveredHeader）。
package delivery

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"plume/internal/core/session"
)

const (
	// BackgroundCoalesceWindow 连续后台通知合并窗口，避免多个子任务同时结束触发连环模型请求。
	BackgroundCoalesceWindow = 400 * time.Millisecond
	// DeliveredHeader 标识后台自动投递通知的安全边界头，防止模型误判为用户手动输入。
	DeliveredHeader = "[Background delivery — automated notification from a finished background task or subagent, not a direct user message.]"
)

// BackgroundNotice 描述单条待聚合的后台完成通知。
type BackgroundNotice struct {
	SessionID string
	ChildID   string
	Summary   string
}

// SystemNotice 表示一条按 (SessionID, SourceID) 键控的系统后台通知（bgjobs / monitor / wakeup），
// 独立于面向人类手动输入的会话待发队列，支持幂等去重、400ms 聚合、步骤边界静默消费与已读自动撤回。
type SystemNotice struct {
	SessionID string
	SourceID  string
	Kind      string
	Payload   string
	At        time.Time
}

// BackgroundCoalescer 按会话聚合短时间内连续抵达的后台通知，窗口到期后一次性回调汇总正文。
type BackgroundCoalescer struct {
	window  time.Duration
	onFlush func(sessionID string, body string, childIDs []string)

	mu      sync.Mutex
	closed  bool
	pending map[string]*coalesceBucket
}

type coalesceBucket struct {
	notices []BackgroundNotice
	timer   *time.Timer
}

// NewBackgroundCoalescer 创建后台通知聚合器；window<=0 时默认使用 400ms。
func NewBackgroundCoalescer(window time.Duration, onFlush func(sessionID string, body string, childIDs []string)) *BackgroundCoalescer {
	if window <= 0 {
		window = BackgroundCoalesceWindow
	}
	return &BackgroundCoalescer{
		window:  window,
		onFlush: onFlush,
		pending: map[string]*coalesceBucket{},
	}
}

// Push 投递一条后台完成通知；同会话同非空 ChildID 幂等覆盖，窗口内不同项并入同一批次并保持首次定时器。
func (c *BackgroundCoalescer) Push(n BackgroundNotice) {
	if strings.TrimSpace(n.SessionID) == "" || strings.TrimSpace(n.Summary) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	b := c.pending[n.SessionID]
	if b == nil {
		b = &coalesceBucket{}
		c.pending[n.SessionID] = b
		sid := n.SessionID
		b.timer = time.AfterFunc(c.window, func() { c.flush(sid) })
	}
	if n.ChildID != "" {
		for i := range b.notices {
			if b.notices[i].ChildID == n.ChildID {
				b.notices[i] = n
				return
			}
		}
	}
	b.notices = append(b.notices, n)
}

// Retract 从待发聚合窗口中撤回指定会话下匹配的 ChildID 通知；若窗口变空则取消定时器。
func (c *BackgroundCoalescer) Retract(sessionID, childID string) bool {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(childID) == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.pending[sessionID]
	if b == nil {
		return false
	}
	kept := b.notices[:0]
	removed := false
	for _, n := range b.notices {
		if n.ChildID == childID {
			removed = true
			continue
		}
		kept = append(kept, n)
	}
	if !removed {
		return false
	}
	if len(kept) == 0 {
		if b.timer != nil {
			b.timer.Stop()
		}
		delete(c.pending, sessionID)
		return true
	}
	b.notices = kept
	return true
}

func (c *BackgroundCoalescer) flush(sessionID string) {
	c.mu.Lock()
	b := c.pending[sessionID]
	delete(c.pending, sessionID)
	closed := c.closed
	onFlush := c.onFlush
	c.mu.Unlock()
	if closed || b == nil || len(b.notices) == 0 || onFlush == nil {
		return
	}
	var lines []string
	var childIDs []string
	lines = append(lines, DeliveredHeader)
	for _, n := range b.notices {
		lines = append(lines, "- "+strings.TrimSpace(n.Summary))
		if n.ChildID != "" {
			childIDs = append(childIDs, n.ChildID)
		}
	}
	onFlush(sessionID, strings.Join(lines, "\n"), childIDs)
}

// Close 停止所有待触发定时器并阻止后续投递，防止进程退出或测试结束时 goroutine 泄漏。
func (c *BackgroundCoalescer) Close() {
	c.mu.Lock()
	c.closed = true
	for sid, b := range c.pending {
		if b.timer != nil {
			b.timer.Stop()
		}
		delete(c.pending, sid)
	}
	c.mu.Unlock()
}

// ExtractBackgroundSourceID 从内部后台协议 XML 载荷中提取来源 ID 与标准种类（bg_job / bg_monitor / scheduled_wakeup）。
func ExtractBackgroundSourceID(payload string) (sourceID, kind string) {
	trimmed := strings.TrimSpace(payload)
	tags := []struct {
		prefix string
		kind   string
	}{
		{"<background_job ", "bg_job"},
		{"<background_monitor ", "bg_monitor"},
		{"<scheduled_wakeup ", "scheduled_wakeup"},
	}
	for _, t := range tags {
		idx := strings.Index(trimmed, t.prefix)
		if idx < 0 {
			continue
		}
		rest := trimmed[idx+len(t.prefix):]
		gt := strings.IndexByte(rest, '>')
		if gt < 0 {
			return "", t.kind
		}
		return extractQuotedAttr(rest[:gt], "id"), t.kind
	}
	return "", "background"
}

// IsBackgroundSystemPayload 报告文本是否为内部后台任务/监视器/唤醒协议载荷。
func IsBackgroundSystemPayload(payload string) bool {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return false
	}
	return strings.Contains(trimmed, "<background_job ") ||
		strings.Contains(trimmed, "<background_monitor ") ||
		strings.Contains(trimmed, "<scheduled_wakeup ") ||
		strings.HasPrefix(trimmed, DeliveredHeader)
}

// FormatSystemNoticesBatch 将一批待消费的系统后台通知格式化为上下文载荷与结构化投递元数据。
func FormatSystemNoticesBatch(notices []SystemNotice) (string, *session.RecordDeliveryMeta) {
	if len(notices) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(notices))
	sourceIDs := make([]string, 0, len(notices))
	kind := ""
	mixedKind := false
	for _, n := range notices {
		p := strings.TrimSpace(n.Payload)
		if p == "" {
			continue
		}
		parts = append(parts, p)
		if n.SourceID != "" {
			sourceIDs = append(sourceIDs, n.SourceID)
		}
		k := strings.TrimSpace(n.Kind)
		if k == "" {
			_, k = ExtractBackgroundSourceID(p)
		}
		if kind == "" {
			kind = k
		} else if kind != k {
			mixedKind = true
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	if kind == "" || mixedKind {
		kind = "bg_job"
	}
	body := parts[0]
	if len(parts) > 1 {
		body = DeliveredHeader + "\n" + strings.Join(parts, "\n")
	}
	summary := fmt.Sprintf("%d background notifications", len(parts))
	if len(parts) == 1 && len(sourceIDs) == 1 {
		summary = sourceIDs[0]
	}
	details, _ := json.Marshal(map[string]any{
		"kind":      kind,
		"count":     len(parts),
		"sourceIds": sourceIDs,
	})
	return body, &session.RecordDeliveryMeta{
		Kind:    kind,
		Status:  "done",
		Summary: summary,
		Details: details,
	}
}

func upsertSystemNotice(dst []SystemNotice, n SystemNotice) []SystemNotice {
	if n.SourceID != "" {
		for i := range dst {
			if dst[i].SourceID == n.SourceID {
				dst[i] = n
				return dst
			}
		}
	}
	return append(dst, n)
}

func removeSystemNotice(dst []SystemNotice, sourceID string) ([]SystemNotice, bool) {
	if len(dst) == 0 || sourceID == "" {
		return dst, false
	}
	kept := dst[:0]
	removed := false
	for _, n := range dst {
		if n.SourceID == sourceID {
			removed = true
			continue
		}
		kept = append(kept, n)
	}
	if len(kept) == 0 {
		return nil, removed
	}
	return kept, removed
}

func extractQuotedAttr(attrs, key string) string {
	needle := key + `="`
	idx := strings.Index(attrs, needle)
	if idx < 0 {
		return ""
	}
	raw := attrs[idx+len(key)+1:]
	for i := 1; i < len(raw); i++ {
		if raw[i] == '\\' {
			i++
			continue
		}
		if raw[i] == '"' {
			if unquoted, err := strconv.Unquote(raw[:i+1]); err == nil {
				return unquoted
			}
			return raw[1:i]
		}
	}
	return ""
}
