// regression_p7_test.go 验证 P7 Scripts 编辑弹窗的二次 Esc 退焦与关闭链路及零响应式违规。
package scripts

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/ui/tokens/theme"
)

func TestP7ScriptsEditorTwoStepEscapeClosesCleanly(t *testing.T) {
	store := corescripts.NewStore(t.TempDir())
	st := &statediag.ScriptsSettingsState{}
	host := Host{Store: store, Reduced: true}
	p := theme.Compute(false, theme.AccentBlue, 0.5)

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 840, 760)
	tester.Frame()

	st.Editor.OpenCreate()
	st.Editor.FocusField = "name"
	Notify(st)
	tester.Frame()
	if !st.Editor.Open {
		t.Fatal("脚本编辑弹窗应已打开")
	}

	// 首次 Esc：输入框退焦至 dialog，弹窗保持打开。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !st.Editor.Open {
		t.Fatal("输入框聚焦时首次 Esc 应仅退焦，不应直接关闭脚本弹窗")
	}
	if st.Editor.FocusField != "dialog" {
		t.Fatalf("首次 Esc 后焦点应退至 dialog，实际=%q", st.Editor.FocusField)
	}

	// 第二次 Esc：正常关闭弹窗。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.Editor.Open {
		t.Fatal("焦点位于 dialog 时第二次 Esc 应正常关闭脚本编辑弹窗")
	}

	assertNoReactiveIssues(t, tester)
}
