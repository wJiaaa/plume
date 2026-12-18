package dialog_test

import (
	"os"
	"path/filepath"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
)

func TestBatch2RetryLegacyMigrationAndSettingsRender(t *testing.T) {
	// 旧偏好在加载边界升级：retryEnabled=false -> 双规则 0 次重试；retryMaxAttempts=4 -> 双规则 4 次。
	pOff := state.DefaultPreferences()
	if upgraded, err := state.UpgradeRawPreferences([]byte(`{"retryEnabled":false}`), &pOff); err != nil || !upgraded {
		t.Fatalf("旧 retryEnabled=false 升级失败：upgraded=%v err=%v", upgraded, err)
	}
	polOff := pOff.ResolvedRetryPolicy()
	if polOff.Network.Retries == nil || *polOff.Network.Retries != 0 || polOff.Upstream.Retries == nil || *polOff.Upstream.Retries != 0 {
		t.Fatalf("旧 retryEnabled=false 应迁移为双规则 0 次，实际=%+v", polOff)
	}
	pFour := state.DefaultPreferences()
	if upgraded, err := state.UpgradeRawPreferences([]byte(`{"retryMaxAttempts":4}`), &pFour); err != nil || !upgraded {
		t.Fatalf("旧 retryMaxAttempts=4 升级失败：upgraded=%v err=%v", upgraded, err)
	}
	polFour := pFour.ResolvedRetryPolicy()
	if polFour.Network.Retries == nil || *polFour.Network.Retries != 4 || polFour.Upstream.Retries == nil || *polFour.Upstream.Retries != 4 {
		t.Fatalf("旧 retryMaxAttempts=4 应迁移为双规则 4 次，实际=%+v", polFour)
	}

	h := newSettingsHarness(t)
	h.app.Settings.SettingsOpen = true
	h.app.Settings.SettingsSection = state.SecGeneral
	h.app.Settings.RetryOpenKind = llm.FailureNetwork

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
	h.app.Projects = []project.Project{proj}
	h.app.Prefs.PermissionMode = string(agent.PermissionAuto)
	h.app.Settings.ProjectLayers.Loaded = false

	h.settle()
	h.applyUntil("加载项目配置覆写提示卡", func() bool {
		return h.app.Settings.ProjectLayers.Loaded && len(h.app.Settings.ProjectLayers.Items) == 1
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
