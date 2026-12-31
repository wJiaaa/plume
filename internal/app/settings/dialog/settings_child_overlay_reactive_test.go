// settings_child_overlay_reactive_test.go 验证全部设置子浮层源在 Section 不变且无全局 notifyAll 时可真正唤醒响应式 Memo，
// 并验证扩展插件槽位 HasModalOverlay 与 HasChildOverlay 的分层区分及回退契约。
package dialog

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/appearance"
	collabset "plume/internal/app/settings/dialog/collab"
	"plume/internal/app/settings/dialog/defaultmodels"
	memset "plume/internal/app/settings/dialog/memory"
	usageset "plume/internal/app/settings/dialog/usage"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/settings/storage"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestAllSettingsChildOverlaysReactivelyWakeMemoWithoutSectionChange(t *testing.T) {
	runOverlayCase := func(
		t *testing.T,
		sec statenav.SettingsSectionID,
		mountBody func(app *state.App, host *Host),
		openFn func(app *state.App, host *Host, tt *ui.Tester),
		closeFn func(app *state.App, host *Host, tt *ui.Tester),
	) {
		t.Helper()
		app := newNarrowSettingsApp(t)
		app.Settings.SetOpen(true)
		app.Settings.SetSection(sec)
		host := newNarrowSettingsHost()

		var gotChild bool
		var gotModal bool
		var evalCount int

		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true

		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			theme.Bind(theme.StaticReader(p))
			// 刻意先挂外层模态聚合 Memo，再挂载页面主体，覆盖页面尚未初始化时的惰性信号订阅陷阱。
			childMemo := ui.NewMemo(func() bool {
				evalCount++
				return HasSettingsChildOverlay(app, host)
			})
			modalMemo := ui.NewMemo(func() bool {
				return HasSettingsModalOverlay(app, host)
			})
			ui.Watch(childMemo.Get, func(v, _ bool) { gotChild = v })
			ui.Watch(modalMemo.Get, func(v, _ bool) { gotModal = v })
			if mountBody != nil {
				mountBody(app, host)
			}
		}, 960, 720)
		defer tt.Close()
		defer tt.SetLocale("")
		tt.SetLocale("zh-Hans")
		tt.Frame()

		if gotChild || gotModal {
			t.Fatalf("section %q 初始态子浮层与模态均应为 false：child=%v modal=%v", sec, gotChild, gotModal)
		}

		beforeOpen := evalCount
		openFn(app, host, tt)
		tt.Frame()
		if evalCount <= beforeOpen || !gotChild || !gotModal {
			t.Fatalf("section %q 打开子浮层后 Memo 必须响应式翻转 true：evals=%d->%d child=%v modal=%v",
				sec, beforeOpen, evalCount, gotChild, gotModal)
		}

		beforeClose := evalCount
		closeFn(app, host, tt)
		tt.Frame()
		if evalCount <= beforeClose || gotChild || gotModal {
			t.Fatalf("section %q 关闭子浮层后 Memo 必须响应式回落 false：evals=%d->%d child=%v modal=%v",
				sec, beforeClose, evalCount, gotChild, gotModal)
		}

		assertCleanDialogInternalSignals(t, tt)
	}

	t.Run("always-allow-lazy-init", func(t *testing.T) {
		runOverlayCase(t, statenav.SecGeneral, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.alwaysAllowDialog().open.Set(true)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.closeAlwaysAllow()
			},
		)
	})

	t.Run("commands-create-and-delete", func(t *testing.T) {
		runOverlayCase(t, statenav.SecCommands, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.commandsState().OpenCreate(commands.ScopeUser)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.commandsState().ResetOverlays()
			},
		)
	})

	t.Run("personalization-editor-and-confirm", func(t *testing.T) {
		runOverlayCase(t, statenav.SecPersonalization,
			func(app *state.App, host *Host) {
				BuildSettingsOverlay(app, host)
				BuildPersonalizationSettingsOverlays(app, host)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.personalizationState().OpenNewEditor()
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.personalizationState().ResetOverlays()
			},
		)
		runOverlayCase(t, statenav.SecPersonalization, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				st := host.personalizationState()
				st.DeleteTarget = &prompt.PresetItem{ID: "custom-1", Name: "Custom"}
				st.Notify()
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.personalizationState().ResetOverlays()
			},
		)
	})

	t.Run("motion-preview-menu-and-confirm", func(t *testing.T) {
		m := locales.In("zh-Hans")
		runOverlayCase(t, statenav.SecMotion,
			func(app *state.App, host *Host) {
				BuildSettingsOverlay(app, host)
			},
			func(_ *state.App, _ *Host, tt *ui.Tester) {
				if err := tt.Click(m.SettingsMotionPreviewMore()); err != nil {
					t.Fatalf("点击动效预览更多按钮失败：%v", err)
				}
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.motionState().CloseInternalOverlay()
			},
		)
	})

	t.Run("defaultmodels-picker", func(t *testing.T) {
		runOverlayCase(t, statenav.SecDefaultModels, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.defaultModelsState().ToggleSlot(defaultmodels.SlotChat)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.defaultModelsState().ClosePickers()
			},
		)
	})

	t.Run("websearch-confirm-clear", func(t *testing.T) {
		runOverlayCase(t, statenav.SecWebSearch, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				st := host.webSearchState()
				st.ConfirmClearKey = websearch.KeyBrave
				st.Notify()
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.webSearchState().ResetOverlays()
			},
		)
	})

	t.Run("memory-preview-and-clear", func(t *testing.T) {
		runOverlayCase(t, statenav.SecMemory,
			func(app *state.App, host *Host) {
				BuildSettingsOverlay(app, host)
				BuildSettingsExtOverlays(app, host)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				st := host.memoryState()
				st.ClearTarget = &memset.ClearTarget{Kind: memset.ClearKindUserAll, Title: "清空"}
				st.Notify()
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.memoryState().ResetOverlays()
			},
		)
	})

	t.Run("scripts-editor", func(t *testing.T) {
		runOverlayCase(t, statenav.SecScripts, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				st := host.ScriptsState()
				st.Editor.OpenCreate()
				st.Notify()
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				st := host.ScriptsState()
				st.ResetOverlays()
				st.Notify()
			},
		)
	})
}

