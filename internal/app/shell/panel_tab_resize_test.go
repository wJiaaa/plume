// panel_tab_resize_test.go 验证拖动调宽时当前标签与标签区同帧贴合、不漂移，以及 Mac 群聊页带声音长名内联标签不越界且切换声音不改变项目切换器宽度。
package shell

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func setupGroupWithLongProjectAnd4Tabs(t *testing.T, prof chromeTestProfile, reduceMotion string) (h *harness, names []string) {
	t.Helper()
	m := locales.In("zh-Hans")
	const projName = "plume-long-project-workspace"
	const branch = "feature/scope-switcher-shrink"

	h = newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.ReduceMotion = reduceMotion
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SidebarOpen = true
	h.settle()

	const groupName = "逐帧拖标签测试群"
	_, resolvedDir := seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), projName))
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
	names = []string{
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
		"gamma-very-long-preview-tab-three.go",
		"delta-very-long-preview-tab-four.go",
	}
	openPreviewTabs(t, h, names...)
	if sc := h.app.PanelScope(); sc != nil && sc.Dir != "" {
		h.app.SetGitStatusSnapshot(sc.Dir, gitutil.Status{IsRepo: true, Branch: branch})
	}
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel, kit.DomainComposer)
	h.settle()
	waitPreviewFileLoaded(t, h, names[len(names)-1])
	return h, names
}

func findVerticalSplitter(h *harness, rightmost bool) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, info := range h.tester.AccessAll() {
		if info.Role != ui.RoleSplitter || info.Bounds.H <= info.Bounds.W || info.Bounds.W <= 0 {
			continue
		}
		if !found || (info.Bounds.X > best.X) == rightmost {
			best = info.Bounds
			found = true
		}
	}
	return best, found
}

type tabResizeFrameStats struct {
	hasPrev  bool
	prevTLW  float32
	prevTabW float32
}

func checkActiveTabFrame(
	t *testing.T,
	h *harness,
	m locales.Messages,
	ctx string,
	name string,
	st *tabResizeFrameStats,
	checkWidthStep bool,
) (tabX, scrollX float32, ok bool) {
	t.Helper()
	tl, okTL := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
	tab, okTab := h.tester.AccessByRole(ui.RoleTab, name)
	closeBtn, okClose := h.tester.AccessByRole(ui.RoleButton, m.PanelCloseTabLabel(name))
	if !okTL || !okTab || !okClose {
		t.Errorf("%s: 找不到标签控件 okTL=%v okTab=%v okClose=%v", ctx, okTL, okTab, okClose)
		return 0, 0, false
	}
	tlR := tl.Bounds
	tabU := tab.UnclippedBounds
	if tabU.W <= 0 {
		tabU = tab.Bounds
	}
	closeU := closeBtn.UnclippedBounds
	if closeU.W <= 0 {
		closeU = closeBtn.Bounds
	}
	const tol = float32(0.5)
	const fixedChromeW = float32(49)
	if tlR.W >= fixedChromeW {
		if tabU.X < tlR.X-tol {
			t.Errorf("%s: 标签左缘越出标签区 tabU=%.2f..%.2f list=%.2f..%.2f (W=%.2f) scrollX=%.2f maxX=%.2f",
				ctx, tabU.X, tabU.X+tabU.W, tlR.X, tlR.X+tlR.W, tlR.W, h.app.panelCtrl.TabScroll().X(), h.app.panelCtrl.TabScroll().MaxX())
		}
		if closeU.W < 15.5 {
			t.Errorf("%s: 关闭按钮宽度不完整 closeU=%.2f (listW=%.2f)", ctx, closeU.W, tlR.W)
		}
		if closeU.X+closeU.W > tlR.X+tlR.W+tol {
			t.Errorf("%s: 关闭按钮右缘越出标签区 closeU=%.2f..%.2f list=%.2f..%.2f (W=%.2f) scrollX=%.2f maxX=%.2f",
				ctx, closeU.X, closeU.X+closeU.W, tlR.X, tlR.X+tlR.W, tlR.W, h.app.panelCtrl.TabScroll().X(), h.app.panelCtrl.TabScroll().MaxX())
		}
		if tabU.W > tab.Bounds.W+tol {
			t.Errorf("%s: 标签被内部裁切 unclippedW=%.2f boundsW=%.2f listW=%.2f", ctx, tabU.W, tab.Bounds.W, tlR.W)
		}
	} else if tlR.W >= 24 {
		// 标签区连固定占位都放不下时，必须以左缘贴齐露出图标。
		if math.Abs(float64(tabU.X-tlR.X)) > float64(tol) {
			t.Errorf("%s: 极窄标签区左缘未贴齐 tabU.X=%.2f list.X=%.2f listW=%.2f", ctx, tabU.X, tlR.X, tlR.W)
		}
	}

	if checkWidthStep && st.hasPrev {
		dTL := tlR.W - st.prevTLW
		dTab := tabU.W - st.prevTabW
		if float32(math.Abs(float64(dTab))) > float32(math.Abs(float64(dTL)))+tol {
			t.Errorf("%s: 单帧标签宽变化超过标签区宽变化 dTab=%.2f dTL=%.2f (tab %.2f->%.2f list %.2f->%.2f)",
				ctx, dTab, dTL, st.prevTabW, tabU.W, st.prevTLW, tlR.W)
		}
		if dTL < -tol && dTab > tol {
			t.Errorf("%s: 收窄时标签宽变大 dTab=%.2f dTL=%.2f (tab %.2f->%.2f list %.2f->%.2f)",
				ctx, dTab, dTL, st.prevTabW, tabU.W, st.prevTLW, tlR.W)
		}
		if dTL > tol && dTab < -tol {
			t.Errorf("%s: 拉宽时标签宽变小 dTab=%.2f dTL=%.2f (tab %.2f->%.2f list %.2f->%.2f)",
				ctx, dTab, dTL, st.prevTabW, tabU.W, st.prevTLW, tlR.W)
		}
	}
	st.hasPrev = true
	st.prevTLW = tlR.W
	st.prevTabW = tabU.W
	return tabU.X, h.app.panelCtrl.TabScroll().X(), true
}

