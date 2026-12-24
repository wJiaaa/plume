// window_chrome_layout_test.go 在任意宿主系统上覆盖三端（含 Mac 全屏与 Linux 按钮在左）主窗口顶行
// 的全量状态矩阵不重叠、窗口按钮区避让、中心点命中一致性、主卡片顶边 y=40 以及面板最窄宽度可用性。
package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
)

type chromeTestProfile struct {
	name          string
	goos          string
	bar           ui.TitleBar
	leftZone      float32
	rightZone     float32
	customButtons bool
}

var mainChromeProfiles = []chromeTestProfile{
	{
		name:     "mac",
		goos:     "darwin",
		bar:      ui.TitleBar{Height: 40, Left: 72, Bottom: 27, ControlsLeft: 12},
		leftZone: 72,
	},
	{
		name: "mac-fullscreen",
		goos: "darwin",
		bar:  ui.TitleBar{},
	},
	{
		name:          "windows",
		goos:          "windows",
		bar:           ui.TitleBar{},
		rightZone:     kit.WindowCaptionButtonWidth * 3,
		customButtons: true,
	},
	{
		name:      "linux-right",
		goos:      "linux",
		bar:       ui.TitleBar{Height: 40, Right: 110, Bottom: 40},
		rightZone: 110,
	},
	{
		name:     "linux-left",
		goos:     "linux",
		bar:      ui.TitleBar{Height: 40, Left: 110, Bottom: 40},
		leftZone: 110,
	},
}

func isWindowsCaptionBtnName(name string, m locales.Messages) bool {
	return name == m.WindowMinimizeLabel() ||
		name == m.WindowMaximizeLabel() ||
		name == m.WindowRestoreLabel() ||
		name == m.WindowCloseLabel()
}

func chromeButtonRects(tt *ui.Tester, topH float32) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Bounds.W <= 0.5 || info.Bounds.H <= 0.5 {
			continue
		}
		if info.Bounds.Y >= topH-0.5 || info.Bounds.Y+info.Bounds.H <= 0.5 {
			continue
		}
		switch info.Role {
		case ui.RoleButton, ui.RoleTab, ui.RoleLink, ui.RoleSwitch, ui.RoleMenuItem:
			out = append(out, info)
		}
	}
	return out
}

func rectsOverlapArea(a, b ui.Rect, tol float32) (bool, float32, float32) {
	ox := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	oy := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if ox > tol && oy > tol {
		return true, ox, oy
	}
	return false, ox, oy
}

func assertTopChromeInvariants(t *testing.T, h *harness, prof chromeTestProfile, winW float32, ctx string) {
	t.Helper()
	const (
		topH = kit.MainToolbarHeight
		tol  = float32(0.5)
	)
	m := locales.In("zh-Hans")
	if !h.app.mainFrameHandle.Valid() {
		t.Errorf("%s: main-frame 句柄无效", ctx)
	} else if frameY := h.app.mainFrameHandle.Bounds().Y; math.Abs(float64(frameY-topH)) > float64(tol) {
		t.Errorf("%s: 主卡片顶边 y=%.2f，预期 %.1f", ctx, frameY, topH)
	}

	btns := chromeButtonRects(h.tester, topH)
	winBtnCount := 0
	for i := 0; i < len(btns); i++ {
		a := btns[i]
		isWinBtn := prof.customButtons && isWindowsCaptionBtnName(a.Name, m)
		if isWinBtn {
			winBtnCount++
			if math.Abs(float64(a.Bounds.W-kit.WindowCaptionButtonWidth)) > float64(tol) || math.Abs(float64(a.Bounds.H-topH)) > float64(tol) {
				t.Errorf("%s: Windows 自绘按钮 %q 尺寸异常: %+v", ctx, a.Name, a.Bounds)
			}
			if a.Bounds.X < winW-prof.rightZone-tol || a.Bounds.X+a.Bounds.W > winW+tol {
				t.Errorf("%s: Windows 自绘按钮 %q 越出右上角按钮区 [%.1f, %.1f]: %+v", ctx, a.Name, winW-prof.rightZone, winW, a.Bounds)
			}
		} else {
			if prof.leftZone > 0 && a.Bounds.X < prof.leftZone-tol {
				t.Errorf("%s: 按钮 %q (%+v) 伸进左侧窗口按钮区 (leftZone=%.1f)", ctx, a.Name, a.Bounds, prof.leftZone)
			}
			if prof.rightZone > 0 && a.Bounds.X+a.Bounds.W > winW-prof.rightZone+tol {
				t.Errorf("%s: 按钮 %q (%+v) 伸进右侧窗口按钮区 (winW=%.1f rightZone=%.1f)", ctx, a.Name, a.Bounds, winW, prof.rightZone)
			}
		}
		for j := i + 1; j < len(btns); j++ {
			b := btns[j]
			if hit, ox, oy := rectsOverlapArea(a.Bounds, b.Bounds, tol); hit {
				t.Errorf("%s: 顶部按钮重叠 %.1f×%.1f: %q(%+v) vs %q(%+v)", ctx, ox, oy, a.Name, a.Bounds, b.Name, b.Bounds)
			}
		}
		// 中心点不得被窗口空白拖动区盖住；无重叠确保不被其他顶行交互控件遮挡。
		center := a.Bounds.Center()
		if h.tester.DragRegionAt(center) {
			t.Errorf("%s: 按钮 %q 中心 %+v 被窗口拖动区盖住", ctx, a.Name, center)
		}
	}
	if prof.customButtons {
		if winBtnCount != 3 {
			t.Errorf("%s: Windows 主窗口顶部应渲染 3 枚自绘按钮，实际 %d", ctx, winBtnCount)
		}
		if mr := h.tester.MaximizeButton(); math.Abs(float64(mr.W-kit.WindowCaptionButtonWidth)) > float64(tol) ||
			math.Abs(float64(mr.H-topH)) > float64(tol) || math.Abs(float64(mr.X-(winW-kit.WindowCaptionButtonWidth*2))) > float64(tol) {
			t.Errorf("%s: MaximizeButton() 区域异常: %+v (winW=%.1f)", ctx, mr, winW)
		}
	}
}

