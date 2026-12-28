// rail_panel_test.go 验证插件独立页借用主对话的右侧面板：声明作用域后出现同一个面板开关，开合逐帧平滑；
// 文件页签以选中项目的目录为根，顶栏切换器与文件链接都能换项目，手动切过后不再跟默认项目走；
// 离开插件页切回当前对话的面板，再回来恢复布局并回到默认项目。
package shell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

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
	h := newHarness(t)
	openRoomsShell(t, h)
	dirs := scopeDirs(t, "alpha", "beta", "gamma")
	projects := []state.PanelScopeProject{{Name: "甲", Dir: dirs[0]}, {Name: "乙", Dir: dirs[1]}}
	mainSID := h.app.CurrentID
	key := state.PanelScopeKey(roomsPageSurface, "g1")

	h.app.actions.OpenRailPage(roomsPageSurface)
	h.notifyAll()
	h.settle()
	if _, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen()); ok {
		t.Fatal("没声明面板作用域的插件页不应出现右侧面板开关")
	}

	h.app.declareRailPanelScope(roomsPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[0]})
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

	ref, ok := h.app.panelCtrl.Open(panelframe.OpenRequest{Kind: state.PanelFiles, OpenPanel: true})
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
	h.app.declareRailPanelScope(roomsPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[2]})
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
	h.app.actions.OpenRailPage(roomsPageSurface)
	h.notifyAll()
	h.settle()
	h.app.declareRailPanelScope(roomsPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[2]})
	h.settle()
	if h.app.PanelSessionID() != key || !h.app.panelCtrl.IsPanelOpen() {
		t.Fatalf("回到插件页应恢复借用的面板：panel=%q open=%v", h.app.PanelSessionID(), h.app.panelCtrl.IsPanelOpen())
	}
	restored, ok := h.findPanelTab(state.PanelFiles)
	if !ok {
		t.Fatal("回到插件页应恢复刚才开的文件页签")
	}
	assertFilesRoot(t, h, restored.ID, dirs[2], "gamma-readme.md", "回来后回到默认项目丙")

	// 没手动切过时跟着页面的默认项目走。
	h.app.declareRailPanelScope(roomsPageSurface, state.PanelScope{Key: "g1", Projects: projects, Default: dirs[0]})
	h.settle()
	assertFilesRoot(t, h, restored.ID, dirs[0], "alpha-readme.md", "默认项目换成甲后面板跟过去")

	// 群消息里的文件链接：先把面板切到文件所在的项目，再在面板里预览。
	h.app.chat.markdown.OpenFilePreviewAtLine(filepath.Join(dirs[1], "beta-readme.md"), 0)
	h.settle()
	if sc := h.app.PanelScope(); sc == nil || sc.Dir != dirs[1] {
		t.Fatalf("点乙里的文件链接应把面板切到乙：%+v", sc)
	}
	if _, ok := h.findPanelTab(state.PanelPreview); !ok {
		t.Fatal("点文件链接应在面板里打开预览")
	}
	assertFilesRoot(t, h, restored.ID, dirs[1], "beta-readme.md", "文件链接切项目后文件页签换到乙")

	h.app.declareRailPanelScope(roomsPageSurface, state.PanelScope{})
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
	h := newHarness(t)
	openRoomsShell(t, h)
	h.app.actions.OpenRailPage(roomsPageSurface)
	h.notifyAll()
	h.settle()
	h.app.declareRailPanelScope(roomsPageSurface, state.PanelScope{Key: "empty"})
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

// samePath 比较两个目录是否同一处（macOS 的临时目录经过 /private 软链接）。
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// TestTSXPanelScopeKeepsOnlyAbsoluteDirsAndOwnedSessions 确认插件声明的作用域记下归属并丢掉相对路径；
// 会话照单全收，用的时候才按会话列表只认插件自己的：刚开的会话进了列表就出现，不用等页面重新声明。
func TestTSXPanelScopeKeepsOnlyAbsoluteDirsAndOwnedSessions(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	raw, err := json.Marshal(map[string]any{
		"key": "g1", "project": "relative/a",
		"projects": []map[string]string{{"name": " 甲 ", "path": dir + "/x/.."}, {"name": "乙", "path": "../b"}},
		"sessions": []map[string]string{{"id": "mine", "label": "小狐", "member": "小狐"}, {"id": "new", "label": "小猫", "dir": dir}, {"id": "user-chat"}, {"id": " "}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var spec pluginui.TSXPanelScopeSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	sc := tsxPanelScope("com.example.team", spec)
	if sc.Owner != "com.example.team" || sc.Default != "" || !slices.Equal(sc.Projects, []state.PanelScopeProject{{Name: "甲", Dir: dir}}) {
		t.Fatalf("应记下归属、只留绝对路径的项目：%+v", sc)
	}
	if len(sc.Sessions) != 3 || sc.Sessions[1] != (state.PanelScopeSession{ID: "new", Label: "小猫", Dir: dir}) {
		t.Fatalf("应保留全部有 ID 的会话：%+v", sc.Sessions)
	}

	h.app.ReplaceSessionList([]session.Summary{{ID: "mine", Owner: "com.example.team"}, {ID: "user-chat"}})
	h.app.SetPanelScope(&sc)
	owned := func() (ids []string) {
		for _, s := range h.app.PanelScopeSessions() {
			ids = append(ids, s.ID)
		}
		return ids
	}
	if got := owned(); !slices.Equal(got, []string{"mine"}) {
		t.Fatalf("只认插件自己、已进会话列表的会话：got %v", got)
	}
	h.app.InsertSessionSummary(session.Summary{ID: "new", Owner: "com.example.team"}, 0)
	if got := owned(); !slices.Equal(got, []string{"mine", "new"}) {
		t.Fatalf("会话进了列表后不用重新声明就应算进来：got %v", got)
	}
}