func checkSettledNoDrift(t *testing.T, h *harness, m locales.Messages, ctx, name string, lastTabX, lastScrollX float32) {
	t.Helper()
	h.tester.Advance(3 * time.Second)
	pumpHarnessUpdates(h)
	h.tester.Frame()
	tab, ok := h.tester.AccessByRole(ui.RoleTab, name)
	if !ok {
		t.Errorf("%s/after-3s: 找不到标签 %q", ctx, name)
		return
	}
	tabU := tab.UnclippedBounds
	if tabU.W <= 0 {
		tabU = tab.Bounds
	}
	sx := h.app.panelCtrl.TabScroll().X()
	if math.Abs(float64(tabU.X-lastTabX)) > 0.5 || math.Abs(float64(sx-lastScrollX)) > 0.5 {
		t.Errorf("%s/after-3s: 松手后仍有位移 tabX %.2f->%.2f scrollX %.2f->%.2f", ctx, lastTabX, tabU.X, lastScrollX, sx)
	}
}

func dragPanelResizerByStep(t *testing.T, h *harness, m locales.Messages, ctx, name string, stepPx float32, minW, startW float32) {
	t.Helper()
	sc := h.app.PanelScope()
	if sc == nil {
		t.Fatalf("%s: 缺少 PanelScope", ctx)
	}
	h.app.Prefs.PanelSessions = map[string]state.SavedPanelState{sc.Key: {Width: startW}}
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
	h.settle()

	sp, ok := findVerticalSplitter(h, true)
	if !ok {
		t.Fatalf("%s: 找不到 panel-resizer", ctx)
	}
	startPt := ui.Point{X: sp.X + sp.W/2, Y: 420}
	totalDrag := max(float32(0), startW-minW)
	h.tester.MoveTo(startPt)
	h.tester.Frame()
	h.tester.PressButton(startPt, 0, 1)

	var st tabResizeFrameStats
	var lastTabX, lastScrollX float32
	// 从 startW 向右拖（面板变窄）到 minW，每帧 stepPx 像素，中间不许 settle。
	// ui.Tester.MoveTo 内部已触发一帧渲染，紧接着直接量该帧，避免多跑一帧掩盖晚一帧错位。
	for d := stepPx; d <= totalDrag+stepPx; d += stepPx {
		dx := min(d, totalDrag)
		h.tester.MoveTo(ui.Point{X: startPt.X + dx, Y: startPt.Y})
		pumpHarnessUpdates(h)
		if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/shrink/%.0f", ctx, dx), name, &st, true); ok {
			lastTabX, lastScrollX = tx, sx
		}
		if dx >= totalDrag {
			break
		}
	}
	// 再从 minW 向左拖回 startW（面板变宽）。
	for d := totalDrag - stepPx; d >= -stepPx; d -= stepPx {
		dx := max(float32(0), d)
		h.tester.MoveTo(ui.Point{X: startPt.X + dx, Y: startPt.Y})
		pumpHarnessUpdates(h)
		if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/grow/%.0f", ctx, dx), name, &st, true); ok {
			lastTabX, lastScrollX = tx, sx
		}
		if dx <= 0 {
			break
		}
	}
	h.tester.ReleaseButton(startPt, 0)
	pumpHarnessUpdates(h)
	h.tester.Frame()
	if tx, sx, ok := checkActiveTabFrame(t, h, m, ctx+"/release", name, &st, true); ok {
		lastTabX, lastScrollX = tx, sx
	}
	checkSettledNoDrift(t, h, m, ctx, name, lastTabX, lastScrollX)
}