func assertPanelHeaderRequiredControls(t *testing.T, h *harness, ctx string, checkFullBtn bool) {
	t.Helper()
	m := locales.In("zh-Hans")
	diag := func() string {
		var parts []string
		for _, spec := range []struct {
			role ui.AccessRole
			name string
		}{
			{ui.RoleButton, m.ProjectPickerLabel()},
			{ui.RoleTabList, m.PanelTabListLabel()},
			{ui.RoleButton, m.PanelAddLabel()},
			{ui.RoleButton, m.PanelPopoutLabel()},
			{ui.RoleButton, m.PanelFullScreenLabel()},
			{ui.RoleButton, m.PanelExitFullScreenLabel()},
		} {
			if info, ok := h.tester.AccessByRole(spec.role, spec.name); ok {
				parts = append(parts, fmt.Sprintf("%s=%+v", spec.name, info.Bounds))
			}
		}
		return strings.Join(parts, " ")
	}
	tabList, ok := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
	if !ok || tabList.Bounds.W < 24 || tabList.Bounds.H <= 0.5 {
		t.Errorf("%s: 页签区 RoleTabList 宽度不足或不可见: ok=%v bounds=%+v [%s]", ctx, ok, tabList.Bounds, diag())
	}
	for _, label := range []string{m.PanelAddLabel(), m.PanelPopoutLabel()} {
		btn, ok := h.tester.AccessByRole(ui.RoleButton, label)
		if !ok || btn.Bounds.W <= 0.5 || btn.Bounds.H <= 0.5 {
			t.Errorf("%s: 面板顶行按钮 %q 缺失或被压没: ok=%v bounds=%+v [%s]", ctx, label, ok, btn.Bounds, diag())
		}
	}
	if checkFullBtn {
		btn, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelFullScreenLabel())
		if !ok {
			btn, ok = h.tester.AccessByRole(ui.RoleButton, m.PanelExitFullScreenLabel())
		}
		if !ok || btn.Bounds.W <= 0.5 || btn.Bounds.H <= 0.5 {
			t.Errorf("%s: 面板顶行全屏/退出全屏按钮缺失或被压没: ok=%v bounds=%+v [%s]", ctx, ok, btn.Bounds, diag())
		}
	}
}

