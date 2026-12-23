// speed_footer_test.go 验证模型弹层底部独立速度行的能力门控显隐、切换记忆、跨模型隔离与会话持久化契约。
package modelmenu

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestModelMenuSpeedFooterAndSessionPersistence(t *testing.T) {
	var savedChanges []session.ModelChange
	a := &state.App{
		Models: []state.ComposerModel{
			{
				Id:               "openai/gpt-5.4",
				ProviderID:       "openai",
				Provider:         "OpenAI",
				ModelID:          "gpt-5.4",
				Name:             "GPT-5.4",
				SupportsThinking: true,
				ThinkingOptions: []llm.ThinkingOption{
					{ID: llm.ThinkingLow},
					{ID: llm.ThinkingHigh, IsDefault: true},
				},
				SupportsFastMode: true,
			},
			{
				Id:               "anthropic/claude-sonnet-4-6",
				ProviderID:       "anthropic",
				Provider:         "Anthropic",
				ModelID:          "claude-sonnet-4-6",
				Name:             "Claude Sonnet 4.6",
				SupportsThinking: true,
				ThinkingOptions: []llm.ThinkingOption{
					{ID: llm.ThinkingLow},
					{ID: llm.ThinkingHigh, IsDefault: true},
				},
				SupportsFastMode: false,
			},
			{
				Id:               "openai/gpt-4.1",
				ProviderID:       "openai",
				Provider:         "OpenAI",
				ModelID:          "gpt-4.1",
				Name:             "GPT-4.1",
				SupportsThinking: false,
				SupportsFastMode: true,
			},
		},
		ModelIdx:  0,
		CurrentID: "sess-1",
		Sessions: []session.Summary{
			{ID: "sess-1", Model: "openai/gpt-5.4"},
		},
	}
	a.Prefs.ReduceMotion = "on"
	cp := a.EnsurePanes().Primary
	cp.SessionID = "sess-1"
	ps := a.ActivePaneScope()
	h := &Host{
		SaveSelection: func(id string, change session.ModelChange) bool {
			savedChanges = append(savedChanges, change)
			a.PatchSessionSummary(id, change.Apply)
			return true
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Justify(s.End)).Children(func() {
			BuildModelTriggerFor(a, h, false, cp)
		})
		BuildModelMenuFor(a, h, a.MainWindow(), ps)
	}, 640, 480)
	defer tt.Close()

	// 1. 支持 Fast 的模型打开菜单后展示底部独立速度行（标准 / 快速），默认未开启。
	tt.Frame()
	if PaneFastModeActive(a, h, cp) {
		t.Fatal("初始应为标准速度，不应激活快速模式")
	}
	if err := tt.Click("GPT-5.4"); err != nil {
		t.Fatalf("打开模型菜单失败：%v", err)
	}
	tt.Frame()
	for _, want := range []string{"速度", "标准", "快速"} {
		if !slices.Contains(tt.Texts(), want) {
			t.Fatalf("支持 Fast 的模型底栏缺少 %q，texts=%q", want, tt.Texts())
		}
	}

	// 2. 点击「快速」后持久化 priority，菜单保持打开且激活闪电态。
	if err := tt.Click("快速"); err != nil {
		t.Fatalf("点击「快速」失败：%v", err)
	}
	tt.Frame()
	if !ps.ModelMenu.Open {
		t.Fatal("切换速度档位不应关闭模型菜单")
	}
	if !PaneFastModeActive(a, h, cp) {
		t.Fatal("点击「快速」后应激活快速模式")
	}
	if got := a.Sessions[0].ServiceTier; got != string(llm.ServiceTierPriority) {
		t.Fatalf("会话摘要 ServiceTier = %q, want %q", got, llm.ServiceTierPriority)
	}
	if len(savedChanges) != 1 || !savedChanges[0].UpdateServiceTier || savedChanges[0].ServiceTier != "priority" {
		t.Fatalf("保存的速度变更不符预期：%+v", savedChanges)
	}

	// 3. 切到不支持 Fast 的 Claude 模型：底栏速度行自动隐藏且触发器快速态关闭，但不清空会话原记录。
	ChooseModelForPane(a, h, cp, 1)
	ps.ModelMenu.Open = true
	ps.SyncModelMenuSignals()
	tt.Frame()
	if slices.Contains(tt.Texts(), "速度") {
		t.Fatalf("不支持 Fast 的模型不应渲染速度底栏，texts=%q", tt.Texts())
	}
	if PaneFastModeActive(a, h, cp) {
		t.Fatal("不支持 Fast 的模型不应处于快速激活态")
	}

	// 4. 切到无推理滑杆但支持 Fast 的 GPT-4.1：速度行仍独立展示且自动恢复快速激活态。
	ChooseModelForPane(a, h, cp, 2)
	ps.ModelMenu.Open = true
	ps.SyncModelMenuSignals()
	tt.Frame()
	if !slices.Contains(tt.Texts(), "速度") {
		t.Fatalf("无思考滑杆但支持 Fast 的模型应独立展示速度行，texts=%q", tt.Texts())
	}
	if !PaneFastModeActive(a, h, cp) {
		t.Fatal("切回支持 Fast 的模型后应恢复会话快速激活态")
	}

	// 5. 点击「标准」显式切回标准，清空会话 ServiceTier 与最近选择缓存。
	if err := tt.Click("标准"); err != nil {
		t.Fatalf("点击「标准」失败：%v", err)
	}
	tt.Frame()
	if PaneFastModeActive(a, h, cp) {
		t.Fatal("切回标准后不应再处于快速激活态")
	}
	if got := a.Sessions[0].ServiceTier; got != "" {
		t.Fatalf("切回标准后会话 ServiceTier 应清空，got=%q", got)
	}
	if a.Composer.LastChosenServiceTier != "" {
		t.Fatalf("切回标准后 LastChosenServiceTier 应清空，got=%q", a.Composer.LastChosenServiceTier)
	}
	assertModelMenuReactiveClean(t, tt)
}