func TestActiveTabPinnedWhileResizing(t *testing.T) {
	m := locales.In("zh-Hans")
	profiles := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			h, names := setupGroupWithLongProjectAnd4Tabs(t, prof, "off")
			tabs := h.panelTabs()
			if len(tabs) != 4 {
				t.Fatalf("%s: 预期 4 个标签，实际 %d", prof.name, len(tabs))
			}
			defW, minW, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, kit.SidebarDefaultWidth, prof.rightZone)
			// 保证起点略高于各端收缩阈值（Windows 约 489、Linux-right 约 461、Mac 约 354）。
			startW := max(defW, minW+100)

			for idx, name := range names {
				t.Run(fmt.Sprintf("tab%d", idx+1), func(t *testing.T) {
					panelframe.SelectPanelTab(&h.app.panels.frame, tabs[idx].ID)
					h.settle()
					for _, step := range []float32{1, 7} {
						dragPanelResizerByStep(t, h, m, fmt.Sprintf("%s/tab%d/panel-step%.0f", prof.name, idx+1, step), name, step, minW, startW)
					}

					// 拖窗口边（1240 -> 1000 -> 1240），每帧 7px 和 1px（取 1px 验证慢拖，避免 Windows 上下堆叠切换帧误报宽度单帧差）。
					if sc := h.app.PanelScope(); sc != nil {
						h.app.Prefs.PanelSessions = map[string]state.SavedPanelState{sc.Key: {Width: startW}}
					}
					h.tester.Resize(1240, 760)
					h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
					h.settle()
					for _, step := range []float32{1, 7} {
						var st tabResizeFrameStats
						var lastTabX, lastScrollX float32
						var prevStacked bool
						for w := float32(1240); w >= 1000; w -= step {
							h.tester.Resize(w, 760)
							pumpHarnessUpdates(h)
							h.tester.Frame()
							stacked := panelframe.ShouldStackSinglePanel(&h.app.App, w-kit.SidebarDefaultWidth-kit.CardInset, 760-kit.MainToolbarHeight, false, prof.rightZone)
							if stacked != prevStacked {
								st = tabResizeFrameStats{}
								prevStacked = stacked
							}
							if !stacked {
								if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/win-step%.0f/w%.0f", prof.name, idx+1, step, w), name, &st, true); ok {
									lastTabX, lastScrollX = tx, sx
								}
							}
						}
						h.tester.Resize(1000, 760)
						pumpHarnessUpdates(h)
						h.tester.Frame()
						curStacked := panelframe.ShouldStackSinglePanel(&h.app.App, 1000-kit.SidebarDefaultWidth-kit.CardInset, 760-kit.MainToolbarHeight, false, prof.rightZone)
						if curStacked != prevStacked {
							st = tabResizeFrameStats{}
						}
						// 以停在 1000 宽的这一帧作为 3 秒无漂移基准（避免拿 w=1002 或堆叠前坐标比 1000 宽稳态）。
						if !curStacked {
							if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/win-step%.0f/w1000", prof.name, idx+1, step), name, &st, true); ok {
								lastTabX, lastScrollX = tx, sx
							}
						} else if curTab, ok := h.tester.AccessByRole(ui.RoleTab, name); ok {
							tabU := curTab.UnclippedBounds
							if tabU.W <= 0 {
								tabU = curTab.Bounds
							}
							lastTabX = tabU.X
							lastScrollX = h.app.panelCtrl.TabScroll().X()
						}
						checkSettledNoDrift(t, h, m, fmt.Sprintf("%s/tab%d/win-step%.0f", prof.name, idx+1, step), name, lastTabX, lastScrollX)
						// 恢复 1240 宽。
						h.tester.Resize(1240, 760)
						h.settle()
					}

					// 拖侧栏（向右拖宽侧栏让面板变窄，再拖回），每帧 7px 和 1px。
					if sc := h.app.PanelScope(); sc != nil {
						h.app.Prefs.PanelSessions = map[string]state.SavedPanelState{sc.Key: {Width: startW}}
					}
					h.tester.Resize(1240, 760)
					h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
					h.settle()
					sp, ok := findVerticalSplitter(h, false)
					if ok && sp.X < 400 {
						startPt := ui.Point{X: sp.X + sp.W/2, Y: 420}
						for _, step := range []float32{1, 7} {
							h.tester.MoveTo(startPt)
							h.tester.Frame()
							h.tester.PressButton(startPt, 0, 1)
							var st tabResizeFrameStats
							var lastTabX, lastScrollX float32
							for d := step; d <= 120; d += step {
								h.tester.MoveTo(ui.Point{X: startPt.X + d, Y: startPt.Y})
								pumpHarnessUpdates(h)
								if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/d%.0f", prof.name, idx+1, step, d), name, &st, true); ok {
									lastTabX, lastScrollX = tx, sx
								}
							}
							for d := float32(120) - step; d >= 0; d -= step {
								h.tester.MoveTo(ui.Point{X: startPt.X + d, Y: startPt.Y})
								pumpHarnessUpdates(h)
								if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/back%.0f", prof.name, idx+1, step, d), name, &st, true); ok {
									lastTabX, lastScrollX = tx, sx
								}
							}
							h.tester.MoveTo(startPt)
							pumpHarnessUpdates(h)
							if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/back0", prof.name, idx+1, step), name, &st, true); ok {
								lastTabX, lastScrollX = tx, sx
							}
							h.tester.ReleaseButton(startPt, 0)
							pumpHarnessUpdates(h)
							h.tester.Frame()
							if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/release", prof.name, idx+1, step), name, &st, true); ok {
								lastTabX, lastScrollX = tx, sx
							}
							checkSettledNoDrift(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f", prof.name, idx+1, step), name, lastTabX, lastScrollX)
						}
					}
				})
			}
		})
	}
}