func TestPluginSlotsHasModalOverlayDistinguishesPopoverFromBlockingModal(t *testing.T) {
	app := newNarrowSettingsApp(t)
	app.Settings.SetOpen(true)
	app.Settings.SetSection(statenav.SettingsSectionID(externalSettingsSectionPrefix + "vendor.mixed"))

	popoverOpen := false
	modalOpen := false
	host := newNarrowSettingsHost()
	host.Plugins = &PluginSlotsHost{
		HasChildOverlay: func(pluginID string) bool {
			return pluginID == "vendor.mixed" && (popoverOpen || modalOpen)
		},
		HasModalOverlay: func(pluginID string) bool {
			return pluginID == "vendor.mixed" && modalOpen
		},
	}

	var gotChild, gotModal bool
	tt := ui.NewTester(func() {
		childMemo := ui.NewMemo(func() bool { return HasSettingsChildOverlay(app, host) })
		modalMemo := ui.NewMemo(func() bool { return HasSettingsModalOverlay(app, host) })
		ui.Watch(childMemo.Get, func(v, _ bool) { gotChild = v })
		ui.Watch(modalMemo.Get, func(v, _ bool) { gotModal = v })
	}, 240, 100)
	defer tt.Close()
	tt.Frame()

	if gotChild || gotModal {
		t.Fatalf("初始态应均为 false：child=%v modal=%v", gotChild, gotModal)
	}

	// 1. 仅打开 TSX 非模态 Popover：HasSettingsChildOverlay=true，HasSettingsModalOverlay=false。
	popoverOpen = true
	app.PluginsSignals().BumpUIMount()
	tt.Frame()
	if !gotChild || gotModal {
		t.Fatalf("仅 TSX 非模态浮层打开时应仅置位 Child 而不置位 Modal：child=%v modal=%v", gotChild, gotModal)
	}

	// 2. 打开阻塞型模态弹窗：两者均为 true。
	modalOpen = true
	app.PluginsSignals().BumpUIMount()
	tt.Frame()
	if !gotChild || !gotModal {
		t.Fatalf("阻塞模态打开时 Child 与 Modal 均应为 true：child=%v modal=%v", gotChild, gotModal)
	}

	// 3. 未提供 HasModalOverlay 时安全回退至 HasChildOverlay。
	host.Plugins.HasModalOverlay = nil
	modalOpen = false
	app.PluginsSignals().BumpUIMount()
	tt.Frame()
	if !gotChild || !gotModal {
		t.Fatalf("HasModalOverlay 为 nil 时应回退到 HasChildOverlay：child=%v modal=%v", gotChild, gotModal)
	}

	assertCleanDialogInternalSignals(t, tt)
}