func seedChromeGroup(t *testing.T, h *harness, groupName, projectDir string) (groupID, resolvedDir string) {
	t.Helper()
	call, modelID := openBotsShell(t, h)
	newBot := func(name, avatar string) string {
		var botRes struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &botRes)
		if botRes.Bot.ID == "" {
			t.Fatalf("建拍档 %s 失败", name)
		}
		return botRes.Bot.ID
	}
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatalf("创建测试项目目录失败: %v", err)
	}
	var created struct {
		Group struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Projects []struct {
				Dir string `json:"dir"`
			} `json:"projects"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{
		"name":     groupName,
		"members":  []string{fox, cat},
		"owner":    fox,
		"projects": []map[string]any{{"dir": projectDir}},
	}, &created)
	if created.Group.ID == "" {
		t.Fatal("建群失败")
	}
	resolvedDir = projectDir
	if len(created.Group.Projects) > 0 && created.Group.Projects[0].Dir != "" {
		resolvedDir = created.Group.Projects[0].Dir
	}
	return created.Group.ID, resolvedDir
}

func setupChromeHarness(t *testing.T, prof chromeTestProfile) (h *harness, chat1, chat2 string, groupName string) {
	t.Helper()
	h = newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.ReduceMotion = "on"
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.settle()

	s1 := seedTestSession(t, h, "对话顶栏测试会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查顶行布局与对齐"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "三端共用 40px 顶行，右侧按钮间距均匀。"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 1000},
	})
	s2 := seedTestSession(t, h, "分屏副会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "分屏右侧内容"}}, Timestamp: time.Now().UnixMilli() - 1000},
	})
	seedChromeSessionGroups(t, h, "分组顶栏会话")

	groupName = "顶栏验收群"
	seedChromeGroup(t, h, groupName, t.TempDir())
	h.applyUntil("群出现在侧栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupName)
	})
	if err := h.tester.Click(groupName); err != nil {
		t.Fatalf("进入群聊页失败：%v", err)
	}
	h.applyUntil("群聊页借用右侧面板出现开关", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleButton, locales.In("zh-Hans").PanelToggleOpen())
		return ok
	})
	// 在当前群聊和主对话各开一个文件标签供 panel=open/max 展示真实图标与操作按钮。
	openPreviewTabs(t, h, "group.go")
	h.setPanelOpen(false)
	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载主对话完成", func() bool {
		v := h.app.Views[s1.ID]
		return v != nil && !v.Loading
	})
	openPreviewTabs(t, h, "alpha.go")
	h.setPanelOpen(false)
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
	h.settle()
	return h, s1.ID, s2.ID, groupName
}

func applyChromeUpdateState(h *harness, mode string) {
	switch mode {
	case "none":
		h.app.HostRuntime.Upd = state.UpdateState{}
	case "available":
		h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
	case "downloading":
		h.app.HostRuntime.Upd = state.UpdateState{
			Status:     state.UpdateDownloading,
			Version:    "0.4.2",
			Total:      100 * 1024 * 1024,
			Downloaded: 65 * 1024 * 1024,
		}
	}
}

func TestMainWindowChromeLayoutMatrix(t *testing.T) {
	pages := []string{"chat", "newchat", "group", "market", "split"}
	sideStates := []bool{true, false}
	panelStates := []string{"closed", "open", "max"}
	updStates := []string{"none", "available", "downloading"}
	widths := []float32{1240, 900, 760}
	m := locales.In("zh-Hans")

	for _, prof := range mainChromeProfiles {
		t.Run(prof.name, func(t *testing.T) {
			h, s1, s2, groupName := setupChromeHarness(t, prof)
			checked := 0
			verifiedClickGroup := false
			verifiedClickChat := false
			verifiedClickMarket := false

			for _, page := range pages {
				// 切回干净基线再进目标页面。
				if h.app.stage != nil && h.app.stage.IsStageActive() {
					h.app.stage.SetEnabled(false)
				}
				panelframe.SetPanelMaximized(&h.app.panels.frame, false)
				h.setPanelOpen(false)
				switch page {
				case "chat":
					h.app.AgentRuntime.LeaveExtensions()
					h.app.LeavePluginRailPage()
					h.app.sessions.OpenSession(s1)
				case "newchat":
					h.app.AgentRuntime.LeaveExtensions()
					h.app.LeavePluginRailPage()
					h.app.sessions.OpenSession("")
				case "group":
					h.app.AgentRuntime.LeaveExtensions()
					h.app.actions.OpenRailPage(botsPageSurface)
					h.app.SidebarOpen = true
					h.tester.Resize(1240, 760)
					h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
					h.applyUntil("群出现在侧栏", func() bool {
						h.tester.Frame()
						return h.tester.HasText(groupName)
					})
					if err := h.tester.Click(groupName); err != nil {
						t.Fatalf("切回群聊页失败：%v", err)
					}
					h.applyUntil("群聊页面板开关就绪", func() bool {
						h.tester.Frame()
						_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
						return ok
					})
				case "market":
					h.app.LeavePluginRailPage()
					h.app.AgentRuntime.SidebarNav.OpenExtensions(&h.app.AgentRuntime.ExtensionsHub, stateext.TabSkills)
				case "split":
					h.app.AgentRuntime.LeaveExtensions()
					h.app.LeavePluginRailPage()
					h.app.sessions.OpenSession(s1)
					h.app.stage.SetEnabled(true)
					h.app.stage.OpenSplit(s2)
				}
				h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
				h.settle()

				for _, sideOpen := range sideStates {
					for _, panelSt := range panelStates {
						if page == "market" && panelSt != "closed" {
							continue
						}
						for _, upd := range updStates {
							for _, winW := range widths {
								ctx := fmt.Sprintf("%s/%s/side=%v/panel=%s/upd=%s/w=%.0f", prof.name, page, sideOpen, panelSt, upd, winW)
								h.app.SidebarOpen = sideOpen
								h.tester.Resize(winW, 760)
								applyChromeUpdateState(h, upd)
								switch panelSt {
								case "closed":
									panelframe.SetPanelMaximized(&h.app.panels.frame, false)
									h.setPanelOpen(false)
								case "open":
									panelframe.SetPanelMaximized(&h.app.panels.frame, false)
									h.setPanelOpen(true)
								case "max":
									h.setPanelOpen(true)
									panelframe.SetPanelMaximized(&h.app.panels.frame, true)
								}
								h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
								h.settle()
								assertTopChromeInvariants(t, h, prof, winW, ctx)
								if (page == "chat" || page == "group") && (panelSt == "open" || panelSt == "max") {
									// Windows/Linux 在 760 宽强开 248px 侧栏时，群聊页并排面板宽仅 254px，扣掉右侧窗口按钮与面板开关后物理可用宽不足 100px，
									// 该极端组合仅验 assertTopChromeInvariants（零重叠/零越界）；其余全部组合严格要求页签区宽 >= 24 且操作按钮完整可见。
									physicallyImpossibleGroup760 := page == "group" && panelSt == "open" && winW == 760 && sideOpen && prof.rightZone > 0
									if !physicallyImpossibleGroup760 {
										assertPanelHeaderRequiredControls(t, h, ctx, winW >= kit.CompactWindowWidth || panelSt == "max")
									}
								}
								checked++

								// 代表状态执行真实 Click 命中验证，确保点击面板开关/更新胶囊命中的就是它自己。
								if page == "group" && sideOpen && panelSt == "closed" && upd == "available" && winW == 1240 && !verifiedClickGroup {
									verifiedClickGroup = true
									if err := h.tester.Click(m.PanelToggleOpen()); err != nil {
										t.Errorf("%s: 点击打开面板失败：%v", ctx, err)
									} else {
										h.settle()
										if !h.app.panelCtrl.IsPanelOpen() {
											t.Errorf("%s: 点击打开面板后未展开", ctx)
										}
										h.setPanelOpen(false)
										h.app.Signals.Notify(kit.DomainPanel, kit.DomainLayout)
										h.settle()
									}
								}
								if page == "chat" && sideOpen && panelSt == "closed" && upd == "available" && winW == 1240 && !verifiedClickChat {
									verifiedClickChat = true
									if err := h.tester.Click("更新 v0.4.2"); err != nil {
										t.Errorf("%s: 点击更新胶囊失败：%v", ctx, err)
									} else {
										h.settle()
										h.app.HostRuntime.Upd.HeaderPopoverOpen = false
										h.app.Signals.Notify(kit.DomainOverlays)
										h.settle()
									}
								}
								if page == "market" && sideOpen && upd == "available" && winW == 1240 && !verifiedClickMarket {
									verifiedClickMarket = true
									if err := h.tester.Click("更新 v0.4.2"); err != nil {
										t.Errorf("%s: 市场页点击更新胶囊失败：%v", ctx, err)
									} else {
										h.settle()
										h.app.HostRuntime.Upd.HeaderPopoverOpen = false
										h.app.Signals.Notify(kit.DomainOverlays)
										h.settle()
									}
								}
							}
						}
					}
				}
			}
			t.Logf("%s: 核验 %d 个顶行组合全部通过", prof.name, checked)
		})
	}
}

func TestPanelMinWidthHeaderControlsVisibleAndClickable(t *testing.T) {
	m := locales.In("zh-Hans")
	targetProfiles := []chromeTestProfile{mainChromeProfiles[2], mainChromeProfiles[3]} // windows, linux-right
	pages := []string{"chat", "group"}
	widths := []float32{1240, 1000, 900}
	sideStates := []bool{true, false}

	for _, prof := range targetProfiles {
		for _, page := range pages {
			t.Run(prof.name+"/"+page, func(t *testing.T) {
				h := newHarness(t)
				h.app.platformOS = prof.goos
				h.app.Prefs.ReduceMotion = "on"
				h.app.Prefs.PanelWidth = 10
				h.app.Prefs.PanelSessions = map[string]state.SavedPanelState{}
				h.tester.SetLocale("zh-Hans")
				h.tester.SetTitleBar(prof.bar)
				h.settle()

				tabName := "narrow.go"
				if page == "chat" {
					s1 := seedTestSession(t, h, "最窄面板顶栏验证", []llm.Message{
						{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}, Timestamp: time.Now().UnixMilli() - 1000},
					})
					h.app.Prefs.PanelSessions[s1.ID] = state.SavedPanelState{Width: 10}
					h.app.sessions.OpenSession(s1.ID)
					h.applyUntil("加载会话完成", func() bool {
						v := h.app.Views[s1.ID]
						return v != nil && !v.Loading
					})
					openPreviewTabs(t, h, tabName)
				} else {
					tabName = "group-narrow.go"
					const groupName = "最窄面板群"
					groupID, resolvedDir := seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), "narrow-project-dir"))
					scopeKey := state.PanelScopeKey(botsPageSurface, groupID)
					h.app.Prefs.PanelSessions[scopeKey] = state.SavedPanelState{Width: 10}
					h.app.SetGitStatusSnapshot(resolvedDir, gitutil.Status{IsRepo: true, Branch: "main"})
					h.applyUntil("群出现在侧栏", func() bool {
						h.tester.Frame()
						return h.tester.HasText(groupName)
					})
					if err := h.tester.Click(groupName); err != nil {
						t.Fatalf("进入群聊页失败：%v", err)
					}
					h.applyUntil("群聊页面板开关就绪", func() bool {
						h.tester.Frame()
						_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
						return ok
					})
					openPreviewTabs(t, h, tabName)
				}

				for _, winW := range widths {
					for _, sideOpen := range sideStates {
						ctx := fmt.Sprintf("%s/%s/w=%.0f/side=%v", prof.name, page, winW, sideOpen)
						h.app.SidebarOpen = sideOpen
						h.tester.Resize(winW, 760)
						h.setPanelOpen(true)
						h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainComposer)
						h.settle()

						inlineOpen := sideOpen && winW >= kit.CompactWindowWidth
						sideW := float32(0)
						leftInset := kit.CardInset
						if inlineOpen {
							sideW = kit.SidebarDefaultWidth
							leftInset = 0
						}
						availW := winW - sideW - leftInset - kit.CardInset
						stacked := page != "group" && panelframe.ShouldStackSinglePanel(&h.app.App, availW, 760-kit.MainToolbarHeight-kit.CardInset-1, false, prof.rightZone)

						if !stacked {
							gotW, minW, _ := panelframe.PanelWidthFor(&h.app.panels.frame, winW, sideW, prof.rightZone)
							wantMin := kit.PanelMinWidth + prof.rightZone
							if availW < kit.ContentMinWidth+wantMin {
								wantMin = min(wantMin, availW*0.5)
							}
							if math.Abs(float64(minW-wantMin)) > 0.5 || math.Abs(float64(gotW-wantMin)) > 0.5 {
								t.Fatalf("%s: 面板未压到理论最窄宽: gotW=%.1f minW=%.1f want=%.1f availW=%.1f", ctx, gotW, minW, wantMin, availW)
							}
						}

						tabList, ok := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
						if !ok || tabList.Bounds.W < 24 || tabList.Bounds.H <= 0.5 {
							t.Fatalf("%s: 最窄面板页签区 RoleTabList 宽不足 24 或不可见 (stacked=%v ok=%v bounds=%+v)", ctx, stacked, ok, tabList.Bounds)
						}
						if !stacked {
							if tabList.Bounds.Y >= kit.MainToolbarHeight-0.5 {
								t.Fatalf("%s: 并排态页签区应在顶行 40px 内，实际 %+v", ctx, tabList.Bounds)
							}
							if tabList.Bounds.X+tabList.Bounds.W > winW-prof.rightZone+0.5 {
								t.Fatalf("%s: 页签区伸进窗口按钮区 (rightZone=%.1f): %+v", ctx, prof.rightZone, tabList.Bounds)
							}
						} else if tabList.Bounds.Y < kit.MainToolbarHeight-0.5 {
							t.Fatalf("%s: 上下堆叠态页签区应在卡片内 (y>=40)，实际 %+v", ctx, tabList.Bounds)
						}

						labels := []string{m.PanelAddLabel(), m.PanelPopoutLabel(), m.PanelFullScreenLabel()}
						rects := []ui.Rect{tabList.Bounds}
						names := []string{m.PanelTabListLabel()}
						if page == "group" {
							switcher, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
							if !ok || switcher.Bounds.W <= 0.5 || switcher.Bounds.H <= 0.5 {
								t.Fatalf("%s: 群聊页最窄面板缺少项目切换器: ok=%v bounds=%+v", ctx, ok, switcher.Bounds)
							}
							rects = append(rects, switcher.Bounds)
							names = append(names, m.ProjectPickerLabel())
						}
						for _, lbl := range labels {
							r, ok := h.tester.Find(lbl)
							if !ok || r.W <= 0.5 || r.H <= 0.5 {
								t.Fatalf("%s: 最窄面板缺少可见控件 %q (stacked=%v rect=%+v)", ctx, lbl, stacked, r)
							}
							if !stacked {
								if r.Y >= kit.MainToolbarHeight-0.5 {
									t.Fatalf("%s: 并排态控件 %q 应在顶行 40px 内，实际 %+v", ctx, lbl, r)
								}
								if r.X+r.W > winW-prof.rightZone+0.5 {
									t.Fatalf("%s: 控件 %q 伸进窗口按钮区 (rightZone=%.1f): %+v", ctx, lbl, prof.rightZone, r)
								}
								if h.tester.DragRegionAt(r.Center()) {
									t.Fatalf("%s: 控件 %q 中心被拖动区覆盖: %+v", ctx, lbl, r)
								}
							} else if r.Y < kit.MainToolbarHeight-0.5 {
								t.Fatalf("%s: 上下堆叠态控件 %q 应在卡片内 (y>=40)，实际 %+v", ctx, lbl, r)
							}
							rects = append(rects, r)
							names = append(names, lbl)
						}
						for i := 0; i < len(rects); i++ {
							for j := i + 1; j < len(rects); j++ {
								if hit, ox, oy := rectsOverlapArea(rects[i], rects[j], 0.5); hit {
									t.Fatalf("%s: 最窄面板控件 %q 与 %q 重叠 %.1f×%.1f: %+v vs %+v", ctx, names[i], names[j], ox, oy, rects[i], rects[j])
								}
							}
						}
						// 真实点击「最大化」验证可点且立即响应，再复原。
						if err := h.tester.Click(m.PanelFullScreenLabel()); err != nil {
							t.Fatalf("%s: 最窄面板点击「%s」失败: %v", ctx, m.PanelFullScreenLabel(), err)
						}
						h.settle()
						if !h.app.panelCtrl.IsMaximized() {
							t.Fatalf("%s: 最窄面板点击「%s」后未进入全屏", ctx, m.PanelFullScreenLabel())
						}
						panelframe.SetPanelMaximized(&h.app.panels.frame, false)
						h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
						h.settle()
					}
				}
			})
		}
	}
}

func TestScopeSwitcherKeepsNaturalWidthWhenTabsOverflow(t *testing.T) {
	m := locales.In("zh-Hans")
	prof := mainChromeProfiles[0] // mac
	h := newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.ReduceMotion = "on"
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SidebarOpen = true
	h.settle()

	const (
		groupName = "切换器不缩群"
		branch    = "feature/chrome-toprow-shrink"
	)
	groupID, resolvedDir := seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), "long-project-workspace"))
	scopeKey := state.PanelScopeKey(botsPageSurface, groupID)
	h.app.Prefs.PanelSessions = map[string]state.SavedPanelState{scopeKey: {Width: 420}}
	h.app.SetGitStatusSnapshot(resolvedDir, gitutil.Status{IsRepo: true, Branch: branch})
	h.applyUntil("群出现在侧栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupName)
	})
	if err := h.tester.Click(groupName); err != nil {
		t.Fatalf("进入群聊页失败: %v", err)
	}
	h.applyUntil("群聊页面板开关就绪", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
		return ok
	})

	measure := func(label string) (switcherW, tabListW float32) {
		h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel, kit.DomainComposer)
		h.settle()
		sw, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
		if !ok || sw.Bounds.W <= 0.5 {
			t.Fatalf("%s: 找不到项目切换器: ok=%v bounds=%+v", label, ok, sw.Bounds)
		}
		tl, ok := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
		if !ok || tl.Bounds.W < 24 {
			t.Fatalf("%s: 页签区 RoleTabList 异常: ok=%v bounds=%+v", label, ok, tl.Bounds)
		}
		return sw.Bounds.W, tl.Bounds.W
	}

	gotPanelW, _, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, kit.SidebarDefaultWidth, prof.rightZone)
	if math.Abs(float64(gotPanelW-420)) > 0.5 {
		t.Fatalf("Mac 1240 宽设定面板应为 420，实际 %.1f", gotPanelW)
	}

	// 1 个页签：先在面板最大化（充足宽度）下读取切换器自然宽，再在 420 宽下量一次。
	openPreviewTabs(t, h, "first-preview-file.go")
	if sc := h.app.PanelScope(); sc != nil && sc.Dir != "" {
		h.app.SetGitStatusSnapshot(sc.Dir, gitutil.Status{IsRepo: true, Branch: branch})
		h.app.Signals.Notify(kit.DomainPanel, kit.DomainComposer)
		h.settle()
	}
	if !h.tester.HasText(branch) {
		t.Fatalf("项目切换器未渲染预期长分支名 %q", branch)
	}
	panelframe.SetPanelMaximized(&h.app.panels.frame, true)
	naturalW, _ := measure("max-1tab")
	panelframe.SetPanelMaximized(&h.app.panels.frame, false)
	w1, tabsW1 := measure("open-1tab")

	// 3 个页签：确认 420 宽下确实触发页签收缩，但切换器宽度仍等于自然宽且与 1 个页签相差 ≤ 0.5px。
	openPreviewTabs(t, h, "second-preview-file.go", "third-preview-file.go")
	panelframe.SetPanelMaximized(&h.app.panels.frame, true)
	naturalW3, tabsNaturalW3 := measure("max-3tabs")
	panelframe.SetPanelMaximized(&h.app.panels.frame, false)
	w3, tabsW3 := measure("open-3tabs")

	if tabsW3 >= tabsNaturalW3-1 {
		t.Fatalf("3 个页签在 420 宽面板下应触发收缩: tabsW3=%.2f tabsNaturalW3=%.2f (tabsW1=%.2f)", tabsW3, tabsNaturalW3, tabsW1)
	}
	if math.Abs(float64(naturalW-naturalW3)) > 0.5 {
		t.Fatalf("切换器自然宽不应随页签数量变化: naturalW=%.2f naturalW3=%.2f", naturalW, naturalW3)
	}
	if math.Abs(float64(w1-w3)) > 0.5 {
		t.Fatalf("1 个与 3 个页签下项目切换器宽度相差超过 0.5px: w1=%.2f w3=%.2f natural=%.2f", w1, w3, naturalW)
	}
	if math.Abs(float64(w1-naturalW)) > 0.5 || math.Abs(float64(w3-naturalW)) > 0.5 {
		t.Fatalf("项目切换器被压窄: natural=%.2f w1=%.2f w3=%.2f", naturalW, w1, w3)
	}
	t.Logf("natural=%.2f w1=%.2f w3=%.2f tabsW1=%.2f tabsW3=%.2f tabsNaturalW3=%.2f", naturalW, w1, w3, tabsW1, tabsW3, tabsNaturalW3)
}

func saveChromeShot(t *testing.T, h *harness, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	path := filepath.Join(dir, name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建截图失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, h.tester.Image()); err != nil {
		t.Fatalf("编码截图失败: %v", err)
	}
	t.Logf("saved shot: %s", path)
}

func TestDumpWindowChromeScreenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_CHROME_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_CHROME_SHOTS，跳过截图导出")
	}
	m := locales.In("zh-Hans")
	for _, prof := range mainChromeProfiles {
		h, s1, _, groupName := setupChromeHarness(t, prof)
		h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
		h.tester.Resize(1240, 760)
		h.tester.SetDark(false)

		switch prof.name {
		case "mac-fullscreen":
			h.app.SidebarOpen = false
			h.setPanelOpen(false)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
			h.settle()
			saveChromeShot(t, h, dir, "mac_fullscreen_chat")
			continue
		case "linux-left":
			h.app.SidebarOpen = true
			h.setPanelOpen(false)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
			h.settle()
			saveChromeShot(t, h, dir, "linux_left_chat")
			continue
		}

		// 三端 × {对话页, 群聊页} × {侧栏开且面板收, 侧栏收且面板开}
		for _, page := range []string{"chat", "group"} {
			if page == "chat" {
				h.app.LeavePluginRailPage()
				h.app.sessions.OpenSession(s1)
			} else {
				h.app.actions.OpenRailPage(botsPageSurface)
				h.app.SidebarOpen = true
				h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
				h.applyUntil("群出现在侧栏", func() bool {
					h.tester.Frame()
					return h.tester.HasText(groupName)
				})
				if err := h.tester.Click(groupName); err != nil {
					t.Fatalf("%s 进入群聊页失败: %v", prof.name, err)
				}
				h.applyUntil("群聊页就绪", func() bool {
					h.tester.Frame()
					_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
					return ok
				})
			}
			for _, layout := range []struct {
				tag       string
				sideOpen  bool
				panelOpen bool
			}{
				{"side_open_panel_closed", true, false},
				{"side_closed_panel_open", false, true},
			} {
				h.app.SidebarOpen = layout.sideOpen
				h.setPanelOpen(layout.panelOpen)
				h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
				h.settle()
				saveChromeShot(t, h, dir, fmt.Sprintf("%s_%s_%s", prof.name, page, layout.tag))
			}
		}

		if prof.name == "windows" {
			h.app.LeavePluginRailPage()
			h.app.sessions.OpenSession(s1)
			h.settle()
			h.app.SidebarOpen = true
			h.setPanelOpen(false)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.tester.SetDark(true)
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays, kit.DomainTheme)
			h.settle()
			saveChromeShot(t, h, dir, "windows_chat_dark")
		}
	}
}

func seedChromeSessionGroups(t *testing.T, h *harness, groupedTitle string) {
	t.Helper()
	h.app.Prefs.SetSessionGroupsEnabled(true)
	h.app.SessionList.Groups.Items = []session.Group{
		{ID: "g1", Name: "冲刺组"},
		{ID: "g2", Name: "调研组"},
	}
	seedNamedGroupSession(t, h, "g1", groupedTitle)
	refreshHarnessSessions(t, h)
}

type chromeTSXStaged struct {
	dir    string
	gen    string
	assets []pluginapi.AssetDigest
}

type chromeTSXFakeRuntime struct {
	mu     sync.Mutex
	staged map[string]chromeTSXStaged
	mounts atomic.Int32
}

func newChromeTSXFakeRuntime() *chromeTSXFakeRuntime {
	return &chromeTSXFakeRuntime{staged: map[string]chromeTSXStaged{}}
}

func (r *chromeTSXFakeRuntime) stage(t *testing.T, pluginID, gen string, files map[string]string) {
	t.Helper()
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("创建 TSX 目录失败: %v", err)
	}
	assets := make([]pluginapi.AssetDigest, 0, len(files))
	for name, src := range files {
		raw := []byte(src)
		if err := os.WriteFile(filepath.Join(uiDir, name), raw, 0o600); err != nil {
			t.Fatalf("写入 %s 失败: %v", name, err)
		}
		sum := sha256.Sum256(raw)
		assets = append(assets, pluginapi.AssetDigest{
			Path:   "ui/" + name,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(raw)),
		})
	}
	r.mu.Lock()
	r.staged[pluginID] = chromeTSXStaged{dir: uiDir, gen: gen, assets: assets}
	r.mu.Unlock()
}

func (r *chromeTSXFakeRuntime) StagedUIAssets(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.staged[pluginID]
	return f.dir, f.gen, append([]pluginapi.AssetDigest(nil), f.assets...), ok
}

func (r *chromeTSXFakeRuntime) MountUI(context.Context, string, pluginapi.UIMountRequest) (json.RawMessage, string, error) {
	r.mounts.Add(1)
	return json.RawMessage(`{"mounted":true}`), "inst-chrome-tsx-1", nil
}

func (r *chromeTSXFakeRuntime) UnmountUI(context.Context, string, string, pluginapi.UIUnmountBody) error {
	return nil
}

func (r *chromeTSXFakeRuntime) InvokeUIRPC(context.Context, string, string, uint64, pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
}

func (r *chromeTSXFakeRuntime) InvokeCapability(context.Context, string, pluginapi.Capability, string, string, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}

const chromeTSXMarker = "TSX-KEEPALIVE-BODY"
const chromeTSXBtnText = "TSX-INC"

func setupChromeTSXRailHarness(t *testing.T, prof chromeTestProfile, reduceMotion string) (h *harness, chatID, pageKey string, rt *chromeTSXFakeRuntime) {
	t.Helper()
	h = newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.ReduceMotion = reduceMotion
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SidebarOpen = true
	h.settle()

	s1 := seedTestSession(t, h, "插件页对照会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查常驻 TSX 插件独立页"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已挂载常驻视图。"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 1000},
	})
	seedChromeSessionGroups(t, h, "分组里的会话")

	const (
		pluginID = "com.acme.chrome-tsx"
		slotID   = "workspace"
	)
	pageKey = "ext:" + pluginID + ":" + slotID
	rt = newChromeTSXFakeRuntime()
	pageSrc := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton } from "mygo/go"

export default function ChromeTSXPage() {
  const [count, setCount] = createSignal(0)
  return (
    <Column style={{ width: "fill", height: "fill", padding: 20, gap: 10 }}>
      <Text>` + chromeTSXMarker + `</Text>
      <Text>{() => "tsx-count:" + String(count())}</Text>
      <PlumeButton text="` + chromeTSXBtnText + `" onClick={() => setCount(count() + 1)} />
    </Column>
  )
}
`
	rt.stage(t, pluginID, "gen-1", map[string]string{"Page.tsx": pageSrc})
	mgr := pluginui.NewManager(pluginui.ManagerConfig{
		Runtime:     rt,
		SessionIDFn: func() string { return s1.ID },
	})
	t.Cleanup(mgr.Close)
	adapter := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{{
				PluginID:     pluginID,
				Origin:       "market",
				DisplayName:  "常驻插件",
				Generation:   "gen-1",
				EnabledOrder: 1,
				Slot: pluginapi.UISlotDecl{
					Kind:         pluginapi.UISlotPage,
					ID:           slotID,
					Title:        "常驻插件",
					Icon:         "layers",
					Presentation: pluginapi.PresentationTSX,
					Entry:        "ui/Page.tsx",
				},
			}}
		},
	})
	h.app.pluginUIMgr = mgr
	h.app.extUI = adapter
	// buildTSXRailKeepAliveHost 在首次建树时读取 a.extUI，需在挂载完 extUI 后重建 Tester 以贴合真实启动顺序。
	h.replaceTester(func() *ui.Tester {
		return ui.NewTester(func() {
			h.viewRuns++
			h.ctx = ui.Current()
			h.app.view()
		}, 1240, 760)
	})
	h.app.platformOS = prof.goos
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	t.Cleanup(func() {
		adapter.CloseTSXHost()
		h.app.extUI = nil
	})
	projDir := t.TempDir()
	h.app.declareRailPanelScope(pageKey, state.PanelScope{
		Key:      "tsx-scope-1",
		Default:  projDir,
		Projects: []state.PanelScopeProject{{ID: "p1", Name: "常驻插件项目", Dir: projDir}},
	})
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel)
	h.settle()
	return h, s1.ID, pageKey, rt
}

