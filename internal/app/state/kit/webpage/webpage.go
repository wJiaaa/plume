// Package webpage 定义回答中网页内容的公共数据：对话卡片、侧栏、预览工具与复制导出共用同一份定义。
package webpage

import (
	"bytes"
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const maxSnapshotIDLen = 64

// Snapshot 是一个网页在界面上要用到的只读信息。
type Snapshot struct {
	ID         string
	SessionID  string
	Title      string
	SourceKind string
	Height     int
	Published  bool
	InPanel    bool
}

// CardDetails 是预览工具写进结果里的数据，对话卡片据此还原网页。
type CardDetails struct {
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

// ParseCardDetails 解码工具结果里的网页数据；不是对象或已损坏时返回空数据，由卡片按没有网页处理。
func ParseCardDetails(raw json.RawMessage) CardDetails {
	var det CardDetails
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(trimmed, &det) != nil {
		return CardDetails{}
	}
	det.SnapshotID = strings.TrimSpace(det.SnapshotID)
	det.Title = strings.TrimSpace(det.Title)
	det.ScreenshotRef = strings.TrimSpace(det.ScreenshotRef)
	return det
}

// PublishedPage 从工具结果里取出已展示的网页；其他工具的结果、只检查没展示的网页返回假。
func PublishedPage(raw json.RawMessage) (CardDetails, bool) {
	det := ParseCardDetails(raw)
	return det, det.Published && !det.Check && IsValidSnapshotID(det.SnapshotID)
}

// IsValidSnapshotID 校验网页编号仅由小写字母、数字和连字符构成且长度在 1..64 内。
func IsValidSnapshotID(id string) bool {
	if len(id) == 0 || len(id) > maxSnapshotIDLen {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}) < 0
}

// IsRealGestureEvent 判断输入是否为真实的点击或按键；已取消的指针抬起不算。
func IsRealGestureEvent(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown:
		return true
	case ui.InputPointerUp:
		return !ev.Canceled
	default:
		return false
	}
}

// SanitizeKey 将任意标识规范化为仅含字母、数字、连字符与下划线的 UI 节点键段，空值回退为 "default"。
func SanitizeKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "default"
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, trimmed)
}

// BuildErrorLine 在 failure 给出文字时显示一行说明和重试按钮，为空时什么都不画。
func BuildErrorLine(keyPrefix string, failure func() func() string, retry func()) {
	ui.Show(func() bool { return failure() != nil }, func() {
		ui.Row().Key(keyPrefix+"-err").Style(
			s.Width(s.Fill), s.Padding(theme.Space6, 0), s.Align(s.Center), s.Gap(theme.Space10),
		).Children(func() {
			ui.Text(func() string {
				if text := failure(); text != nil {
					return text()
				}
				return ""
			}).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.Danger), s.MinWidth(0))
			action.Button(action.ButtonSpec{
				Key: keyPrefix + "-err-retry", Label: locales.CommonRetry, Icon: icons.RefreshCw,
				Tone: action.ToneOutline, Size: action.SizeXS, OnClick: retry,
			})
		})
	})
}
