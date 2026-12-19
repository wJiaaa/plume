// rail_panel_test.go 验证插件独立页借用主对话的右侧面板：声明会话后出现同一个面板开关，开合逐帧平滑，
// 文件页签以那个会话的目录为根；离开插件页切回当前对话的面板，再回来恢复。
package shell

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// openBotsPageForPanelTest 挂上内置协作插件并打开拍档页，返回等插件就绪后的测试壳。
func openBotsPageForPanelTest(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	h.applyUntil("拍档插件就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == botsPluginID {
				return e.Phase == "ready"
			}
		}
		return false
	})
	return h
}

// seedSessionInDir 建一个工作目录为 dir 的会话，供插件页声明为面板会话。
func seedSessionInDir(t *testing.T, h *harness, title, dir string) session.Summary {
	t.Helper()
	s := seedTestSession(t, h, title, nil)
	row, err := h.store.SetCWD(context.Background(), s.ID, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !h.app.PatchSessionSummary(s.ID, func(cur *session.Summary) { cur.CWD = row.CWD }) {
		t.Fatal("待设目录的会话缺失")
	}
	return row
}

func sameDir(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

func TestRailPageBorrowsMainPanelForDeclaredSession(t *testing.T) {
	m := locales.In("zh-Hans")
	h := openBotsPageForPanelTest(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rail-panel-readme.md"), []byte("# hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	borrowed := seedSessionInDir(t, h, "借用面板的会话", dir)
	mainSID := h.app.CurrentID

	h.app.actions.OpenRailPage(botsPageSurface)
	h.notifyAll()
	h.settle()
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen()); ok {
		t.Fatal("没声明面板会话的插件页不应出现右侧面板开关")
	}

	h.app.declareRailPanelSession(botsPageSurface, borrowed.ID)
	h.settle()
	if got := h.app.PanelSessionID(); got != borrowed.ID {
		t.Fatalf("声明后面板应跟随声明的会话：got %q want %q", got, borrowed.ID)
	}
	if got := h.app.panelCtrl.CurrentScope().SessionID; got != borrowed.ID {
		t.Fatalf("面板作用域应切到声明的会话：got %q", got)
	}
	toggle, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	if !ok {
		t.Fatalf("声明面板会话后插件页应出现主对话同一个面板开关，texts=%q", h.tester.Texts())
	}

	// 逐帧：点开关后面板宽度单调变宽直到停住，中途不回弹。
	h.tester.ClickAt(toggle.Bounds.Center())
	var widths []float32
	for range 40 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		widths = append(widths, h.app.panelCtrl.LastPanelBodyWidth())
	}
	if !h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("点开关后面板应展开")
	}
	assertMonotonicGrowth(t, widths)

	ref, ok := h.app.panelCtrl.Open(panelframe.OpenRequest{Kind: state.PanelFiles, OpenPanel: true})
	if !ok {
		t.Fatal("文件页签没打开")
	}
	h.applyUntil("文件页签列出声明会话目录里的文件", func() bool {
		h.tester.Frame()
		return h.tester.HasText("rail-panel-readme.md")
	})
	if root, _, _, _ := panelfiles.InspectContext(&h.app.panels.files, ref.ID); !sameDir(root, dir) {
		t.Fatalf("文件页签应以声明会话的目录为根：got %q want %q", root, dir)
	}

	h.app.LeavePluginRailPage()
	h.settle()
	if h.app.PanelSessionID() != mainSID || h.app.panelCtrl.CurrentScope().SessionID != mainSID {
		t.Fatalf("离开插件页后面板应切回当前对话：panel=%q scope=%q main=%q",
			h.app.PanelSessionID(), h.app.panelCtrl.CurrentScope().SessionID, mainSID)
	}
	for _, r := range h.panelTabs() {
		if r.ID == ref.ID {
			t.Fatal("插件页里开的文件页签不应出现在当前对话的面板里")
		}
	}

	h.app.actions.OpenRailPage(botsPageSurface)
	h.notifyAll()
	h.settle()
	if h.app.PanelSessionID() != borrowed.ID || !h.app.panelCtrl.IsPanelOpen() {
		t.Fatalf("回到插件页应恢复借用的面板：panel=%q open=%v", h.app.PanelSessionID(), h.app.panelCtrl.IsPanelOpen())
	}
	if _, ok := h.findPanelTab(state.PanelFiles); !ok {
		t.Fatal("回到插件页应恢复刚才开的文件页签")
	}

	h.app.declareRailPanelSession(botsPageSurface, "")
	h.settle()
	if h.app.PanelSessionID() != mainSID {
		t.Fatalf("取消声明后面板应跟随当前对话：got %q", h.app.PanelSessionID())
	}
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleClose()); ok {
		t.Fatal("取消声明后插件页不应再显示面板开关")
	}
}

// assertMonotonicGrowth 断言逐帧宽度只增不减、最终停在正宽度，且确实经历了中间帧（不是一步跳到位）。
func assertMonotonicGrowth(t *testing.T, widths []float32) {
	t.Helper()
	var mid int
	final := widths[len(widths)-1]
	for i := 1; i < len(widths); i++ {
		if widths[i]+0.5 < widths[i-1] {
			t.Fatalf("第 %d 帧面板宽度回退：%v", i, widths)
		}
		if widths[i] > 1 && widths[i] < final-1 {
			mid++
		}
	}
	if final < 100 {
		t.Fatalf("面板最终宽度过小：%v", widths)
	}
	if mid == 0 {
		t.Fatalf("面板应逐帧滑开而不是一步到位：%v", widths)
	}
}
