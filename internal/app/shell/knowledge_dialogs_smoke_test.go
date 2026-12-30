// knowledge_dialogs_smoke_test.go 在完整主壳里走通环境卡片「规范」「记忆」入口、弹窗读写、模态门控与设置跳转。
package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	appearancehost "plume/internal/app/shell/hosts/appearance"
	envview "plume/internal/app/state/environment"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent/prompt"
	corememory "plume/internal/core/commands/memory"
)

func (h *harness) mustClick(t *testing.T, label string) {
	t.Helper()
	if err := h.tester.Click(label); err != nil {
		t.Fatalf("点击 %q 失败：%v，画面=%q", label, err, h.tester.Texts())
	}
	h.settle()
}

// waitFrames 边推进画面边等待：弹窗的读盘结果要到下一帧才回到界面，applyUntil 等待时不推进画面，机器一忙就等不到。
func (h *harness) waitFrames(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !done(); {
		if time.Now().After(deadline) {
			t.Fatalf("等不到%s，画面=%q", what, h.tester.Texts())
		}
		time.Sleep(5 * time.Millisecond)
		h.tester.Frame()
	}
	h.settle()
}

func TestKnowledgeDialogsFromEnvironmentCard(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_KNOWLEDGE_SHELL_DIR"))
	h := newHarness(t)
	h.tester.Resize(1280, 760)
	h.app.Prefs.SetAutoTitle(prefs.BoolPtr(false))
	h.app.Prefs.SetReduceMotion("on")
	h.app.SetSidebarOpen(false)
	h.app.Prefs.SetEnvironmentCard(&envview.Prefs{Open: true})
	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
	h.notifyAll()
	snap := func(name string) {
		if outDir != "" {
			saveOverview015PNG(t, outDir, name+".png", h.tester.Image())
		}
	}

	cwd := initEnvTestRepo(t, "main")
	rules := filepath.Join(cwd, "AGENTS.md")
	if err := os.WriteFile(rules, []byte("# 约定\n- 先跑测试\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := h.app.RT.Ext.ExtBundle.Memory
	if _, err := store.Learn(corememory.LearnInput{ProjectCWD: cwd, Entry: "发布前先跑冒烟测试"}); err != nil {
		t.Fatal(err)
	}
	seedEnvProjectSession(t, h, "规范与记忆", cwd, true)
	h.settle()
	for _, want := range []string{"添加项目脚本", "规范", "记忆"} {
		if !h.tester.HasExactText(want) {
			t.Fatalf("环境卡片缺少 %q，画面=%q", want, h.tester.Texts())
		}
	}
	snap("shell-env-card")

	h.mustClick(t, "规范")
	h.waitFrames(t, "规范载入", func() bool { return h.tester.HasText("先跑测试") })
	if !h.app.hasModalBackdropOpen() {
		t.Fatal("规范弹窗打开时应计入主窗口模态")
	}
	h.settle()
	snap("shell-rules")
	h.mustClick(t, "仅自己")
	if err := h.tester.Focus("希望 Plume 在这个项目里怎么配合你？"); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("先说结论")
	h.settle()
	h.mustClick(t, "保存")
	h.waitFrames(t, "个人规范保存", func() bool {
		pi, ok := prompt.LoadPersonalProjectInstruction(h.app.RT.Data.DataDir, cwd)
		return ok && pi.Content == "先说结论"
	})
	h.settle()
	h.app.Prefs.SetPersonalization(&prefs.PersonalizationPrefs{CustomInstructions: "## 回答方式\n- **先说结论**，再给理由\n- 命令用 `代码` 标出来\n"})
	h.mustClick(t, "所有项目通用的规范")
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != statenav.SecPersonalization {
		t.Fatalf("应打开设置的个性化页：open=%v section=%s", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection)
	}
	snap("shell-settings-rules")
	h.mustClick(t, "预览")
	if h.tester.HasText("**先说结论**") || !h.tester.HasText("先说结论") {
		t.Fatalf("设置页的通用规范也应能切到预览，画面=%q", h.tester.Texts())
	}
	snap("shell-settings-rules-preview")
	h.app.CloseSettings()
	h.notifyAll()
	h.tester.Advance(600 * time.Millisecond)
	h.settle()
	if h.app.hasModalBackdropOpen() {
		t.Fatal("弹窗和设置都关闭后不应再有模态")
	}

	h.mustClick(t, "记忆")
	h.waitFrames(t, "记忆载入", func() bool { return h.tester.HasText("发布前先跑冒烟测试") })
	h.settle()
	snap("shell-memory")
	h.mustClick(t, "去设置更改")
	if !h.app.Settings.SettingsOpen || h.app.Settings.SettingsSection != statenav.SecMemory {
		t.Fatalf("应打开设置的记忆页：open=%v section=%s", h.app.Settings.SettingsOpen, h.app.Settings.SettingsSection)
	}
	snap("shell-settings-memory")
	h.mustClick(t, "开关：自动记忆")
	if cfg, err := store.Settings(); err != nil || cfg.UserEnabled || cfg.ProjectEnabled {
		t.Fatalf("关闭自动记忆应写入存储：%+v err=%v", cfg, err)
	}
	h.app.CloseSettings()
	h.notifyAll()
	h.tester.Advance(600 * time.Millisecond)
	h.settle()
	h.mustClick(t, "记忆")
	h.waitFrames(t, "记忆弹窗显示已关闭", func() bool {
		return h.tester.HasText("自动记忆已关闭。") && h.tester.HasText("发布前先跑冒烟测试")
	})
}

func TestKnowledgeRulesWithoutProjectEditGlobalInstructions(t *testing.T) {
	h := newHarness(t)
	h.tester.Resize(1280, 760)
	h.app.Prefs.SetReduceMotion("on")
	h.app.SetSidebarOpen(false)
	h.app.Prefs.SetEnvironmentCard(&envview.Prefs{Open: true})
	h.notifyAll()
	seedEnvProjectSession(t, h, "没有项目", t.TempDir(), false)
	h.settle()
	if !h.tester.HasExactText("规范") || !h.tester.HasExactText("记忆") {
		t.Fatalf("没有项目的对话也应提供「规范」和「记忆」，画面=%q", h.tester.Texts())
	}
	h.mustClick(t, "规范")
	if h.tester.HasText("项目成员共用") {
		t.Fatalf("没有项目时不应出现项目规范，画面=%q", h.tester.Texts())
	}
	if err := h.tester.Focus("希望 Plume 怎么配合你？"); err != nil {
		t.Fatal(err)
	}
	h.tester.Type("先说结论")
	h.settle()
	h.mustClick(t, "保存")
	if got, _ := h.app.Prefs.ResolvedPersonalization(); got != "先说结论" {
		t.Fatalf("应写入所有项目通用的规范：%q", got)
	}
}