func newTestFaviconBitmap() *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 14, 14))
	for y := range 14 {
		for x := range 14 {
			img.SetRGBA(x, y, color.RGBA{R: 56, G: 132, B: 244, A: 255})
		}
	}
	return ui.NewBitmap(img)
}

func setupMacAudibleInlineTab(t *testing.T, dark bool) (*harness, []string, *int, *bool) {
	t.Helper()
	m := locales.In("zh-Hans")
	prof := mainChromeProfiles[0] // mac
	const inlineKind = "ext:test:inline-audible"
	titles := []string{
		"alpha-very-long-streaming-audio-page-one",
		"beta-very-long-streaming-audio-page-two",
		"gamma-very-long-streaming-audio-page-three",
	}
	activeIdx := 0
	audible := true
	fav := newTestFaviconBitmap()

	h := newHarness(t)
	h.app.platformOS = prof.goos
	h.app.Prefs.ReduceMotion = "off"
	if dark {
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
		h.tester.SetDark(true)
	} else {
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
		h.tester.SetDark(false)
	}
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SidebarOpen = true
	h.settle()

	const projName = "plume-long-project-workspace"
	const branch = "feature/scope-switcher-shrink"
	const groupName = "音频内联标签群"
	_, resolvedDir := seedChromeGroup(t, h, groupName, filepath.Join(t.TempDir(), projName))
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

	origHas := h.app.panels.frame.HasPluginPanelKind
	origMeta := h.app.panels.frame.PanelTabMeta
	origBody := h.app.panels.frame.BuildPluginPanelBody
	h.app.panels.frame.HasPluginPanelKind = func(kind string) bool {
		return kind == inlineKind || (origHas != nil && origHas(kind))
	}
	h.app.panels.frame.BuildPluginPanelBody = func(msgs locales.Messages, req stateplugins.PanelBodyReq) {
		if req.Kind == inlineKind {
			return
		}
		if origBody != nil {
			origBody(msgs, req)
		}
	}
	h.app.panels.frame.PanelTabMeta = func(tabID int, kind string, msgs locales.Messages) (stateplugins.PanelTabMeta, bool) {
		if kind != inlineKind {
			if origMeta != nil {
				return origMeta(tabID, kind, msgs)
			}
			return stateplugins.PanelTabMeta{}, false
		}
		inlines := make([]stateplugins.PanelInlineTab, len(titles))
		for i, title := range titles {
			idx := i
			inlines[i] = stateplugins.PanelInlineTab{
				ID:       fmt.Sprintf("aud-%d", i),
				Title:    title,
				Icon:     icons.Globe,
				Favicon:  fav,
				Active:   activeIdx == i,
				Closable: true,
				Audible:  audible && activeIdx == i,
				OnSelect: func() {
					activeIdx = idx
					h.app.Signals.Notify(kit.DomainPanel)
				},
			}
		}
		return stateplugins.PanelTabMeta{Title: titles[activeIdx], InlineTabs: inlines}, true
	}

	if _, ok := h.app.panelCtrl.Open(panelframe.OpenRequest{Kind: state.PanelTabKind(inlineKind), OpenPanel: true}); !ok {
		t.Fatal("打开测试内联标签失败")
	}
	if sc := h.app.PanelScope(); sc != nil && sc.Dir != "" {
		h.app.SetGitStatusSnapshot(sc.Dir, gitutil.Status{IsRepo: true, Branch: branch})
	}
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel, kit.DomainComposer)
	h.settle()
	return h, titles, &activeIdx, &audible
}

