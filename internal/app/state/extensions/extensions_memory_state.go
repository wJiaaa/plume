// extensions_memory_state.go 定义上下文弹层「记忆文件」只读预览抽屉/弹窗的状态机。
package extensions

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/commands/memory"
)

// MemoryPreviewState 维护上下文用量弹层中点击单份记忆文件后打开的只读查看抽屉状态。
type MemoryPreviewState struct {
	Open           bool
	Kind           string // "user" | "learned" | "summary"
	Title          string
	Path           string
	Content        string
	Chars          int
	LastPromptedAt int64
	LoadError      string
	Scroll         *ui.ScrollState
}

// ScrollState 返回记忆文件预览抽屉的非空滚动状态（首次访问时惰性创建）。
func (s *MemoryPreviewState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// Show 以指定的记忆文件引用与只读正文打开预览弹窗。
func (s *MemoryPreviewState) Show(ref memory.MemoryFileRef, title, content string) {
	if s == nil {
		return
	}
	resolvedTitle := strings.TrimSpace(title)
	if resolvedTitle == "" {
		resolvedTitle = defaultMemoryTitle(ref.Kind, ref.Path)
	}
	chars := ref.Chars
	if chars <= 0 && content != "" {
		chars = len([]rune(content))
	}
	s.Open = true
	s.Kind = ref.Kind
	s.Title = resolvedTitle
	s.Path = strings.TrimSpace(ref.Path)
	s.Content = content
	s.Chars = chars
	s.LastPromptedAt = ref.LastPromptedAt
	s.LoadError = ""
	resetScroll(&s.Scroll)
}

// ShowError 打开记忆文件预览弹窗并展示只读读取错误。
func (s *MemoryPreviewState) ShowError(ref memory.MemoryFileRef, title, errText string) {
	if s == nil {
		return
	}
	s.Show(ref, title, "")
	s.LoadError = strings.TrimSpace(errText)
}

// Close 关闭只读预览弹窗并重置滚动位置。
func (s *MemoryPreviewState) Close() {
	if s == nil {
		return
	}
	s.Open = false
	s.LoadError = ""
	resetScroll(&s.Scroll)
}

// LastPromptedTime 将 LastPromptedAt（兼容 Unix 秒或毫秒时间戳）转换为 time.Time；<=0 时返回零值。
func (s *MemoryPreviewState) LastPromptedTime() time.Time {
	if s == nil || s.LastPromptedAt <= 0 {
		return time.Time{}
	}
	return normalizeUnixTime(s.LastPromptedAt)
}

func normalizeUnixTime(ts int64) time.Time {
	// 1e12 以上按毫秒时间戳解析，否则按秒解析（兼容 core/commands/memory 中毫秒与秒混用场景）。
	if ts >= 1_000_000_000_000 {
		return time.UnixMilli(ts)
	}
	return time.Unix(ts, 0)
}

func defaultMemoryTitle(kind, path string) string {
	switch kind {
	case "user":
		return "个人记忆"
	case "learned":
		return "项目经验（learned.md）"
	case "summary":
		return "项目记忆摘要（MEMORY.md）"
	default:
		if clean := strings.TrimSpace(path); clean != "" {
			return filepath.Base(clean)
		}
		return "记忆文件"
	}
}