func TestSettingsHostChildOverlayAggregationAndClose(t *testing.T) {
	host := newNarrowSettingsHost()

	var got bool
	var evals int
	tt := ui.NewTester(func() {
		memo := ui.NewMemo(func() bool {
			evals++
			return host.WatchHasChildOverlay()
		})
		ui.Watch(memo.Get, func(v, _ bool) { got = v })
	}, 240, 100)
	defer tt.Close()
	tt.Frame()

	if got || host.HasChildOverlay() {
		t.Fatalf("初始态聚合子浮层应为 false：watch=%v untrack=%v", got, host.HasChildOverlay())
	}

	cases := []struct {
		name string
		open func()
	}{
		{"providers-add-modal", func() { host.Providers.ModelsState().OpenAddModal() }},
		{"appearance-color-picker", func() { host.Appearance.UIState().SetColorPickerKey("set-color-accent") }},
		{"storage-date-picker", func() { host.Storage.State().SetStorageDatePickerOpen(true) }},
		{"storage-archived-clear", func() { host.Storage.State().SetArchivedClearConfirm(true) }},
		{"scripts-editor", func() {
			st := host.ScriptsState()
			st.Editor.OpenCreate()
			st.Notify()
		}},
		{"always-allow-dialog", func() { host.alwaysAllowDialog().open.Set(true) }},
	}

	for _, tc := range cases {
		beforeOpen := evals
		tc.open()
		tt.Frame()
		if evals <= beforeOpen || !got || !host.HasChildOverlay() {
			t.Fatalf("%s 打开后 WatchHasChildOverlay/HasChildOverlay 必须为 true：evals=%d->%d watch=%v untrack=%v",
				tc.name, beforeOpen, evals, got, host.HasChildOverlay())
		}

		beforeClose := evals
		host.CloseChildOverlays()
		tt.Frame()
		if evals <= beforeClose || got || host.HasChildOverlay() {
			t.Fatalf("%s 经 CloseChildOverlays 关闭后必须回落 false：evals=%d->%d watch=%v untrack=%v",
				tc.name, beforeClose, evals, got, host.HasChildOverlay())
		}
	}

	assertCleanDialogInternalSignals(t, tt)
}

