// window_chrome_layout_test.go 在任意宿主系统上覆盖三端（含 Mac 全屏与 Linux 按钮在左）主窗口顶行
// 的全量状态矩阵不重叠、窗口按钮区避让、中心点命中一致性、主卡片顶边 y=40 以及面板最窄宽度可用性。
package shell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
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

const (
	chromeGroupPluginID    = "com.acme.chrome-group"
	chromeGroupPageSlotID  = "main"
	chromeGroupSideSlotID  = "sidebar"
	chromeGroupPageSurface = "ext:" + chromeGroupPluginID + ":" + chromeGroupPageSlotID
)

type chromeGroupItem struct {
	id         string
	name       string
	projectDir string
}

func mountChromeGroupRailPage(t *testing.T, h *harness, pageTitle string, items []chromeGroupItem, extraBtn string) {
	t.Helper()
	h.tester.SetLocale("zh-Hans")
	pluginRT, rtWrap := attachTSXTestRuntimeForHarness(t, h)

	var sidebarBtns strings.Builder
	if extraBtn != "" {
		fmt.Fprintf(&sidebarBtns, "      <PlumeButton text=%q onClick={() => {}} />\n", extraBtn)
	}
	for _, it := range items {
		if it.projectDir == "" {
			fmt.Fprintf(&sidebarBtns, "      <PlumeButton text=%q onClick={() => { PlumeHost.setPanelScope({ key: \"__clear__\" }) }} />\n", it.name)
			continue
		}
		scopeRaw, _ := json.Marshal(map[string]any{
			"key":            it.id,
			"defaultProject": it.projectDir,
			"projects": []map[string]string{{
				"id":   "p-" + it.id,
				"name": filepath.Base(it.projectDir),
				"dir":  it.projectDir,
			}},
		})
		fmt.Fprintf(&sidebarBtns, "      <PlumeButton text=%q onClick={() => { PlumeHost.setPanelScope(%s) }} />\n", it.name, string(scopeRaw))
	}
	pageSrc := `
import { Column, Text } from "mygo/ui"
export default function ChromePage() {
  return <Column style={{ width: "fill", height: "fill", padding: 16 }}><Text>ChromePage</Text></Column>
}
`
	sidebarSrc := fmt.Sprintf(`
import { Column } from "mygo/ui"
import { PlumeButton, PlumeHost } from "mygo/go"
export default function ChromeSidebar() {
  return (
    <Column style={{ width: "fill", gap: 4, padding: 8 }}>
%s    </Column>
  )
}
`, sidebarBtns.String())

	assets := rtWrap.stageFiles(t, chromeGroupPluginID, "g1", map[string]string{
		"Page.tsx":    pageSrc,
		"Sidebar.tsx": sidebarSrc,
	})
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              chromeGroupPluginID,
			Version:         "1.0.0",
			DisplayName:     pageTitle,
			Description:     "三端顶栏与面板布局验收独立页",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			UISlots: []pluginapi.UISlotDecl{
				{Kind: pluginapi.UISlotPage, ID: chromeGroupPageSlotID, Title: pageTitle, Icon: "orbit", Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx", Order: 45, DefaultNavSlot: pluginapi.NavSlotShortcutList},
				{Kind: pluginapi.UISlotPageSidebar, ID: chromeGroupSideSlotID, PageID: chromeGroupPageSlotID, Title: pageTitle + "侧栏", Presentation: pluginapi.PresentationTSX, Entry: "ui/Sidebar.tsx"},
			},
			UIAssets: assets,
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: chromeGroupPluginID, Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, _ *pluginsdk.Host) error { return nil })
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册顶栏验收独立页插件失败: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("刷新顶栏验收独立页目录失败: %v", err)
	}
	h.app.extUI.BindTSXInteraction(pluginui.TSXInteractionHooks{
		CloseSidebarDrawer: h.app.closeCompactSidebarDrawer,
		SetPanelScope: func(pid, pageID, sid string, spec *pluginui.TSXPanelScopeSpec) {
			if spec != nil && spec.Key == "__clear__" {
				h.app.setTSXPanelScope(pid, pageID, pageID, nil)
				return
			}
			if spec != nil {
				h.app.setTSXPanelScope(pid, pageID, pageID, spec)
				return
			}
			h.app.setTSXPanelScope(pid, pageID, sid, nil)
		},
	})
	h.app.extUI.InvalidateCatalogCache()
	h.app.actions.OpenRailPage(chromeGroupPageSurface)
	h.notifyAll()
	h.settle()
}

func seedChromeGroup(t *testing.T, h *harness, groupName, projectDir string) (groupID, resolvedDir string) {
	t.Helper()
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatalf("创建测试项目目录失败: %v", err)
	}
	resolvedDir = projectDir
	if eval, err := filepath.EvalSymlinks(projectDir); err == nil {
		resolvedDir = eval
	}
	groupID = "g-chrome"
	mountChromeGroupRailPage(t, h, "协作", []chromeGroupItem{{
		id:         groupID,
		name:       groupName,
		projectDir: resolvedDir,
	}}, "")
	return groupID, resolvedDir
}

func setupChromeHarness(t *testing.T, prof chromeTestProfile) (h *harness, chat1, chat2 string, groupName string) {
	t.Helper()
	h = newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.SetReduceMotion("on")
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
	h.notifyWithLayout()
	h.settle()
	return h, s1.ID, s2.ID, groupName
}

