// settings_fine_grained_signal_test.go 验证设置页原生细粒度信号（Prefs / SettingsUIState）原位驱动：
// 切换外观主题/字号/宽屏/减弱动效/指针光标、通用偏好开关与默认模型开关时，
// 页面根节点与核心控件零销毁重建（pageBuilds == 1, unmounts == 0），且跨子域零无关信号串扰。
package dialog_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setappearance "plume/internal/app/settings/appearance"
	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/settings/dialog/defaultmodels"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func clickRoleByName(t *testing.T, tester *ui.Tester, role ui.AccessRole, name string) {
	t.Helper()
	for _, info := range tester.AccessAll() {
		if info.Role == role && info.Name == name {
			tester.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
			return
		}
	}
	t.Fatalf("找不到 Role=%v Name=%q 的交互控件", role, name)
}

func watchReaderHits[T comparable](read func() T) *int {
	hits := 0
	first := true
	ui.Watch(read, func(_, _ T) {
		if first {
			first = false
			return
		}
		hits++
	})
	return &hits
}

func TestSettingsFineGrainedAppearanceZeroRebuildAndSignalIsolation(t *testing.T) {
	darkMode := false
	updates := make(chan func(), 64)
	pref := prefs.DefaultPreferences()
	pref.ReduceMotion = "on"
	app := newSettingsApp(t, t.TempDir(), pref, func(fn func()) { updates <- fn })
	app.appearanceHost.ResolvedDarkTarget = func() bool { return darkMode }
	app.appearanceHost.SetThemeSource = func(src mygo.ThemeSource) {
		app.Prefs.SetTheme(string(src))
		switch src {
		case mygo.ThemeDark:
			darkMode = true
		case mygo.ThemeLight:
			darkMode = false
		}
		app.SavePreferences()
	}

	m := locales.In("zh-Hans")
	pageBuilds, unmounts := 0, 0
	var (
		themeHits, wideChatHits, reduceMotionHits, pointerHits *int
		generalRevHits, defaultModelsRevHits, codeStyleHits    *int
		sectionHits, openHits                                  *int
	)

	tester := ui.NewTesterWith(func() {
		pageBuilds++
		ui.OnCleanup(func() { unmounts++ })
		themeHits = watchReaderHits(app.Prefs.Theme)
		wideChatHits = watchReaderHits(app.Prefs.WideChat)
		reduceMotionHits = watchReaderHits(app.Prefs.ReduceMotionMode)
		pointerHits = watchReaderHits(app.Prefs.UsePointerCursorEnabled)
		generalRevHits = watchReaderHits(func() [3]any {
			return [3]any{app.Prefs.AutoTitleEnabled(), app.Prefs.ShowThinking(), app.Prefs.ResolvedPermissionMode()}
		})
		defaultModelsRevHits = watchReaderHits(func() [3]string {
			return [3]string{app.Prefs.Model(), app.Prefs.ImageModel(), app.Prefs.TitleModel()}
		})
		codeStyleHits = watchReaderHits(func() prefs.CodeAppearanceSnap {
			return app.Prefs.CodeAppearanceSnap(app.appearanceHost.FontsState().WatchCodeCustomOpen())
		})
		sectionHits = watchReaderHits(app.Settings.WatchSection)
		openHits = watchReaderHits(app.Settings.WatchOpen)

		palRes := theme.NewResolver(func() theme.Target {
			_ = app.Prefs.Theme()
			_ = app.Prefs.AppearanceColorsSnap()
			_ = app.Prefs.AppearanceModeSnap()
			_ = app.Prefs.ReduceMotionMode()
			_ = app.Appearance.SkinRev()
			_ = app.Appearance.ContrastPreviewRev()
			return theme.Target{
				Dark:     darkMode,
				Accent:   app.Prefs.ResolvedAccentColorFor(darkMode),
				Contrast: app.Prefs.ContrastValueFor(darkMode),
				Reduced:  true,
			}
		})
		theme.Bind(palRes)
		ui.ScrollView().Key("fg-appearance-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
				setappearance.BuildAppearancePage(&app.App, &app.appearanceHost)
			})
		})
	}, 960, 2200, ui.TesterOptions{Now: time.Now()})
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if pageBuilds != 1 || unmounts != 0 {
		t.Fatalf("初始挂载应仅构建一次：pageBuilds=%d unmounts=%d", pageBuilds, unmounts)
	}
	uiFontBefore := app.appearanceHost.FontsState().UiFontHandle
	if !uiFontBefore.Valid() {
		t.Fatal("初始挂载后 UI 字体输入框元素句柄应有效")
	}

	// 1. 切换浅色 -> 深色主题：配色卡片区与 UI 字体输入框绝不销毁重建，仅原位切换分组标题与预设。
	if err := tester.Click(m.SettingsThemeDark()); err != nil {
		t.Fatalf("点击深色主题卡失败：%v", err)
	}
	tester.Frame()
	if !darkMode || app.Prefs.Theme() != string(mygo.ThemeDark) {
		t.Fatalf("点击深色主题卡后状态未更新：darkMode=%v theme=%q", darkMode, app.Prefs.Theme())
	}
	if !tester.HasText(m.SettingsAppearanceDarkThemeGroup()) {
		t.Fatalf("切至深色主题后配色分组标题应原位切换为 %q", m.SettingsAppearanceDarkThemeGroup())
	}
	if app.appearanceHost.FontsState().UiFontHandle != uiFontBefore || !uiFontBefore.Valid() {
		t.Fatal("切至深色主题时配色区 UI 字体输入框被销毁重建，违反原位更新契约")
	}
	if *themeHits != 1 || *generalRevHits != 0 || *defaultModelsRevHits != 0 || *wideChatHits != 0 {
		t.Fatalf("切主题存在无关信号串扰：theme=%d general=%d defaultModels=%d wideChat=%d",
			*themeHits, *generalRevHits, *defaultModelsRevHits, *wideChatHits)
	}

	// 2. 点击深色预设 Moss、切换宽屏对话、切换减弱动效与使用指针光标，全程零页面重建、零串扰通用/默认模型/代码样式信号。
	if err := tester.Click("Moss"); err != nil {
		t.Fatalf("深色模式下点击 Moss 预设失败：%v", err)
	}
	tester.Frame()
	if app.Prefs.DarkAccentColor() != "#3ECF8E" {
		t.Fatalf("点击 Moss 后深色强调色应为 #3ECF8E，got=%q", app.Prefs.DarkAccentColor())
	}

	if err := tester.Click(m.SettingsChatWidthWide()); err != nil {
		t.Fatalf("切换宽屏对话失败：%v", err)
	}
	tester.Frame()
	if !app.Prefs.WideChat() || *wideChatHits != 1 {
		t.Fatalf("切换宽屏后状态或信号未命中：WideChat=%v wideChatHits=%d", app.Prefs.WideChat(), *wideChatHits)
	}

	if err := tester.Click(m.SettingsRunningIndicatorSpinner()); err != nil {
		t.Fatalf("切换运行指示样式失败：%v", err)
	}
	tester.Frame()
	if app.Prefs.RunningIndicator() != "spinner" {
		t.Fatalf("切换运行指示后状态未更新：RunningIndicator=%q", app.Prefs.RunningIndicator())
	}
	if !tester.HasText(m.SettingsAppearanceMotionEntryTitle()) || *reduceMotionHits != 0 {
		t.Fatalf("外观页应展示交互动效跳转入口且不误触发 ReduceMotion 信号，reduceHits=%d", *reduceMotionHits)
	}

	clickRoleByName(t, tester, ui.RoleSwitch, "使用指针光标")
	tester.Frame()
	if !app.Prefs.UsePointerCursorEnabled() || *pointerHits != 1 {
		t.Fatalf("切换使用指针光标失败：enabled=%v hits=%d", app.Prefs.UsePointerCursorEnabled(), *pointerHits)
	}

	if pageBuilds != 1 || unmounts != 0 {
		t.Fatalf("外观页连续交互期间页面根节点发生重建：pageBuilds=%d unmounts=%d", pageBuilds, unmounts)
	}
	if app.appearanceHost.FontsState().UiFontHandle != uiFontBefore || !uiFontBefore.Valid() {
		t.Fatal("外观页连续交互期间 UI 字体控件句柄发生重建")
	}
	if *generalRevHits != 0 || *defaultModelsRevHits != 0 || *codeStyleHits != 0 || *sectionHits != 0 || *openHits != 0 {
		t.Fatalf("外观开关触发了无关子域信号：general=%d defaultModels=%d codeStyle=%d section=%d open=%d",
			*generalRevHits, *defaultModelsRevHits, *codeStyleHits, *sectionHits, *openHits)
	}
	assertCleanDialogTestSignals(t, tester)
}