func TestAudibleInlineTabFitsWithScopeSwitcher(t *testing.T) {
	m := locales.In("zh-Hans")
	h, titles, activeIdx, audible := setupMacAudibleInlineTab(t, false)

	for _, aud := range []bool{true, false} {
		*audible = aud
		var swWidth float32
		hasSW := false
		for i, title := range titles {
			*activeIdx = i
			h.app.Signals.Notify(kit.DomainPanel)
			h.settle()
			sw, okS := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
			tl, okTL := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
			tab, okTab := h.tester.AccessByRole(ui.RoleTab, title)
			closeBtn, okClose := h.tester.AccessByRole(ui.RoleButton, m.PanelCloseTabLabel(title))
			if !okS || !okTL || !okTab || !okClose {
				t.Fatalf("audible=%v tab%d: 找不到控件 okS=%v okTL=%v okTab=%v okClose=%v", aud, i+1, okS, okTL, okTab, okClose)
			}
			if !hasSW {
				swWidth = sw.Bounds.W
				hasSW = true
			} else if math.Abs(float64(sw.Bounds.W-swWidth)) > 0.5 {
				t.Errorf("audible=%v tab%d: 切换标签时切换器宽度变化 %.2f -> %.2f", aud, i+1, swWidth, sw.Bounds.W)
			}
			closeU := closeBtn.UnclippedBounds
			if closeU.W <= 0 {
				closeU = closeBtn.Bounds
			}
			tabU := tab.UnclippedBounds
			if tabU.W <= 0 {
				tabU = tab.Bounds
			}
			chipW := (closeU.X + closeU.W + 2) - tabU.X
			if closeU.W < 15.5 || closeU.X < tl.Bounds.X-0.5 || closeU.X+closeU.W > tl.Bounds.X+tl.Bounds.W+0.5 {
				t.Errorf("audible=%v tab%d: 关闭按钮不完整或越出标签区 closeU=%+v list=%+v", aud, i+1, closeU, tl.Bounds)
			}
			if chipW > tl.Bounds.W+0.5 {
				t.Errorf("audible=%v tab%d: 整个标签宽超出标签区 chipW=%.2f listW=%.2f", aud, i+1, chipW, tl.Bounds.W)
			}
			if tabU.W > tab.Bounds.W+0.5 {
				t.Errorf("audible=%v tab%d: 标签内部被裁切 unclippedW=%.2f boundsW=%.2f", aud, i+1, tabU.W, tab.Bounds.W)
			}
			t.Logf("audible=%v tab%d: swW=%.2f listW=%.2f chipW=%.2f closeU=%.2f..%.2f",
				aud, i+1, sw.Bounds.W, tl.Bounds.W, chipW, closeU.X, closeU.X+closeU.W)
		}
	}

	// 专门对比切换 Audible 前后项目切换器宽度不变。
	*activeIdx = 1
	*audible = false
	h.app.Signals.Notify(kit.DomainPanel)
	h.settle()
	swOff, okOff := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
	*audible = true
	h.app.Signals.Notify(kit.DomainPanel)
	h.settle()
	swOn, okOn := h.tester.AccessByRole(ui.RoleButton, m.ProjectPickerLabel())
	if !okOff || !okOn {
		t.Fatalf("找不到切换器: okOff=%v okOn=%v", okOff, okOn)
	}
	if math.Abs(float64(swOn.Bounds.W-swOff.Bounds.W)) > 0.5 {
		t.Errorf("切换 Audible 前后项目切换器宽度变化: off=%.2f on=%.2f", swOff.Bounds.W, swOn.Bounds.W)
	}
}

