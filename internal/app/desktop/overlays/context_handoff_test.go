// context_handoff_test.go 验证上下文用量弹层的「整理交接到新会话」按钮展示条件、子会话隐藏及悬停/展开与主题语言切换零违规。
package overlays

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

func TestContextPopoverNearLimitHandoffButton(t *testing.T) {
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "sess-top", Title: "长对话", ProjectID: "proj-1"},
			{ID: "sess-child", Title: "子任务", ParentSessionID: "sess-top"},
		},
	}
	a.Prefs.SetReduceMotion("on")
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	ps.Pane.SessionID = "sess-top"
	ps.SetContextOpen(true)

	usage := statediag.ContextUsageInfo{
		UsedTokens:  86000,
		WindowTotal: 100000,
		Ratio:       0.86,
		Measured:    true,
	}
	var handedOffID string
	h := &Host{
		SessionActionsHost: SessionActionsHost{
			ContextUsageForSession: func(string) (statediag.ContextUsageInfo, bool) { return usage, true },
		},
		SessionMetaHost: SessionMetaHost{
			HandoffToNewSession: func(sid string) { handedOffID = sid },
		},
	}
	palSig := ui.NewSignal(theme.Compute(false, prefs.AccentPresets[0].Color, 0.5))

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:   "ctx-anchor",
				Label: func() string { return "ctx" },
				Ref:   &ps.Pane.ContextBtnHandle,
				ExtraStyle: []s.Attr{
					s.Position(s.Absolute), s.Left(300), s.Top(520), s.Width(80), s.Height(28),
				},
			})
			newView(a, h).buildContextPopoverFor(win, ps)
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	mZH := locales.In("zh-Hans")
	if !tester.HasText(mZH.ContextNearLimit()) {
		t.Fatalf("比例 >= 80%% 时应展示上限提示，texts=%q", tester.Texts())
	}
	if !tester.HasText(mZH.ContextHandoffNewSession()) {
		t.Fatalf("顶层未归档会话应展示「整理交接到新会话」按钮，texts=%q", tester.Texts())
	}
	if err := tester.Click(mZH.ContextHandoffNewSession()); err != nil {
		t.Fatalf("点击交接按钮失败: %v", err)
	}
	tester.Frame()
	if handedOffID != "sess-top" {
		t.Fatalf("期望交接目标 sess-top，got %q", handedOffID)
	}
	if ps.ContextOpen {
		t.Fatal("点击交接按钮后应自动关闭上下文弹层")
	}
	assertReactiveClean(t, tester)
}

func TestContextPopoverHidesHandoffForChildSession(t *testing.T) {
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "sess-child", Title: "子任务", ParentSessionID: "sess-top"},
		},
	}
	a.Prefs.SetReduceMotion("on")
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	ps.Pane.SessionID = "sess-child"
	ps.SetContextOpen(true)

	usage := statediag.ContextUsageInfo{UsedTokens: 90000, WindowTotal: 100000, Ratio: 0.90, Measured: true}
	h := &Host{
		SessionActionsHost: SessionActionsHost{
			ContextUsageForSession: func(string) (statediag.ContextUsageInfo, bool) { return usage, true },
		},
		SessionMetaHost: SessionMetaHost{
			HandoffToNewSession: func(string) {},
		},
	}
	palSig := ui.NewSignal(theme.Compute(false, prefs.AccentPresets[0].Color, 0.5))

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:   "ctx-anchor-child",
				Label: func() string { return "ctx" },
				Ref:   &ps.Pane.ContextBtnHandle,
				ExtraStyle: []s.Attr{
					s.Position(s.Absolute), s.Left(300), s.Top(520), s.Width(80), s.Height(28),
				},
			})
			newView(a, h).buildContextPopoverFor(win, ps)
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	mZH := locales.In("zh-Hans")
	if tester.HasText(mZH.ContextHandoffNewSession()) {
		t.Fatalf("子会话不应展示「整理交接到新会话」按钮，texts=%q", tester.Texts())
	}
	assertReactiveClean(t, tester)
}

func TestContextPopoverHoverDoesNotRebuildBarsOrChevron(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	a.Prefs.SetReduceMotion("on")
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	ps.SetContextOpen(true)

	usage := statediag.ContextUsageInfo{
		UsedTokens:  42000,
		WindowTotal: 100000,
		Ratio:       0.42,
		Measured:    true,
		CacheRead:   12000,
		Input:       8000,
		Segments: []statediag.ContextSegment{
			{Key: "systemPrompt", Tokens: 10000},
			{Key: "memoryFiles", Tokens: 12000},
			{Key: "messages", Tokens: 20000},
		},
		MemoryFiles: []session.MemoryFileToken{
			{Path: "/tmp/CLAUDE.md", Tokens: 12000},
		},
	}
	h := &Host{
		SessionActionsHost: SessionActionsHost{
			CurrentContextUsage: func() (statediag.ContextUsageInfo, bool) { return usage, true },
		},
	}
	palSig := ui.NewSignal(theme.Compute(false, prefs.AccentPresets[0].Color, 0.5))

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.ButtonBase().Key("ctx-anchor").Ref(&ps.Pane.ContextBtnHandle).Style(
				s.Position(s.Absolute), s.Left(300), s.Top(520), s.Width(80), s.Height(28),
			).Label("ctx")
			newView(a, h).buildContextPopoverFor(win, ps)
		})
	}, 900, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 验证打开后能正常渲染图例与展开记忆文件列表，切换语言/主题后实时更新且零违规。
	mZH := locales.In("zh-Hans")
	memRect, ok := tester.Find(mZH.ContextSegMemoryFiles())
	if !ok {
		t.Fatalf("应渲染记忆文件图例行，texts=%q", tester.Texts())
	}
	tester.MoveTo(memRect.Center())
	tester.Frame()
	tester.ClickAt(memRect.Center())
	tester.Frame()
	if !tester.HasText("CLAUDE.md") {
		t.Fatalf("点击记忆文件行后应展开文件明细，texts=%q", tester.Texts())
	}

	palSig.Set(theme.Compute(true, prefs.AccentPresets[0].Color, 0.5))
	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText(locales.In("en").ContextWindowTitle()) {
		t.Fatalf("切换英文后上下文弹层标题应实时更新，texts=%q", tester.Texts())
	}
	assertReactiveClean(t, tester)
}