func applyChromeUpdateState(h *harness, mode string) {
	switch mode {
	case "none":
		h.app.HostRuntime.Upd = stateupd.UpdateState{}
	case "available":
		h.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
	case "downloading":
		h.app.HostRuntime.Upd = stateupd.UpdateState{
			Status:     stateupd.UpdateDownloading,
			Version:    "0.4.2",
			Total:      100 * 1024 * 1024,
			Downloaded: 65 * 1024 * 1024,
		}
	}
	h.app.BumpUpd()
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
					h.app.actions.OpenRailPage(chromeGroupPageSurface)
					h.app.SetSidebarOpen(true)
					h.tester.Resize(1240, 760)
					h.notifySidebarWithLayout()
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
					h.app.AgentRuntime.SidebarNav.OpenExtensions(h.app.turnHost.ExtensionsHub(), stateext.TabSkills)
					h.app.SyncStageNav()
				case "split":
					h.app.AgentRuntime.LeaveExtensions()
					h.app.LeavePluginRailPage()
					h.app.sessions.OpenSession(s1)
					h.app.stage.SetEnabled(true)
					h.app.stage.OpenSplit(s2)
				}
				h.notifySidebarWithLayout()
				h.settle()

				for _, sideOpen := range sideStates {
					for _, panelSt := range panelStates {
						if page == "market" && panelSt != "closed" {
							continue
						}
						for _, upd := range updStates {
							for _, winW := range widths {
								ctx := fmt.Sprintf("%s/%s/side=%v/panel=%s/upd=%s/w=%.0f", prof.name, page, sideOpen, panelSt, upd, winW)
								h.app.SetSidebarOpen(sideOpen)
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
								h.notifySidebarWithLayout()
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
										h.notifyWithLayout()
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
										h.app.BumpUpd()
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
										h.app.BumpUpd()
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
				h.app.Prefs.SetReduceMotion("on")
				h.app.Prefs.SetPanelWidth(10)
				h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{})
				h.tester.SetLocale("zh-Hans")
				h.tester.SetTitleBar(prof.bar)
				h.settle()

				tabName := "narrow.go"
				if page == "chat" {
					s1 := seedTestSession(t, h, "最窄面板顶栏验证", []llm.Message{
						{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}, Timestamp: time.Now().UnixMilli() - 1000},
					})
					h.app.Prefs.SetPanelSession(s1.ID, prefs.SavedPanelState{Width: 10})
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
					scopeKey := state.PanelScopeKey(chromeGroupPageSurface, groupID)
					h.app.Prefs.SetPanelSession(scopeKey, prefs.SavedPanelState{Width: 10})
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
						h.app.SetSidebarOpen(sideOpen)
						h.tester.Resize(winW, 760)
						h.setPanelOpen(true)
						h.notifySidebarWithLayout()
						h.app.Workspace.BumpWorkspace()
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
						h.notifyWithLayout()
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
	h.app.Prefs.SetReduceMotion("on")
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SetSidebarOpen(true)
	h.settle()

	const (
		groupName = "切换器不缩群"
		branch    = "feature/chrome-toprow-shrink"
	)
	groupID, resolvedDir := seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), "long-project-workspace"))
	scopeKey := state.PanelScopeKey(chromeGroupPageSurface, groupID)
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
	// 进入群聊后再写入 PanelSessions，避免 c.layouts[scopeKey].Width 缓存锁定导致后续切换 600 宽不生效。
	h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: 420}})

	measure := func(label string) (switcherW, tabListW float32) {
		h.notifyWithLayout()
		h.app.Workspace.BumpWorkspace()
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

	// 1 个页签：先在面板最大化（充足宽度）下读取切换器自然宽，再在 420 宽（空间不足）下量一次。
	openPreviewTabs(t, h, "first-preview-file.go")
	firstTab, ok := h.app.panelCtrl.ActiveTab()
	if !ok {
		t.Fatal("打开首个预览标签后找不到 ActiveTab")
	}
	if sc := h.app.PanelScope(); sc != nil && sc.Dir != "" {
		h.app.SetGitStatusSnapshot(sc.Dir, gitutil.Status{IsRepo: true, Branch: branch})
		h.app.PanelSignals().BumpFrame()
		h.app.Workspace.BumpWorkspace()
		h.settle()
	}
	if !h.tester.HasText(branch) {
		t.Fatalf("项目切换器未渲染预期长分支名 %q", branch)
	}
	panelframe.SetPanelMaximized(&h.app.panels.frame, true)
	naturalW, tabsNaturalW1 := measure("max-1tab")
	panelframe.SetPanelMaximized(&h.app.panels.frame, false)
	w1, tabsW1 := measure("open-1tab")

	// 3 个页签（总宽达到上限 193）：确认切换到任意标签时切换器与标签区宽度均不变，且再加第 4 个标签也不再变化。
	moreTabs := openPreviewTabs(t, h, "second-preview-file.go", "third-preview-file.go")
	panelframe.SetPanelMaximized(&h.app.panels.frame, true)
	naturalW3, _ := measure("max-3tabs")
	panelframe.SetPanelMaximized(&h.app.panels.frame, false)
	panelframe.SelectPanelTab(&h.app.panels.frame, firstTab.ID)
	w3First, tabsW3First := measure("open-3tabs-first")
	panelframe.SelectPanelTab(&h.app.panels.frame, moreTabs[0].ID)
	w3Second, tabsW3Second := measure("open-3tabs-second")
	panelframe.SelectPanelTab(&h.app.panels.frame, moreTabs[1].ID)
	w3Third, tabsW3Third := measure("open-3tabs-third")
	openPreviewTabs(t, h, "fourth-preview-file.go")
	w4, tabsW4 := measure("open-4tabs")

	if math.Abs(float64(naturalW-naturalW3)) > 0.5 {
		t.Fatalf("切换器自然宽不应随页签数量变化: naturalW=%.2f naturalW3=%.2f", naturalW, naturalW3)
	}
	if w1 >= naturalW-1 || w1 < 37 {
		t.Fatalf("420 宽不足同时容纳切换器与完整标签时，切换器应先收缩并保留图标箭头: w1=%.2f natural=%.2f", w1, naturalW)
	}
	if math.Abs(float64(tabsW1-tabsNaturalW1)) > 1 {
		t.Fatalf("420 宽下单个标签未完整保留: tabsW1=%.2f want=%.2f (naturalW=%.2f w1=%.2f)", tabsW1, tabsNaturalW1, naturalW, w1)
	}
	// first-preview-file.go 总宽约 169px 小于上限 193px，因此 1 个标签比封顶 3 个标签预留更少，未白白压缩切换器。
	if w3First > w1+0.5 || tabsW3First < tabsW1-0.5 {
		t.Fatalf("3 个标签总宽封顶应不小于 1 个标签预留宽且切换器不反增: w1=%.2f w3=%.2f tabsW1=%.2f tabsW3=%.2f", w1, w3First, tabsW1, tabsW3First)
	}
	for _, tc := range []struct {
		name string
		w    float32
		tw   float32
	}{
		{"second", w3Second, tabsW3Second},
		{"third", w3Third, tabsW3Third},
		{"fourth", w4, tabsW4},
	} {
		if math.Abs(float64(w3First-tc.w)) > 0.5 {
			t.Fatalf("3/4 个页签（已达上限）切换至 %s 时切换器宽度相差超过 0.5px: first=%.2f %s=%.2f", tc.name, w3First, tc.name, tc.w)
		}
		if math.Abs(float64(tabsW3First-tc.tw)) > 0.5 {
			t.Fatalf("3/4 个页签（已达上限）切换至 %s 时标签区宽度相差超过 0.5px: first=%.2f %s=%.2f", tc.name, tabsW3First, tc.name, tc.tw)
		}
	}

	// 宽度足够同时容纳切换器自然宽与当前标签时（收起侧栏、面板 600 宽），切换器应保持自然宽且当前标签完整。
	h.app.SetSidebarOpen(false)
	h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: 600}})
	h.notifySidebarWithLayout()
	h.settle()
	if gotWideW, _, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, 0, prof.rightZone); math.Abs(float64(gotWideW-600)) > 0.5 {
		t.Fatalf("宽裕态面板宽度应为 600，实际 %.1f", gotWideW)
	}
	wWide, tabsWide := measure("wide-600")
	if math.Abs(float64(wWide-naturalW)) > 0.5 {
		t.Fatalf("宽度充足时项目切换器未保持自然宽: wWide=%.2f natural=%.2f", wWide, naturalW)
	}
	if tabsWide < tabsNaturalW1-1 {
		t.Fatalf("宽度充足时当前标签未完整保留: tabsWide=%.2f want>=%.2f", tabsWide, tabsNaturalW1)
	}
	t.Logf("natural=%.2f w1=%.2f w3=%.2f w4=%.2f tabsW1=%.2f tabsW3=%.2f tabsNaturalW1=%.2f wWide=%.2f tabsWide=%.2f", naturalW, w1, w3First, w4, tabsW1, tabsW3First, tabsNaturalW1, wWide, tabsWide)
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
		h.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
		h.app.BumpUpd()
		h.tester.Resize(1240, 760)
		h.tester.SetDark(false)

		switch prof.name {
		case "mac-fullscreen":
			h.app.SetSidebarOpen(false)
			h.setPanelOpen(false)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.notifySidebarWithLayout()
			h.settle()
			saveChromeShot(t, h, dir, "mac_fullscreen_chat")
			continue
		case "linux-left":
			h.app.SetSidebarOpen(true)
			h.setPanelOpen(false)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.notifySidebarWithLayout()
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
				h.app.actions.OpenRailPage(chromeGroupPageSurface)
				h.app.SetSidebarOpen(true)
				h.notifySidebarWithLayout()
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
				h.app.SetSidebarOpen(layout.sideOpen)
				h.setPanelOpen(layout.panelOpen)
				h.notifySidebarWithLayout()
				h.settle()
				saveChromeShot(t, h, dir, fmt.Sprintf("%s_%s_%s", prof.name, page, layout.tag))
			}
		}

		if prof.name == "windows" {
			h.app.LeavePluginRailPage()
			h.app.sessions.OpenSession(s1)
			h.settle()
			h.app.SetSidebarOpen(true)
			h.setPanelOpen(false)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.tester.SetDark(true)
			h.notifySidebarWithLayout()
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
	h.app.Prefs.SetReduceMotion(reduceMotion)
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SetSidebarOpen(true)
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
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{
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
	h.notifySidebarWithLayout()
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
			h.notifyWithLayout()
			h.settle()

			checked := 0
			for _, sideOpen := range sideStates {
				for _, panelSt := range panelStates {
					for _, upd := range updStates {
						for _, winW := range widths {
							ctx := fmt.Sprintf("%s/tsx-rail/side=%v/panel=%s/upd=%s/w=%.0f", prof.name, sideOpen, panelSt, upd, winW)
							h.app.SetSidebarOpen(sideOpen)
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
							h.notifySidebarWithLayout()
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
			h.app.SetSidebarOpen(true)
			h.tester.Resize(1240, 760)
			h.setPanelOpen(true)
			h.notifySidebarWithLayout()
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
			h.notifyWithLayout()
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
		h.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
		h.app.BumpUpd()
		h.tester.Resize(1240, 760)
		h.tester.SetDark(false)
		h.app.LeavePluginRailPage()
		h.app.sessions.OpenSession(s1)
		h.applyUntil("加载会话完成", func() bool { v := h.app.Views[s1]; return v != nil && !v.Loading })
		openPreviewTabs(t, h, "second-preview-tab.go", "third-very-long-preview-tab.go")
		h.app.SetSidebarOpen(true)
		h.setPanelOpen(true)
		h.tester.MoveTo(ui.Point{X: 600, Y: 300})
		h.notifySidebarWithLayout()
		h.settle()
		saveChromeShot(t, h, dir, prof.name+"_grouped_panel_3tabs")

		if prof.name == "windows" {
			h.tester.Resize(760, 760)
			h.notifySidebarWithLayout()
			h.settle()
			saveChromeShot(t, h, dir, "windows_narrow_760")
		}

		// 2. 插件独立页（tsx-rail）、面板开着三个标签。
		th, _, pageKey, _ := setupChromeTSXRailHarness(t, prof, "on")
		th.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
		th.app.BumpUpd()
		th.tester.Resize(1240, 760)
		th.tester.SetDark(false)
		th.app.actions.OpenRailPage(pageKey)
		waitChromeTSXText(t, th, chromeTSXMarker)
		openPreviewTabs(t, th,
			"alpha-very-long-preview-tab-one.go",
			"beta-very-long-preview-tab-two.go",
			"gamma-very-long-preview-tab-three.go",
		)
		th.app.SetSidebarOpen(true)
		th.setPanelOpen(true)
		th.tester.MoveTo(ui.Point{X: 600, Y: 300})
		th.notifySidebarWithLayout()
		th.settle()
		saveChromeShot(t, th, dir, prof.name+"_tsx_rail_panel_open")
	}
}

func waitPreviewFileLoaded(t *testing.T, h *harness, marker string) {
	t.Helper()
	m := locales.In("zh-Hans")
	h.applyUntil("等待预览文件读取完成", func() bool {
		h.tester.Frame()
		return !h.tester.HasText(m.PreviewLoading()) && h.tester.HasText(marker)
	})
}

func setupGroupWithLongProjectAnd3Tabs(t *testing.T, prof chromeTestProfile, reduceMotion string) (h *harness, resolvedDir, projName, branch string) {
	t.Helper()
	m := locales.In("zh-Hans")
	projName = "plume-long-project-workspace"
	branch = "feature/scope-switcher-shrink"

	h = newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.SetReduceMotion(reduceMotion)
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SetSidebarOpen(true)
	h.settle()

	const groupName = "窄窗切换器测试群"
	_, resolvedDir = seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), projName))
	h.app.SetGitStatusSnapshot(resolvedDir, gitutil.Status{IsRepo: true, Branch: branch})
	h.applyUntil("群出现在侧栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupName)
	})
	if err := h.tester.Click(groupName); err != nil {
		t.Fatalf("%s: 进入群聊页失败: %v", prof.name, err)
	}
	h.applyUntil("群聊页面板开关就绪", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
		return ok
	})
	openPreviewTabs(t, h,
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
		"gamma-very-long-preview-tab-three.go",
	)
	if sc := h.app.PanelScope(); sc != nil && sc.Dir != "" {
		h.app.SetGitStatusSnapshot(sc.Dir, gitutil.Status{IsRepo: true, Branch: branch})
	}
	h.notifyWithLayout()
	h.app.Workspace.BumpWorkspace()
	h.settle()
	waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
	return h, resolvedDir, projName, branch
}

