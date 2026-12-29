// draft.go 解码宿主交给卡片与面板的初始数据。
package preview

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// cardDetails 对应 preview 工具写入 ToolResult.Details 的交互预览元数据。
type cardDetails struct {
	SnapshotID    string   `json:"snapshotId"`
	Title         string   `json:"title"`
	SourceKind    string   `json:"sourceKind,omitempty"`
	Height        int      `json:"height"`
	Check         bool     `json:"check,omitempty"`
	CheckedOK     bool     `json:"checkedOk"`
	Published     bool     `json:"published"`
	Exceptions    []string `json:"exceptions,omitempty"`
	ConsoleErrors []string `json:"consoleErrors,omitempty"`
	ScreenshotRef string   `json:"screenshotRef,omitempty"`
}

// cardInitContext 对应宿主 buildToolCardContext 注入 v.InitialContext 的标准工具卡输入载荷。
type cardInitContext struct {
	PaneID     string          `json:"paneId"`
	SessionID  string          `json:"sessionId"`
	CallID     string          `json:"callId"`
	ToolName   string          `json:"toolName"`
	Status     string          `json:"status"`
	Summary    string          `json:"summary"`
	Result     string          `json:"result"`
	Partial    string          `json:"partial"`
	LiveOutput string          `json:"liveOutput"`
	Pending    bool            `json:"pending"`
	Done       bool            `json:"done"`
	IsError    bool            `json:"isError"`
	Input      json.RawMessage `json:"input"`
	DetailsRaw json.RawMessage `json:"details"`
	// 兼容平铺上下文或直接传入快照标识的测试与宿主场景。
	ResourceID string `json:"resourceId"`
	SnapshotID string `json:"snapshotId"`
	ActiveID   string `json:"activeId"`
	Title      string `json:"title"`
	Details    cardDetails
}

// PublishedPage 从工具结果里取出已展示网页的编号、标题和截图；其他工具的结果或没展示出来的网页返回假。
func PublishedPage(details json.RawMessage) (id, title, shot string, ok bool) {
	var d cardDetails
	if json.Unmarshal(details, &d) != nil || !d.Published || d.Check || !pluginapi.IsValidWebPreviewSnapshotID(d.SnapshotID) {
		return "", "", "", false
	}
	return d.SnapshotID, strings.TrimSpace(d.Title), strings.TrimSpace(d.ScreenshotRef), true
}

func parseCardInitContext(raw json.RawMessage) cardInitContext {
	var out cardInitContext
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return out
	}
	_ = json.Unmarshal(trimmed, &out)
	if det := bytes.TrimSpace(out.DetailsRaw); len(det) > 0 && det[0] == '{' {
		_ = json.Unmarshal(det, &out.Details)
	}
	if out.Details.SnapshotID == "" {
		out.Details.SnapshotID = firstNonEmpty(out.SnapshotID, out.ResourceID, out.ActiveID)
	}
	if out.Details.Title == "" {
		out.Details.Title = strings.TrimSpace(out.Title)
	}
	return out
}

func parsePanelInitContext(raw json.RawMessage) (resourceID string, title string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return "", ""
	}
	var env struct {
		ResourceID string          `json:"resourceId"`
		SnapshotID string          `json:"snapshotId"`
		ActiveID   string          `json:"activeId"`
		ItemID     string          `json:"itemId"`
		Title      string          `json:"title"`
		Details    json.RawMessage `json:"details"`
	}
	if json.Unmarshal(trimmed, &env) != nil {
		return "", ""
	}
	res := firstNonEmpty(env.ResourceID, env.SnapshotID, env.ActiveID, env.ItemID)
	ttl := strings.TrimSpace(env.Title)
	if (res == "" || ttl == "") && len(bytes.TrimSpace(env.Details)) > 0 {
		var det cardDetails
		if json.Unmarshal(env.Details, &det) == nil {
			res = firstNonEmpty(res, det.SnapshotID)
			ttl = firstNonEmpty(ttl, det.Title)
		}
	}
	if res != "" && !pluginapi.IsValidWebPreviewSnapshotID(res) {
		res = ""
	}
	return res, ttl
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
