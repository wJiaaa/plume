// store_test.go 验证 prefs.Store 全字段往返保真、nil 与显式默认值区分、零值惰性响应式、深拷贝隔离与判等去重契约。
package prefs

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/core/appearance/background"
	"plume/internal/core/llm"
	"plume/internal/ui/engines/markdown/syntax"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/motion"
)

func fullNonZeroSentinelPreferences() Preferences {
	lightContrast := 0.72
	darkContrast := 0.48
	customMotion := motion.Preset(motion.PresetFocus)
	customMotion.SpeedPercent = 115
	customMarkdown := markdownstyle.Preset(markdownstyle.PresetMinimal)
	customMarkdown.InlineTintPct = 11
	streamCfg := syntax.DefaultStreamTextConfig()
	streamCfg.Effect = syntax.StreamEffectSoftEdge
	streamCfg.WaitIndicator = syntax.StreamWaitOrbit
	streamCfg.BlurIn.Blur = 3.25
	streamCfg.Rise.Distance = 4.5
	topNav := []string{SidebarTopNavHome, "plugin.top"}
	shortcuts := []string{SidebarShortcutExtensions, "plugin.list"}
	return Preferences{
		Theme:             "dark",
		LightAccentColor:  "#112233",
		DarkAccentColor:   "#445566",
		LightBackground:   "#f8f9fa",
		LightForeground:   "#1a1b1c",
		DarkBackground:    "#121314",
		DarkForeground:    "#e5e6e7",
		LightUIFont:       `"Inter", sans-serif`,
		DarkUIFont:        `"SF Pro Text", sans-serif`,
		CodeFont:          `"JetBrains Mono", monospace`,
		LightContrast:     &lightContrast,
		DarkContrast:      &darkContrast,
		UsePointerCursor:  BoolPtr(true),
		FontSize:          16,
		WideChat:          true,
		TodoPosition:      TodoPositionTranscript,
		DiffMarkers:       "symbols",
		CodeLightTheme:    "github-light",
		CodeDarkTheme:     "github-dark",
		CodeFontSize:      15,
		CodeLineHeight:    1.75,
		CodeLetterSpacing: 0.04,
		InlineCodeLightBg: "#eeeeee",
		InlineCodeLightFg: "#222222",
		InlineCodeDarkBg:  "#222222",
		InlineCodeDarkFg:  "#dddddd",
		RunningIndicator:  "spinner",
		ReduceMotion:      "on",
		InteractionMotion: &InteractionMotionPref{
			Source:      MotionPlugin,
			Preset:      motion.PresetFocus,
			Custom:      &customMotion,
			Plugin:      &MotionPluginRef{PluginID: "plume.skin", SkinID: "aurora"},
			LocalSource: MotionCustom,
		},
		MarkdownStyle: &MarkdownStylePref{
			Source:      MarkdownPlugin,
			Preset:      markdownstyle.PresetMinimal,
			Custom:      &customMarkdown,
			Plugin:      &MarkdownPluginRef{PluginID: "plume.skin", SkinID: "aurora"},
			LocalSource: MarkdownCustom,
		},
		StreamText:     &streamCfg,
		Model:          "openai/gpt-5",
		ImageModel:     "openai/gpt-image-1",
		StarredModels:  []string{"openai/gpt-5", "anthropic/claude"},
		ThinkingEffort: "high",
		ShowThinking:   true,
		AutoTitle:      BoolPtr(false),
		TitleModel:     "openai/gpt-5-mini",
		Personalization: &PersonalizationPrefs{
			CustomInstructions: "keep replies direct",
			Tone:               "concise",
		},
		RetryPolicy: &llm.RetryPolicy{
			Network: llm.RetryRule{
				Retries:       nil,
				Strategy:      llm.RetryStrategyLinear,
				IntervalMs:    4000,
				MaxIntervalMs: 25000,
			},
			Upstream: llm.RetryRule{
				Retries:       llm.RetryInt(3),
				Strategy:      llm.RetryStrategyFixed,
				IntervalMs:    6000,
				MaxIntervalMs: 18000,
			},
		},
		SystemNotifications: BoolPtr(false),
		NotificationSound:   true,
		KeepAwakePolicy:     KeepAwakePolicyDisplay,
		SidebarWidth:        296,
		SidebarTopNav:       &topNav,
		SidebarShortcuts:    &shortcuts,
		PanelWidth:          480,
		CollapsedSections:   []string{"§pinned", "proj:alpha"},
		CollapsedThreads:    []string{"sess-parent-1"},
		Vibrancy:            BoolPtr(false),
		FontSmoothing:       BoolPtr(true),
		PermissionMode:      "ask",
		SelectedProjectID:   "proj-alpha",
		ChatWorkspaceRoot:   "custom/workspaces",
		DiffSplit:           true,
		DiffWrap:            BoolPtr(true),
		DiffTreeView:        true,
		ProjectSortMode:     "manual",
		PanelSessions: map[string]SavedPanelState{
			"sess-1": {
				Open:      true,
				Width:     512,
				ActiveKey: "preview:main.go",
				Tabs: []SavedPanelTab{
					{
						Key:            "preview:main.go",
						Kind:           "preview",
						Owner:          BuiltinPanelOwner,
						Title:          "main.go",
						RestoreVersion: PanelRestoreBlobVersionV1,
						RestoreBlob:    json.RawMessage(`{"filePath":"main.go"}`),
					},
				},
			},
		},
		UpdateCheckHours:         IntPtr(12),
		UpdateChannel:            UpdateChannelBeta,
		PreferredEditor:          "zed",
		CollapseProjectOnArchive: true,
		SessionGroupsEnabled:     BoolPtr(false),

		SessionCardsShowTimer:       true,
		SessionCardsClearDoneOnView: true,

		EnvironmentCard: &envview.Prefs{
			Open:      true,
			Hidden:    []string{"openIn"},
			Collapsed: []string{"references"},
		},
		StartPane: &StartPanePrefs{
			HiddenSections: []string{"tips", "recent"},
		},
		Plugins: map[string]PluginPref{
			"plume.browser": {
				Enabled:            BoolPtr(false),
				ExternalMCPGranted: BoolPtr(true),
			},
		},
		MarketAutoUpdate: BoolPtr(false),
		SplitViewEnabled: BoolPtr(false),
		NativeUIEnabled:  BoolPtr(false),
		Grain:            "grain",
		ChatBackground: &ChatBackgroundPrefs{
			File:      "bg.webp",
			Fit:       "tile",
			Strength:  0.33,
			Effect:    "dither",
			OnNewChat: BoolPtr(false),
			InChat:    BoolPtr(true),
		},
		OnboardingCompleted:       true,
		FoxIntroCompleted:         true,
		FoxIntroAttempts:          2,
		HomePixelFox:              BoolPtr(false),
		SpawnOffersEnabled:        BoolPtr(false),
		SpawnDismissedProposalIDs: []string{"prop-1", "prop-2"},
		SideChatDefaultModel:      "openai/gpt-5-mini",
		SideChatConfirmCloseTab:   BoolPtr(false),
		TerminalShell:             "/opt/homebrew/bin/fish",
		TerminalOptionAsAlt:       true,
		TerminalCursorStyle:       TerminalCursorBar,
		TerminalCursorBlink:       BoolPtr(false),
		TerminalCopyOnSelect:      true,
	}
}