func TestScopeSwitcherShrinksBeforeActiveTabOnRightChrome(t *testing.T) {
	m := locales.In("zh-Hans")
	const (
		switcherMinW float32 = 38
		activeTabEst float32 = 193 // pad 12 + icon 13 + gap 6 + maxText 144 + close 16 + chipPadR 2
	)
	// 三端统一按「先连续收缩切换器至仅留图标与箭头，仍不够再压标签」校验，不再按右侧窗口按钮让位区分。
	profiles := []chromeTestProfile{
		mainChromeProfiles[0], // mac (rc=0)
		mainChromeProfiles[2], // windows (rc=138)
		mainChromeProfiles[3], // linux-right (rc=110)
	}

	for _, prof := range profiles {
		t.Run(prof.name+"/group", func(t *testing.T) {
			h, _, projName, branch := setupGroupWithLongProjectAnd3Tabs(t, prof, "on")
			defer func() { h.app.Prefs.SetReduceMotion("on") }()

			// 1. 1240 宽默认 420 面板：先缩切换器至最小（或仅剩够放下完整当前标签的宽度），让当前标签拿到应有宽度。
			sw, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
			if !ok {
				t.Fatalf("%s: 找不到项目切换器", prof.name)
			}
			tl, ok := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
			if !ok {
				t.Fatalf("%s: 找不到页签区 RoleTabList", prof.name)
			}
			togglePad := max(kit.PanelToggleRoom, max(kit.CardInset+8, prof.rightZone+8)-kit.CardInset+34)
			panelW1240, _, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, kit.SidebarDefaultWidth, prof.rightZone)
			avail1240 := panelW1240 - togglePad - 10 - 72
			wantMinTabs1240 := min(activeTabEst, max(float32(28), avail1240-switcherMinW))
			if tl.Bounds.W < wantMinTabs1240-4 {
				t.Errorf("%s/1240: 页签区未优先于切换器保留宽度: tabListW=%.2f want>=%.2f switcherW=%.2f avail=%.2f",
					prof.name, tl.Bounds.W, wantMinTabs1240-4, sw.Bounds.W, avail1240)
			}
			if sw.Bounds.W < switcherMinW-1 || sw.UnclippedBounds.W > sw.Bounds.W+0.5 {
				t.Errorf("%s/1240: 切换器最窄态异常或外框被裁切: bounds=%+v unclipped=%+v",
					prof.name, sw.Bounds, sw.UnclippedBounds)
			}
			if !strings.Contains(sw.Description, projName) {
				t.Errorf("%s/1240: 切换器读屏描述未包含完整项目名 %q: desc=%q name=%q",
					prof.name, projName, sw.Description, sw.Name)
			}
			// 校验悬停提示包含完整项目名（落于顶行下方，避开顶行内被裁掉的文本节点）。
			h.tester.MoveTo(sw.Bounds.Center())
			h.tester.Advance(1200 * time.Millisecond)
			pumpHarnessUpdates(h)
			h.tester.Frame()
			tipHit := false
			for _, in := range h.tester.AccessAll() {
				if in.Bounds.Y >= kit.MainToolbarHeight && strings.Contains(in.Name, projName) {
					tipHit = true
					break
				}
			}
			if !tipHit {
				t.Errorf("%s/1240: 切换器悬停提示未包含完整项目名 %q (branch=%q)", prof.name, projName, branch)
			}
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.settle()

			// 2. 三端拖分隔条连续校验：收起侧栏后从最窄宽拖宽到 760 再拖回，切换器与页签区宽度须连续单调变化，不突跳、不反转；宽裕态保持切换器自然宽。
			h.app.SetSidebarOpen(false)
			h.notifySidebarWithLayout()
			h.settle()
			sc := h.app.PanelScope()
			if sc == nil {
				t.Fatalf("%s: 缺少 PanelScope", prof.name)
			}
			scopeKey := sc.Key
			_, minDragW, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, 0, prof.rightZone)
			var swWidths, tlWidths []float32
			var steps []float32
			for w := minDragW; w < 760; w += 16 {
				steps = append(steps, w)
			}
			steps = append(steps, 760)
			for _, w := range steps {
				h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: w}})
				h.notifyWithLayout()
				h.settle()
				sCur, okS := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
				tCur, okT := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
				if !okS || !okT {
					t.Fatalf("%s/drag w=%.0f: 找不到切换器或页签区: okS=%v okT=%v", prof.name, w, okS, okT)
				}
				swWidths = append(swWidths, sCur.Bounds.W)
				tlWidths = append(tlWidths, tCur.Bounds.W)
			}
			for i := 1; i < len(steps); i++ {
				if swWidths[i] < swWidths[i-1]-0.5 {
					t.Errorf("%s/drag w=%.0f->%.0f: 切换器宽度反转 %.2f -> %.2f", prof.name, steps[i-1], steps[i], swWidths[i-1], swWidths[i])
				}
				if tlWidths[i] < tlWidths[i-1]-0.5 {
					t.Errorf("%s/drag w=%.0f->%.0f: 页签区宽度反转 %.2f -> %.2f", prof.name, steps[i-1], steps[i], tlWidths[i-1], tlWidths[i])
				}
				dW := steps[i] - steps[i-1]
				if swWidths[i]-swWidths[i-1] > dW+2 {
					t.Errorf("%s/drag w=%.0f->%.0f: 切换器单步跳变 %.2f -> %.2f", prof.name, steps[i-1], steps[i], swWidths[i-1], swWidths[i])
				}
				if tlWidths[i]-tlWidths[i-1] > dW+2 {
					t.Errorf("%s/drag w=%.0f->%.0f: 页签区单步跳变 %.2f -> %.2f", prof.name, steps[i-1], steps[i], tlWidths[i-1], tlWidths[i])
				}
			}
			// 面板 760 宽足够同时容纳切换器自然宽 260 + 完整当前标签 (~193)，切换器应恢复自然宽。
			panelframe.SetPanelMaximized(&h.app.panels.frame, true)
			h.settle()
			maxSW, _ := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
			panelframe.SetPanelMaximized(&h.app.panels.frame, false)
			h.settle()
			lastSW := swWidths[len(swWidths)-1]
			lastTL := tlWidths[len(tlWidths)-1]
			if math.Abs(float64(lastSW-maxSW.Bounds.W)) > 1 {
				t.Errorf("%s/drag w=760: 宽裕态切换器未保持自然宽: cur=%.2f natural=%.2f tabListW=%.2f", prof.name, lastSW, maxSW.Bounds.W, lastTL)
			}
			if lastTL < activeTabEst-4 {
				t.Errorf("%s/drag w=760: 宽裕态当前标签未完整保留: tabListW=%.2f want>=%.2f", prof.name, lastTL, activeTabEst-4)
			}
			// 再从 760 拖回 minDragW，验证反向收缩也连续单调无反转。
			var backSW, backTL []float32
			for i := len(steps) - 1; i >= 0; i-- {
				h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: steps[i]}})
				h.notifyWithLayout()
				h.settle()
				sCur, _ := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
				tCur, _ := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
				backSW = append(backSW, sCur.Bounds.W)
				backTL = append(backTL, tCur.Bounds.W)
			}
			for i := 1; i < len(backSW); i++ {
				if backSW[i] > backSW[i-1]+0.5 {
					t.Errorf("%s/drag-back: 切换器宽度反转 %.2f -> %.2f", prof.name, backSW[i-1], backSW[i])
				}
				if backTL[i] > backTL[i-1]+0.5 {
					t.Errorf("%s/drag-back: 页签区宽度反转 %.2f -> %.2f", prof.name, backTL[i-1], backTL[i])
				}
			}
			// 复位默认宽与侧栏开。
			h.app.Prefs.SetPanelSessions(nil)
			h.app.SetSidebarOpen(true)
			h.notifySidebarWithLayout()
			h.settle()

			// 3. Windows 900 宽（侧栏开）：切换器仍保留图标+箭头且页签区 >= 24，控件零重叠不越界。
			if prof.name == "windows" {
				h.tester.Resize(900, 760)
				h.notifySidebarWithLayout()
				h.settle()
				assertTopChromeInvariants(t, h, prof, 900, "windows/group/w=900")
				sw900, okS := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
				tl900, okT := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
				if !okS || !okT || sw900.Bounds.W < switcherMinW-1 || tl900.Bounds.W < 24 {
					t.Errorf("windows/900: 切换器或页签区异常: okS=%v sw=%+v okT=%v tl=%+v", okS, sw900.Bounds, okT, tl900.Bounds)
				}
				assertPanelHeaderRequiredControls(t, h, "windows/group/w=900", true)
			}

			// 4. 开合与最大化逐帧检查（windows）：面板滑行单调平滑，切换器与页签区宽度单调无反转、单帧变化不超过面板宽增量。
			if prof.name == "windows" {
				h.tester.Resize(1240, 760)
				h.app.Prefs.SetReduceMotion("off")
				h.notifyWithLayout()
				h.settle()
				checkMotion := func(name string, trigger func()) {
					trigger()
					type widthSample struct {
						panelW float32
						val    float32
					}
					var pws []float32
					var sws, tls []widthSample
					for range 45 {
						pumpHarnessUpdates(h)
						h.tester.Frame()
						pw := h.panelRect().W
						pws = append(pws, pw)
						if sCur, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel()); ok && sCur.Bounds.W > 0.5 {
							sws = append(sws, widthSample{panelW: pw, val: sCur.Bounds.W})
						}
						if tCur, ok := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel()); ok && tCur.Bounds.W > 0.5 {
							tls = append(tls, widthSample{panelW: pw, val: tCur.Bounds.W})
						}
					}
					// 先校验面板自身 300ms 弹簧滑行确实发生多帧动画且单帧无突跳（避免退化为减动效单帧瞬切而空过）。
					pLo, pHi := pws[0], pws[0]
					for _, w := range pws[1:] {
						pLo, pHi = min(pLo, w), max(pHi, w)
					}
					pSpan := pHi - pLo
					if pSpan < 1 {
						t.Errorf("%s: 面板宽未发生动画变化 (span=%.2f)", name, pSpan)
					} else {
						for i := 1; i < len(pws); i++ {
							dp := float32(math.Abs(float64(pws[i] - pws[i-1])))
							if dp > pSpan*0.24+1.5 {
								t.Errorf("%s: panel 宽度单帧跳变 %.2f -> %.2f (span=%.2f)", name, pws[i-1], pws[i], pSpan)
							}
						}
					}
					checkMonotonicWidth := func(label string, samples []widthSample) {
						if len(samples) < 2 {
							return
						}
						lo, hi := samples[0].val, samples[0].val
						for _, s := range samples[1:] {
							lo, hi = min(lo, s.val), max(hi, s.val)
						}
						span := hi - lo
						if span < 1 {
							return
						}
						dir := float32(1)
						if samples[len(samples)-1].val-samples[0].val < 0 {
							dir = -1
						}
						for i := 1; i < len(samples); i++ {
							dv := samples[i].val - samples[i-1].val
							if dv*dir < -0.75 {
								t.Errorf("%s: %s 宽度反转 prev=%.2f cur=%.2f (span=%.2f)", name, label, samples[i-1].val, samples[i].val, span)
							}
							// 切换器与页签区按优先级分段分配面板可用宽，单帧合法增减上限为当帧面板宽度变化量（同步骤 2 拖拽不变量）。
							dPanel := float32(math.Abs(float64(samples[i].panelW - samples[i-1].panelW)))
							if float32(math.Abs(float64(dv))) > dPanel+2.0 {
								t.Errorf("%s: %s 宽度单帧跳变超过面板增量 %.2f -> %.2f (dPanel=%.2f, span=%.2f)", name, label, samples[i-1].val, samples[i].val, dPanel, span)
							}
						}
					}
					checkMonotonicWidth("switcher", sws)
					checkMonotonicWidth("tabList", tls)
				}
				checkMotion("windows/maximize", func() { panelframe.SetPanelMaximized(&h.app.panels.frame, true) })
				checkMotion("windows/restore", func() { panelframe.SetPanelMaximized(&h.app.panels.frame, false) })
				checkMotion("windows/close", func() { h.setPanelOpen(false) })
				checkMotion("windows/open", func() { h.setPanelOpen(true) })
			}
		})
	}

	// 插件独立页（tsx-rail）Windows 1240 宽验证。
	t.Run("windows/tsx-rail", func(t *testing.T) {
		prof := mainChromeProfiles[2]
		h, _, pageKey, _ := setupChromeTSXRailHarness(t, prof, "on")
		h.app.actions.OpenRailPage(pageKey)
		waitChromeTSXText(t, h, chromeTSXMarker)
		openPreviewTabs(t, h,
			"alpha-very-long-preview-tab-one.go",
			"beta-very-long-preview-tab-two.go",
			"gamma-very-long-preview-tab-three.go",
		)
		h.setPanelOpen(true)
		h.notifyWithLayout()
		h.app.Workspace.BumpWorkspace()
		h.settle()
		waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
		sw, okS := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
		tl, okT := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
		if !okS || !okT {
			t.Fatalf("windows/tsx-rail: 找不到切换器或页签区: okS=%v okT=%v", okS, okT)
		}
		if tl.Bounds.W < 124 {
			t.Errorf("windows/tsx-rail: 页签区未优先于切换器保留宽度: tabListW=%.2f switcherW=%.2f", tl.Bounds.W, sw.Bounds.W)
		}
		if sw.Bounds.W < switcherMinW-1 {
			t.Errorf("windows/tsx-rail: 切换器过窄裁切图标/箭头: switcherW=%.2f", sw.Bounds.W)
		}
	})

	// 三端（动画开着）验证：短标签+长标签来回切换时切换器与标签区左缘/宽度不变；单短标签放得下时切换器保持自然宽且不白白压缩；当前标签完整显示。
	for _, prof := range profiles {
		t.Run(prof.name+"/tab-switch-stable", func(t *testing.T) {
			// A. 只有一个短名标签、空间放得下时，切换器保持自然宽。
			// 放进独立子测试，避免 hs 与下文 h 并存并共用包级 botsWorkspaces["win:main"]。
			var swShortFit, swShortNat ui.AccessInfo
			if !t.Run("short-fit", func(t *testing.T) {
				hs := newHarness(t)
				hs.app.platformOS = prof.goos
				hs.app.Prefs.SetReduceMotion("off")
				hs.tester.SetLocale("zh-Hans")
				hs.tester.SetTitleBar(prof.bar)
				hs.tester.Resize(1240, 760)
				hs.app.SetSidebarOpen(true)
				hs.settle()
				const shortGroup = "短标签自然宽群"
				seedChromeGroup(t, hs, shortGroup, filepath.Join(t.TempDir(), "app"))
				hs.applyUntil("群出现在侧栏", func() bool {
					hs.tester.Frame()
					return hs.tester.HasText(shortGroup)
				})
				if err := hs.tester.Click(shortGroup); err != nil {
					t.Fatalf("%s: 进入短标签群失败: %v", prof.name, err)
				}
				hs.applyUntil("短标签群面板开关就绪", func() bool {
					hs.tester.Frame()
					_, ok := hs.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
					return ok
				})
				openPreviewTabs(t, hs, "a.go")
				hs.notifyWithLayout()
				hs.app.Workspace.BumpWorkspace()
				hs.settle()
				waitPreviewFileLoaded(t, hs, "a.go")
				var okS, okTab, okTL bool
				swShortFit, okS = hs.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
				tabShortFit, okTab := hs.tester.AccessByRole(ui.RoleTab, "a.go")
				tlShortFit, okTL := hs.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
				if !okS || !okTab || !okTL {
					t.Fatalf("%s/short-fit: 缺少切换器/标签/页签区: okS=%v okTab=%v okTL=%v", prof.name, okS, okTab, okTL)
				}
				panelframe.SetPanelMaximized(&hs.app.panels.frame, true)
				hs.settle()
				swShortNat, _ = hs.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
				panelframe.SetPanelMaximized(&hs.app.panels.frame, false)
				hs.settle()
				if math.Abs(float64(swShortFit.Bounds.W-swShortNat.Bounds.W)) > 0.5 {
					t.Errorf("%s/short-fit: 单个短标签放得下时切换器未保持自然宽: cur=%.2f natural=%.2f", prof.name, swShortFit.Bounds.W, swShortNat.Bounds.W)
				}
				if tabShortFit.UnclippedBounds.W > tabShortFit.Bounds.W+0.5 || tabShortFit.Bounds.X+tabShortFit.Bounds.W > tlShortFit.Bounds.X+tlShortFit.Bounds.W+1 {
					t.Errorf("%s/short-fit: 短标签未完整显示: tab=%+v unclipped=%+v list=%+v", prof.name, tabShortFit.Bounds, tabShortFit.UnclippedBounds, tlShortFit.Bounds)
				}
			}) {
				return
			}

			// B. 长项目名 + 长分支名 + 默认 420 宽（Windows 按 minW=438），对比「只有 1 个短标签」与「1 短 + 2 长来回切换」。
			h, tabs, _, _, _ := setupGroupWithShortAndLongTabs(t, prof, "off")
			if len(tabs) != 3 {
				t.Fatalf("%s/tab-switch-stable: 预期 3 个标签，实际 %d", prof.name, len(tabs))
			}
			// 先记下 3 标签态基准，切换顺序：a.go -> alpha -> beta -> a.go。
			panelframe.SelectPanelTab(&h.app.panels.frame, tabs[0].ID)
			h.settle()
			swBase, okS := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
			tlBase, okT := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
			if !okS || !okT {
				t.Fatalf("%s/tab-switch-stable: 找不到切换器或页签区: okS=%v okT=%v", prof.name, okS, okT)
			}
			panelW, _, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, kit.SidebarDefaultWidth, prof.rightZone)
			togglePad := max(kit.PanelToggleRoom, max(kit.CardInset+8, prof.rightZone+8)-kit.CardInset+34)
			avail := panelW - togglePad - 10 - 72
			wantMinTL := min(activeTabEst, max(float32(28), avail-switcherMinW))
			if tlBase.Bounds.W < wantMinTL-4 {
				t.Errorf("%s/tab-switch-stable: 3 标签态页签区宽度不足: got=%.2f want>=%.2f avail=%.2f", prof.name, tlBase.Bounds.W, wantMinTL-4, avail)
			}

			seq := []struct {
				name string
				id   int
			}{
				{"alpha", tabs[1].ID},
				{"beta", tabs[2].ID},
				{"a.go", tabs[0].ID},
				{"alpha-again", tabs[1].ID},
				{"a.go-again", tabs[0].ID},
			}
			for _, step := range seq {
				panelframe.SelectPanelTab(&h.app.panels.frame, step.id)
				for frameIdx := range 20 {
					pumpHarnessUpdates(h)
					h.tester.Frame()
					swCur, okSC := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
					tlCur, okTC := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
					if !okSC || !okTC {
						t.Fatalf("%s/tab-switch-stable/%s/f%d: 找不到切换器或页签区", prof.name, step.name, frameIdx)
					}
					if math.Abs(float64(swCur.Bounds.X-swBase.Bounds.X)) > 0.5 || math.Abs(float64(swCur.Bounds.W-swBase.Bounds.W)) > 0.5 {
						t.Errorf("%s/tab-switch-stable/%s/f%d: 切换器位置或宽度跳变: base=(x=%.2f w=%.2f) cur=(x=%.2f w=%.2f)",
							prof.name, step.name, frameIdx, swBase.Bounds.X, swBase.Bounds.W, swCur.Bounds.X, swCur.Bounds.W)
					}
					if math.Abs(float64(tlCur.Bounds.X-tlBase.Bounds.X)) > 0.5 || math.Abs(float64(tlCur.Bounds.W-tlBase.Bounds.W)) > 0.5 {
						t.Errorf("%s/tab-switch-stable/%s/f%d: 标签区位置或宽度跳变: base=(x=%.2f w=%.2f) cur=(x=%.2f w=%.2f)",
							prof.name, step.name, frameIdx, tlBase.Bounds.X, tlBase.Bounds.W, tlCur.Bounds.X, tlCur.Bounds.W)
					}
				}
				if strings.HasPrefix(step.name, "a.go") {
					shortTab, okST := h.tester.AccessByRole(ui.RoleTab, "a.go")
					if !okST || shortTab.UnclippedBounds.W > shortTab.Bounds.W+0.5 || shortTab.Bounds.X < tlBase.Bounds.X-1 || shortTab.Bounds.X+shortTab.Bounds.W > tlBase.Bounds.X+tlBase.Bounds.W+1 {
						t.Errorf("%s/tab-switch-stable/%s: 短名标签未完整显示: ok=%v bounds=%+v unclipped=%+v list=%+v",
							prof.name, step.name, okST, shortTab.Bounds, shortTab.UnclippedBounds, tlBase.Bounds)
					}
				}
			}

			// 关掉两个长名标签，仅保留 1 个短名标签 a.go：证明切换器比 3 标签态明显更宽，未白白被封顶宽 193 压缩。
			h.app.panelCtrl.Close(tabs[2].ID, false)
			h.app.panelCtrl.Close(tabs[1].ID, false)
			h.notifyWithLayout()
			h.app.Workspace.BumpWorkspace()
			h.settle()
			swOnlyShort, okSO := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
			if !okSO || swOnlyShort.Bounds.W <= swBase.Bounds.W+50 {
				t.Errorf("%s/only-short: 只有一个短标签时不应白白按上限 193 压缩切换器: onlyShort=%.2f threeTabs=%.2f",
					prof.name, swOnlyShort.Bounds.W, swBase.Bounds.W)
			}
			t.Logf("%s/tab-switch-stable: shortFit=%.2f/%.2f baseSW=%.2f baseTL=%.2f onlyShortSW=%.2f",
				prof.name, swShortFit.Bounds.W, swShortNat.Bounds.W, swBase.Bounds.W, tlBase.Bounds.W, swOnlyShort.Bounds.W)
		})
	}
}

