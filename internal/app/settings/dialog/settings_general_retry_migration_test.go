package dialog_test

import (
	"os"
	"path/filepath"
	"testing"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
)

func TestBatch2RetryAndGeneralSettingsRender(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.Settings.SetOpen(true)
	h.app.Settings.SetSection(statenav.SecGeneral)
	h.app.dialogHost.UIState().SetRetryOpenKind(llm.FailureNetwork)

	// 1. 注入一条永久授权，验证 UI 渲染与撤销。
	grant := agent.AlwaysAllowGrant{Subject: "read:/tmp/example"}
	if err := h.app.RT.Data.AlwaysAllow.Grant(grant); err != nil {
		t.Fatal(err)
	}

	// 2. 注入一个带 .plume/config.json 的项目，验证异步项目覆写提示卡。
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".plume"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".plume", "config.json"), []byte(`{"permissionMode":"ask","providers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	proj, err := project.New(ws, "示例项目")
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceProjects([]project.Project{proj})
	h.app.Prefs.SetPermissionMode(string(agent.PermissionAuto))
	h.app.dialogHost.UIState().ProjectLayers.Loaded = false

	h.settle()
	h.applyUntil("加载项目配置覆写提示卡", func() bool {
		layers := &h.app.dialogHost.UIState().ProjectLayers
		return layers.Loaded && len(layers.Items) == 1
	})
	h.settle()

	for _, want := range []string{"网络中断", "上游故障", "以后不再问", "已记住 1 项授权，遇到这些操作不会再弹出审批。", "项目配置：示例项目", "permissionMode", "providers"} {
		if !h.tester.HasText(want) {
			t.Fatalf("常规页第 2 批缺少预期文案 %q", want)
		}
	}

	// 常规页只留摘要；点「管理」在弹窗里看到人话标题与位置，单条撤销后名单清空。
	clickInSettingsPage(t, h, "管理")
	for _, want := range []string{"读取 example", "/tmp/example", " · Plume"} {
		if !h.tester.HasText(want) {
			t.Fatalf("授权管理弹窗缺少 %q", want)
		}
	}
	if err := h.tester.Click("撤销"); err != nil {
		t.Fatalf("点击永久授权撤销失败：%v", err)
	}
	h.settle()
	if len(h.app.RT.Data.AlwaysAllow.List()) != 0 {
		t.Fatalf("撤销后永久授权列表应为空，实际=%+v", h.app.RT.Data.AlwaysAllow.List())
	}
	if !h.tester.HasText("已没有记住的授权") {
		t.Fatal("撤销最后一条后弹窗应提示已没有记住的授权")
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestSettingsGeneralPermissionDirectSetAndGlobalBypassConfirm(t *testing.T) {
	h := newSettingsHarness(t)
	var applied []agent.PermissionMode
	h.app.dialogHost.SetDefaultPermission = func(mode agent.PermissionMode) {
		applied = append(applied, mode)
		h.app.Prefs.SetPermissionMode(string(mode))
	}
	h.app.Prefs.SetPermissionMode(string(agent.PermissionAuto))
	h.app.Settings.SetOpen(true)
	h.app.Settings.SetSection(statenav.SecGeneral)
	h.settle()

	// 1. 切到「请求批准」直连 SetDefaultPermission，不弹全局确认框。
	clickInSettingsPage(t, h, "请求批准")
	if len(applied) != 1 || applied[0] != agent.PermissionAsk {
		t.Fatalf("点击请求批准应直连 SetDefaultPermission(ask)，got=%v", applied)
	}
	if h.app.MainWindow().Confirms.PeekBypass() != nil {
		t.Fatalf("切到请求批准不应打开 Bypass 确认框：%#v", h.app.MainWindow().Confirms.PeekBypass())
	}

	// 2. 切到「完全访问」必须打开全局 Bypass 确认框且不得提前调用 SetDefaultPermission(bypass)。
	clickInSettingsPage(t, h, "完全访问")
	cf := h.app.MainWindow().Confirms.PeekBypass()
	if cf == nil || !cf.IsGlobal {
		t.Fatalf("点击完全访问应打开全局 Bypass 确认框 (IsGlobal=true)，got=%#v", cf)
	}
	if len(applied) != 1 || h.app.Prefs.ResolvedPermissionMode() != agent.PermissionAsk {
		t.Fatalf("全局确认框未确认前绝不得提前应用 bypass：applied=%v pref=%q", applied, h.app.Prefs.PermissionMode())
	}
	assertCleanDialogTestSignals(t, h.tester)
}