func waitChromeTSXText(t *testing.T, h *harness, want string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		pumpHarnessUpdates(h)
		h.tester.Frame()
		if h.tester.HasText(want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待 TSX 文本 %q 超时", want)
}

func assertTSXHiddenUnreachable(t *testing.T, h *harness, ctx string) {
	t.Helper()
	if h.tester.HasText(chromeTSXMarker) {
		t.Errorf("%s: 切走后仍看得见 %q", ctx, chromeTSXMarker)
	}
	for _, info := range h.tester.AccessAll() {
		if info.Bounds.W <= 0.5 || info.Bounds.H <= 0.5 {
			continue
		}
		if info.Name == chromeTSXMarker || info.Name == chromeTSXBtnText || strings.HasPrefix(info.Name, "tsx-count:") {
			t.Errorf("%s: 切走后读屏仍能读到隐藏 TSX 元素 %q (%+v)", ctx, info.Name, info.Bounds)
		}
	}
}

func assertPanelTabsWithinList(t *testing.T, h *harness, ctx string, checkMaxWidth bool) {
	t.Helper()
	m := locales.In("zh-Hans")
	tl, ok := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
	if !ok || tl.Bounds.W < 24 {
		return
	}
	for _, info := range h.tester.AccessAll() {
		if info.Role != ui.RoleTab || info.Bounds.W <= 0.5 || info.Bounds.H <= 0.5 || info.Bounds.Y >= kit.MainToolbarHeight-0.5 {
			continue
		}
		if info.Bounds.X < tl.Bounds.X-1 || info.Bounds.X+info.Bounds.W > tl.Bounds.X+tl.Bounds.W+1 {
			t.Errorf("%s: 标签 %q (%+v) 溢出页签容器 %+v", ctx, info.Name, info.Bounds, tl.Bounds)
		}
		if checkMaxWidth && info.Bounds.W > 144+64 {
			t.Errorf("%s: 标签 %q 宽度 %.1f 超出文字上限 144+图标留白", ctx, info.Name, info.Bounds.W)
		}
	}
}

func TestTSXRailKeepAliveChromeLayoutMatrix(t *testing.T) {
	sideStates := []bool{true, false}
	panelStates := []string{"closed", "open", "max"}
	updStates := []string{"none", "available", "downloading"}
	widths := []float32{1240, 900, 760}

	for _, prof := range mainChromeProfiles {
		t.Run(prof.name, func(t *testing.T) {
			h, chatID, pageKey, rt := setupChromeTSXRailHarness(t, prof, "on")
			h.app.actions.OpenRailPage(pageKey)
			waitChromeTSXText(t, h, chromeTSXMarker)
			waitChromeTSXText(t, h, "tsx-count:0")
			openPreviewTabs(t, h,
				"alpha-very-long-preview-tab-one.go",
				"beta-very-long-preview-tab-two.go",
				"gamma-very-long-preview-tab-three.go",
			)
			h.setPanelOpen(false)
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
			h.settle()

			checked := 0
			for _, sideOpen := range sideStates {
				for _, panelSt := range panelStates {
					for _, upd := range updStates {
						for _, winW := range widths {
							ctx := fmt.Sprintf("%s/tsx-rail/side=%v/panel=%s/upd=%s/w=%.0f", prof.name, sideOpen, panelSt, upd, winW)
							h.app.SidebarOpen = sideOpen
							h.tester.Resize(winW, 760)
							applyChromeUpdateState(h, upd)
							switch panelSt {
							case "closed":
								panelframe.SetPanelMaximized(&h.app.panels.frame, false)
								h.setPanelOpen(false)
							case "open":
								panelframe.SetPanelMaximized(&h.app.panels.frame, false)
								h.setPanelOpen(true)
							case "max":
								h.setPanelOpen(true)
								panelframe.SetPanelMaximized(&h.app.panels.frame, true)
							}
							h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
							h.settle()

							assertTopChromeInvariants(t, h, prof, winW, ctx)
							if panelSt != "max" {
								bodyRect, ok := h.tester.Find(chromeTSXMarker)
								if !ok || bodyRect.Y < kit.MainToolbarHeight-0.5 {
									t.Errorf("%s: 常驻 TSX 页正文应从 y=%.0f 以下开始: ok=%v rect=%+v", ctx, kit.MainToolbarHeight, ok, bodyRect)
								}
							} else {
								assertTSXHiddenUnreachable(t, h, ctx+"/maximized")
							}
							if panelSt == "open" || panelSt == "max" {
								physicallyImpossible760 := panelSt == "open" && winW == 760 && sideOpen && prof.rightZone > 0
								if !physicallyImpossible760 {
									assertPanelHeaderRequiredControls(t, h, ctx, winW >= kit.CompactWindowWidth || panelSt == "max")
								}
								assertPanelTabsWithinList(t, h, ctx, panelSt == "open" && winW == 1240)
							}
							checked++
						}
					}
				}
			}

			// 切走再切回：校验切走后不可见/不可点/读屏不可读，切回首帧不闪不移位且保留状态。
			panelframe.SetPanelMaximized(&h.app.panels.frame, false)
			h.app.SidebarOpen = true
			h.tester.Resize(1240, 760)
			h.setPanelOpen(true)
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel)
			h.settle()
			if err := h.tester.Click(chromeTSXBtnText); err != nil {
				t.Fatalf("%s: 点击 TSX 按钮失败: %v", prof.name, err)
			}
			waitChromeTSXText(t, h, "tsx-count:1")
			origBody, ok := h.tester.Find(chromeTSXMarker)
			if !ok {
				t.Fatalf("%s: 找不到 TSX 正文标记", prof.name)
			}
			origBtn, ok := h.tester.AccessByRole(ui.RoleButton, chromeTSXBtnText)
			if !ok {
				t.Fatalf("%s: 找不到 TSX 按钮", prof.name)
			}

			h.app.sessions.OpenSession(chatID)
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
			h.settle()
			assertTSXHiddenUnreachable(t, h, prof.name+"/tsx-left")
			h.tester.ClickAt(origBtn.Bounds.Center())
			h.settle()

			// 切回后第 1 帧直接校验位置、内容与计数（不等待 settle）。
			h.app.actions.OpenRailPage(pageKey)
			pumpHarnessUpdates(h)
			h.tester.Frame()
			if !h.tester.HasText(chromeTSXMarker) || !h.tester.HasText("tsx-count:1") {
				t.Fatalf("%s: 切回 TSX 页首帧闪烁丢失内容或被隐藏点击误改计数", prof.name)
			}
			backBody, ok := h.tester.Find(chromeTSXMarker)
			if !ok || math.Abs(float64(backBody.X-origBody.X)) > 0.5 || math.Abs(float64(backBody.Y-origBody.Y)) > 0.5 {
				t.Fatalf("%s: 切回 TSX 页首帧正文位移: orig=%+v back=%+v", prof.name, origBody, backBody)
			}
			backBtn, ok := h.tester.AccessByRole(ui.RoleButton, chromeTSXBtnText)
			if !ok || math.Abs(float64(backBtn.Bounds.X-origBtn.Bounds.X)) > 0.5 || math.Abs(float64(backBtn.Bounds.Y-origBtn.Bounds.Y)) > 0.5 {
				t.Fatalf("%s: 切回 TSX 页首帧按钮位移: orig=%+v back=%+v", prof.name, origBtn.Bounds, backBtn.Bounds)
			}
			if rt.mounts.Load() != 1 {
				t.Fatalf("%s: 保活 TSX 页切走切回不应重建挂载，mounts=%d", prof.name, rt.mounts.Load())
			}
			t.Logf("%s: tsx-rail 核验 %d 个组合 + 保活切走切回全部通过", prof.name, checked)
		})
	}
}