func setupGroupWithShortAndLongTabs(t *testing.T, prof chromeTestProfile, reduceMotion string) (h *harness, tabs []statewf.PanelTabRef, resolvedDir, projName, branch string) {
	t.Helper()
	m := locales.In("zh-Hans")
	projName = "plume-long-project-workspace"
	branch = "feature/scope-switcher-shrink"

	h = newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.SetReduceMotion(reduceMotion)
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SetSidebarOpen(true)
	h.settle()

	const groupName = "切换标签稳宽群"
	_, resolvedDir = seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), projName))
	h.app.SetGitStatusSnapshot(resolvedDir, gitutil.Status{IsRepo: true, Branch: branch})
	h.applyUntil("群出现在侧栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupName)
	})
	if err := h.tester.Click(groupName); err != nil {
		t.Fatalf("%s: 进入群聊页失败: %v", prof.name, err)
	}
	h.applyUntil("群聊页面板开关就绪", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
		return ok
	})
	tabs = openPreviewTabs(t, h,
		"a.go",
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
	)
	if sc := h.app.PanelScope(); sc != nil && sc.Dir != "" {
		h.app.SetGitStatusSnapshot(sc.Dir, gitutil.Status{IsRepo: true, Branch: branch})
	}
	h.notifyWithLayout()
	h.app.Workspace.BumpWorkspace()
	h.settle()
	waitPreviewFileLoaded(t, h, "beta-very-long-preview-tab-two.go")
	return h, tabs, resolvedDir, projName, branch
}

func TestDumpChrome4Fix1Screenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_CHROME4_FIX1_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_CHROME4_FIX1_SHOTS，跳过截图导出")
	}
	targets := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	for _, prof := range targets {
		h, _, _, _ := setupGroupWithLongProjectAnd3Tabs(t, prof, "on")
		h.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
		h.app.BumpUpd()
		h.tester.Resize(1240, 760)
		h.tester.SetDark(false)
		h.tester.MoveTo(ui.Point{X: 600, Y: 300})
		h.notifySidebarWithLayout()
		h.settle()
		waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
		saveChromeShot(t, h, dir, prof.name+"_group_3tabs_1240")

		if prof.name == "mac" {
			h.tester.SetDark(true)
			h.settle()
			waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
			saveChromeShot(t, h, dir, "mac_group_3tabs_1240_dark")
		}
		if prof.name == "windows" {
			h.tester.SetDark(true)
			h.settle()
			waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
			saveChromeShot(t, h, dir, "windows_group_3tabs_1240_dark")

			h.tester.SetDark(false)
			h.tester.Resize(900, 760)
			h.notifySidebarWithLayout()
			h.settle()
			waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
			saveChromeShot(t, h, dir, "windows_group_3tabs_900")
		}
	}

	// 补拍 Mac 当前标签为短名标签（1 短 + 2 长，当前选中 a.go）的 1240 浅色截图，对照切换器宽度不变且短标签完整。
	hs, tabs, _, _, _ := setupGroupWithShortAndLongTabs(t, mainChromeProfiles[0], "on")
	hs.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
	hs.app.BumpUpd()
	if len(tabs) > 0 {
		panelframe.SelectPanelTab(&hs.app.panels.frame, tabs[0].ID)
	}
	hs.tester.Resize(1240, 760)
	hs.tester.SetDark(false)
	hs.tester.MoveTo(ui.Point{X: 600, Y: 300})
	hs.notifySidebarWithLayout()
	hs.settle()
	waitPreviewFileLoaded(t, hs, "a.go")
	saveChromeShot(t, hs, dir, "mac_group_short_tab_1240")
}