func TestSettingsFineGrainedDialogGeneralAndNavFontSizeZeroRebuild(t *testing.T) {
	updates := make(chan func(), 64)
	pref := prefs.DefaultPreferences()
	pref.ReduceMotion = "on"
	app := newSettingsApp(t, t.TempDir(), pref, func(fn func()) { updates <- fn })
	app.Settings.SetOpen(true)
	app.Settings.SetSection(statenav.SecGeneral)

	rootBuilds, unmounts := 0, 0
	var (
		autoTitleHits, showThinkingHits, collapseHits, sessionGroupsHits, notifyHits, notifySoundHits, keepAwakeHits *int
		appearanceRevHits, defaultModelsRevHits, retryRevHits, projectLayersHits                                     *int
		alwaysAllowHits, openHits, sectionHits, fontSizeHits, chatWsHits                                             *int
	)
	var previewSounds []state.AlertSoundKind
	app.Host.PlayAlertSound = func(kind state.AlertSoundKind) {
		previewSounds = append(previewSounds, kind)
	}

	tester := ui.NewTesterWith(func() {
		rootBuilds++
		ui.OnCleanup(func() { unmounts++ })
		app.winCtx = ui.Current()
		autoTitleHits = watchReaderHits(app.Prefs.AutoTitleEnabled)
		showThinkingHits = watchReaderHits(app.Prefs.ShowThinking)
		collapseHits = watchReaderHits(app.Prefs.CollapseProjectOnArchive)
		sessionGroupsHits = watchReaderHits(app.Prefs.IsSessionGroupsEnabled)
		notifyHits = watchReaderHits(app.Prefs.NotificationsEnabled)
		notifySoundHits = watchReaderHits(app.Prefs.NotificationSoundEnabled)
		keepAwakeHits = watchReaderHits(app.Prefs.KeepAwakeEnabled)
		appearanceRevHits = watchReaderHits(func() [3]any {
			return [3]any{app.Prefs.Theme(), app.Prefs.WideChat(), app.Prefs.UsePointerCursorEnabled()}
		})
		defaultModelsRevHits = watchReaderHits(func() [3]string {
			return [3]string{app.Prefs.Model(), app.Prefs.ImageModel(), app.Prefs.TitleModel()}
		})
		retryRevHits = watchReaderHits(func() uint64 {
			return prefs.RetryPolicyHash(app.Prefs.ResolvedRetryPolicy())
		})
		projectLayersHits = watchReaderHits(app.dialogHost.UIState().ProjectLayers.WatchRev)
		alwaysAllowHits = watchReaderHits(app.Settings.WatchAlwaysAllowRev)
		openHits = watchReaderHits(app.Settings.WatchOpen)
		sectionHits = watchReaderHits(app.Settings.WatchSection)
		fontSizeHits = watchReaderHits(app.Prefs.FontSizeValue)
		chatWsHits = watchReaderHits(app.Prefs.ChatWorkspaceRoot)

		palRes := theme.NewResolver(func() theme.Target {
			_ = app.Prefs.Theme()
			_ = app.Prefs.ReduceMotionMode()
			_ = app.Appearance.SkinRev()
			return theme.Target{
				Dark:     app.appearanceHost.ResolvedDarkTarget(),
				Accent:   prefs.AccentPresets[0].Color,
				Contrast: 0.5,
				Reduced:  true,
			}
		})
		theme.Bind(palRes)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			setdialog.BuildSettingsOverlay(&app.App, &app.dialogHost)
			setdialog.BuildSettingsExtOverlays(&app.App, &app.dialogHost)
		})
	}, 1240, 1400, ui.TesterOptions{Now: time.Now()})
	tester.SetLocale("zh-Hans")
	tester.Frame()

	m := locales.In("zh-Hans")
	if rootBuilds != 1 || unmounts != 0 {
		t.Fatalf("设置弹窗初始挂载计数异常：rootBuilds=%d unmounts=%d", rootBuilds, unmounts)
	}

	// 1. 依次点击通用页高频开关：仅对应细粒度信号递增，外观/默认模型/重试/项目分层/永久授权/导航信号全部为 0。
	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsAutoTitleTitle())
	tester.Frame()
	if app.Prefs.AutoTitleEnabled() || *autoTitleHits != 1 {
		t.Fatalf("切换自动标题开关失败：enabled=%v hits=%d", app.Prefs.AutoTitleEnabled(), *autoTitleHits)
	}
	if *showThinkingHits != 0 || *appearanceRevHits != 0 || *defaultModelsRevHits != 0 || *retryRevHits != 0 ||
		*projectLayersHits != 0 || *alwaysAllowHits != 0 || *openHits != 0 || *sectionHits != 0 {
		t.Fatalf("切换自动标题触发了无关信号：showThinking=%d appearance=%d defaultModels=%d retry=%d layers=%d aa=%d open=%d sec=%d",
			*showThinkingHits, *appearanceRevHits, *defaultModelsRevHits, *retryRevHits, *projectLayersHits, *alwaysAllowHits, *openHits, *sectionHits)
	}

	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsShowThinkingTitle())
	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsCollapseArchiveTitle())
	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsSessionGroupsTitle())
	tester.Frame()

	// 向下滚动通用页使底部桌面分组开关进入视口（新增终端偏好分组后桌面分组位置下移）。
	app.dialogHost.UIState().ScrollState().ScrollTo(0, 1100)
	tester.Frame()
	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsNotificationsTitle())
	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsNotificationSoundTitle())
	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsKeepAwakeTitle())
	tester.Frame()
	if !app.Prefs.ShowThinking() || !app.Prefs.CollapseProjectOnArchive() || app.Prefs.IsSessionGroupsEnabled() || app.Prefs.NotificationsEnabled() || !app.Prefs.NotificationSoundEnabled() || app.Prefs.KeepAwakeEnabled() {
		t.Fatalf("通用开关写回失败：showThinking=%v collapse=%v sessionGroups=%v notify=%v notifySound=%v keepAwake=%v",
			app.Prefs.ShowThinking(), app.Prefs.CollapseProjectOnArchive(), app.Prefs.IsSessionGroupsEnabled(), app.Prefs.NotificationsEnabled(), app.Prefs.NotificationSoundEnabled(), app.Prefs.KeepAwakeEnabled())
	}
	if *showThinkingHits != 1 || *collapseHits != 1 || *sessionGroupsHits != 1 || *notifyHits != 1 || *notifySoundHits != 1 || *keepAwakeHits != 1 {
		t.Fatalf("通用开关细粒度信号命中次数异常：showThinking=%d collapse=%d sessionGroups=%d notify=%d notifySound=%d keepAwake=%d",
			*showThinkingHits, *collapseHits, *sessionGroupsHits, *notifyHits, *notifySoundHits, *keepAwakeHits)
	}
	if len(previewSounds) != 1 || previewSounds[0] != state.AlertSoundPreview {
		t.Fatalf("开启后台提示音开关应触发一次试听提示音，实际=%v", previewSounds)
	}
	clickRoleByName(t, tester, ui.RoleSwitch, m.SettingsNotificationSoundTitle())
	tester.Frame()
	if app.Prefs.NotificationSoundEnabled() || *notifySoundHits != 2 || len(previewSounds) != 1 {
		t.Fatalf("关闭后台提示音开关不应再触发试听：enabled=%v hits=%d sounds=%v", app.Prefs.NotificationSoundEnabled(), *notifySoundHits, previewSounds)
	}

	// 2. 滚回行为分组使聊天临时工作区行进入视口，更新目录并点击「恢复默认」，验证原位更新且「恢复默认」按钮精确显隐。
	app.dialogHost.UIState().ScrollState().ScrollTo(0, 520)
	customRoot := filepath.Join(t.TempDir(), "scratch-root")
	app.Prefs.SetChatWorkspaceRoot(customRoot)
	app.SavePreferences()
	tester.Frame()
	if *chatWsHits != 1 || !hasTextContaining(tester, customRoot) || !tester.HasText("恢复默认") {
		t.Fatalf("更新聊天临时工作区后应原位刷新路径与恢复默认按钮：hits=%d custom=%q", *chatWsHits, customRoot)
	}
	if err := tester.Click("恢复默认"); err != nil {
		t.Fatalf("点击恢复默认聊天临时工作区失败：%v", err)
	}
	tester.Frame()
	if app.Prefs.ChatWorkspaceRoot() != "" || *chatWsHits != 2 || tester.HasText("恢复默认") {
		t.Fatalf("恢复默认后路径与按钮未原位复位：root=%q hits=%d", app.Prefs.ChatWorkspaceRoot(), *chatWsHits)
	}

	// 3. 修改字号（旧实现把 fontSize 塞进 navKey 会重建整个左侧导航栏并丢失导航焦点），
	// 验证聚焦左侧导航项后调整字号，根与导航均零重建且焦点不丢。
	app.Prefs.SetFontSize(16)
	app.SavePreferences()
	tester.Frame()
	if *fontSizeHits != 1 || *openHits != 0 || *sectionHits != 0 {
		t.Fatalf("调整字号应仅命中 FontSize 信号：fontSize=%d open=%d section=%d", *fontSizeHits, *openHits, *sectionHits)
	}
	if rootBuilds != 1 || unmounts != 0 {
		t.Fatalf("弹窗内连续切换通用开关与字号不应触发根重建：rootBuilds=%d unmounts=%d", rootBuilds, unmounts)
	}
	assertCleanDialogTestSignals(t, tester)
}

