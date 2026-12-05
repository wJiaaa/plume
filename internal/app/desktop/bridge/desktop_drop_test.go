// desktop_drop_test.go 验证双分屏场景下外部文件拖放按 PaneRect 命中目标窗格及未命中回落逻辑。
package bridge

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

func TestDispatchFileDropHitsTargetPaneRect(t *testing.T) {
	a := &state.App{}
	left := pane.NewChatPane("left", pane.ModeFull)
	left.SessionID = "sess-left"
	left.PaneRect = ui.Rect{X: 0, Y: 0, W: 500, H: 800}

	right := pane.NewChatPane("right", pane.ModeFull)
	right.SessionID = "sess-right"
	right.PaneRect = ui.Rect{X: 500, Y: 0, W: 500, H: 800}

	a.Panes.Primary = left
	a.Panes.Secondary = right
	a.Panes.ActiveID = left.ID

	var attached []string
	a.Bus.HasSkinStudioDialog = func() bool { return false }
	a.Bus.HasMainGitDialog = func() bool { return false }
	a.Bus.HasSettingsCommandsOverlay = func() bool { return false }
	a.Bus.AttachFilePaths = func(paths []string) {
		attached = append(attached, paths...)
	}

	// 命中右侧窗格：应切换到右窗格并记录目标窗格/会话后附加文件。
	DispatchFileDrop(a, []string{"/tmp/demo.txt"}, 720, 300)
	if a.Panes.ActiveID != right.ID || a.TargetPaneID != right.ID || a.TargetSessionID != "sess-right" {
		t.Fatalf("拖放到右屏应命中并激活右窗格，active=%q targetPane=%q targetSess=%q", a.Panes.ActiveID, a.TargetPaneID, a.TargetSessionID)
	}
	if len(attached) != 1 || attached[0] != "/tmp/demo.txt" {
		t.Fatalf("应派发 AttachFilePaths，got=%v", attached)
	}

	// 落点在两窗格外：应平滑回落当前激活窗格（right）。
	if got := ResolveFileDropPane(a, 1400, 900); got != right {
		t.Fatalf("未命中任何 PaneRect 时应回落当前激活窗格，got=%v", got)
	}
}