func TestActiveTabStaysVisibleAcrossPanelAnimations(t *testing.T) {
	m := locales.In("zh-Hans")
	profiles := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	tabNames := []string{
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
		"gamma-very-long-preview-tab-three.go",
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			h, _, _, _ := setupGroupWithLongProjectAnd3Tabs(t, prof, "off")
			tabs := h.panelTabs()
			if len(tabs) != 3 {
				t.Fatalf("%s: 预期 3 个标签，实际 %d", prof.name, len(tabs))
			}
			roles := []struct {
				pos  string
				id   int
				name string
			}{
				{"first", tabs[0].ID, tabNames[0]},
				{"middle", tabs[1].ID, tabNames[1]},
				{"last", tabs[2].ID, tabNames[2]},
			}
			for _, role := range roles {
				t.Run(role.pos, func(t *testing.T) {
					panelframe.SetPanelMaximized(&h.app.panels.frame, false)
					h.setPanelOpen(true)
					panelframe.SelectPanelTab(&h.app.panels.frame, role.id)
					h.settle()

					runSeq := func(action string, checkNoReverse bool, isSlide bool, trigger func()) {
						trigger()
						var xs []float32
						var lastScrollX, lastTabX float32
						hasLast := false
						for f := range 45 {
							pumpHarnessUpdates(h)
							h.tester.Frame()
							tl, okTL := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
							tab, okTab := h.tester.AccessByRole(ui.RoleTab, role.name)
							if isSlide && (!okTL || tl.Bounds.W < 80) {
								continue
							}
							if !okTL || !okTab {
								t.Errorf("%s/%s/%s/f%d: 当前标签消失: okTL=%v okTab=%v tl=%+v tab=%+v",
									prof.name, role.pos, action, f, okTL, okTab, tl.Bounds, tab.Bounds)
								continue
							}
							// 须一直露着图标与名称开头（左端未滚出视口，右端留出至少 24px 露出图标+开头）。
							if tab.Bounds.W < 24 || tab.Bounds.X < tl.Bounds.X-1 || tab.Bounds.X > tl.Bounds.X+tl.Bounds.W-24 {
								t.Errorf("%s/%s/%s/f%d: 当前标签未露出图标和名称开头: tab=%+v list=%+v scrollX=%.2f maxX=%.2f",
									prof.name, role.pos, action, f, tab.Bounds, tl.Bounds, h.app.panelCtrl.TabScroll().X(), h.app.panelCtrl.TabScroll().MaxX())
							}
							xs = append(xs, tab.Bounds.X)
							lastScrollX = h.app.panelCtrl.TabScroll().X()
							lastTabX = tab.Bounds.X
							hasLast = true
						}
						if checkNoReverse && len(xs) >= 2 {
							dir := xs[len(xs)-1] - xs[0]
							if math.Abs(float64(dir)) > 1 {
								sign := float32(1)
								if dir < 0 {
									sign = -1
								}
								for i := 1; i < len(xs); i++ {
									if (xs[i]-xs[i-1])*sign < -0.75 {
										t.Errorf("%s/%s/%s: 当前标签左缘反转 f%d=%.2f -> f%d=%.2f (start=%.2f end=%.2f)",
											prof.name, role.pos, action, i-1, xs[i-1], i, xs[i], xs[0], xs[len(xs)-1])
									}
								}
							}
						}
						if hasLast {
							for f := range 10 {
								pumpHarnessUpdates(h)
								h.tester.Frame()
								tab, okTab := h.tester.AccessByRole(ui.RoleTab, role.name)
								if isSlide && !okTab {
									continue
								}
								if !okTab {
									t.Errorf("%s/%s/%s/post-f%d: 停稳后找不到当前标签", prof.name, role.pos, action, f)
									break
								}
								curScrollX := h.app.panelCtrl.TabScroll().X()
								if math.Abs(float64(tab.Bounds.X-lastTabX)) > 0.5 || math.Abs(float64(curScrollX-lastScrollX)) > 0.5 {
									t.Errorf("%s/%s/%s/post-f%d: 动画停后标签仍移动: tabX %.2f->%.2f scrollX %.2f->%.2f",
										prof.name, role.pos, action, f, lastTabX, tab.Bounds.X, lastScrollX, curScrollX)
									break
								}
							}
						}
					}

					runSeq("maximize", true, false, func() { panelframe.SetPanelMaximized(&h.app.panels.frame, true) })
					runSeq("restore", true, false, func() { panelframe.SetPanelMaximized(&h.app.panels.frame, false) })
					// 最大化第 6 帧中途还原。
					runSeq("mid-restore", false, false, func() {
						panelframe.SetPanelMaximized(&h.app.panels.frame, true)
						for range 6 {
							pumpHarnessUpdates(h)
							h.tester.Frame()
						}
						panelframe.SetPanelMaximized(&h.app.panels.frame, false)
					})
					runSeq("close", false, true, func() { h.setPanelOpen(false) })
					runSeq("open", false, true, func() { h.setPanelOpen(true) })
				})
			}
		})
	}
}

func TestWindowResizeDividerMonotonicAllPlatforms(t *testing.T) {
	m := locales.In("zh-Hans")
	for _, prof := range mainChromeProfiles {
		t.Run(prof.name, func(t *testing.T) {
			h, _, _, groupName := setupChromeHarness(t, prof)
			h.app.actions.OpenRailPage(chromeGroupPageSurface)
			h.app.SetSidebarOpen(true)
			h.tester.Resize(1240, 760)
			h.notifySidebarWithLayout()
			h.applyUntil("群出现在侧栏", func() bool {
				h.tester.Frame()
				return h.tester.HasText(groupName)
			})
			if err := h.tester.Click(groupName); err != nil {
				t.Fatalf("%s: 进入群聊页失败: %v", prof.name, err)
			}
			h.applyUntil("群聊页面板开关就绪", func() bool {
				h.tester.Frame()
				_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
				return ok
			})
			h.setPanelOpen(true)
			h.app.Prefs.SetPanelSessions(nil)
			h.notifySidebarWithLayout()
			h.settle()

			var prevDivX float32
			hasPrev := false
			for w := float32(1240); w >= 760; w -= 1 {
				panelW, _, _ := panelframe.PanelWidthFor(&h.app.panels.frame, w, kit.SidebarDefaultWidth, prof.rightZone)
				divX := w - panelW
				if hasPrev && divX > prevDivX+0.5 {
					t.Errorf("%s w=%.0f->%.0f: 分界线左缘往右回头 %.2f -> %.2f (panelW=%.2f)", prof.name, w+1, w, prevDivX, divX, panelW)
				}
				prevDivX, hasPrev = divX, true
			}

			// 真实 UI 走一遍 1240 -> 760（步长 1px），核对真实渲染出的面板左缘（项目切换器左缘）单调向左不回头。
			var prevUIPanelX float32
			hasPrevUI := false
			for w := float32(1240); w >= 760; w -= 1 {
				h.tester.Resize(w, 760)
				h.tester.Frame()
				sw, ok := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
				if !ok {
					t.Fatalf("%s/ui w=%.0f: 找不到项目切换器", prof.name, w)
				}
				curLeft := sw.Bounds.X
				if hasPrevUI && curLeft > prevUIPanelX+0.5 {
					t.Errorf("%s/ui w=%.0f->%.0f: 渲染分界线（切换器左缘）回头 %.2f -> %.2f", prof.name, w+1, w, prevUIPanelX, curLeft)
				}
				prevUIPanelX, hasPrevUI = curLeft, true
			}
		})
	}
}

func TestPanelTabClickMinimalScrollAllPlatforms(t *testing.T) {
	m := locales.In("zh-Hans")
	profiles := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	names := []string{
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
		"gamma-very-long-preview-tab-three.go",
		"delta-very-long-preview-tab-four.go",
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			h := newHarness(t)
			h.app.platformOS = prof.goos
			h.app.Prefs.SetReduceMotion("off")
			h.tester.SetLocale("zh-Hans")
			h.tester.SetTitleBar(prof.bar)
			h.tester.Resize(1240, 760)
			h.app.SetSidebarOpen(true)
			h.settle()

			const groupName = "最小滚动群"
			groupID, resolvedDir := seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), "plume-short"))
			if h.app.Prefs.PanelSessions() == nil {
				h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{})
			}
			h.app.Prefs.SetPanelSession(state.PanelScopeKey(chromeGroupPageSurface, groupID), prefs.SavedPanelState{Width: 700})
			h.app.SetGitStatusSnapshot(resolvedDir, gitutil.Status{IsRepo: true, Branch: "main"})
			h.applyUntil("群出现在侧栏", func() bool {
				h.tester.Frame()
				return h.tester.HasText(groupName)
			})
			if err := h.tester.Click(groupName); err != nil {
				t.Fatalf("%s: 进入群聊页失败: %v", prof.name, err)
			}
			h.applyUntil("群聊页面板开关就绪", func() bool {
				h.tester.Frame()
				_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
				return ok
			})
			// 收起侧栏使可用宽大于 700+420，确保三端面板真实达到 700px。
			h.app.SetSidebarOpen(false)
			tabs := openPreviewTabs(t, h, names...)
			h.notifyWithLayout()
			h.app.Workspace.BumpWorkspace()
			h.settle()
			waitPreviewFileLoaded(t, h, names[3])

			// 先切到第一个再切到第二个，确保从第二个切到第三个时第三个右缘超出（或接近）可视区。
			panelframe.SelectPanelTab(&h.app.panels.frame, tabs[0].ID)
			h.settle()
			panelframe.SelectPanelTab(&h.app.panels.frame, tabs[1].ID)
			h.settle()

			scrollSt := h.app.panelCtrl.TabScroll()
			tlBefore, okTL := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
			tab3Before, okT3 := h.tester.AccessByRole(ui.RoleTab, names[2])
			if !okTL || !okT3 {
				t.Fatalf("%s: 切换前找不到标签区或第 3 个标签: okTL=%v okT3=%v", prof.name, okTL, okT3)
			}
			prevScrollX := scrollSt.X()
			// ui.RoleTab 位于标签芯片内层选择按钮上，外侧还有关闭按钮 16px 与右内边距 2px；按完整芯片宽计算最小滚动距离。
			cr := tab3Before.UnclippedBounds
			if cr.W <= 1 {
				cr = tab3Before.Bounds
			}
			const tabCloseAndPad = float32(18)
			chipW := cr.W + tabCloseAndPad
			sr := tlBefore.Bounds
			leftPad := min(float32(30), max(float32(0), sr.W-chipW-2))
			rightPad := min(float32(30), max(float32(0), sr.W-chipW-leftPad))
			minDelta := max(float32(0), (cr.X+chipW)-(sr.X+sr.W-rightPad))

			panelframe.SelectPanelTab(&h.app.panels.frame, tabs[2].ID)
			h.settle()

			curScrollX := scrollSt.X()
			moved := curScrollX - prevScrollX
			tlAfter, okTLA := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
			tab3After, okT3A := h.tester.AccessByRole(ui.RoleTab, names[2])
			if !okTLA || !okT3A {
				t.Fatalf("%s: 切换后找不到标签区或第 3 个标签", prof.name)
			}
			if moved > minDelta+1 {
				t.Errorf("%s: 点击第 3 个标签滚动过度: prev=%.2f cur=%.2f moved=%.2f minDelta=%.2f listW=%.2f chipW=%.2f",
					prof.name, prevScrollX, curScrollX, moved, minDelta, sr.W, chipW)
			}
			if sr.W > chipW+leftPad+40 && tab3After.Bounds.X <= tlAfter.Bounds.X+leftPad+20 {
				t.Errorf("%s: 第 3 个标签被贴到最左边: tabX=%.2f listX=%.2f leftPad=%.2f listW=%.2f chipW=%.2f",
					prof.name, tab3After.Bounds.X, tlAfter.Bounds.X, leftPad, tlAfter.Bounds.W, chipW)
			}
			t.Logf("%s: listW=%.2f chipW=%.2f prevX=%.2f curX=%.2f moved=%.2f minDelta=%.2f tab3AfterX=%.2f listX=%.2f",
				prof.name, sr.W, chipW, prevScrollX, curScrollX, moved, minDelta, tab3After.Bounds.X, tlAfter.Bounds.X)
		})
	}
}

