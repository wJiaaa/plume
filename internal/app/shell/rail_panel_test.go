// rail_panel_test.go 验证插件独立页借用主对话的右侧面板：声明作用域后出现同一个面板开关，开合逐帧平滑；
// 文件页签以选中项目的目录为根，顶栏切换器与文件链接都能换项目，手动切过后不再跟默认项目走；
// 离开插件页切回当前对话的面板，再回来恢复布局并回到默认项目。
package shell

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
)

const (
	testRailPluginID    = "com.acme.rail-panel"
	testRailPageSlotID  = "main"
	testRailPageSurface = "ext:" + testRailPluginID + ":" + testRailPageSlotID
)

// samePath 比较两个目录是否同一处（macOS 的临时目录经过 /private 软链接）。
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// openTestRailPageForPanelTest 装配外部 TSX 可路由独立页测试插件，返回就绪后的测试壳。
func openTestRailPageForPanelTest(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	pluginRT, rtWrap := attachTSXTestRuntimeForHarness(t, h)
	assets := rtWrap.stageFiles(t, testRailPluginID, "g1", map[string]string{
		"Main.tsx": `import { Text } from "mygo/ui"; export default function M() { return <Text>rail-panel-test-page</Text> }`,
	})
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              testRailPluginID,
			Version:         "1.0.0",
			DisplayName:     "协作面板测试页",
			Description:     "验证独立页借用右侧面板与独立会话深链路由",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:                     pluginapi.UISlotPage,
				ID:                       testRailPageSlotID,
				Title:                    "协作测试页",
				Icon:                     "orbit",
				Presentation:             pluginapi.PresentationTSX,
				Entry:                    "ui/Main.tsx",
				HandlesOwnedSessionLinks: true,
			}},
			UIAssets: assets,
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: testRailPluginID, Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, _ *pluginsdk.Host) error { return nil })
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册测试独立页插件失败: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("刷新插件目录失败: %v", err)
	}
	h.app.extUI.InvalidateCatalogCache()
	return h
}

