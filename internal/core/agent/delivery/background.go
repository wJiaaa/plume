// background.go 定义系统后台通知模型（SystemNotice）、唯一权威安全边界头（DeliveredHeader）、
// 自动化投递文本识别（IsAutomatedText）、结构化投递记录判断（IsBackgroundDeliveryRecord）与批量格式化。
package delivery

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"plume/internal/core/session"
)

const (
	// BackgroundCoalesceWindow 连续后台通知合并窗口，避免多个子任务同时结束触发连环模型请求。
	BackgroundCoalesceWindow = 400 * time.Millisecond
	// DeliveredHeader 标识后台自动投递通知的唯一权威安全边界头，防止模型误判为用户手动输入。
	DeliveredHeader = "[Background delivery — automated notification from a finished background task or subagent, not a direct user message.]"
	// TagBackgroundJob、TagBackgroundMonitor 与 TagScheduledWakeup 是宿主后台系统通知协议的唯一权威 XML 标签名。
	TagBackgroundJob     = "background_job"
	TagBackgroundMonitor = "background_monitor"
	TagScheduledWakeup   = "scheduled_wakeup"
)

// BackgroundSystemTagNames 返回全部后台系统通知 XML 标签名（按固定优先级顺序）。
func BackgroundSystemTagNames() [3]string {
	return [3]string{TagBackgroundJob, TagBackgroundMonitor, TagScheduledWakeup}
}

// ContainsBackgroundSystemTag 报告文本中是否包含任意后台系统通知 XML 开标签。
func ContainsBackgroundSystemTag(raw string) bool {
	for _, tag := range BackgroundSystemTagNames() {
		if strings.Contains(raw, "<"+tag+" ") {
			return true
		}
	}
	return false
}

// CountBackgroundSystemTags 统计文本中出现的全部后台系统通知 XML 开标签总数。
func CountBackgroundSystemTags(raw string) int {
	total := 0
	for _, tag := range BackgroundSystemTagNames() {
		total += strings.Count(raw, "<"+tag+" ")
	}
	return total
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

// IsAutomatedText 报告纯文本是否以宿主合成的自动化投递抬头（后台通知、跨会话来信、派生汇报、询问答复或后台协议标签）开头，
// 供自动标题过滤、人类排队项过滤与卡片分类统一复用，消除跨包重复硬编码。
func IsAutomatedText(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, DeliveredHeader) ||
		strings.HasPrefix(trimmed, PeerLetterLead) ||
		strings.HasPrefix(trimmed, SpawnedReportHead) ||
		strings.HasPrefix(trimmed, OfferAnswerLead) ||
		strings.HasPrefix(trimmed, "<session-report") {
		return true
	}
	for _, tag := range BackgroundSystemTagNames() {
		if strings.HasPrefix(trimmed, "<"+tag+" ") {
			return true
		}
	}
	return false
}

// ExtractBackgroundSourceID 从内部后台协议 XML 载荷中提取来源 ID 与标准种类（bg_job / bg_monitor / scheduled_wakeup）。
func ExtractBackgroundSourceID(payload string) (sourceID, kind string) {
	trimmed := strings.TrimSpace(payload)
	tags := []struct {
		prefix string
		kind   string
	}{
		{"<" + TagBackgroundJob + " ", "bg_job"},
		{"<" + TagBackgroundMonitor + " ", "bg_monitor"},
		{"<" + TagScheduledWakeup + " ", "scheduled_wakeup"},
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
		return ExtractQuotedAttr(rest[:gt], "id"), t.kind
	}
	return "", "background"
}

// IsBackgroundDeliveryRecord 仅依据持久化记录上的结构化投递与来源元数据判定是否为后台系统投递，
// 绝不对普通用户正文做标签子串或前缀文本嗅探。
func IsBackgroundDeliveryRecord(rec session.Record) bool {
	if rec.Delivery != nil && strings.TrimSpace(rec.Delivery.Kind) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(rec.Origin)) {
	case "background", "system":
		return true
	default:
		return false
	}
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

// ExtractQuotedAttr 从内部 XML 标签属性片段中提取 key="..." 对应的双引号属性值（自动反转义 Go/JSON 转义序列）。
func ExtractQuotedAttr(attrs, key string) string {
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
