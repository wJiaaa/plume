// engine_lock_test.go 验证已有会话的外部执行引擎锁定判定、菜单过滤/提示与写入拦截。
package modelmenu

import (
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func newEngineLockTestApp() *state.App {
	a := &state.App{
		Models: []state.ComposerModel{
			{Id: "magpie/claude-sonnet", ProviderID: "magpie", Provider: "Magpie", ModelID: "claude-sonnet", Name: "Claude Sonnet"},
			{Id: "magpie/gpt-5", ProviderID: "magpie", Provider: "Magpie", ModelID: "gpt-5", Name: "GPT-5"},
			{Id: "eng-com-plumeai-acp-antigravity/gemini-4", ProviderID: "eng-com-plumeai-acp-antigravity", Provider: "Antigravity (ACP)", ModelID: "gemini-4", Name: "Gemini 4", Route: llm.ProviderRoutePluginEngine, ManagedBy: "com.plumeai.acp"},
			{Id: "eng-com-plumeai-acp-antigravity/claude-opus", ProviderID: "eng-com-plumeai-acp-antigravity", Provider: "Antigravity (ACP)", ModelID: "claude-opus", Name: "Claude Opus", Route: llm.ProviderRoutePluginEngine, ManagedBy: "com.plumeai.acp"},
			{Id: "eng-com-plumeai-codex-codex/gpt-5-codex", ProviderID: "eng-com-plumeai-codex-codex", Provider: "Codex CLI", ModelID: "gpt-5-codex", Name: "GPT-5 Codex", Route: llm.ProviderRoutePluginEngine, ManagedBy: "com.plumeai.codex"},
			{Id: "eng-com-plumeai-codex-codex/gpt-5-codex-mini", ProviderID: "eng-com-plumeai-codex-codex", Provider: "Codex CLI", ModelID: "gpt-5-codex-mini", Name: "GPT-5 Codex Mini", Route: llm.ProviderRoutePluginEngine, ManagedBy: "com.plumeai.codex"},
		},
		Gateway: magpie.Gateway{DefaultModel: "claude-sonnet"},
	}
	a.EnsurePanes()
	return a
}

func TestEmptySessionAllowsAnyEngineOrNativeSwitch(t *testing.T) {
	a := newEngineLockTestApp()
	a.Sessions = []session.Summary{{ID: "s-empty", Model: "magpie/claude-sonnet", MessageCount: 0}}
	a.CurrentID = "s-empty"
	a.Composer.Panes.Primary.SessionID = "s-empty"
	a.ModelIdx = 0

	// 空会话可自由切到 Antigravity，再切到 Codex，再切回原生 API。
	ChooseModel(a, nil, 2)
	if got, _ := ModelForSession(a, nil, "s-empty"); got.Id != a.Models[2].Id {
		t.Fatalf("空会话应允许切到 Antigravity，got=%q", got.Id)
	}
	ChooseModel(a, nil, 4)
	if got, _ := ModelForSession(a, nil, "s-empty"); got.Id != a.Models[4].Id {
		t.Fatalf("空会话应允许切到 Codex，got=%q", got.Id)
	}
	ChooseModel(a, nil, 1)
	if got, _ := ModelForSession(a, nil, "s-empty"); got.Id != a.Models[1].Id {
		t.Fatalf("空会话应允许切回原生模型，got=%q", got.Id)
	}
}

func TestStartedPluginEngineSessionLocksToSameEngineOnly(t *testing.T) {
	a := newEngineLockTestApp()
	a.Sessions = []session.Summary{
		{ID: "s-agy", Model: a.Models[2].Id, MessageCount: 2},
		{ID: "s-codex", Model: a.Models[4].Id, MessageCount: 1},
	}
	a.CurrentID = "s-agy"
	a.Composer.Panes.Primary.SessionID = "s-agy"
	a.ModelIdx = 2

	// 1. 允许同一引擎内切换（Antigravity Gemini 4 -> Antigravity Claude Opus）。
	ChooseModel(a, nil, 3)
	if got, _ := ModelForSession(a, nil, "s-agy"); got.Id != a.Models[3].Id {
		t.Fatalf("同引擎内切换模型应成功，got=%q want=%q", got.Id, a.Models[3].Id)
	}

	// 2. 禁止切到另一个外部引擎（Codex）或原生模型（Magpie）。
	ChooseModel(a, nil, 4)
	ChooseModel(a, nil, 0)
	if got, _ := ModelForSession(a, nil, "s-agy"); got.Id != a.Models[3].Id || a.ModelIdx != 3 {
		t.Fatalf("已有外部引擎会话不应允许跨引擎或切回原生模型，got=%q ModelIdx=%d", got.Id, a.ModelIdx)
	}

	// 3. ConfirmModelSwitchAndResend 也必须拦截跨引擎切换。
	a.Overlays.ModelSwitchConfirm = &state.ModelSwitchConfirmState{
		SessionID: "s-agy",
		ModelID:   a.Models[4].Id,
		ModelIdx:  4,
	}
	ConfirmModelSwitchAndResend(a, nil)
	if got, _ := ModelForSession(a, nil, "s-agy"); got.Id != a.Models[3].Id {
		t.Fatalf("确认重发路径也必须拦截跨引擎切换，got=%q", got.Id)
	}

	// 4. 菜单过滤仅保留 Antigravity 模型、收藏和对应提示文案。
	v := &view{App: a}
	cache := v.ensureModelMenuCache()
	lock := v.sessionEngineLockFor("s-agy")
	starred := []string{a.Models[0].Id, a.Models[2].Id, a.Models[4].Id}
	scope := v.scopeModelMenuForLock(cache, lock, starred)
	if !lock.Locked || !lock.IsPlugin || lock.ProviderName != "Antigravity (ACP)" {
		t.Fatalf("unexpected lock: %+v", lock)
	}
	if scope.allowedCount != 2 || scope.hiddenCount != 4 || len(scope.groups) != 1 {
		t.Fatalf("菜单应仅保留 2 个 Antigravity 模型并隐藏其余 4 个，got=%+v", scope)
	}
	if len(scope.allFavs) != 1 || scope.allFavs[0] != 2 {
		t.Fatalf("收藏区应仅保留同引擎模型，got=%v", scope.allFavs)
	}
	if notice := modelMenuLockNotice(locales.In("zh-Hans"), lock, scope.hiddenCount); notice == "" {
		t.Fatal("外部引擎锁定应返回底部提示文案")
	}

	// 5. 切到另一会话 s-codex，其自身应独立锁定在 Codex CLI 引擎内。
	a.CurrentID = "s-codex"
	a.Composer.Panes.Primary.SessionID = "s-codex"
	SyncSessionModelAndEffortOnSwitch(a, nil)
	ChooseModel(a, nil, 5)
	if got, _ := ModelForSession(a, nil, "s-codex"); got.Id != a.Models[5].Id {
		t.Fatalf("Codex 会话同引擎切模型应成功，got=%q", got.Id)
	}
	ChooseModel(a, nil, 2)
	if got, _ := ModelForSession(a, nil, "s-codex"); got.Id != a.Models[5].Id {
		t.Fatalf("Codex 会话不应切到 Antigravity，got=%q", got.Id)
	}
}

func TestStartedNativeSessionAllowsNativeSwitchButBlocksExternalEngines(t *testing.T) {
	a := newEngineLockTestApp()
	a.Sessions = []session.Summary{{ID: "s-native", Model: a.Models[0].Id, MessageCount: 3}}
	a.CurrentID = "s-native"
	a.Composer.Panes.Primary.SessionID = "s-native"
	a.ModelIdx = 0

	// 原生模型之间照常自由切换。
	ChooseModel(a, nil, 1)
	if got, _ := ModelForSession(a, nil, "s-native"); got.Id != a.Models[1].Id {
		t.Fatalf("已有原生会话应允许切到另一原生模型，got=%q", got.Id)
	}

	// 禁止中途切入外部引擎（Antigravity / Codex）。
	ChooseModel(a, nil, 2)
	ChooseModel(a, nil, 4)
	if got, _ := ModelForSession(a, nil, "s-native"); got.Id != a.Models[1].Id || a.ModelIdx != 1 {
		t.Fatalf("已有原生会话不应允许切入外部引擎，got=%q ModelIdx=%d", got.Id, a.ModelIdx)
	}

	// 菜单过滤应仅留 2 个原生模型并隐藏 4 个外部引擎模型，同时生成底部提示文案。
	v := &view{App: a}
	cache := v.ensureModelMenuCache()
	lock := v.sessionEngineLockFor("s-native")
	scope := v.scopeModelMenuForLock(cache, lock, nil)
	if !lock.Locked || lock.IsPlugin {
		t.Fatalf("unexpected native lock: %+v", lock)
	}
	if scope.allowedCount != 2 || scope.hiddenCount != 4 {
		t.Fatalf("原生会话应保留 2 个原生模型并隐藏 4 个外部引擎模型，got=%+v", scope)
	}
	if notice := modelMenuLockNotice(locales.In("zh-Hans"), lock, scope.hiddenCount); notice == "" {
		t.Fatal("原生会话隐藏外部引擎时应返回底部提示文案")
	}
	if notice := modelMenuLockNotice(locales.In("zh-Hans"), lock, 0); notice != "" {
		t.Fatalf("无外部引擎被隐藏时不应展示冗余提示，got=%q", notice)
	}
}

func TestStartedSessionWithUninstalledEngineDoesNotDeadlock(t *testing.T) {
	a := newEngineLockTestApp()
	a.Sessions = []session.Summary{{ID: "s-orphan", Model: "eng-removed-plugin/m1", MessageCount: 2}}
	a.CurrentID = "s-orphan"
	a.Composer.Panes.Primary.SessionID = "s-orphan"
	a.ModelIdx = 0

	// 原绑定模型已不存在，不应按回退默认模型锁定，仍可切到任意可用模型（含其他引擎）。
	ChooseModel(a, nil, 4)
	if got, _ := ModelForSession(a, nil, "s-orphan"); got.Id != a.Models[4].Id {
		t.Fatalf("原引擎卸载后应允许切到可用模型，got=%q", got.Id)
	}
}
