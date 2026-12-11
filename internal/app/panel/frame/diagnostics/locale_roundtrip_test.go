// locale_roundtrip_test.go 验证后台任务面板与调用轨迹面板在中文→英文→中文热切换时零重建原位更新。
package diagnostics

import (
	"testing"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// TestDiagnosticsPanelsLocaleRoundTrip 验证后台任务与调用轨迹双面板中英双语热切零重建原位更新。
func TestDiagnosticsPanelsLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	tasksSt := &statediag.JobsPanelState{}
	traceSt := &statediag.TracePanelState{}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.With(pal, func() {
			ui.Column().Children(func() {
				BuildTasksPanel(tasksSt, TasksHost{})
				BuildTracePanel(traceSt, TraceHost{})
			})
		})
	}, 960, 860)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	for _, want := range []string{"后台任务", zh.DiagFilterAll(), zh.DiagJobRunning(), zh.DiagJobEnded(), "调用轨迹", zh.DiagTraceEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文面板缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"Background Tasks", en.DiagFilterAll(), en.DiagJobRunning(), en.DiagJobEnded(), "Execution Trace", en.DiagTraceEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range []string{"后台任务", zh.DiagFilterAll(), zh.DiagJobRunning(), "调用轨迹", zh.DiagTraceEmpty()} {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q，texts=%v", stale, tt.Texts())
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"后台任务", zh.DiagFilterAll(), "调用轨迹", zh.DiagTraceEmpty()} {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复 %q，texts=%v", want, tt.Texts())
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