func tabChipFadeDiff(refImg image.Image, refRect ui.Rect, curImg image.Image, curRect ui.Rect, winW float32) float64 {
	scale := float32(refImg.Bounds().Dx()) / winW
	if scale <= 0 {
		scale = 1
	}
	luma := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		return (float64(r) + float64(g) + float64(b)) / (3 * 257)
	}
	// 采样图标区与名称开头（相对标签左缘 8..34px、垂直 6..20px），检查是否被左羽化压灰。
	var sum float64
	var refLumas, curLumas []float64
	for dy := float32(6); dy <= 20; dy += 1 {
		for dx := float32(8); dx <= 34; dx += 1 {
			rx := int(math.Round(float64((refRect.X + dx) * scale)))
			ry := int(math.Round(float64((refRect.Y + dy) * scale)))
			cx := int(math.Round(float64((curRect.X + dx) * scale)))
			cy := int(math.Round(float64((curRect.Y + dy) * scale)))
			if !image.Pt(rx, ry).In(refImg.Bounds()) || !image.Pt(cx, cy).In(curImg.Bounds()) {
				continue
			}
			rc, cc := refImg.At(rx, ry), curImg.At(cx, cy)
			rr, rg, rb, _ := rc.RGBA()
			cr, cg, cb, _ := cc.RGBA()
			sum += (math.Abs(float64(rr)-float64(cr)) + math.Abs(float64(rg)-float64(cg)) + math.Abs(float64(rb)-float64(cb))) / (3 * 257)
			refLumas = append(refLumas, luma(rc))
			curLumas = append(curLumas, luma(cc))
		}
	}
	n := len(refLumas)
	if n == 0 {
		return 0
	}
	refFrac := refRect.X*scale - float32(math.Round(float64(refRect.X*scale)))
	curFrac := curRect.X*scale - float32(math.Round(float64(curRect.X*scale)))
	if math.Abs(float64(refFrac-curFrac)) < 0.05 {
		return sum / float64(n)
	}
	// 当参考图与当前图存在半像素栅格相位差（如 refRect.X=772.5 对 tab.X=848）时，
	// 1px 笔画边缘会产生纯抗锯齿错位；改为对比整块区域均值与最暗 15% 笔画核心亮度升高量（真羽化压灰会冲淡 >80）。
	var refSum, curSum float64
	for i := range n {
		refSum += refLumas[i]
		curSum += curLumas[i]
	}
	slices.Sort(refLumas)
	slices.Sort(curLumas)
	k := max(1, n*15/100)
	var refDark, curDark float64
	for i := range k {
		refDark += refLumas[i]
		curDark += curLumas[i]
	}
	meanDiff := math.Abs(curSum-refSum) / float64(n)
	darkRise := (curDark - refDark) / float64(k)
	// 将 darkRise 阈值 15 折算至调用方 6 的尺度，保持整块未压灰时通过、暗笔画被冲淡时必报。
	return max(meanDiff, darkRise*6/15)
}

func TestAdaptiveTabLabelAndNoFadeOverlapAllPlatforms(t *testing.T) {
	m := locales.In("zh-Hans")
	profiles := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	names := []string{
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
		"gamma-very-long-preview-tab-three.go",
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			h, _, _, _ := setupGroupWithLongProjectAnd3Tabs(t, prof, "off")
			tabs := h.panelTabs()
			if len(tabs) != 3 {
				t.Fatalf("%s: 预期 3 个标签，实际 %d", prof.name, len(tabs))
			}
			sc := h.app.PanelScope()
			if sc == nil {
				t.Fatalf("%s: 缺少 PanelScope", prof.name)
			}
			scopeKey := sc.Key

			// 先在 760 宽裕态下（侧栏收起）为每个标签采一张无羽化覆盖参考图，并验证宽度上限仍为 144。
			// SelectPanelTab 会调用 PersistScope 把内存里未拖过的 Width=0 落盘覆写 Prefs.PanelSessions，
			// 故每次切标签后重新写入目标宽度并刷新结算，确保真正采到指定宽度下的布局。
			h.app.SetSidebarOpen(false)
			refImgs := make([]image.Image, 3)
			refRects := make([]ui.Rect, 3)
			refWidths := make([]float32, 3)
			for i, name := range names {
				panelframe.SelectPanelTab(&h.app.panels.frame, tabs[i].ID)
				h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: 760}})
				h.notifySidebarWithLayout()
				h.settle()
				tab, ok := h.tester.AccessByRole(ui.RoleTab, name)
				if !ok {
					t.Fatalf("%s/ref/%s: 找不到标签", prof.name, name)
				}
				if tab.Bounds.W < 170 {
					t.Fatalf("%s/ref/%s: 宽裕态未按 144 文字上限展开: tabW=%.2f", prof.name, name, tab.Bounds.W)
				}
				refImgs[i] = cloneImage(h.tester.Image())
				refRects[i] = tab.Bounds
				refWidths[i] = tab.Bounds.W
				if i > 0 && math.Abs(float64(refWidths[i]-refWidths[0])) > 1.5 {
					t.Errorf("%s/wide: 切换长标签宽度跳变 %s=%.2f vs %s=%.2f", prof.name, names[0], refWidths[0], name, refWidths[i])
				}
			}

			// 1. 默认面板宽和最窄面板宽（1240 宽，侧栏开）：first/middle/last 图标、名称开头、关闭按钮均完整且无羽化压灰。
			h.app.SetSidebarOpen(true)
			_, minDragW, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, kit.SidebarDefaultWidth, prof.rightZone)
			widths := []struct {
				label string
				width float32
			}{
				{"default", 0},
				{"min", minDragW},
			}
			roles := []string{"first", "middle", "last"}
			for _, wc := range widths {
				for i, name := range names {
					panelframe.SelectPanelTab(&h.app.panels.frame, tabs[i].ID)
					if wc.width > 0 {
						h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: wc.width}})
					} else {
						h.app.Prefs.SetPanelSessions(nil)
					}
					h.notifySidebarWithLayout()
					h.settle()
					tl, okTL := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
					tab, okTab := h.tester.AccessByRole(ui.RoleTab, name)
					closeBtn, okClose := h.tester.AccessByRole(ui.RoleButton, m.PanelCloseTabLabel(name))
					if !okTL || !okTab || !okClose {
						t.Fatalf("%s/%s/%s: 找不到标签控件: okTL=%v okTab=%v okClose=%v",
							prof.name, wc.label, roles[i], okTL, okTab, okClose)
					}
					if tab.Bounds.X < tl.Bounds.X-0.5 || tab.Bounds.X+tab.Bounds.W > tl.Bounds.X+tl.Bounds.W+0.5 {
						t.Errorf("%s/%s/%s: 当前标签超出标签区: tab=%+v list=%+v",
							prof.name, wc.label, roles[i], tab.Bounds, tl.Bounds)
					}
					if tab.UnclippedBounds.W > tab.Bounds.W+0.5 {
						t.Errorf("%s/%s/%s: 当前标签图标或文字被裁切: bounds=%+v unclipped=%+v",
							prof.name, wc.label, roles[i], tab.Bounds, tab.UnclippedBounds)
					}
					if closeBtn.Bounds.W < 15 || closeBtn.Bounds.X < tl.Bounds.X-0.5 || closeBtn.Bounds.X+closeBtn.Bounds.W > tl.Bounds.X+tl.Bounds.W+0.5 {
						t.Errorf("%s/%s/%s: 关闭按钮不完整或超出标签区: close=%+v list=%+v",
							prof.name, wc.label, roles[i], closeBtn.Bounds, tl.Bounds)
					}
					if diff := tabChipFadeDiff(refImgs[i], refRects[i], h.tester.Image(), tab.Bounds, 1240); diff > 6 {
						t.Errorf("%s/%s/%s: 图标与名称开头疑似被羽化压灰: diff=%.2f tab=%+v list=%+v scrollX=%.2f maxX=%.2f",
							prof.name, wc.label, roles[i], diff, tab.Bounds, tl.Bounds, h.app.panelCtrl.TabScroll().X(), h.app.panelCtrl.TabScroll().MaxX())
					}
					t.Logf("%s/%s/%s: listW=%.2f tabW=%.2f closeX=%.2f..%.2f",
						prof.name, wc.label, roles[i], tl.Bounds.W, tab.Bounds.W, closeBtn.Bounds.X, closeBtn.Bounds.X+closeBtn.Bounds.W)
				}
			}

			// 2. 拖分隔条从最宽(760)到最窄(minDragW)再拖回最宽：标签宽度单调连续变化，不来回。
			h.app.SetSidebarOpen(false)
			_, minNoSideW, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, 0, prof.rightZone)
			panelframe.SelectPanelTab(&h.app.panels.frame, tabs[2].ID)
			var steps []float32
			for w := float32(760); w > minNoSideW; w -= 12 {
				steps = append(steps, w)
			}
			steps = append(steps, minNoSideW)
			var shrinkWs []float32
			for _, w := range steps {
				h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: w}})
				h.notifyWithLayout()
				h.settle()
				tab, ok := h.tester.AccessByRole(ui.RoleTab, names[2])
				if !ok {
					t.Fatalf("%s/drag-shrink w=%.0f: 找不到当前标签", prof.name, w)
				}
				shrinkWs = append(shrinkWs, tab.Bounds.W)
			}
			for i := 1; i < len(shrinkWs); i++ {
				if shrinkWs[i] > shrinkWs[i-1]+0.5 {
					t.Errorf("%s/drag-shrink w=%.0f->%.0f: 标签宽度反转 %.2f -> %.2f",
						prof.name, steps[i-1], steps[i], shrinkWs[i-1], shrinkWs[i])
				}
			}
			if shrinkWs[len(shrinkWs)-1] >= shrinkWs[0]-0.5 {
				t.Errorf("%s/drag-shrink: 拖到最窄标签未缩短: wide=%.2f narrow=%.2f",
					prof.name, shrinkWs[0], shrinkWs[len(shrinkWs)-1])
			}
			var growWs []float32
			for i := len(steps) - 1; i >= 0; i-- {
				h.app.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{scopeKey: {Width: steps[i]}})
				h.notifyWithLayout()
				h.settle()
				tab, ok := h.tester.AccessByRole(ui.RoleTab, names[2])
				if !ok {
					t.Fatalf("%s/drag-grow w=%.0f: 找不到当前标签", prof.name, steps[i])
				}
				growWs = append(growWs, tab.Bounds.W)
			}
			for i := 1; i < len(growWs); i++ {
				if growWs[i] < growWs[i-1]-0.5 {
					t.Errorf("%s/drag-grow: 标签宽度反转 %.2f -> %.2f", prof.name, growWs[i-1], growWs[i])
				}
			}
			if math.Abs(float64(growWs[len(growWs)-1]-refWidths[2])) > 1.5 {
				t.Errorf("%s/drag-grow: 拖回最宽后标签未恢复 144 上限宽: cur=%.2f ref=%.2f",
					prof.name, growWs[len(growWs)-1], refWidths[2])
			}
		})
	}

	// Windows 900 宽（标签区窄于单个标签最小宽）：first/middle/last 均以左缘贴齐标签区左边，露出图标而非关闭按钮，且停后不再动。
	t.Run("windows-narrow-900-left-align-icon", func(t *testing.T) {
		winProf := mainChromeProfiles[2]
		h, _, _, _ := setupGroupWithLongProjectAnd3Tabs(t, winProf, "on")
		h.tester.Resize(900, 760)
		h.app.SetSidebarOpen(true)
		h.notifySidebarWithLayout()
		h.settle()
		tabs := h.panelTabs()
		if len(tabs) != 3 {
			t.Fatalf("预期 3 个标签，实际 %d", len(tabs))
		}
		roles := []string{"first", "middle", "last"}
		for i, name := range names {
			panelframe.SelectPanelTab(&h.app.panels.frame, tabs[i].ID)
			h.notifyWithLayout()
			h.settle()
			tl, okTL := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
			tab, okTab := h.tester.AccessByRole(ui.RoleTab, name)
			closeBtn, okClose := h.tester.AccessByRole(ui.RoleButton, m.PanelCloseTabLabel(name))
			if !okTL || !okTab || !okClose {
				t.Fatalf("windows-900/%s: 找不到标签控件: okTL=%v okTab=%v okClose=%v",
					roles[i], okTL, okTab, okClose)
			}
			if math.Abs(float64(tab.Bounds.X-tl.Bounds.X)) > 0.5 {
				t.Errorf("windows-900/%s: 标签左缘未贴齐标签区左边: tab=%+v list=%+v",
					roles[i], tab.Bounds, tl.Bounds)
			}
			if closeBtn.Bounds.X < tl.Bounds.X+tl.Bounds.W-0.5 {
				t.Errorf("windows-900/%s: 关闭按钮挤进了窄标签区（应优先露出左侧图标）: close=%+v list=%+v",
					roles[i], closeBtn.Bounds, tl.Bounds)
			}
			sx0 := h.app.panelCtrl.TabScroll().X()
			tx0 := tab.Bounds.X
			h.tester.Advance(3 * time.Second)
			h.drainUpdates()
			h.tester.Frame()
			sx1 := h.app.panelCtrl.TabScroll().X()
			tab1, okTab1 := h.tester.AccessByRole(ui.RoleTab, name)
			if !okTab1 || math.Abs(float64(sx1-sx0)) > 0.5 || math.Abs(float64(tab1.Bounds.X-tx0)) > 0.5 {
				t.Errorf("windows-900/%s: 动画停后仍在移动: scrollX %.2f->%.2f tabX %.2f->%.2f",
					roles[i], sx0, sx1, tx0, tab1.Bounds.X)
			}
			t.Logf("windows-900/%s: listX=%.2f listW=%.2f tabX=%.2f tabW=%.2f closeX=%.2f scrollX=%.2f",
				roles[i], tl.Bounds.X, tl.Bounds.W, tab.Bounds.X, tab.Bounds.W, closeBtn.Bounds.X, sx0)
		}
	})
}

