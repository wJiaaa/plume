// regression_p8_test.go 回归测试 Phase P8 拖放路由优先读取 PanelHandle.Bounds() 实时布局矩形。
package bridge

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
)

func TestP8DropRoutesUsingLivePanelHandleBounds(t *testing.T) {
	a := &state.App{}
	a.Panels.PanelOpen = true
	a.Panels.PanelRect = ui.Rect{} // 刻意保持历史缓存为空，验证必须走 PanelHandle.Bounds()
	a.Panels.PanelTabs = []*state.PanelTab{{
		Id:    1,
		Kind:  state.PanelFiles,
		Files: &state.FilesPanelState{RootPath: t.TempDir()},
	}}
	a.Panels.ActivePanelTabID = 1

	var droppedFiles []string
	var attachedMain []string
	a.Panels.FilesDropHandler = func(_ *state.FilesPanelState, paths []string) bool {
		droppedFiles = append([]string(nil), paths...)
		return true
	}
	h := &Host{
		AttachFilePaths: func(_ *state.ChatPane, paths []string) {
			attachedMain = append(attachedMain, paths...)
		},
	}

	panelW := ui.NewSignal(float32(360))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("main-stage").Style(s.Grow(1), s.Height(s.Fill))
			ui.Box().Key("live-panel").Ref(&a.Panels.PanelHandle).Style(
				s.Width(func() s.Length { return s.Px(panelW.Get()) }),
				s.Height(s.Fill),
			)
		})
	}, 1000, 600)
	tester.Frame()

	// 1. 面板宽度 360（X: 640..1000）：落点 700 应命中 PanelHandle.Bounds() 路由给文件面板。
	DispatchFileDrop(a, h, []string{"/tmp/live.go"}, 700, 200)
	if len(droppedFiles) != 1 || droppedFiles[0] != "/tmp/live.go" || len(attachedMain) != 0 {
		t.Fatalf("应经实时 PanelHandle.Bounds() 路由到文件面板：files=%v main=%v bounds=%+v",
			droppedFiles, attachedMain, a.Panels.PanelHandle.Bounds())
	}

	// 2. 面板实时收窄到 200（X: 800..1000）：原 X=700 应立刻落回主聊天，X=850 仍命中面板。
	droppedFiles, attachedMain = nil, nil
	panelW.Set(200)
	tester.Frame()

	DispatchFileDrop(a, h, []string{"/tmp/to-main.go"}, 700, 200)
	if len(attachedMain) != 1 || len(droppedFiles) != 0 {
		t.Fatalf("面板收窄后 X=700 应落回主聊天：files=%v main=%v bounds=%+v",
			droppedFiles, attachedMain, a.Panels.PanelHandle.Bounds())
	}

	droppedFiles, attachedMain = nil, nil
	DispatchFileDrop(a, h, []string{"/tmp/to-panel.go"}, 850, 200)
	if len(droppedFiles) != 1 || len(attachedMain) != 0 {
		t.Fatalf("面板收窄后 X=850 应命中面板：files=%v main=%v bounds=%+v",
			droppedFiles, attachedMain, a.Panels.PanelHandle.Bounds())
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if sf := tester.StaticEffects(); len(sf) > 0 {
		t.Fatalf("StaticEffects=%v", sf)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("OwnedWrites=%v", ow)
	}
}