func TestPrefsStoreSnapshotRoundTrip(t *testing.T) {
	in := fullNonZeroSentinelPreferences()

	// 反射守卫：确保 Preferences 全部字段均已构造非零哨兵值，未来新增字段时立即暴露漏覆盖。
	rv := reflect.ValueOf(in)
	rt := rv.Type()
	const expectedFieldCount = 87
	if rt.NumField() != expectedFieldCount {
		t.Fatalf("Preferences 字段数变更：%d != %d，请同步更新 prefs.Store 与哨兵用例", rt.NumField(), expectedFieldCount)
	}
	for i := 0; i < rt.NumField(); i++ {
		if rv.Field(i).IsZero() {
			t.Fatalf("哨兵输入遗漏第 %d 个字段 %s（仍为零值）", i+1, rt.Field(i).Name)
		}
	}

	store := NewStore(in)
	got := store.Snapshot()
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("NewStore(in).Snapshot() 与输入不等价\ngot:  %+v\nwant: %+v", got, in)
	}

	// 验证 nil vs &default（含 Vibrancy、FontSmoothing、SidebarTopNav、SidebarShortcuts、InteractionMotion、MarkdownStyle、RetryPolicy、ChatBackground）。
	emptyTop := []string{}
	emptyShort := []string{}
	defMotion := DefaultInteractionMotion()
	defMarkdown := DefaultMarkdownStyle()
	defContrast := DefaultContrast
	explicitDefaults := Preferences{
		LightContrast:        &defContrast,
		DarkContrast:         &defContrast,
		UsePointerCursor:     BoolPtr(false),
		InteractionMotion:    &defMotion,
		MarkdownStyle:        &defMarkdown,
		AutoTitle:            BoolPtr(true),
		SystemNotifications:  BoolPtr(true),
		SidebarTopNav:        &emptyTop,
		SidebarShortcuts:     &emptyShort,
		Vibrancy:             BoolPtr(true),
		FontSmoothing:        BoolPtr(false),
		DiffWrap:             BoolPtr(false),
		UpdateCheckHours:     IntPtr(6),
		SessionGroupsEnabled: BoolPtr(true),
		MarketAutoUpdate:     BoolPtr(true),
		SplitViewEnabled:     BoolPtr(true),
		NativeUIEnabled:      BoolPtr(true),
		ChatBackground: &ChatBackgroundPrefs{
			OnNewChat: BoolPtr(true),
			InChat:    BoolPtr(true),
		},
	}

	nilStore := NewStore(Preferences{})
	nilSnap := nilStore.Snapshot()
	if nilSnap.Vibrancy != nil || nilSnap.FontSmoothing != nil || nilSnap.SidebarShortcuts != nil || nilSnap.SidebarTopNav != nil ||
		nilSnap.InteractionMotion != nil || nilSnap.MarkdownStyle != nil || nilSnap.ChatBackground != nil {
		t.Fatalf("nil 偏好往返后不得被提升为非 nil 指针: %+v", nilSnap)
	}

	expStore := NewStore(explicitDefaults)
	expSnap := expStore.Snapshot()
	if !reflect.DeepEqual(expSnap, explicitDefaults) {
		t.Fatalf("显式默认值（&true/&false/&[]string{}）往返失真\ngot:  %+v\nwant: %+v", expSnap, explicitDefaults)
	}
	if expSnap.SidebarShortcuts == nil || len(*expSnap.SidebarShortcuts) != 0 {
		t.Fatalf("显式空切片 &[]string{} 不得退化为 nil: %#v", expSnap.SidebarShortcuts)
	}
	if expSnap.Vibrancy == nil || !*expSnap.Vibrancy {
		t.Fatalf("Vibrancy: BoolPtr(true) 往返失真: %#v", expSnap.Vibrancy)
	}

	// 验证 Load 在已订阅 Store 上切回 nil 与 Reset 行为。
	expStore.Load(Preferences{})
	if !reflect.DeepEqual(expStore.Snapshot(), Preferences{}) {
		t.Fatalf("Load(Preferences{}) 后快照未清空: %+v", expStore.Snapshot())
	}
	expStore.Reset()
	if !reflect.DeepEqual(expStore.Snapshot(), DefaultPreferences()) {
		t.Fatalf("Reset() 后快照未恢复默认值: %+v", expStore.Snapshot())
	}
}