func TestSettingsFineGrainedDefaultModelsZeroPageRebuild(t *testing.T) {
	updates := make(chan func(), 64)
	pref := prefs.DefaultPreferences()
	pref.ReduceMotion = "on"
	app := newSettingsApp(t, t.TempDir(), pref, func(fn func()) { updates <- fn })

	chatOpts := []kit.ModelPickerOption{
		{ID: "anthropic/claude-haiku-4-5", ModelID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic", Window: "200K"},
		{ID: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "128K"},
	}
	imgOpts := []kit.ModelPickerOption{
		{ID: "openai/gpt-image-1", ModelID: "gpt-image-1", Name: "GPT Image 1", Provider: "OpenAI"},
	}
	app.Prefs.SetModel(chatOpts[0].ID)
	st := defaultmodels.NewState()
	st.MemoryLoaded = true
	st.MemoryAutoEnabled = true
	app.Settings.SetMemorySettings("", true)
	app.Prefs.SetSideChatDefaultModel("")

	host := defaultmodels.Host{
		DefaultChatModel:  app.Prefs.Model,
		DefaultImageModel: app.Prefs.ImageModel,
		TitleModel:        app.Prefs.TitleModel,
		MemoryModel:       app.Settings.WatchMemoryModel,
		SideChatModel:     app.Prefs.SideChatDefaultModel,
		ChatModels:        func() []kit.ModelPickerOption { _ = app.ModelCatalogRev(); return chatOpts },
		ImageModels:       func() []kit.ModelPickerOption { _ = app.ModelCatalogRev(); return imgOpts },
		EffectiveImageHint: func() string {
			_ = app.ModelCatalogRev()
			return imgOpts[0].Name
		},
		AutoTitleEnabled:  app.Prefs.AutoTitleEnabled,
		MemoryAvailable:   func() bool { return true },
		MemoryAutoEnabled: app.Settings.WatchMemoryAutoEnabled,
		Reduced:           func() bool { _ = app.Prefs.ReduceMotionMode(); return true },
		OnSelectChatModel: func(id string) {
			app.Prefs.SetModel(id)
			app.SavePreferences()
		},
		OnSelectImageModel: func(id string) {
			app.Prefs.SetImageModel(id)
			app.SavePreferences()
		},
		OnSelectTitleModel: func(id string) {
			app.Prefs.SetTitleModel(id)
			app.SavePreferences()
		},
		OnSelectMemoryModel: func(id string) error {
			app.Settings.SetMemorySettings(id, ui.Untrack(app.Settings.WatchMemoryAutoEnabled))
			return nil
		},
		OnSelectSideChatModel: func(id string) error {
			app.Prefs.SetSideChatDefaultModel(id)
			return nil
		},
	}

	m := locales.In("zh-Hans")
	pageBuilds, unmounts := 0, 0
	var appearanceRevHits, defaultModelsRevHits *int

	tester := ui.NewTesterWith(func() {
		pageBuilds++
		ui.OnCleanup(func() { unmounts++ })
		appearanceRevHits = watchReaderHits(func() [3]any {
			return [3]any{app.Prefs.Theme(), app.Prefs.WideChat(), app.Prefs.FontSizeValue()}
		})
		defaultModelsRevHits = watchReaderHits(func() [5]any {
			return [5]any{
				app.Prefs.Model(),
				app.Prefs.ImageModel(),
				app.Prefs.TitleModel(),
				app.Settings.WatchMemoryModel(),
				app.Prefs.SideChatDefaultModel(),
			}
		})
		pal := theme.Compute(false, theme.AccentBlue, 0.5)
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
			defaultmodels.BuildPage(st, host)
		})
		defaultmodels.BuildOverlays(st, host)
	}, 800, 800, ui.TesterOptions{Now: time.Now()})
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if pageBuilds != 1 || unmounts != 0 {
		t.Fatalf("默认模型页初始挂载异常：pageBuilds=%d unmounts=%d", pageBuilds, unmounts)
	}

	// 1. 交互点击切换默认对话模型：仅触发默认模型细粒度信号，零重建页面。
	if err := tester.Click("Claude Haiku 4.5"); err != nil {
		t.Fatalf("打开默认对话模型选择器失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("GPT-5 Mini"); err != nil {
		t.Fatalf("选择 GPT-5 Mini 失败：%v", err)
	}
	tester.Frame()
	if app.Prefs.Model() != "openai/gpt-5-mini" {
		t.Fatalf("默认对话模型未更新：prefs=%q", app.Prefs.Model())
	}

	// 2. 热切自动标题、记忆自动整理开关并更新侧边聊天默认模型：原位响应，页面根零重建且外观子域零触发。
	app.Prefs.SetAutoTitle(prefs.BoolPtr(false))
	app.SavePreferences()
	app.Settings.SetMemorySettings("", false)
	app.Prefs.SetSideChatDefaultModel("openai/gpt-5-mini")
	tester.Frame()

	joined := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{
		m.SettingsTitleModelDisabledHint(),
		m.SettingsMemoryModelDisabledHint(),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("关闭开关后默认模型页应原位展示提示 %q，texts=%q", want, joined)
		}
	}
	if pageBuilds != 1 || unmounts != 0 {
		t.Fatalf("切换默认模型与关联开关期间页面根节点发生重建：pageBuilds=%d unmounts=%d", pageBuilds, unmounts)
	}
	if *appearanceRevHits != 0 || *defaultModelsRevHits == 0 {
		t.Fatalf("默认模型子域信号隔离异常：appearanceRev=%d defaultModelsRev=%d", *appearanceRevHits, *defaultModelsRevHits)
	}
	assertCleanDialogTestSignals(t, tester)
}
