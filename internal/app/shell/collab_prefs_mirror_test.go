// collab_prefs_mirror_test.go 验证原生协作与工作树偏好通过 state.RuntimeConfig 单一真源无锁并发读取、
// SetOffersEnabled 经 PostUI 回流主线程落盘，以及设置页直接改写侧聊默认模型后后台立即可见。
package shell

import (
	"context"
	"slices"
	"sync"
	"testing"

	setworktree "plume/internal/app/settings/dialog/worktree"
	collabsessions "plume/internal/app/shell/turnctl/collab/sessions"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	"plume/internal/app/state"
	"plume/internal/core/agent/delivery/subagent"
)

func TestCollabRuntimeConfigConcurrentBackgroundReadsAndPostUI(t *testing.T) {
	h := newHarness(t)
	h.settle()

	var wg sync.WaitGroup
	stopCh := make(chan struct{})

	// 后台持续并发读取模块开关、开新会话偏好与工作树可用态，并在有限次数内从后台触发 SetOffersEnabled。
	for i := range 4 {
		workerID := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			toggles := 0
			for {
				select {
				case <-stopCh:
					return
				default:
				}
				_ = h.app.nativeCollab.IsModuleEnabled(collabsessions.ModuleID)
				_ = h.app.nativeCollab.IsModuleEnabled(collabspawnsession.ModuleID)
				_ = h.app.nativeCollab.IsModuleEnabled(collabsidechat.ModuleID)
				_ = h.app.nativeCollab.IsModuleEnabled(subagent.ModuleID)
				_ = h.app.nativeCollab.SpawnModule().OffersEnabled()
				cfg := h.app.RT.Config()
				_ = cfg.IsPluginEnabled(setworktree.PluginID, true)
				_ = cfg.SideChatDefaultModel()
				_ = cfg.SpawnDismissedProposalIDs()
				if workerID == 0 && toggles < 16 {
					toggles++
					h.app.nativeCollab.SpawnModule().SetOffersEnabled(toggles%2 == 0)
				}
			}
		}()
	}

	// 主线程同时刷新 UI 帧、切换原生模块/工作树开关并保存偏好，制造高密度竞争窗口。
	for round := range 8 {
		enabled := round%2 == 0
		if err := h.app.nativeCollab.SetModuleEnabled(collabsidechat.ModuleID, enabled); err != nil {
			t.Fatalf("setNativeCollabModuleEnabled failed: %v", err)
		}
		if err := h.app.actions.SetPluginEnabled(setworktree.PluginID, enabled); err != nil {
			t.Fatalf("toggle worktree failed: %v", err)
		}
		h.app.Prefs.SetSideChatDefaultModel("openai/gpt-5")
		h.app.SavePreferences()
		h.drainUpdates()
		h.tester.Frame()
	}

	close(stopCh)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		wg.Wait()
	}()
	for {
		h.drainUpdates()
		select {
		case <-doneCh:
			goto drained
		default:
		}
	}
drained:
	h.drainUpdates()

	// 最终收敛校验：后台关闭 Offers 后立即无锁可见，经 PostUI 回到主线程同步 Prefs 与 RuntimeConfig。
	if err := h.app.nativeCollab.SetModuleEnabled(collabsidechat.ModuleID, true); err != nil {
		t.Fatalf("re-enable side-chat failed: %v", err)
	}
	if err := h.app.actions.SetPluginEnabled(setworktree.PluginID, false); err != nil {
		t.Fatalf("disable worktree failed: %v", err)
	}
	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		h.app.nativeCollab.SpawnModule().SetOffersEnabled(false)
	}()
	<-bgDone
	if h.app.nativeCollab.SpawnModule().OffersEnabled() {
		t.Fatal("后台调用 SetOffersEnabled(false) 后 OffersEnabled 应立即可见 false")
	}
	h.drainUpdates()
	if h.app.Prefs.SpawnOffersEnabled() || h.app.RT.Config().IsSpawnOffersEnabled() {
		t.Fatal("SetOffersEnabled(false) 经 PostUI 回流主线程后应同步写入 Prefs 与 RuntimeConfig")
	}
	if h.app.RT.Config().IsPluginEnabled(setworktree.PluginID, true) {
		t.Fatal("停用 worktree 后 RuntimeConfig.IsPluginEnabled 应为 false")
	}
	if got := h.app.RT.Config().SideChatDefaultModel(); got != "openai/gpt-5" {
		t.Fatalf("侧聊默认模型快照不符: got=%q", got)
	}
	if err := h.app.actions.SetPluginEnabled(setworktree.PluginID, true); err != nil {
		t.Fatalf("re-enable worktree failed: %v", err)
	}
	if !h.app.RT.Config().IsPluginEnabled(setworktree.PluginID, true) {
		t.Fatal("重新启用 worktree 后 RuntimeConfig.IsPluginEnabled 应为 true")
	}
}

func TestCollabRuntimeConfigSyncsSideChatModelDismissedCopyAndDisableParity(t *testing.T) {
	// 零值 RuntimeConfig 默认开启 SpawnOffersEnabled。
	var zeroCfg state.RuntimeConfig
	if !zeroCfg.IsSpawnOffersEnabled() {
		t.Fatal("零值 RuntimeConfig.IsSpawnOffersEnabled 应默认返回 true")
	}

	h := newHarness(t)
	h.settle()

	// 模拟设置页经 state.App 直接改写侧聊默认模型与已忽略建议卡并调用 SavePreferences。
	h.app.App.Prefs.SetSideChatDefaultModel("  anthropic/claude-haiku-4-5  ")
	h.app.App.Prefs.SetSpawnDismissedProposalIDs([]string{"prop-a", "prop-b"})
	h.app.App.SavePreferences()

	cfg := h.app.RT.Config()
	if got := cfg.SideChatDefaultModel(); got != "anthropic/claude-haiku-4-5" {
		t.Fatalf("state.App.SavePreferences 应同步发布 SideChatDefaultModel: got=%q", got)
	}
	dismissed := cfg.SpawnDismissedProposalIDs()
	if !slices.Equal(dismissed, []string{"prop-a", "prop-b"}) {
		t.Fatalf("SpawnDismissedProposalIDs 不符: got=%v", dismissed)
	}
	// 篡改返回切片不得污染 RuntimeConfig 内部快照。
	dismissed[0] = "mutated"
	if got := h.app.RT.Config().SpawnDismissedProposalIDs(); !slices.Equal(got, []string{"prop-a", "prop-b"}) {
		t.Fatalf("SpawnDismissedProposalIDs 必须返回独立副本防止外部篡改: got=%v", got)
	}

	// 验证侧聊模块停用时 collab.IsModuleDisabled 与 isNativeCollabModuleEnabled 保持一致。
	if err := h.app.nativeCollab.SetModuleEnabled(collabsidechat.ModuleID, false); err != nil {
		t.Fatalf("disable side-chat failed: %v", err)
	}
	if !h.app.nativeCollab.IsModuleDisabled(collabsidechat.ModuleID) || h.app.nativeCollab.IsModuleEnabled(collabsidechat.ModuleID) {
		t.Fatal("停用侧聊模块后 IsModuleDisabled 与 isNativeCollabModuleEnabled 必须保持一致")
	}
	if _, err := h.app.nativeCollab.SideChatModule().CreateSideChatSession(context.Background(), "parent-1", ""); err == nil {
		t.Fatal("侧聊模块停用后 CreateSideChatSession 必须被拒绝")
	}
}
