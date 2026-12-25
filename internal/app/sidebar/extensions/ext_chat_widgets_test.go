// ext_chat_widgets_test.go 无头测试对话区扩展原生交互组件：上下文记忆文件只读预览弹窗。
package extensions

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/commands/memory"
)

func TestMemoryReadOnlyModal(t *testing.T) {
	p := testPalette()

	// 验证上下文记忆文件只读预览弹窗：展示路径、最后进入提示词时间、正文及外部打开回调。
	memState := &stateext.MemoryPreviewState{}
	promptTS := time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC).UnixMilli()
	memState.Show(memory.MemoryFileRef{
		Kind:           "learned",
		Path:           "/repo/.plume/memory/learned.md",
		Chars:          42,
		LastPromptedAt: promptTS,
	}, "项目经验（learned.md）", "# 核心约定\n始终使用 GOWORK=off 执行测试。")

	var openedPath string
	memTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildMemoryFileModal(memState, MemoryModalHost{
			OnOpenPath: func(path string) error {
				openedPath = path
				return nil
			},
		})
	}, 860, 720)

	memTester.Frame()
	if _, ok := memTester.Find("只读"); !ok {
		t.Fatal("记忆预览弹窗应标明只读徽标")
	}
	if _, ok := memTester.Find("文件路径：/repo/.plume/memory/learned.md"); !ok {
		t.Fatalf("记忆预览弹窗应展示完整文件路径，texts=%v", memTester.Texts())
	}
	if _, ok := memTester.Find("核心约定"); !ok {
		t.Fatalf("记忆预览弹窗应渲染只读正文内容，texts=%v", memTester.Texts())
	}
	if err := memTester.Click("在外部打开"); err != nil {
		t.Fatalf("点击在外部打开失败：%v", err)
	}
	if openedPath != "/repo/.plume/memory/learned.md" {
		t.Fatalf("点击在外部打开应回调目标路径，got=%q", openedPath)
	}
	assertCleanExtSignals(t, memTester)
}