func saveChrome4PNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func cropHeaderStrip(img image.Image, x0, y0, x1, y1 int) *image.RGBA {
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	out := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	draw.Draw(out, out.Bounds(), img, image.Point{X: x0, Y: y0}, draw.Src)
	return out
}

func TestDumpChrome4Fix3Screenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_CHROME4_FIX3_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_CHROME4_FIX3_SHOTS，跳过截图导出")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	saveStrip := func(name string, strips []*image.RGBA) {
		if len(strips) == 0 {
			return
		}
		w := strips[0].Bounds().Dx()
		stripH := strips[0].Bounds().Dy()
		out := image.NewRGBA(image.Rect(0, 0, w, stripH*len(strips)))
		for i, st := range strips {
			for y := range stripH {
				copy(out.Pix[(i*stripH+y)*out.Stride:], st.Pix[y*st.Stride:y*st.Stride+w*4])
			}
		}
		saveChrome4PNG(t, filepath.Join(dir, name+".png"), out)
	}

	themes := []struct {
		suffix string
		dark   bool
	}{
		{suffix: "", dark: false},
		{suffix: "_dark", dark: true},
	}

	// 1. Windows 1240 选中第 2 个长名标签，拖窄再拖回，每 10 帧截取顶行并竖拼。
	winProf := mainChromeProfiles[2] // windows
	for _, th := range themes {
		h, _ := setupGroupWithLongProjectAnd4Tabs(t, winProf, "off")
		if th.dark {
			appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
			h.tester.SetDark(true)
		} else {
			appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
			h.tester.SetDark(false)
		}
		tabs := h.panelTabs()
		panelframe.SelectPanelTab(&h.app.panels.frame, tabs[1].ID)
		defW, minW, _ := panelframe.PanelWidthFor(&h.app.panels.frame, 1240, kit.SidebarDefaultWidth, winProf.rightZone)
		startW := max(defW, minW+100)
		if sc := h.app.PanelScope(); sc != nil {
			h.app.Prefs.PanelSessions = map[string]state.SavedPanelState{sc.Key: {Width: startW}}
		}
		h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
		h.settle()

		sp, ok := findVerticalSplitter(h, true)
		if !ok {
			t.Fatal("windows: 找不到 panel-resizer")
		}
		startPt := ui.Point{X: sp.X + sp.W/2, Y: 420}
		totalDrag := max(float32(0), startW-minW)
		h.tester.MoveTo(startPt)
		h.tester.Frame()
		h.tester.PressButton(startPt, 0, 1)

		var strips []*image.RGBA
		frameIdx := 0
		capture := func(force bool) {
			if force || frameIdx%10 == 0 {
				img := h.tester.Image()
				strips = append(strips, cropHeaderStrip(img, 580, 0, img.Bounds().Dx(), 44))
			}
			frameIdx++
		}
		capture(true)
		for d := float32(1); d <= totalDrag+1; d++ {
			dx := min(d, totalDrag)
			h.tester.MoveTo(ui.Point{X: startPt.X + dx, Y: startPt.Y})
			pumpHarnessUpdates(h)
			capture(dx >= totalDrag)
			if dx >= totalDrag {
				break
			}
		}
		for d := totalDrag - 1; d >= -1; d-- {
			dx := max(float32(0), d)
			h.tester.MoveTo(ui.Point{X: startPt.X + dx, Y: startPt.Y})
			pumpHarnessUpdates(h)
			capture(dx <= 0)
			if dx <= 0 {
				break
			}
		}
		h.tester.ReleaseButton(startPt, 0)
		pumpHarnessUpdates(h)
		h.tester.Frame()
		capture(true)
		saveStrip("windows_drag_middle_strip"+th.suffix, strips)
	}

	// 2. Mac 群聊页默认宽 1240，带声音图标且可关闭的长名内联标签。
	for _, th := range themes {
		h, _, activeIdx, audible := setupMacAudibleInlineTab(t, th.dark)
		*activeIdx = 1
		*audible = true
		h.app.Signals.Notify(kit.DomainPanel)
		h.settle()
		saveChrome4PNG(t, filepath.Join(dir, "mac_audible_default_1240"+th.suffix+".png"), h.tester.Image())
	}
}

