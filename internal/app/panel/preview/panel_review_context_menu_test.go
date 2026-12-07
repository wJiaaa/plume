// panel_review_context_menu_test.go 回归测试审核面板 DiffStream 文件行右键上下文菜单（打开/系统定位/复制路径/撤销）。
package preview

import (
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestReviewPaneFileItemRightClickOpensContextMenu(t *testing.T) {
	dir := t.TempDir()
	absPath := filepath.Join(dir, "src", "app.go")
	before, after := "package src\n", "package src\n// updated\n"

	a := &state.App{}
	var undoCalled bool
	h := &Host{
		RequestDeliveryUndo: func(_, _, _, singlePath string, ids []string) {
			if singlePath == "src/app.go" && len(ids) == 1 && ids[0] == "chg-1" {
				undoCalled = true
			}
		},
	}
	tab := &state.PanelTab{
		Id:   1,
		Kind: state.PanelReview,
		Review: &statewf.ReviewPanelState{
			SessionID: "s1",
			CWD:       dir,
			TurnKey:   "s1:1",
			Summary: filechanges.Summary{
				Files: []filechanges.ChangedFile{{
					Path: absPath, DisplayPath: "src/app.go",
					Added: 1, Removed: 0, CanUndo: true, ChangeIDs: []string{"chg-1"},
					Before: &before, After: &after,
				}},
			},
			OpenFiles: map[string]bool{},
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")
	v := &view{App: a, host: h}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		v.buildReviewPane(tab, p)
	}, 640, 480)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 右键文件行右侧元数据区（落在 head 上、避开内层 toggle ButtonBase）触发 DiffStream OnRightClick -> 渲染审核文件右键菜单。
	b, ok := tester.Find("M")
	if !ok {
		t.Fatalf("审核面板未渲染状态徽标，texts=%v", tester.Texts())
	}
	tester.RightClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})

	for _, want := range []string{
		m.MdContextOpenInFiles(),
		m.PreviewOpenDefault(),
		m.SettingsRevealInFinder(),
		m.MdContextCopyRelPath(),
		m.MdContextCopyAbsPath(),
		m.DeliveryUndoButton(),
	} {
		if _, found := tester.Find(want); !found {
			t.Fatalf("审核面板右键菜单缺少条目 %q，texts=%v", want, tester.Texts())
		}
	}

	// 点击「撤销」菜单项验证回调触发并关闭菜单。
	if err := tester.Click(m.DeliveryUndoButton()); err != nil {
		t.Fatalf("点击右键菜单撤销项失败：%v", err)
	}
	if !undoCalled {
		t.Fatal("点击审核右键菜单撤销项应触发 RequestDeliveryUndo")
	}
	assertPreviewSignalHygiene(t, tester)
}