// scopeDirs 建 n 个各放一份 readme 的项目目录，readme 名带序号，供面板作用域切换项目时辨认。
func scopeDirs(t *testing.T, names ...string) []string {
	t.Helper()
	dirs := make([]string, len(names))
	for i, name := range names {
		dirs[i] = t.TempDir()
		if err := os.WriteFile(filepath.Join(dirs[i], name+"-readme.md"), []byte("# "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dirs
}

// assertFilesRoot 等文件页签列出 dir 里的 readme，并断言页签以 dir 为根。
func assertFilesRoot(t *testing.T, h *harness, tabID int, dir, readme, what string) {
	t.Helper()
	h.applyUntil(what, func() bool {
		h.tester.Frame()
		return h.tester.HasText(readme)
	})
	if root, _, _, _ := panelfiles.InspectContext(&h.app.panels.files, tabID); !samePath(root, dir) {
		t.Fatalf("%s：文件页签的根 got %q want %q", what, root, dir)
	}
}

func TestRailPageBorrowsMainPanelForDeclaredScope(t *testing.T) {
	m := locales.In("zh-Hans")
	h := openTestRailPageForPanelTest(t)
	dirs := scopeDirs(t, "alpha", "beta", "gamma")
	projects := []state.PanelScopeProject{{Name: "甲", Dir: dirs[0]}, {Name: "乙", Dir: dirs[1]}}
	mainSID := h.app.CurrentID
	key := state.PanelScopeKey(testRailPageSurface, "g1")

	h.app.actions.OpenRailPage(testRailPageSurface)
	h.notifyAll()
	h.settle()
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen()); ok {
		t.Fatal("没声明面板作用域的插件页不应出现右侧面板开关")
	}

	h.app.declareRailPanelScope(testRailPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[0]})
	h.settle()
	if got := h.app.PanelSessionID(); got != key || h.app.panelCtrl.CurrentScope().SessionID != key {
		t.Fatalf("声明后面板应切到作用域：panel=%q scope=%q want %q", got, h.app.panelCtrl.CurrentScope().SessionID, key)
	}
	toggle, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	if !ok {
		t.Fatalf("声明面板作用域后插件页应出现主对话同一个面板开关，texts=%q", h.tester.Texts())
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

	ref, ok := h.app.panelCtrl.Open(panelframe.OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if !ok {
		t.Fatal("作用域有项目时应能打开文件页签")
	}
	assertFilesRoot(t, h, ref.ID, dirs[0], "alpha-readme.md", "文件页签以默认项目为根")

	// 顶栏切换器：点开选「乙」，文件页签换到乙的目录，之后不再跟着页面给的默认项目走。
	h.applyUntil("顶栏出现项目切换器", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
		return ok
	})
	picker, _ := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
	h.tester.ClickAt(picker.Bounds.Center())
	h.applyUntil("切换器菜单列出作用域里的项目", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleMenuItem, "乙")
		return ok
	})
	item, _ := h.tester.AccessByRole(ui.RoleMenuItem, "乙")
	h.tester.ClickAt(item.Bounds.Center())
	h.settle()
	if sc := h.app.PanelScope(); sc == nil || sc.Dir != dirs[1] || !sc.Manual {
		t.Fatalf("选「乙」后面板应切到乙并记为手动选择：%+v", sc)
	}
	assertFilesRoot(t, h, ref.ID, dirs[1], "beta-readme.md", "切换项目后文件页签换到乙")

	projects = append(projects, state.PanelScopeProject{Name: "丙", Dir: dirs[2]})
	h.app.declareRailPanelScope(testRailPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[2]})
	h.settle()
	if got := h.app.PanelSessionCWD(); got != dirs[1] {
		t.Fatalf("手动切过项目后，页面换了默认项目面板也不应跟过去：got %q", got)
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

	// 页面卸载时会取消声明，回来挂载后再声明一次：面板按作用域保存过的布局恢复，项目回到页面给的默认项目。
	h.app.actions.OpenRailPage(testRailPageSurface)
	h.notifyAll()
	h.settle()
	h.app.declareRailPanelScope(testRailPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[2]})
	h.settle()
	if h.app.PanelSessionID() != key || !h.app.panelCtrl.IsPanelOpen() {
		t.Fatalf("回到插件页应恢复借用的面板：panel=%q open=%v", h.app.PanelSessionID(), h.app.panelCtrl.IsPanelOpen())
	}
	restored, ok := h.findPanelTab(statewf.PanelFiles)
	if !ok {
		t.Fatal("回到插件页应恢复刚才开的文件页签")
	}
	assertFilesRoot(t, h, restored.ID, dirs[2], "gamma-readme.md", "回来后回到默认项目丙")

	// 没手动切过时跟着页面的默认项目走。
	h.app.declareRailPanelScope(testRailPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[0]})
	h.settle()
	assertFilesRoot(t, h, restored.ID, dirs[0], "alpha-readme.md", "默认项目换成甲后面板跟过去")

	// 群消息里的文件链接：先把面板切到文件所在的项目，再在面板里预览。
	h.app.chat.markdown.OpenFilePreviewAtLine(filepath.Join(dirs[1], "beta-readme.md"), 0)
	h.settle()
	if sc := h.app.PanelScope(); sc == nil || sc.Dir != dirs[1] {
		t.Fatalf("点乙里的文件链接应把面板切到乙：%+v", sc)
	}
	if _, ok := h.findPanelTab(statewf.PanelPreview); !ok {
		t.Fatal("点文件链接应在面板里打开预览")
	}
	assertFilesRoot(t, h, restored.ID, dirs[1], "beta-readme.md", "文件链接切项目后文件页签换到乙")

	h.app.declareRailPanelScope(testRailPageSurface, state.PanelScope{})
	h.settle()
	if h.app.PanelSessionID() != mainSID || h.app.PanelScope() != nil {
		t.Fatalf("取消声明后面板应跟随当前对话：got %q", h.app.PanelSessionID())
	}
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleClose()); ok {
		t.Fatal("取消声明后插件页不应再显示面板开关")
	}
}

func TestRailPageScopeWithoutProjectsKeepsSessionOnlyPanelsOut(t *testing.T) {
	m := locales.In("zh-Hans")
	h := openTestRailPageForPanelTest(t)
	h.app.actions.OpenRailPage(testRailPageSurface)
	h.notifyAll()
	h.settle()
	h.app.declareRailPanelScope(testRailPageSurface, state.PanelScope{Key: "empty"})
	h.settle()
	if cwd := h.app.PanelSessionCWD(); cwd != "" {
		t.Fatalf("没有项目的作用域不应有目录（也不能退回侧栏选中的项目）：got %q", cwd)
	}
	toggle, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	if !ok {
		t.Fatal("没有项目时也借用面板（终端与会话页签照常）")
	}
	h.tester.ClickAt(toggle.Bounds.Center())
	h.settle()
	h.applyUntil("开始页列出终端", func() bool {
		h.tester.Frame()
		return h.tester.HasText(m.PanelTerminalTitle())
	})
	for _, title := range []string{m.MenuProjectFiles(), m.PanelTasksTitle()} {
		if h.tester.HasText(title) {
			t.Fatalf("没有项目的作用域不应列出「%s」：texts=%q", title, h.tester.Texts())
		}
	}
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel()); ok {
		t.Fatal("没有项目时不应显示项目切换器")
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
