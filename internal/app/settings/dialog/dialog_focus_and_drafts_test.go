// dialog_focus_and_drafts_test.go 验证设置主弹窗、重试数字框连按、个性化/记忆二次打开清脏草稿与左侧导航图标色。
package dialog_test

import (
	"bytes"
	"image"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setdialog "plume/internal/app/settings/dialog"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/prefs"
	toolsext "plume/internal/core/agent/tools/ext"
	corememory "plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func hasTextFieldValue(tt *ui.Tester, want string) bool {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTextField && info.Value == want {
			return true
		}
	}
	return false
}

func hasTextContaining(tt *ui.Tester, sub string) bool {
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, sub) {
			return true
		}
	}
	return false
}

func TestRetryNumberFieldContinuousStepKeepsFocus(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	h.app.Settings.SetOpen(true)
	h.app.Settings.SetSection(statenav.SecGeneral)
	h.app.dialogHost.UIState().SetRetryOpenKind(llm.FailureNetwork)
	pol := h.app.Prefs.ResolvedRetryPolicy()
	pol.Network.Retries = llm.RetryInt(3)
	h.app.Prefs.SetRetryPolicy(&pol)
	h.settle()

	h.app.dialogHost.UIState().ScrollState().ScrollTo(0, 700)
	h.settle()

	// 找到「重试次数」数字框（RoleTextField / Label = "重试次数"）并点击聚焦。
	var timesBox ui.Rect
	found := false
	for _, info := range h.tester.AccessAll() {
		if info.Role == ui.RoleTextField && strings.Contains(info.Name, "重试次数") {
			timesBox = info.Bounds
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("找不到「重试次数」数值输入框，access=%+v", h.tester.AccessAll())
	}
	h.tester.ClickAt(ui.Point{X: timesBox.X + timesBox.W/2, Y: timesBox.Y + timesBox.H/2})
	h.tester.Frame()

	// 连续按 3 次 ↑ 与 1 次 ↓：不重建 NumberField、不失焦，数值从 3 → 4 → 5 → 6 → 5。
	for step, expected := range []int{4, 5, 6} {
		h.tester.Key(0, ui.KeyUp)
		h.tester.Frame()
		got := h.app.Prefs.ResolvedRetryPolicy().Network.Retries
		if got == nil || *got != expected {
			t.Fatalf("第 %d 次按 ↑ 后重试次数应为 %d，实际=%v", step+1, expected, got)
		}
	}
	h.tester.Key(0, ui.KeyDown)
	h.tester.Frame()
	got := h.app.Prefs.ResolvedRetryPolicy().Network.Retries
	if got == nil || *got != 5 {
		t.Fatalf("连续按 ↓ 后重试次数应回落至 5，实际=%v", got)
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestPersonalizationAndMemoryReopenDiscardsDirtyDraft(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	h.app.RT.Ext.ExtBundle = &toolsext.Bundle{
		Memory: corememory.NewStore(h.app.DataDir, nil),
	}
	// 写入已持久化的自定义指令，验证二次打开后丢弃脏草稿并还原持久化内容。
	h.app.Prefs.SetPersonalization(&prefs.PersonalizationPrefs{CustomInstructions: "persisted-instruction"})
	h.app.SavePreferences()
	h.app.Settings.SetOpen(true)
	h.app.Settings.SetSection(statenav.SecPersonalization)
	h.settle()

	pst := setdialog.PersonalizationStateForTest(&h.app.dialogHost)
	if pst.InstructionsDraft != "persisted-instruction" || !hasTextFieldValue(h.tester, "persisted-instruction") {
		t.Fatalf("首次打开个性化页应载入持久化指令，draft=%q access=%+v", pst.InstructionsDraft, h.tester.AccessAll())
	}
	// 模拟用户编辑出未保存的脏草稿。
	pst.InstructionsDraft = "unsaved-dirty-personalization"
	pst.Notify()
	h.settle()
	if !hasTextFieldValue(h.tester, "unsaved-dirty-personalization") {
		t.Fatalf("修改草稿后应反映在输入框中，draft=%q", pst.InstructionsDraft)
	}

	// 通过 Esc 关闭设置弹窗并再次打开个性化页：未保存脏草稿必须被丢弃并还原为持久化内容。
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.Settings.IsOpen() {
		t.Fatal("按 Esc 应关闭设置弹窗")
	}
	h.app.Settings.SetSection(statenav.SecPersonalization)
	h.app.Settings.SetOpen(true)
	h.settle()

	if pst.InstructionsDraft != "persisted-instruction" {
		t.Fatalf("二次打开个性化页应丢弃未保存脏草稿，got=%q want=%q", pst.InstructionsDraft, "persisted-instruction")
	}
	if hasTextFieldValue(h.tester, "unsaved-dirty-personalization") || !hasTextFieldValue(h.tester, "persisted-instruction") {
		t.Fatalf("二次打开个性化页输入框应回显持久化内容，draft=%q", pst.InstructionsDraft)
	}

	// 切到记忆页，制造未保存的新增记忆草稿后关闭再重开，验证草稿被清空。
	h.app.Settings.SetSection(statenav.SecMemory)
	h.settle()

	mst := setdialog.MemoryStateForTest(&h.app.dialogHost)
	mst.NewUserDraft = "unsaved-dirty-memory"
	mst.Notify()
	h.settle()
	if !hasTextFieldValue(h.tester, "unsaved-dirty-memory") {
		t.Fatalf("记忆页新增输入框应回显草稿，draft=%q", mst.NewUserDraft)
	}

	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.Settings.IsOpen() {
		t.Fatal("记忆页按 Esc 应关闭设置弹窗")
	}
	h.app.Settings.SetSection(statenav.SecMemory)
	h.app.Settings.SetOpen(true)
	h.settle()

	if mst.NewUserDraft != "" {
		t.Fatalf("二次打开记忆页应清空未保存草稿，got=%q", mst.NewUserDraft)
	}
	if hasTextFieldValue(h.tester, "unsaved-dirty-memory") {
		t.Fatalf("二次打开记忆页输入框不应残留脏草稿")
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestSettingsMainDialogNavIconExitModalAndShortcuts(t *testing.T) {
	updates := make(chan func(), 64)
	pref := prefs.DefaultPreferences()
	pref.ReduceMotion = "off"
	app := newSettingsApp(t, t.TempDir(), pref, func(fn func()) { updates <- fn })
	app.Settings.SetOpen(true)
	app.Settings.SetSection(statenav.SecGeneral)

	cmdKCount := 0
	newSessionCount := 0
	bgClicks := 0
	app.dialogHost.ToggleCmdK = func() { cmdKCount++ }
	app.dialogHost.OpenSession = func(id string) {
		if id == "" {
			newSessionCount++
		}
	}

	tester := ui.NewTester(func() {
		c := ui.Current()
		app.winCtx = c
		palRes := theme.NewResolver(func() theme.Target {
			_ = app.Appearance.SkinRev()
			_ = app.Prefs.ReduceMotionMode()
			return theme.Target{
				Dark:     c.Theme().Dark,
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  app.WatchReduceMotion(),
			}
		})
		theme.Bind(palRes)
		c.Root().Style(s.Background(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.Shell })))
		bgBtn := ui.ButtonBase().Key("settings-underlying-btn").Style(
			s.Position(s.Absolute), s.Left(4), s.Top(4), s.Width(100), s.Height(32),
		).Label("底层测试按钮")
		bgBtn.Children(func() { ui.Text("底层测试按钮").Style(s.FontSize(12)) })
		bgBtn.OnClick(func() { bgClicks++ })
		setdialog.BuildSettingsOverlay(&app.App, &app.dialogHost)
	}, 1180, 820)
	tester.SetLocale("zh-Hans")
	tester.SetDark(false)
	tester.SetPreferences(ui.Preferences{ReduceMotion: false})
	tester.Advance(240 * time.Millisecond)

	// 1. 弹窗开启期间，底层按钮被 .Modal() 置为 inert（不可点，且不暴露在可交互无障碍树中）。
	for _, info := range tester.AccessAll() {
		if info.Name == "底层测试按钮" {
			t.Fatalf("设置弹窗开启期间 .Modal() 应屏蔽底层按钮无障碍节点，实际仍存在：%#v", info)
		}
	}

	// 2. 切换章节后左侧导航图标色应实时变化（不再被挂载期 Untrack 冻死）。
	navIconRect := func(name string) image.Rectangle {
		t.Helper()
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == name && info.Bounds.X < 360 {
				x0 := int(info.Bounds.X) + 6
				y0 := int(info.Bounds.Y) + 4
				return image.Rect(x0, y0, x0+22, y0+24)
			}
		}
		t.Fatalf("找不到左侧导航按钮 %q", name)
		return image.Rectangle{}
	}
	genRect := navIconRect("常规")
	appRect := navIconRect("外观")
	genBefore := regionPix(tester.Image(), genRect)
	appBefore := regionPix(tester.Image(), appRect)

	app.Settings.SetSection(statenav.SecAppearance)
	tester.Advance(160 * time.Millisecond)
	genAfter := regionPix(tester.Image(), genRect)
	appAfter := regionPix(tester.Image(), appRect)
	if bytes.Equal(genBefore, genAfter) || bytes.Equal(appBefore, appAfter) {
		t.Fatal("切换设置章节后左侧导航图标色应实时更新，不得冻结在初始态")
	}

	// 3. 打开状态下 Cmd+K 应关闭设置并触发 ToggleCmdK；Cmd+N 应关闭设置并触发新建会话。
	tester.Key(ui.Cmd, ui.KeyK)
	tester.Frame()
	if app.Settings.IsOpen() || cmdKCount != 1 {
		t.Fatalf("设置弹窗内按 Cmd+K 应关闭设置并呼出命令面板：open=%v cmdKCount=%d", app.Settings.IsOpen(), cmdKCount)
	}

	tester.Advance(200 * time.Millisecond)
	app.Settings.SetOpen(true)
	tester.Advance(200 * time.Millisecond)

	tester.Key(ui.Cmd, ui.KeyN)
	tester.Frame()
	if app.Settings.IsOpen() || newSessionCount != 1 {
		t.Fatalf("设置弹窗内按 Cmd+N 应关闭设置并新建会话：open=%v newSessionCount=%d", app.Settings.IsOpen(), newSessionCount)
	}

	// 4. 开启态点击暗幕不会穿透到底层按钮；进入退场淡出期（仅推进 32ms，远小于 120ms 动画）后立即卸掉 .Modal()，底层窗口按钮立刻可点。
	tester.Advance(200 * time.Millisecond)
	app.Settings.SetOpen(true)
	tester.Advance(200 * time.Millisecond)

	tester.ClickAt(ui.Point{X: 30, Y: 16})
	tester.Frame()
	if bgClicks != 0 || app.Settings.IsOpen() {
		t.Fatalf("打开态点暗幕应拦截底层点击并关闭设置：bgClicks=%d open=%v", bgClicks, app.Settings.IsOpen())
	}

	// 此时正处于 120ms 退场淡出期（仅推进 32ms），.Modal() 与暗幕拦截已立即卸除，底层按钮应立刻响应。
	tester.Advance(32 * time.Millisecond)
	tester.ClickAt(ui.Point{X: 30, Y: 16})
	tester.Frame()
	if bgClicks != 1 {
		t.Fatalf("关闭设置弹窗后的退场淡出期内应立即卸掉 .Modal()，预期底层点击生效 bgClicks=1，实际=%d", bgClicks)
	}

	assertCleanDialogTestSignals(t, tester)
}

func TestSaveGlobalInstructionsSyncsPersonalizationState(t *testing.T) {
	h := newSettingsHarness(t)
	defer h.tester.Close()
	defer h.tester.SetLocale("")

	st := setdialog.PersonalizationState(&h.app.App, &h.app.dialogHost)
	st.InstructionsDraft = "old-draft"

	setdialog.SaveGlobalInstructions(&h.app.App, &h.app.dialogHost, "updated-from-knowledge")
	if got, _ := h.app.Prefs.ResolvedPersonalization(); got != "updated-from-knowledge" {
		t.Fatalf("Prefs 全局规范未写入：got=%q", got)
	}
	if st.InstructionsDraft != "updated-from-knowledge" {
		t.Fatalf("SaveGlobalInstructions 未同步到 personalization.State 草稿：got=%q", st.InstructionsDraft)
	}
}