func TestDumpChrome4Fix2Screenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_CHROME4_FIX2_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_CHROME4_FIX2_SHOTS，跳过截图导出")
	}
	targets := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	for _, prof := range targets {
		h, _, _, _ := setupGroupWithLongProjectAnd3Tabs(t, prof, "on")
		h.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
		h.app.BumpUpd()
		h.tester.Resize(1240, 760)
		h.tester.SetDark(false)
		h.tester.MoveTo(ui.Point{X: 600, Y: 300})
		h.notifySidebarWithLayout()
		h.settle()
		waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
		saveChromeShot(t, h, dir, prof.name+"_group_default_1240")

		if prof.name == "windows" {
			h.tester.Resize(900, 760)
			h.notifySidebarWithLayout()
			h.settle()
			waitPreviewFileLoaded(t, h, "gamma-very-long-preview-tab-three.go")
			saveChromeShot(t, h, dir, "windows_group_narrow_900")
		}
	}

	// Windows 1240 宽插件独立页（tsx-rail）开着面板和 3 个长名标签。
	winProf := mainChromeProfiles[2]
	th, _, pageKey, _ := setupChromeTSXRailHarness(t, winProf, "on")
	th.app.HostRuntime.Upd = stateupd.UpdateState{Status: stateupd.UpdateAvailable, Version: "0.4.2"}
	th.tester.Resize(1240, 760)
	th.tester.SetDark(false)
	th.app.actions.OpenRailPage(pageKey)
	waitChromeTSXText(t, th, chromeTSXMarker)
	openPreviewTabs(t, th,
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
		"gamma-very-long-preview-tab-three.go",
	)
	th.app.SetSidebarOpen(true)
	th.setPanelOpen(true)
	th.tester.MoveTo(ui.Point{X: 600, Y: 300})
	th.notifySidebarWithLayout()
	th.settle()
	waitPreviewFileLoaded(t, th, "gamma-very-long-preview-tab-three.go")
	saveChromeShot(t, th, dir, "windows_tsx_rail_panel_1240")
}

const (
	chromeTSXHeaderAlphaTitle = "AlphaHdrTitle"
	chromeTSXHeaderAlphaBtn   = "AlphaHdrAction"
	chromeTSXHeaderBetaTitle  = "BetaHdrTitle"
	chromeTSXHeaderBetaBtn    = "BetaHdrAction"
)

func setupChromeTSXPageHeaderHarness(
	t *testing.T,
	prof chromeTestProfile,
	reduceMotion string,
) (h *harness, chatID, alphaPageKey, betaPageKey, ownSID, foreignSID, archivedSID string, rt *chromeTSXFakeRuntime) {
	t.Helper()
	h, s1, _, _ := setupChromeHarness(t, prof)
	h.app.Prefs.SetReduceMotion(reduceMotion)
	chatID = s1

	const (
		alphaPlugin = "com.acme.chrome-hdr-alpha"
		betaPlugin  = "com.acme.chrome-hdr-beta"
	)
	alphaPageKey = "ext:" + alphaPlugin + ":main"
	betaPageKey = "ext:" + betaPlugin + ":main"

	ownSID, foreignSID, archivedSID = "sess-hdr-own", "sess-hdr-foreign", "sess-hdr-archived"
	for _, sum := range []session.Summary{
		{ID: ownSID, Title: "Alpha自有会话", Owner: alphaPlugin},
		{ID: foreignSID, Title: "他插件会话", Owner: "com.other.plugin"},
		{ID: archivedSID, Title: "Alpha归档会话", Owner: alphaPlugin, Archived: true},
	} {
		h.app.InsertSessionSummary(sum, len(h.app.Sessions))
	}

	projA := filepath.Join(t.TempDir(), "alpha-project-workspace")
	projB := filepath.Join(t.TempDir(), "beta-project-workspace")
	_ = os.MkdirAll(projA, 0o755)
	_ = os.MkdirAll(projB, 0o755)

	rt = newChromeTSXFakeRuntime()
	alphaPageSrc := `
import { Column, Text, createEffect } from "mygo/ui"
import { PlumeHost, useSignal } from "mygo/go"

export default function AlphaPage() {
  const [surfaceVisible] = useSignal<boolean>("surfaceVisible")
  createEffect(() => {
    if (!surfaceVisible()) return
    PlumeHost.setPanelScope({
      key: "alpha-scope",
      defaultProject: "` + filepath.ToSlash(projA) + `",
      projects: [
        { id: "p-alpha", name: "Alpha-Very-Long-Workspace", dir: "` + filepath.ToSlash(projA) + `" },
        { id: "p-beta", name: "Beta-Workspace", dir: "` + filepath.ToSlash(projB) + `" }
      ],
      sessions: [
        { id: "` + ownSID + `", label: "Alpha Own", member: "Alpha", dir: "` + filepath.ToSlash(projA) + `" },
        { id: "` + chatID + `", label: "Main Leak", member: "User", dir: "` + filepath.ToSlash(projA) + `" },
        { id: "` + foreignSID + `", label: "Foreign Leak", member: "Other", dir: "` + filepath.ToSlash(projA) + `" },
        { id: "` + archivedSID + `", label: "Archived Leak", member: "Alpha", dir: "` + filepath.ToSlash(projA) + `" }
      ]
    })
  })
  return (
    <Column style={{ width: "fill", height: "fill", padding: 20 }}>
      <Text>AlphaPageBody</Text>
    </Column>
  )
}
`
	alphaHdrSrc := `
import { Row, Text, Show, createSignal } from "mygo/ui"
import { PlumeButton } from "mygo/go"

export default function AlphaHeader() {
  const [empty, setEmpty] = createSignal(false)
  return (
    <Row style={{ gap: 6, align: "center" }}>
      <Show when={() => !empty()}>
        <Row style={{ gap: 6, align: "center" }}>
          <Text>` + chromeTSXHeaderAlphaTitle + `</Text>
          <PlumeButton text="` + chromeTSXHeaderAlphaBtn + `" size="sm" onClick={() => setEmpty(true)} />
        </Row>
      </Show>
    </Row>
  )
}
`
	betaPageSrc := `
import { Column, Text } from "mygo/ui"
export default function BetaPage() {
  return <Column style={{ width: "fill", height: "fill", padding: 20 }}><Text>BetaPageBody</Text></Column>
}
`
	betaHdrSrc := `
import { Row, Text } from "mygo/ui"
import { PlumeButton } from "mygo/go"
export default function BetaHeader() {
  return (
    <Row style={{ gap: 6, align: "center" }}>
      <Text>` + chromeTSXHeaderBetaTitle + `</Text>
      <PlumeButton text="` + chromeTSXHeaderBetaBtn + `" size="sm" onClick={() => {}} />
    </Row>
  )
}
`
	rt.stage(t, alphaPlugin, "gen-1", map[string]string{"Page.tsx": alphaPageSrc, "Header.tsx": alphaHdrSrc})
	rt.stage(t, betaPlugin, "gen-1", map[string]string{"Page.tsx": betaPageSrc, "Header.tsx": betaHdrSrc})

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{
		Runtime:     rt,
		SessionIDFn: func() string { return chatID },
	})
	t.Cleanup(mgr.Close)
	adapter := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{
				{
					PluginID: alphaPlugin, Origin: "market", DisplayName: "Alpha页", Generation: "gen-1", EnabledOrder: 1,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "main", Title: "Alpha页", Icon: "layers", Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx"},
				},
				{
					PluginID: alphaPlugin, Origin: "market", DisplayName: "Alpha页", Generation: "gen-1", EnabledOrder: 1,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPageHeader, ID: "hdr", PageID: "main", Title: "Alpha页头", Presentation: pluginapi.PresentationTSX, Entry: "ui/Header.tsx"},
				},
				{
					PluginID: betaPlugin, Origin: "market", DisplayName: "Beta页", Generation: "gen-1", EnabledOrder: 2,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "main", Title: "Beta页", Icon: "sparkles", Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx"},
				},
				{
					PluginID: betaPlugin, Origin: "market", DisplayName: "Beta页", Generation: "gen-1", EnabledOrder: 2,
					Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPageHeader, ID: "hdr", PageID: "main", Title: "Beta页头", Presentation: pluginapi.PresentationTSX, Entry: "ui/Header.tsx"},
				},
			}
		},
	})
	h.app.bindTSXInteraction(adapter, nil)
	h.app.pluginUIMgr = mgr
	h.app.extUI = adapter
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
	h.notifySidebarWithLayout()
	h.settle()
	return h, chatID, alphaPageKey, betaPageKey, ownSID, foreignSID, archivedSID, rt
}