func TestSettingsHostsPreserveRuntimeStateAcrossRewire(t *testing.T) {
	dataDir := t.TempDir()

	provHost := &setproviders.Host{}
	prevModels := provHost.ModelsState()
	prevModels.DraftAPIKey = "sk-keep"
	prevStore := provHost.EnsureStore(dataDir)
	nextExt := &setproviders.ExternalEngineSource{}
	provHost.Deps = setproviders.Deps{ExternalEngines: nextExt}
	if provHost.ModelsState() != prevModels || provHost.EnsureStore(dataDir) != prevStore || provHost.ModelsState().DraftAPIKey != "sk-keep" {
		t.Fatal("替换 providers.Host.Deps 后未保留 ModelsState 或 ProviderStore 实例")
	}
	if provHost.ExternalEngines != nextExt {
		t.Fatal("替换 providers.Host.Deps 后新依赖未生效")
	}

	appHost := &appearance.Host{}
	prevFonts := appHost.FontsState()
	prevAppUI := appHost.UIState()
	prevAppUI.SetColorPickerKey("set-color-accent")
	appHost.Deps = appearance.Deps{ResolvedDarkTarget: func() bool { return true }}
	if appHost.FontsState() != prevFonts || appHost.UIState() != prevAppUI || !appHost.HasChildOverlay() {
		t.Fatal("替换 appearance.Host.Deps 后未保留 FontsState 或 UIState 实例")
	}
	if appHost.ResolvedDarkTarget == nil || !appHost.ResolvedDarkTarget() {
		t.Fatal("替换 appearance.Host.Deps 后新依赖未生效")
	}

	storageHost := &storage.Host{}
	prevStorageSt := storageHost.State()
	prevStorageSt.SetArchivedClearConfirm(true)
	storageHost.Deps = storage.Deps{AppVersionString: func() string { return "2.0.0" }}
	if storageHost.State() != prevStorageSt || !storageHost.HasChildOverlay() {
		t.Fatal("替换 storage.Host.Deps 后未保留 StorageUIState 实例")
	}
	if storageHost.AppVersionString == nil || storageHost.AppVersionString() != "2.0.0" {
		t.Fatal("替换 storage.Host.Deps 后新依赖未生效")
	}

	dialogHost := &Host{Deps: Deps{
		Appearance: appHost,
		Providers:  provHost,
		Storage:    storageHost,
	}}
	prevDialogUI := dialogHost.UIState()
	prevScripts := dialogHost.ScriptsState()
	prevScripts.Editor.OpenCreate()
	dialogHost.Deps = Deps{
		Appearance:          appHost,
		Providers:           provHost,
		Storage:             storageHost,
		CurrentChosenLocale: func() string { return "en" },
	}
	if dialogHost.UIState() != prevDialogUI || dialogHost.ScriptsState() != prevScripts || !dialogHost.ScriptsState().HasChildOverlay() {
		t.Fatal("替换 dialog.Host.Deps 后未保留 DialogUIState 或 ScriptsSettingsState 实例")
	}
	if dialogHost.CurrentChosenLocale == nil || dialogHost.CurrentChosenLocale() != "en" {
		t.Fatal("替换 dialog.Host.Deps 后新依赖未生效")
	}

	// 验证设置从关闭态打开时会自动清理遗留的取色器与日期日历瞬态浮层。
	app := newNarrowSettingsApp(t)
	app.Settings.SetOpen(false)
	app.Settings.SetSection(statenav.SecGeneral)
	host := newNarrowSettingsHost()
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.Bind(theme.StaticReader(p))
		BuildSettingsOverlay(app, host)
	}, 960, 720)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	host.Appearance.UIState().SetColorPickerKey("set-color-accent")
	host.Storage.State().SetStorageDatePickerOpen(true)
	app.Settings.SetSection(statenav.SecModels)
	app.Settings.SetOpen(true)
	tt.Frame()
	if host.Appearance.HasChildOverlay() || host.Storage.State().IsStorageDatePickerOpen() {
		t.Fatalf("重新打开设置时应自动清理遗留瞬态浮层：appearance=%v datePicker=%v",
			host.Appearance.HasChildOverlay(), host.Storage.State().IsStorageDatePickerOpen())
	}
	assertCleanDialogInternalSignals(t, tt)
}