func TestPrefsStoreZeroValueReactivity(t *testing.T) {
	var s Store
	themeReads, awakeReads, widthReads, updateReads, diffReads := 0, 0, 0, 0, 0
	var gotTheme, gotAwake, gotChannel string
	var gotWidth float32
	var gotHours int
	var gotDiffSplit, gotDiffWrap, gotDiffTree bool

	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			themeReads++
			gotTheme = s.Theme()
		})
		ui.Dynamic(func() {
			awakeReads++
			gotAwake = s.KeepAwakePolicy()
		})
		ui.Dynamic(func() {
			widthReads++
			gotWidth = s.SidebarWidth()
		})
		ui.Dynamic(func() {
			updateReads++
			gotHours = s.ResolvedUpdateCheckHours()
			gotChannel = s.ResolvedUpdateChannel()
		})
		ui.Dynamic(func() {
			diffReads++
			gotDiffSplit = s.DiffSplit()
			gotDiffWrap = s.DiffWrapEnabled()
			gotDiffTree = s.DiffTreeView()
		})
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if themeReads != 1 || awakeReads != 1 || widthReads != 1 || updateReads != 1 || diffReads != 1 {
		t.Fatalf("首次挂载读次数异常: %d %d %d %d %d", themeReads, awakeReads, widthReads, updateReads, diffReads)
	}

	// 单改 KeepAwakePolicy（string 信号）仅唤醒 awake 订阅者，不波及 Theme/Width/Update/Diff。
	s.SetKeepAwakePolicy(KeepAwakePolicyDisplay)
	tt.Frame()
	if gotAwake != KeepAwakePolicyDisplay || awakeReads != 2 || themeReads != 1 || widthReads != 1 || updateReads != 1 || diffReads != 1 {
		t.Fatalf("KeepAwakePolicy 细粒度通知串扰: got=%q reads=%d/%d/%d/%d/%d", gotAwake, themeReads, awakeReads, widthReads, updateReads, diffReads)
	}

	// 修改 SidebarWidth、Theme、UpdateCheckHours、UpdateChannel 与 Diff 字段均精确触发各自订阅者。
	s.SetSidebarWidth(312)
	s.SetTheme("dark")
	s.SetUpdateCheckHours(IntPtr(24))
	s.SetUpdateChannel(UpdateChannelBeta)
	s.SetDiffSplit(true)
	s.SetDiffWrap(BoolPtr(true))
	s.SetDiffTreeView(true)
	tt.Frame()

	if gotTheme != "dark" || gotWidth != 312 || gotHours != 24 || gotChannel != UpdateChannelBeta ||
		!gotDiffSplit || !gotDiffWrap || !gotDiffTree {
		t.Fatalf("零值 Store 写入后状态未同步: theme=%q width=%v hours=%d ch=%q diff=%v/%v/%v",
			gotTheme, gotWidth, gotHours, gotChannel, gotDiffSplit, gotDiffWrap, gotDiffTree)
	}
	if ch := (Preferences{UpdateChannel: "prerelease"}).ResolvedUpdateChannel(); ch != UpdateChannelStable {
		t.Fatalf("已移除的旧渠道名 prerelease 应回退 stable，got=%q", ch)
	}
	if ch := (Preferences{UpdateChannel: "preview"}).ResolvedUpdateChannel(); ch != UpdateChannelStable {
		t.Fatalf("已移除的旧渠道名 preview 应回退 stable，got=%q", ch)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("响应式检查异常: untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}

func TestPrefsStoreDeepCopyIsolation(t *testing.T) {
	in := fullNonZeroSentinelPreferences()
	s := NewStore(in)

	// 1. 篡改传入切片、map 与嵌套指针，Store 内部不得受影响。
	in.StarredModels[0] = "corrupted"
	in.CollapsedSections[0] = "corrupted"
	in.CollapsedThreads[0] = "corrupted"
	in.EnvironmentCard.Hidden[0] = "corrupted"
	in.StartPane.HiddenSections[0] = "corrupted"
	in.PanelSessions["sess-1"].Tabs[0].RestoreBlob[0] = 'X'
	*in.Plugins["plume.browser"].Enabled = true
	*in.RetryPolicy.Upstream.Retries = 999
	*in.ChatBackground.OnNewChat = true

	snap := s.Snapshot()
	if snap.StarredModels[0] != "openai/gpt-5" ||
		snap.CollapsedSections[0] != "§pinned" ||
		snap.CollapsedThreads[0] != "sess-parent-1" ||
		snap.EnvironmentCard.Hidden[0] != "openIn" ||
		snap.StartPane.HiddenSections[0] != "tips" ||
		string(snap.PanelSessions["sess-1"].Tabs[0].RestoreBlob) != `{"filePath":"main.go"}` ||
		*snap.Plugins["plume.browser"].Enabled != false ||
		*snap.RetryPolicy.Upstream.Retries != 3 ||
		*snap.ChatBackground.OnNewChat != false {
		t.Fatalf("外部输入被篡改后污染了 Store 内部状态: %+v", snap)
	}

	// 2. 篡改 Getter 返回的切片/map/指针，Store 内部仍不受影响。
	starred := s.StarredModels()
	starred[0] = "mutated"
	if s.StarredModels()[0] != "openai/gpt-5" {
		t.Fatalf("StarredModels 返回值与内部共享底层数组")
	}

	ps, ok := s.PanelSession("sess-1")
	if !ok {
		t.Fatal("PanelSession 未找到已写入会话")
	}
	ps.Tabs[0].RestoreBlob[0] = 'Z'
	ps2, _ := s.PanelSession("sess-1")
	if string(ps2.Tabs[0].RestoreBlob) != `{"filePath":"main.go"}` {
		t.Fatalf("PanelSession 返回值与内部共享 RestoreBlob")
	}

	plugins := s.Plugins()
	*plugins["plume.browser"].Enabled = true
	if s.PluginEnabled("plume.browser", true) {
		t.Fatalf("Plugins 返回值与内部共享 Enabled 指针")
	}
}

func TestPrefsStoreFloatNaNAndEqualWriteDedupe(t *testing.T) {
	var s Store
	widthHits, contrastHits, starredHits, pluginsHits, retryHits, bgHits := 0, 0, 0, 0, 0, 0

	tt := ui.NewTester(func() {
		ui.Dynamic(func() { widthHits++; _ = s.SidebarWidth() })
		ui.Dynamic(func() { contrastHits++; _ = s.LightContrast() })
		ui.Dynamic(func() { starredHits++; _ = s.StarredModels() })
		ui.Dynamic(func() { pluginsHits++; _ = s.Plugins() })
		ui.Dynamic(func() { retryHits++; _ = s.RetryPolicy() })
		ui.Dynamic(func() { bgHits++; _ = s.ChatBackground() })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	// 浮点 NaN 首次写入触发，二次写入同 NaN 不得重复触发。
	nan32 := float32(math.NaN())
	nan64 := math.NaN()
	s.SetSidebarWidth(nan32)
	s.SetLightContrast(&nan64)
	tt.Frame()
	if widthHits != 2 || contrastHits != 2 {
		t.Fatalf("首次写入 NaN 应触发通知: widthHits=%d contrastHits=%d", widthHits, contrastHits)
	}
	s.SetSidebarWidth(nan32)
	s.SetLightContrast(&nan64)
	tt.Frame()
	if widthHits != 2 || contrastHits != 2 {
		t.Fatalf("重复写入 NaN 不得触发虚假通知: widthHits=%d contrastHits=%d", widthHits, contrastHits)
	}

	// 不可比切片、map、嵌套指针结构体：等值写入（不同内存地址）不得重复触发通知。
	s.SetStarredModels([]string{"m1", "m2"})
	s.SetPluginEnabled("plume.demo", true)
	s.SetRetryPolicy(&llm.RetryPolicy{
		Network:  llm.RetryRule{Retries: llm.RetryInt(5), Strategy: llm.RetryStrategyLinear, IntervalMs: 1000, MaxIntervalMs: 5000},
		Upstream: llm.RetryRule{Retries: nil, Strategy: llm.RetryStrategyFixed, IntervalMs: 2000, MaxIntervalMs: 6000},
	})
	s.SetChatBackground(&ChatBackgroundPrefs{File: "a.png", Strength: 0.2, OnNewChat: BoolPtr(true), InChat: BoolPtr(false)})
	tt.Frame()
	if starredHits != 2 || pluginsHits != 2 || retryHits != 2 || bgHits != 2 {
		t.Fatalf("首次等值基准写入计数异常: starred=%d plugins=%d retry=%d bg=%d",
			starredHits, pluginsHits, retryHits, bgHits)
	}

	// 再次写入新分配但值完全相同的切片/map/指针对象，全部应静音。
	s.SetStarredModels([]string{"m1", "m2"})
	s.SetPluginEnabled("plume.demo", true)
	s.SetRetryPolicy(&llm.RetryPolicy{
		Network:  llm.RetryRule{Retries: llm.RetryInt(5), Strategy: llm.RetryStrategyLinear, IntervalMs: 1000, MaxIntervalMs: 5000},
		Upstream: llm.RetryRule{Retries: nil, Strategy: llm.RetryStrategyFixed, IntervalMs: 2000, MaxIntervalMs: 6000},
	})
	s.SetChatBackground(&ChatBackgroundPrefs{File: "a.png", Strength: 0.2, OnNewChat: BoolPtr(true), InChat: BoolPtr(false)})
	tt.Frame()
	if starredHits != 2 || pluginsHits != 2 || retryHits != 2 || bgHits != 2 {
		t.Fatalf("等值重分配对象写入触发了虚假重绘: starred=%d plugins=%d retry=%d bg=%d",
			starredHits, pluginsHits, retryHits, bgHits)
	}
}

func TestPrefsStorePointerReceiversAndMethodParity(t *testing.T) {
	// 红线 7：Store 严禁存在任何值接收者方法。
	if n := reflect.TypeOf(Store{}).NumMethod(); n != 0 {
		t.Fatalf("prefs.Store 禁止值接收者方法，发现 %d 个", n)
	}

	// 红线 9：*Store 必须完整保留 *Preferences 全部既有导出方法及精确签名。
	// 因为 *Store 上重复的 IsSpawnOffersEnabled 已收敛为 SpawnOffersEnabled，这里按映射核验精确签名不放松断言。
	storeMethodName := map[string]string{
		"IsSpawnOffersEnabled": "SpawnOffersEnabled",
	}
	prefPtrType := reflect.TypeOf(&Preferences{})
	storePtrType := reflect.TypeOf(&Store{})
	for i := 0; i < prefPtrType.NumMethod(); i++ {
		pm := prefPtrType.Method(i)
		wantName := pm.Name
		if mapped, ok := storeMethodName[pm.Name]; ok {
			wantName = mapped
		}
		sm, ok := storePtrType.MethodByName(wantName)
		if !ok {
			t.Errorf("*Store 缺少 *Preferences 既有导出方法 %s（映射 %s）", pm.Name, wantName)
			continue
		}
		if pm.Type.NumIn() != sm.Type.NumIn() || pm.Type.NumOut() != sm.Type.NumOut() {
			t.Errorf("方法 %s 签名参数/返回数不一致: prefs=%v store=%v", pm.Name, pm.Type, sm.Type)
			continue
		}
		for j := 1; j < pm.Type.NumIn(); j++ {
			if pm.Type.In(j) != sm.Type.In(j) {
				t.Errorf("方法 %s 第 %d 个入参类型不一致: prefs=%v store=%v", pm.Name, j, pm.Type.In(j), sm.Type.In(j))
			}
		}
		for j := 0; j < pm.Type.NumOut(); j++ {
			if pm.Type.Out(j) != sm.Type.Out(j) {
				t.Errorf("方法 %s 第 %d 个出参类型不一致: prefs=%v store=%v", pm.Name, j, pm.Type.Out(j), sm.Type.Out(j))
			}
		}
	}

	// 红线 3（P25）：严禁存在单参 SetMotion 方法。
	if _, forbidden := storePtrType.MethodByName("SetMotion"); forbidden {
		t.Fatalf("违反 P25 红线：*Store 不得命名 SetMotion 方法")
	}
}

func TestSessionCardsDefaultsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		raw              string
		timer, clearDone bool
	}{
		{"", true, true},
		{"{}", true, true},
		{`{"sessionCardsShowTimer":false}`, false, true},
		{`{"sessionCardsClearDoneOnView":false}`, true, false},
	} {
		if tc.raw != "" {
			if err := WritePreferences(dir, []byte(tc.raw)); err != nil {
				t.Fatal(err)
			}
		}
		p, err := LoadPreferences(dir)
		if err != nil {
			t.Fatal(err)
		}
		store := NewStore(p)
		if store.SessionCardsShowTimer() != tc.timer || store.SessionCardsClearDoneOnView() != tc.clearDone {
			t.Fatalf("偏好 %q 缺省值或显式关闭未生效", tc.raw)
		}

		store.SetSessionCardsShowTimer(!tc.timer)
		store.SetSessionCardsClearDoneOnView(!tc.clearDone)
		data, err := json.Marshal(store.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		if err := WritePreferences(dir, data); err != nil {
			t.Fatal(err)
		}
		saved, err := LoadPreferences(dir)
		if err != nil {
			t.Fatal(err)
		}
		if saved.SessionCardsShowTimer == tc.timer || saved.SessionCardsClearDoneOnView == tc.clearDone {
			t.Fatalf("偏好 %q 翻转后未正确持久化", tc.raw)
		}
	}
}

func TestStoreGlobalChatBackgroundAndResolvedUIFontStack(t *testing.T) {
	store := NewStore(DefaultPreferences())
	if got := store.ResolvedUIFontStackFor(false); got != "" {
		t.Fatalf("未设置字体时应返回空串，实际 %q", got)
	}
	store.SetLightUIFont("Inter, sans-serif")
	if got, want := store.ResolvedUIFontStackFor(false), WithHanFallback(SanitizeFontStack("Inter, sans-serif")); got != want {
		t.Fatalf("浅色界面字体栈 = %q, want %q", got, want)
	}

	store.SetGlobalChatBackground(&background.GlobalConfig{
		File:      "chat-123.png",
		Fit:       background.FitMode("invalid-fit"),
		Strength:  9.9,
		Effect:    background.EffectMode("invalid-effect"),
		OnNewChat: true,
		InChat:    false,
	})
	bg := store.ChatBackground()
	if bg == nil || bg.File != "chat-123.png" || bg.Fit != string(background.FitCover) ||
		bg.Effect != string(background.EffectNone) || bg.Strength != background.MaxStrength ||
		!store.ChatBackgroundShowOnNewChat() || store.ChatBackgroundShowInChat() {
		t.Fatalf("全局背景偏好规范化结果异常: %+v", bg)
	}

	store.SetGlobalChatBackground(&background.GlobalConfig{File: "../escape.png"})
	if store.ChatBackground() != nil {
		t.Fatalf("非法背景文件名应清空全局背景偏好")
	}
}

func TestTerminalPreferencesDefaultsNormalizationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	def, err := LoadPreferences(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(def)
	if store.TerminalShell() != "" || store.TerminalOptionAsAlt() || store.ResolvedTerminalCursorStyle() != TerminalCursorBlock ||
		!store.TerminalCursorBlinkEnabled() || store.TerminalCopyOnSelect() {
		t.Fatalf("终端偏好默认值异常：shell=%q optAlt=%v cursor=%q blink=%v copy=%v",
			store.TerminalShell(), store.TerminalOptionAsAlt(), store.ResolvedTerminalCursorStyle(),
			store.TerminalCursorBlinkEnabled(), store.TerminalCopyOnSelect())
	}

	store.SetTerminalShell("  /bin/zsh  ")
	store.SetTerminalOptionAsAlt(true)
	store.SetTerminalCursorStyle("underline")
	store.SetTerminalCursorBlink(BoolPtr(false))
	store.SetTerminalCopyOnSelect(true)

	raw, err := json.Marshal(store.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if err := WritePreferences(dir, raw); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPreferences(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.TerminalShell != "/bin/zsh" || !loaded.TerminalOptionAsAlt ||
		loaded.ResolvedTerminalCursorStyle() != TerminalCursorUnderline ||
		loaded.TerminalCursorBlinkEnabled() || !loaded.TerminalCopyOnSelect {
		t.Fatalf("终端偏好落盘恢复异常：%+v", loaded)
	}

	// 非法光标样式在加载边界应归一化回默认 block。
	if err := WritePreferences(dir, []byte(`{"terminalCursorStyle":"invalid"}`)); err != nil {
		t.Fatal(err)
	}
	norm, err := LoadPreferences(dir)
	if err != nil {
		t.Fatal(err)
	}
	if norm.TerminalCursorStyle != TerminalCursorBlock {
		t.Fatalf("非法光标样式应归一化为 block，got=%q", norm.TerminalCursorStyle)
	}
}
