// state_cache.go 提供零业务依赖的标准双文本 editor.DiffState 构建器，核心入口为 BuildEditorDiffState。
package diffstream

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// DefaultDiffFitContentMaxLines 是 BuildEditorDiffState 启用 FitContent 的默认增删总行数阈值。
const DefaultDiffFitContentMaxLines = 800

// BuildEditorDiffState 根据文件路径与旧/新双边文本构造标准 editor.DiffState。
// 双边均为空时返回 nil；FitContent 经 ui.Untrack 按 DefaultDiffFitContentMaxLines（800 行）计算，
// 避免在响应式渲染体内惰性构建时意外订阅 DiffState 内部信号。
func BuildEditorDiffState(filePath, oldText, newText string) *editor.DiffState {
	if oldText == "" && newText == "" {
		return nil
	}
	oldBuf := editor.NewBuffer(oldText)
	newBuf := editor.NewBuffer(newText)
	if filePath != "" {
		if lang := editor.LanguageFor(filepath.Base(filePath)); lang != nil {
			oldBuf.SetLanguage(lang)
			newBuf.SetLanguage(lang)
		}
	}
	ds := &editor.DiffState{
		Old:          oldBuf,
		New:          newBuf,
		Inline:       editor.DiffInlineWordAlt,
		Indicators:   editor.DiffBars,
		ContextLines: 3,
	}
	// 因为调用方可能在视图渲染闭包内惰性构建 DiffState，所以用 ui.Untrack 隔离 ds.Stats() 的内部信号读取。
	ds.FitContent = ui.Untrack(func() bool {
		added, deleted := ds.Stats()
		return added+deleted <= DefaultDiffFitContentMaxLines
	})
	return ds
}