func TestSettingsChildOverlayRegistryCoverageAndBehavior(t *testing.T) {
	// 1. 注册表结构完整性：精确 16 项、名称唯一、回调非空、跨分栏监测与原生插件归属精确匹配。
	if len(settingsChildOverlayRegistry) != 16 {
		t.Fatalf("设置子浮层注册表应精确包含 16 页，got=%d", len(settingsChildOverlayRegistry))
	}
	seenNames := map[string]bool{}
	alwaysWatchCount := 0
	nativePluginCount := 0
	for _, entry := range settingsChildOverlayRegistry {
		if entry.name == "" || seenNames[entry.name] {
			t.Fatalf("注册表条目名称缺失或重复：%q", entry.name)
		}
		seenNames[entry.name] = true
		if entry.watch == nil || entry.close == nil {
			t.Fatalf("注册表条目 %q 缺少 watch 或 close 回调", entry.name)
		}
		if entry.section == "" && entry.pluginID == "" {
			t.Fatalf("注册表条目 %q 必须至少声明 section 或 pluginID", entry.name)
		}
		if entry.alwaysWatch {
			alwaysWatchCount++
		}
		if entry.pluginID != "" {
			nativePluginCount++
		}
	}
	if alwaysWatchCount != 2 || nativePluginCount != 5 {
		t.Fatalf("注册表分类计数异常：alwaysWatch=%d nativePlugin=%d", alwaysWatchCount, nativePluginCount)
	}

	// 2. 活动分栏窄订阅、跨分栏全局监测（storage/appearance/窗口确认框）与 SecPlugins 详情路由。
	app := newNarrowSettingsApp(t)
	app.Settings.SetOpen(true)
	app.Settings.SetSection(statenav.SecCommands)
	host := newNarrowSettingsHost()

	var gotChild, gotModal bool
	var childEvals int
	tt := ui.NewTester(func() {
		childMemo := ui.NewMemo(func() bool {
			childEvals++
			return HasSettingsChildOverlay(app, host)
		})
		modalMemo := ui.NewMemo(func() bool {
			return HasSettingsModalOverlay(app, host)
		})
		ui.Watch(childMemo.Get, func(v, _ bool) { gotChild = v })
		ui.Watch(modalMemo.Get, func(v, _ bool) { gotModal = v })
	}, 240, 120)
	defer tt.Close()
	tt.Frame()

	// 非活动分栏（SecDefaultModels）打开浮层不得惊动当前 SecCommands 下的外层 Memo。
	beforeInactive := childEvals
	host.defaultModelsState().ToggleSlot(defaultmodels.SlotChat)
	tt.Frame()
	if childEvals != beforeInactive || gotChild || gotModal {
		t.Fatalf("非活动分栏浮层不得打破窄订阅：evals=%d->%d child=%v modal=%v", beforeInactive, childEvals, gotChild, gotModal)
	}
	if !host.HasChildOverlay() {
		t.Fatal("Host.HasChildOverlay 应聚合跨分栏任意子浮层")
	}

	// 切换至 SecDefaultModels 后立即命中，CloseChildOverlays 统一关闭。
	app.Settings.SetSection(statenav.SecDefaultModels)
	tt.Frame()
	if !gotChild || !gotModal {
		t.Fatalf("切到 SecDefaultModels 后应命中已打开的模型弹层：child=%v modal=%v", gotChild, gotModal)
	}
	host.CloseChildOverlays()
	tt.Frame()
	if gotChild || gotModal || host.HasChildOverlay() {
		t.Fatalf("CloseChildOverlays 后应全部回落 false：child=%v modal=%v host=%v", gotChild, gotModal, host.HasChildOverlay())
	}

	// 全局窗口确认框在任意分栏均保持对 Child 与 Modal 生效。
	app.Settings.SetSection(statenav.SecCommands)
	tt.Frame()
	app.MainWindow().Confirms.SetStoragePurge(&stateoverlay.StoragePurgeConfirmState{Days: 7})
	tt.Frame()
	if !gotChild || !gotModal {
		t.Fatalf("全局存储确认框在任意分栏均应置位 Child 与 Modal：child=%v modal=%v", gotChild, gotModal)
	}
	app.MainWindow().Confirms.SetStoragePurge(nil)
	tt.Frame()
	if gotChild || gotModal {
		t.Fatalf("关闭全局存储确认框后应回落 false：child=%v modal=%v", gotChild, gotModal)
	}

	// SecPlugins 详情页侧聊模型弹层：仅选中对应插件详情时生效，未选中时保持窄隔离。
	app.Settings.SetSection(statenav.SecPlugins)
	host.sideChatState().Picker = &modelpicker.State{}
	tt.Frame()
	host.sideChatState().Picker.SetOpen(true)
	tt.Frame()
	if gotChild || gotModal {
		t.Fatalf("SecPlugins 未选中 side-chat 详情时不得误命中侧聊浮层：child=%v modal=%v", gotChild, gotModal)
	}
	host.pluginsState().OpenDetail(collabset.SideChatPluginID)
	app.Settings.BumpPluginDetailRev()
	tt.Frame()
	if !gotChild || !gotModal || !host.HasChildOverlay() {
		t.Fatalf("SecPlugins 选中 side-chat 详情后应命中侧聊弹层：child=%v modal=%v host=%v", gotChild, gotModal, host.HasChildOverlay())
	}
	host.CloseChildOverlays()
	tt.Frame()
	if gotChild || gotModal || host.HasChildOverlay() {
		t.Fatalf("CloseChildOverlays 应关闭侧聊弹层：child=%v modal=%v host=%v", gotChild, gotModal, host.HasChildOverlay())
	}
	assertCleanDialogInternalSignals(t, tt)

	// 3. usage 页严格保留 blockingOnly 语义：非模态下拉菜单置位 Child 但不置位 Modal（同时覆盖独立分栏与 SecPlugins 详情页）。
	usageApp := newNarrowSettingsApp(t)
	usageApp.Settings.SetOpen(true)
	usageApp.Settings.SetSection(statenav.SecUsage)
	usageHost := newNarrowSettingsHost()

	var usageChild, usageModal bool
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")
	usageTT := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.Bind(theme.StaticReader(p))
		usageset.BuildPage(usageHost.usageState(), usageset.Host{
			QueryReport: func(filter usageset.Filter, done func(usageset.Report, error)) {
				done(usageset.Report{
					RangeValid: true,
					Providers:  []string{"anthropic", "openai"},
				}, nil)
			},
		})
		childMemo := ui.NewMemo(func() bool { return HasSettingsChildOverlay(usageApp, usageHost) })
		modalMemo := ui.NewMemo(func() bool { return HasSettingsModalOverlay(usageApp, usageHost) })
		ui.Watch(childMemo.Get, func(v, _ bool) { usageChild = v })
		ui.Watch(modalMemo.Get, func(v, _ bool) { usageModal = v })
	}, 960, 720)
	defer usageTT.Close()
	defer usageTT.SetLocale("")
	usageTT.SetLocale("zh-Hans")
	usageTT.Frame()

	if err := usageTT.Click(m.UsageProviderAll()); err != nil {
		t.Fatalf("打开使用统计页供应商下拉失败：%v", err)
	}
	usageTT.Frame()
	if !usageChild || usageModal || !usageHost.HasChildOverlay() {
		t.Fatalf("SecUsage 供应商下拉应仅置位 Child 而不置位 blocking Modal：child=%v modal=%v host=%v", usageChild, usageModal, usageHost.HasChildOverlay())
	}

	usageApp.Settings.SetSection(statenav.SecPlugins)
	usageHost.pluginsState().OpenDetail(usageset.PluginID)
	usageApp.Settings.BumpPluginDetailRev()
	usageTT.Frame()
	if !usageChild || usageModal {
		t.Fatalf("SecPlugins 详情页下 usage 供应商下拉同样应严格遵守 blockingOnly：child=%v modal=%v", usageChild, usageModal)
	}

	usageHost.CloseChildOverlays()
	usageTT.Frame()
	if usageChild || usageModal || usageHost.HasChildOverlay() {
		t.Fatalf("CloseChildOverlays 应关闭 usage 下拉浮层：child=%v modal=%v host=%v", usageChild, usageModal, usageHost.HasChildOverlay())
	}
	assertCleanDialogInternalSignals(t, usageTT)
}