func TestContextPopoverActualRequestManifestAndLocaleSwitch(t *testing.T) {
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "sess-manifest", Title: "清单测试"},
		},
	}
	a.Prefs.SetReduceMotion("on")
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	ps.Pane.SessionID = "sess-manifest"
	ps.SetContextOpen(true)

	usage := statediag.ContextUsageInfo{
		UsedTokens:  36000,
		WindowTotal: 128000,
		Ratio:       0.28,
		Measured:    true,
		CacheRead:   14000,
		Input:       4000,
	}
	manifest := statediag.ContextManifestInfo{
		SessionID:         "sess-manifest",
		TurnID:            "turn-42",
		StepIndex:         2,
		Epoch:             3,
		PersonaPresetID:   "coding",
		RoleID:            "code-reviewer",
		PersonaPolicy:     "inherit",
		EffectiveReadOnly: true,
		ReadOnlyReasons:   []string{"plan", "policy", "isolation", "inherited"},
		DirectToolCount:   7,
		DeferredToolCount: 19,
		Segments: []statediag.ContextManifestSegment{
			{ID: "s0.charter", Layer: "S0_charter", Tokens: 1200},
			{ID: "s1.role", Layer: "S1_persona_role", Tokens: 650},
			{ID: "s2.ws", Layer: "S2_workspace_project", Tokens: 900},
			{ID: "s3.mem", Layer: "S3_knowledge_index", Tokens: 1400},
			{ID: "h2.ev", Layer: "H2_event", Tokens: 320},
		},
		TrimmedSegmentIDs:     []string{"plugin.notes", "memory.extra"},
		LastRebuildCause:      session.AttrCausePromptChanged,
		LastDivergedSegmentID: "s3.mem",
		LastCacheMetricsAvail: true,
	}

	h := &Host{
		SessionActionsHost: SessionActionsHost{
			ContextUsageForSession:    func(string) (statediag.ContextUsageInfo, bool) { return usage, true },
			ContextManifestForSession: func(string) (statediag.ContextManifestInfo, bool) { return manifest, true },
		},
	}
	palSig := ui.NewSignal(theme.Compute(false, prefs.AccentPresets[0].Color, 0.5))

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:   "ctx-anchor-manifest",
				Label: func() string { return "ctx" },
				Ref:   &ps.Pane.ContextBtnHandle,
				ExtraStyle: []s.Attr{
					s.Position(s.Absolute), s.Left(300), s.Top(580), s.Width(80), s.Height(28),
				},
			})
			newView(a, h).buildContextPopoverFor(win, ps)
		})
	}, 900, 720)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()

	mZH := locales.In("zh-Hans")
	wantZH := []string{
		mZH.ContextManifestTitle(),
		mZH.ContextManifestIdentity(),
		mZH.PromptPresetCoding() + " · code-reviewer (" + mZH.ContextManifestRolePolicyInherit() + ")",
		mZH.ContextManifestReadOnlyPlan(),
		mZH.ContextManifestReadOnlyPolicy(),
		mZH.ContextManifestReadOnlyIsolation(),
		mZH.ContextManifestReadOnlyInherited(),
		mZH.ContextManifestToolsSummary(7, 19),
		mZH.ContextManifestLayerCharter(),
		mZH.ContextManifestLayerPersonaRole(),
		mZH.ContextManifestLayerWorkspace(),
		mZH.ContextManifestLayerKnowledge(),
		mZH.ContextManifestLayerEvents(),
		mZH.ContextManifestTrimmedWarn(2, "plugin.notes, memory.extra"),
		mZH.ContextManifestRebuildContent("s3.mem"),
	}
	for _, want := range wantZH {
		if !tester.HasText(want) {
			t.Fatalf("中文上下文清单缺少文案 %q，实际 texts=%q", want, tester.Texts())
		}
	}

	// 切换至英文 + 深色主题，断言全部清单文案与原因零重建实时切换。
	palSig.Set(theme.Compute(true, prefs.AccentPresets[0].Color, 0.5))
	tester.SetLocale("en")
	tester.Frame()

	mEN := locales.In("en")
	wantEN := []string{
		mEN.ContextManifestTitle(),
		mEN.PromptPresetCoding() + " · code-reviewer (" + mEN.ContextManifestRolePolicyInherit() + ")",
		mEN.ContextManifestReadOnlyPlan(),
		mEN.ContextManifestToolsSummary(7, 19),
		mEN.ContextManifestLayerCharter(),
		mEN.ContextManifestLayerEvents(),
		mEN.ContextManifestTrimmedWarn(2, "plugin.notes, memory.extra"),
		mEN.ContextManifestRebuildContent("s3.mem"),
	}
	for _, want := range wantEN {
		if !tester.HasText(want) {
			t.Fatalf("英文上下文清单缺少文案 %q，实际 texts=%q", want, tester.Texts())
		}
	}
	assertReactiveClean(t, tester)
}
