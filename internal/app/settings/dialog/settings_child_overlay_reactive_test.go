// settings_child_overlay_reactive_test.go 验证全部设置子浮层源在 Section 不变且无全局 notifyAll 时可真正唤醒响应式 Memo，
// 并验证扩展插件槽位 HasModalOverlay 与 HasChildOverlay 的分层区分及回退契约。
package dialog

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/dialog/defaultmodels"
	memset "plume/internal/app/settings/dialog/memory"
	scriptssettings "plume/internal/app/settings/dialog/scripts"
	"plume/internal/app/state"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestAllSettingsChildOverlaysReactivelyWakeMemoWithoutSectionChange(t *testing.T) {
	runOverlayCase := func(
		t *testing.T,
		sec state.SettingsSectionID,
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
		runOverlayCase(t, state.SecGeneral, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.alwaysAllowDialog().open.Set(true)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.closeAlwaysAllow()
			},
		)
	})

	t.Run("commands-create-and-delete", func(t *testing.T) {
		runOverlayCase(t, state.SecCommands, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.commandsState().OpenCreate(commands.ScopeUser)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.commandsState().ResetOverlays()
			},
		)
	})

	t.Run("personalization-editor-and-confirm", func(t *testing.T) {
		runOverlayCase(t, state.SecPersonalization,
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
		runOverlayCase(t, state.SecPersonalization, nil,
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
		runOverlayCase(t, state.SecMotion,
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
		runOverlayCase(t, state.SecDefaultModels, nil,
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.defaultModelsState().ToggleSlot(defaultmodels.SlotChat)
			},
			func(_ *state.App, host *Host, _ *ui.Tester) {
				host.defaultModelsState().ClosePickers()
			},
		)
	})

	t.Run("searchindex-confirm-clear", func(t *testing.T) {
		runOverlayCase(t, state.SecWebSearch, nil,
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
		runOverlayCase(t, state.SecMemory,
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
		runOverlayCase(t, state.SecScripts, nil,
			func(app *state.App, _ *Host, _ *ui.Tester) {
				app.AgentRuntime.ScriptsSettings.Editor.OpenCreate()
				scriptssettings.Notify(&app.AgentRuntime.ScriptsSettings)
			},
			func(app *state.App, _ *Host, _ *ui.Tester) {
				app.AgentRuntime.ScriptsSettings.ResetOverlays()
				scriptssettings.Notify(&app.AgentRuntime.ScriptsSettings)
			},
		)
	})
}

func TestPluginSlotsHasModalOverlayDistinguishesPopoverFromBlockingModal(t *testing.T) {
	app := newNarrowSettingsApp(t)
	app.Settings.SetOpen(true)
	app.Settings.SetSection(state.SettingsSectionID(externalSettingsSectionPrefix + "vendor.mixed"))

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