func TestTabWidthStableAcrossPanelSlide(t *testing.T) {
	m := locales.In("zh-Hans")
	profiles := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
		mainChromeProfiles[4], // linux-left
	}
	tabNames := []string{
		"alpha-very-long-preview-tab-one.go",
		"beta-very-long-preview-tab-two.go",
		"gamma-very-long-preview-tab-three.go",
	}
	const activeIdx = 1
	activeName := tabNames[activeIdx]

	findUnclippedX := func(h *harness, label string) (float32, bool) {
		info, ok := h.tester.AccessByRole(ui.RoleButton, label)
		if !ok {
			return 0, false
		}
		if info.UnclippedBounds.W > 0 {
			return info.UnclippedBounds.X, true
		}
		return info.Bounds.X, true
	}

	checkNoSingleFrameJump := func(t *testing.T, ctx, label string, xs []float32, reverseAt int) {
		t.Helper()
		if len(xs) < 3 {
			return
		}
		for i := 1; i < len(xs)-1; i++ {
			if reverseAt >= 0 && (i == reverseAt || i == reverseAt-1) {
				continue
			}
			cur := float32(math.Abs(float64(xs[i] - xs[i-1])))
			prev := float32(0)
			if i >= 2 {
				prev = float32(math.Abs(float64(xs[i-1] - xs[i-2])))
			}
			next := float32(math.Abs(float64(xs[i+1] - xs[i])))
			if cur > 4 && cur > 2.5*prev && cur > 2.5*next {
				t.Errorf("%s: %s 单帧跳动 step=%d move=%.2fpx (prev=%.2f next=%.2f x=%.2f->%.2f)",
					ctx, label, i, cur, prev, next, xs[i-1], xs[i])
			}
		}
	}

	for _, prof := range profiles {
		for _, page := range []string{"chat", "group"} {
			t.Run(prof.name+"/"+page, func(t *testing.T) {
				h, chat1, _, groupName := setupChromeHarness(t, prof)
				h.app.Prefs.ReduceMotion = "off"
				h.app.SidebarOpen = true
				h.tester.Resize(1240, 760)
				h.notifyAll()
				h.settle()

				if page == "group" {
					h.app.actions.OpenRailPage(botsPageSurface)
					h.app.Signals.Notify(kit.DomainLayout, kit.DomainSidebar)
					h.applyUntil("群出现在侧栏", func() bool {
						h.tester.Frame()
						return h.tester.HasText(groupName)
					})
					if err := h.tester.Click(groupName); err != nil {
						t.Fatalf("%s/%s: 进入群聊页失败: %v", prof.name, page, err)
					}
					h.applyUntil("群聊页面板开关就绪", func() bool {
						h.tester.Frame()
						_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
						return ok
					})
				} else {
					h.app.sessions.OpenSession(chat1)
					h.applyUntil("对话加载完成", func() bool {
						v := h.app.Views[chat1]
						return v != nil && !v.Loading
					})
				}

				openPreviewTabs(t, h, tabNames...)
				tabs := h.panelTabs()
				if len(tabs) < 2 {
					t.Fatalf("%s/%s: 预期至少 2 个标签，实际 %d", prof.name, page, len(tabs))
				}
				targetID := tabs[len(tabs)-2].ID
				panelframe.SelectPanelTab(&h.app.panels.frame, targetID)
				h.setPanelOpen(true)
				h.settle()
				waitPreviewFileLoaded(t, h, tabNames[len(tabNames)-1])
				panelframe.SelectPanelTab(&h.app.panels.frame, targetID)
				h.settle()

				baseTab, okBase := h.tester.AccessByRole(ui.RoleTab, activeName)
				if !okBase {
					t.Fatalf("%s/%s: 展开态找不到标签 %q", prof.name, page, activeName)
				}
				baseW := baseTab.UnclippedBounds.W
				if baseW <= 0 {
					baseW = baseTab.Bounds.W
				}

				runSlide := func(action string, trigger func(f int)) {
					var closeXs, addXs []float32
					reverseAt := -1
					widthReported := false
					for f := range 45 {
						if action == "open-mid-reverse" && f == 7 {
							reverseAt = len(closeXs)
						}
						trigger(f)
						pumpHarnessUpdates(h)
						h.tester.Frame()
						tl, okTL := h.tester.AccessByRole(ui.RoleTabList, m.PanelTabListLabel())
						tab, okTab := h.tester.AccessByRole(ui.RoleTab, activeName)
						if okTab {
							w := tab.UnclippedBounds.W
							if w <= 0 {
								w = tab.Bounds.W
							}
							if !widthReported && math.Abs(float64(w-baseW)) > 0.5 {
								t.Errorf("%s/%s/%s/f%d: 标签完整宽变化 %.2f != 展开宽 %.2f (tlW=%.2f)",
									prof.name, page, action, f, w, baseW, tl.Bounds.W)
								widthReported = true
							}
						}
						if !okTL || tl.Bounds.W < 80 {
							continue
						}
						if cx, ok := findUnclippedX(h, m.PanelCloseTabLabel(activeName)); ok {
							closeXs = append(closeXs, cx)
						}
						if ax, ok := findUnclippedX(h, m.PanelAddLabel()); ok {
							addXs = append(addXs, ax)
						}
					}
					ctx := prof.name + "/" + page + "/" + action
					checkNoSingleFrameJump(t, ctx, "×", closeXs, reverseAt)
					checkNoSingleFrameJump(t, ctx, "＋", addXs, reverseAt)
					h.settle()
				}

				h.setPanelOpen(false)
				h.settle()
				runSlide("open", func(f int) {
					if f == 0 {
						h.setPanelOpen(true)
					}
				})
				runSlide("close", func(f int) {
					if f == 0 {
						h.setPanelOpen(false)
					}
				})
				runSlide("open-mid-reverse", func(f int) {
					if f == 0 {
						h.setPanelOpen(true)
					} else if f == 7 {
						h.setPanelOpen(false)
					}
				})
			})
		}
	}
}
