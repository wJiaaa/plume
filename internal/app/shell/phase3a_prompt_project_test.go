// phase3a_prompt_project_test.go 端到端验证 P3-01（个性化设置/预设继承/合成消息隐藏）与 P3-02（7 类项目配置覆写、告警去重与焦点刷新）。
package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
)

func TestPhase3AProjectConfigFullOverridesAndNoticeDedup(t *testing.T) {
	h := newHarness(t)
	projDir := t.TempDir()
	plumeDir := filepath.Join(projDir, ".plume")
	if err := os.MkdirAll(plumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(plumeDir, "config.json")
	cfgJSON := `{
  "defaultModel": "p/proj-model",
  "favoriteModels": ["p/proj-model"],
  "imageModel": "p/img-proj",
  "thinking": "high",
  "permissionMode": "ask",
  "personalization": {
    "customInstructions": "Use strict Go style",
    "tone": "concise"
  },
  "retryPolicy": {
    "network": { "retries": 2, "intervalMs": 2000 }
  },
  "apiKey": "secret-should-be-refused",
  "alwaysAllow": ["bash"]
}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	h.app.Models = []state.ComposerModel{
		{Id: "p/global-model", ProviderID: "p", ModelID: "global-model", Name: "Global"},
		{Id: "p/proj-model", ProviderID: "p", ModelID: "proj-model", Name: "Proj"},
	}
	h.app.Prefs.Model = "p/global-model"
	h.app.Prefs.ThinkingEffort = "low"
	h.app.Prefs.PermissionMode = string(agent.PermissionFull)
	h.app.Prefs.Personalization = &state.PersonalizationPrefs{
		CustomInstructions: "Global rule",
		Tone:               "friendly",
	}

	proj := sidebarproj.AddProjectPath(&h.app.App, projDir)
	if proj == nil {
		t.Fatal("添加项目目录失败")
	}
	h.app.Prefs.SelectedProjectID = proj.ID

	// 1. 首次刷新项目配置：应触发 refused + loosened 两条 warning Toast，且重复刷新同一配置不再重复弹 Toast。
	h.app.PendingToasts = nil
	h.app.AgentRuntime.ProjectNoticeSigs = nil
	var captured []string
	collectToasts := func() {
		for _, toast := range h.app.PendingToasts {
			if toast.Type == "warning" {
				captured = append(captured, toast.Title)
			}
		}
		h.app.PendingToasts = nil
	}
	sidebarproj.RefreshProjectConfigFor(&h.app.App, projDir)
	h.applyUntil("首次加载项目配置", func() bool {
		collectToasts()
		return h.app.ProjectCfgLoaded && h.app.ProjectCfgCWD == projDir
	})
	collectToasts()
	firstToastCount := len(captured)
	if firstToastCount < 2 {
		t.Fatalf("首进带 refused+loosened 的项目配置应弹出告警 Toast，got=%d (%+v)", firstToastCount, captured)
	}

	sidebarproj.RefreshProjectConfigFor(&h.app.App, projDir)
	h.applyUntil("重复刷新项目配置", func() bool {
		collectToasts()
		return h.app.ProjectCfgLoaded
	})
	collectToasts()
	if len(captured) != firstToastCount {
		t.Fatalf("相同项目配置告警重复刷新不应刷屏：want=%d got=%d (%+v)", firstToastCount, len(captured), captured)
	}

	// 2. 验证 7 类覆写：模型、思考深度、权限收紧、个性化深合并、重试策略。
	if gotModel, ok := chatmodelmenu.ModelForSession(&h.app.App, ""); !ok || gotModel.Id != "p/proj-model" {
		t.Fatalf("空白会话应采用项目 defaultModel=p/proj-model，got=%+v ok=%v", gotModel, ok)
	}
	if gotEffort := chatmodelmenu.ThinkingEffortForSession(&h.app.App, ""); gotEffort != llm.ThinkingHigh {
		t.Fatalf("空白会话应采用项目 thinking=high，got=%q", gotEffort)
	}
	effPerm, promptCfg, retrySrc := h.app.resolveTurnProjectConfig(
		"sess-1", "", projDir, "Proj", h.app.GlobalProjectSnapshot(), agent.PermissionFull,
	)
	if effPerm != agent.PermissionAsk {
		t.Fatalf("项目配置 permissionMode=ask 应收紧全局 full 权限，got=%q", effPerm)
	}
	if promptCfg.Tone != prompt.ToneConcise || promptCfg.CustomInstructions != "Use strict Go style" {
		t.Fatalf("项目 personalization 覆写未生效：got=%+v", promptCfg)
	}
	rp := retrySrc()
	if rp.Network.Retries == nil || *rp.Network.Retries != 2 || rp.Network.IntervalMs != 2000 {
		t.Fatalf("项目 retryPolicy.network 覆写未生效：got=%+v", rp.Network)
	}

	// 3. 修复配置消除告警，再重新破坏配置：窗口重获焦点刷新后应再次提醒。
	if err := os.WriteFile(cfgPath, []byte(`{"thinking":"medium"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.onMainWindowFocused()
	h.applyUntil("修好配置后清除告警", func() bool {
		collectToasts()
		return h.app.ProjectCfgLoaded && len(h.app.ProjectCfg.Refused) == 0 && len(h.app.ProjectCfg.Loosened) == 0
	})
	if err := os.WriteFile(cfgPath, []byte(`{"apiKey":"again"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.onMainWindowFocused()
	h.applyUntil("再次破坏配置后重新告警", func() bool {
		collectToasts()
		return h.app.ProjectCfgLoaded && len(h.app.ProjectCfg.Refused) == 1
	})
	collectToasts()
	if len(captured) <= firstToastCount {
		t.Fatalf("项目配置修好后再出现敏感键应重新弹出告警 Toast，got=%d (%+v)", len(captured), captured)
	}

	// 4. 确认 EffectiveProjectConfigFor 返回包含数组整体替换标识的结构。
	if err := os.WriteFile(cfgPath, []byte(`{"favoriteModels":["p/proj-model"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := project.LoadProjectConfigWithGlobal(projDir, h.app.GlobalProjectSnapshot())
	if !cfg.Effective.HasFavoriteModels || len(cfg.Overrides) == 0 || cfg.Overrides[0].Kind != "array" {
		t.Fatalf("favoriteModels 应标记为 array 整体替换：got=%+v", cfg)
	}
}

func TestPhase3AShowSessionSkipsSyntheticMessages(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	s, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "正常用户提问"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, s.ID, llm.Message{
		Role:      llm.RoleUser,
		Synthetic: true,
		MidTurn:   true,
		Content:   []llm.Content{{Type: "text", Text: "内部续写指令不应展示"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Append(ctx, s.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "模型正式回复"}},
	}); err != nil {
		t.Fatal(err)
	}

	h.app.showSession(s.ID)
	h.applyUntil("等待会话加载完成", func() bool {
		v := h.app.Views[s.ID]
		return v != nil && !v.Loading
	})
	v := h.app.Views[s.ID]
	if len(v.Messages) != 2 {
		t.Fatalf("Synthetic 内部消息应被 showSession 隐藏，期望 2 条展示消息，got=%d", len(v.Messages))
	}
	for _, msg := range v.Messages {
		if strings.Contains(msg.Text, "内部续写指令") {
			t.Fatalf("Synthetic 消息意外泄漏到了会话视图：%q", msg.Text)
		}
	}
}
