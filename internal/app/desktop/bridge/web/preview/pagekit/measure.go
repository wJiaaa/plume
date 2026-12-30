// measure.go 解析网页自测结果，并把确定的版面毛病写成模型能照着改的说明。
package pagekit

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// CheckWidth 是展示前检查使用的宽度，与对话正文同宽，量出来的高度和换行才和用户看到的一致。
	CheckWidth = 760
	// NarrowWidth 是第二遍检查使用的宽度，约等于侧栏打开时内容能用的宽度。
	NarrowWidth = 340
	// CheckHeight 是检查窗口的高度，内容更高时按实际高度记录。
	CheckHeight = 900
	// MaxInlineHeight 是网页在正文中能占的最大高度。
	MaxInlineHeight = 8000

	minInlineHeight  = 24
	overflowSlack    = 1
	maxOverlapIssues = 3
)

// Measure 是网页在给定宽度下的自测结果。
type Measure struct {
	Width          int      `json:"width"`
	Height         int      `json:"height"`
	ViewportWidth  int      `json:"viewportWidth"`
	ViewportHeight int      `json:"viewportHeight"`
	ContentHeight  int      `json:"contentHeight"`
	Blank          bool     `json:"blank"`
	Text           string   `json:"text"` // 看得见的文字，供复制与导出使用
	Widest         string   `json:"widest"`
	Overlaps       []string `json:"overlaps"`
	Exceptions     []string `json:"exceptions"`
	ConsoleErrors  []string `json:"consoleErrors"`
}

// ParseMeasure 解析网页返回的自测文本。
func ParseMeasure(raw any) (Measure, bool) {
	text, ok := raw.(string)
	if !ok || text == "" {
		return Measure{}, false
	}
	var m Measure
	if json.Unmarshal([]byte(text), &m) != nil {
		return Measure{}, false
	}
	return m, true
}

// LayoutIssues 列出能确定的版面毛病：空白、横向超出、文字互相压住。
func (m Measure) LayoutIssues() []string {
	if m.ViewportWidth <= 0 {
		return nil
	}
	if m.Blank {
		return []string{"layout: the page renders nothing visible; draw the complete first frame without waiting for a click"}
	}
	var out []string
	if over := m.Width - m.ViewportWidth; over > overflowSlack {
		where := ""
		if w := strings.TrimSpace(m.Widest); w != "" {
			where = " (widest: " + w + ")"
		}
		out = append(out, fmt.Sprintf("layout: content is %dpx wider than the %dpx column%s; let it wrap or shrink", over, m.ViewportWidth, where))
	}
	for i, pair := range m.Overlaps {
		if i >= maxOverlapIssues {
			break
		}
		out = append(out, "layout: text overlaps: "+pair)
	}
	return out
}

// InlineHeight 把网页上报的内容高度收进可用范围；无效时返回 0。
func InlineHeight(h int) int {
	if h <= 0 {
		return 0
	}
	return min(max(h, minInlineHeight), MaxInlineHeight)
}
