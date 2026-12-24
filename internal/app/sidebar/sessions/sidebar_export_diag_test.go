package sessions

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestSidebarSessionMenuExportsDiagnosticBundle(t *testing.T) {
	a := &state.App{
		Sessions:    []session.Summary{{ID: "s-diag", Title: "诊断会话", MessageCount: 2}},
		CurrentID:   "s-diag",
		SessionList: NewSessionListState(),
		RT:          &state.Runtime{},
	}
	exportedID := ""
	h := &Host{
		OpenSessionWindow:       func(string) {},
		ExportSessionDiagnostic: func(id string) { exportedID = id },
		ExportSessionSQLite:     func(string) {},
		ExportSessionMarkdown:   func(string) {},
	}
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("row-anchor").Style(s.Width(28), s.Height(28)).Ref(&a.SessionMenuAnchorHandle)
			BuildSessionMenu(a, h)
		})
	}, 960, 640)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	OpenSessionMenuAtAnchor(a, "s-diag", "row-1")
	a.Signals.Notify(kit.DomainOverlays)
	tt.Frame()

	label := locales.In("zh-Hans").SessionMenuExportDiagnostic()
	if !tt.HasText(label) {
		t.Fatalf("会话菜单缺少 %q，画面=%q", label, tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("点击 %q 失败: %v", label, err)
	}
	if exportedID != "s-diag" {
		t.Fatalf("期望回调 ExportSessionDiagnostic(%q)，got=%q", "s-diag", exportedID)
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("发现未追踪信号读取: %+v", got)
	}
}