func TestDumpChrome4Screenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_CHROME4_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_CHROME4_SHOTS，跳过截图导出")
	}
	targets := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	for _, prof := range targets {
		// 1. 侧栏有分组、面板开着三个标签（+ Windows 760 最窄窗口）。
		h, s1, _, _ := setupChromeHarness(t, prof)
		h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
		h.tester.Resize(1240, 760)
		h.tester.SetDark(false)
		h.app.LeavePluginRailPage()
		h.app.sessions.OpenSession(s1)
		h.applyUntil("加载会话完成", func() bool { v := h.app.Views[s1]; return v != nil && !v.Loading })
		openPreviewTabs(t, h, "second-preview-tab.go", "third-very-long-preview-tab.go")
		h.app.SidebarOpen = true
		h.setPanelOpen(true)
		h.tester.MoveTo(ui.Point{X: 600, Y: 300})
		h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
		h.settle()
		saveChromeShot(t, h, dir, prof.name+"_grouped_panel_3tabs")

		if prof.name == "windows" {
			h.tester.Resize(760, 760)
			h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
			h.settle()
			saveChromeShot(t, h, dir, "windows_narrow_760")
		}

		// 2. 插件独立页（tsx-rail）、面板开着三个标签。
		th, _, pageKey, _ := setupChromeTSXRailHarness(t, prof, "on")
		th.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
		th.tester.Resize(1240, 760)
		th.tester.SetDark(false)
		th.app.actions.OpenRailPage(pageKey)
		waitChromeTSXText(t, th, chromeTSXMarker)
		openPreviewTabs(t, th,
			"alpha-very-long-preview-tab-one.go",
			"beta-very-long-preview-tab-two.go",
			"gamma-very-long-preview-tab-three.go",
		)
		th.app.SidebarOpen = true
		th.setPanelOpen(true)
		th.tester.MoveTo(ui.Point{X: 600, Y: 300})
		th.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainOverlays)
		th.settle()
		saveChromeShot(t, th, dir, prof.name+"_tsx_rail_panel_open")
	}
}