func assertTSXPageHeaderHidden(t *testing.T, h *harness, title, btnText, ctx string) {
	t.Helper()
	if h.tester.HasText(title) {
		t.Errorf("%s: 隐藏态仍可见页头文本 %q", ctx, title)
	}
	for _, info := range h.tester.AccessAll() {
		if info.Bounds.W <= 0.5 || info.Bounds.H <= 0.5 {
			continue
		}
		if info.Name == title || info.Name == btnText {
			t.Errorf("%s: 隐藏态读屏仍可读到页头控件 %q (%+v)", ctx, info.Name, info.Bounds)
		}
	}
}

func TestTSXPageHeaderChromeLayoutMatrix(t *testing.T) {
	sideStates := []bool{true, false}
	panelStates := []string{"closed", "open", "max"}
	updStates := []string{"none", "available", "downloading"}
	widths := []float32{1240, 900, 760}

	for _, prof := range mainChromeProfiles {
		t.Run(prof.name, func(t *testing.T) {
			h, chatID, alphaKey, betaKey, ownSID, _, _, _ := setupChromeTSXPageHeaderHarness(t, prof, "on")
			h.app.actions.OpenRailPage(alphaKey)
			waitChromeTSXText(t, h, chromeTSXHeaderAlphaTitle)
			h.applyUntil("等待 PlumeHost.setPanelScope 生效", func() bool {
				pumpHarnessUpdates(h)
				h.tester.Frame()
				return h.app.PanelScope() != nil
			})

			// 校验 PlumeHost.setPanelScope 已过滤跨插件/主对话/归档会话。
			gotSess := h.app.PanelScopeSessions()
			if len(gotSess) != 1 || gotSess[0].ID != ownSID {
				t.Fatalf("%s: setPanelScope 应仅保留自有活跃会话 %q，实际=%+v", prof.name, ownSID, gotSess)
			}

			openPreviewTabs(t, h,
				"alpha-very-long-preview-tab-one.go",
				"beta-very-long-preview-tab-two.go",
				"gamma-very-long-preview-tab-three.go",
			)
			h.setPanelOpen(false)
			h.notifyWithLayout()
			h.settle()

			checked := 0
			for _, sideOpen := range sideStates {
				for _, panelSt := range panelStates {
					for _, upd := range updStates {
						for _, winW := range widths {
							ctx := fmt.Sprintf("%s/tsx-page-header/side=%v/panel=%s/upd=%s/w=%.0f", prof.name, sideOpen, panelSt, upd, winW)
							h.app.SetSidebarOpen(sideOpen)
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
							h.notifySidebarWithLayout()
							h.settle()

							assertTopChromeInvariants(t, h, prof, winW, ctx)
							if panelSt != "max" {
								if btn, ok := h.tester.AccessByRole(ui.RoleButton, chromeTSXHeaderAlphaBtn); ok && btn.Bounds.W > 0.5 {
									if btn.Bounds.Y < -0.5 || btn.Bounds.Y+btn.Bounds.H > kit.MainToolbarHeight+0.5 {
										t.Errorf("%s: TSX page_header 按钮越出 40px 顶行: %+v", ctx, btn.Bounds)
									}
								}
							} else {
								assertTSXPageHeaderHidden(t, h, chromeTSXHeaderAlphaTitle, chromeTSXHeaderAlphaBtn, ctx+"/maximized")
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

			// 顶行空白区可拖拽，页头交互按钮不可拖拽；切至空态后空白区保持可拖拽。
			panelframe.SetPanelMaximized(&h.app.panels.frame, false)
			h.setPanelOpen(false)
			applyChromeUpdateState(h, "none")
			h.app.SetSidebarOpen(true)
			h.tester.Resize(1240, 760)
			h.notifySidebarWithLayout()
			h.settle()

			hdrBtn, ok := h.tester.AccessByRole(ui.RoleButton, chromeTSXHeaderAlphaBtn)
			if !ok {
				t.Fatalf("%s: 找不到 TSX page_header 按钮 %q", prof.name, chromeTSXHeaderAlphaBtn)
			}
			if h.tester.DragRegionAt(hdrBtn.Bounds.Center()) {
				t.Errorf("%s: TSX page_header 按钮中心不应命中拖拽区", prof.name)
			}
			emptyPt := ui.Point{X: hdrBtn.Bounds.X + hdrBtn.Bounds.W + 80, Y: kit.MainToolbarHeight / 2}
			if !h.tester.DragRegionAt(emptyPt) {
				t.Errorf("%s: TSX page_header 右侧空白区 %+v 应保持可拖拽", prof.name, emptyPt)
			}

			// 切至另一个 TSX 独立页（开启动效）：逐帧校验零重影（不会同帧出现两套页头文字或按钮）。
			h.app.Prefs.SetReduceMotion("off")
			h.app.actions.OpenRailPage(betaKey)
			h.notifyWithLayout()
			for step := 0; step < 22; step++ {
				pumpHarnessUpdates(h)
				h.tester.Advance(16 * time.Millisecond)
				h.tester.Frame()
				hasAlpha := h.tester.HasText(chromeTSXHeaderAlphaTitle)
				hasBeta := h.tester.HasText(chromeTSXHeaderBetaTitle)
				if hasAlpha && hasBeta {
					t.Fatalf("%s: 切页第 %d 帧出现 page_header 双层重影（Alpha 与 Beta 同时可见）", prof.name, step)
				}
			}
			waitChromeTSXText(t, h, chromeTSXHeaderBetaTitle)
			assertTSXPageHeaderHidden(t, h, chromeTSXHeaderAlphaTitle, chromeTSXHeaderAlphaBtn, prof.name+"/after-switch-to-beta")

			// 切回 Alpha 后点击按钮令其进入空态：控件消失且原按钮位置变为可拖拽区。
			h.app.Prefs.SetReduceMotion("on")
			h.app.actions.OpenRailPage(alphaKey)
			h.notifyWithLayout()
			h.settle()
			waitChromeTSXText(t, h, chromeTSXHeaderAlphaTitle)
			if err := h.tester.Click(chromeTSXHeaderAlphaBtn); err != nil {
				t.Fatalf("%s: 点击 Alpha 页头切空态失败: %v", prof.name, err)
			}
			h.settle()
			assertTSXPageHeaderHidden(t, h, chromeTSXHeaderAlphaTitle, chromeTSXHeaderAlphaBtn, prof.name+"/empty-state")
			if !h.tester.DragRegionAt(hdrBtn.Bounds.Center()) {
				t.Errorf("%s: 页头空态后顶行空白区应保持可拖拽", prof.name)
			}

			// 切离至主对话：页头不可见，且 PlumeHost.setPanelScope 自动清零恢复主对话作用域。
			h.app.sessions.OpenSession(chatID)
			h.notifyWithLayout()
			h.settle()
			assertTSXPageHeaderHidden(t, h, chromeTSXHeaderAlphaTitle, chromeTSXHeaderAlphaBtn, prof.name+"/left-to-chat")
			assertTSXPageHeaderHidden(t, h, chromeTSXHeaderBetaTitle, chromeTSXHeaderBetaBtn, prof.name+"/left-to-chat-beta")
			if h.app.PanelScope() != nil {
				t.Fatalf("%s: 切离 TSX 页后主对话面板作用域应已清零，实际=%+v", prof.name, h.app.PanelScope())
			}
			if h.app.PanelSessionID() != chatID {
				t.Fatalf("%s: 切离 TSX 页后 PanelSessionID 应恢复主对话 %q，实际=%q", prof.name, chatID, h.app.PanelSessionID())
			}
			t.Logf("%s: tsx-page-header 核验 %d 个组合 + 拖拽/零重影/空态/作用域恢复全部通过", prof.name, checked)
		})
	}
}

func TestMainTopRowSwitchesBetweenExtensionsHubAndHeaderlessPluginPage(t *testing.T) {
	prof := mainChromeProfiles[0]
	h, _, _, _ := setupChromeHarness(t, prof)
	h.app.SetSidebarOpen(true)
	h.app.Prefs.SetReduceMotion("on")

	const (
		plainPlugin = "com.acme.plain-page"
		plainPageID = "ext:" + plainPlugin + ":main"
	)
	rt := newChromeTSXFakeRuntime()
	rt.stage(t, plainPlugin, "gen-1", map[string]string{
		"Page.tsx": `
import { Column, Text } from "mygo/ui"
export default function PlainPage() {
  return <Column style={{ width: "fill", height: "fill", padding: 20 }}><Text>PlainHeaderlessBody</Text></Column>
}
`,
	})
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: rt})
	t.Cleanup(mgr.Close)
	adapter := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{{
				PluginID: plainPlugin, Origin: "market", DisplayName: "Plain页", Generation: "gen-1", EnabledOrder: 1,
				Slot: pluginapi.UISlotDecl{
					Kind: pluginapi.UISlotPage, ID: "main", Title: "Plain页", Icon: "clock",
					Presentation: pluginapi.PresentationTSX, Entry: "ui/Page.tsx",
				},
			}}
		},
	})
	h.app.bindTSXInteraction(adapter, nil)
	h.app.pluginUIMgr = mgr
	h.app.extUI = adapter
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
	h.notifySidebarWithLayout()
	h.settle()

	m := locales.In("zh-Hans")
	hasMarketCrumbInTopRow := func() bool {
		for _, info := range h.tester.AccessAll() {
			if info.Bounds.W <= 0.5 || info.Bounds.H <= 0.5 {
				continue
			}
			if info.Bounds.Y < kit.MainToolbarHeight && info.Name == m.SidebarNavMarketplace() {
				return true
			}
		}
		return false
	}

	// 1. 先进入「插件市场」：40px 顶行必须渲染插件市场面包屑。
	h.app.LeavePluginRailPage()
	h.app.AgentRuntime.SidebarNav.OpenExtensions(h.app.turnHost.ExtensionsHub(), stateext.TabSkills)
	h.app.SyncStageNav()
	h.notifySidebarWithLayout()
	h.settle()
	if !hasMarketCrumbInTopRow() {
		t.Fatalf("进入插件市场后顶行应显示 %q 面包屑", m.SidebarNavMarketplace())
	}

	// 2. 直接切到无 page_header 的插件独立页：顶行不得残留「插件市场」面包屑。
	h.app.actions.OpenRailPage(plainPageID)
	h.notifySidebarWithLayout()
	h.settle()
	waitChromeTSXText(t, h, "PlainHeaderlessBody")
	if hasMarketCrumbInTopRow() {
		t.Fatalf("从插件市场切到无 page_header 插件独立页后，顶行仍残留 %q 面包屑", m.SidebarNavMarketplace())
	}

	// 3. 再从无 page_header 插件独立页直接切回「插件市场」：顶行必须恢复「插件市场」面包屑。
	h.app.LeavePluginRailPage()
	h.app.AgentRuntime.SidebarNav.OpenExtensions(h.app.turnHost.ExtensionsHub(), stateext.TabSkills)
	h.app.SyncStageNav()
	h.notifySidebarWithLayout()
	h.settle()
	if !hasMarketCrumbInTopRow() {
		t.Fatalf("从无 page_header 插件独立页切回插件市场后，顶行未恢复 %q 面包屑", m.SidebarNavMarketplace())
	}
}
