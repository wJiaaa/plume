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
	stateext "plume/internal/app/state/extensions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/llm"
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
	h.app.Prefs.SetReduceMotion(reduceMotion)
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(prof.bar)
	h.tester.Resize(1240, 760)
	h.app.SetSidebarOpen(true)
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
	h.syncLayoutSignals()
	h.app.Signals.Notify(kit.DomainPanel, kit.DomainComposer)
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
	find := accessFinder(h)
	tl, okTL := find(ui.RoleTabList, m.PanelTabListLabel())
	tab, okTab := find(ui.RoleTab, name)
	closeBtn, okClose := find(ui.RoleButton, m.PanelCloseTabLabel(name))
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
	h.app.Prefs.SetPanelSessions(map[string]state.SavedPanelState{sc.Key: {Width: startW}})
	h.syncLayoutSignals()
	h.app.Signals.Notify(kit.DomainPanel)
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
	var lagCount int
	// 从 startW 向右拖（面板变窄）到 minW，每帧 stepPx 像素，中间不许 settle。
	// ui.Tester.MoveTo 内部已触发一帧渲染，紧接着直接量该帧，避免多跑一帧掩盖晚一帧错位。
	for d := stepPx; d <= totalDrag+stepPx; d += stepPx {
		dx := min(d, totalDrag)
		h.tester.MoveTo(ui.Point{X: startPt.X + dx, Y: startPt.Y})
		stepCtx := fmt.Sprintf("%s/shrink/%.0f", ctx, dx)
		if tx, sx, ok := checkActiveTabFrame(t, h, m, stepCtx, name, &st, true); ok {
			lastTabX, lastScrollX = tx, sx
		}
		checkActionFrameMatchesNext(t, h, m, stepCtx, name, &lagCount)
		if dx >= totalDrag {
			break
		}
	}
	// 再从 minW 向左拖回 startW（面板变宽）。
	for d := totalDrag - stepPx; d >= -stepPx; d -= stepPx {
		dx := max(float32(0), d)
		h.tester.MoveTo(ui.Point{X: startPt.X + dx, Y: startPt.Y})
		stepCtx := fmt.Sprintf("%s/grow/%.0f", ctx, dx)
		if tx, sx, ok := checkActiveTabFrame(t, h, m, stepCtx, name, &st, true); ok {
			lastTabX, lastScrollX = tx, sx
		}
		checkActionFrameMatchesNext(t, h, m, stepCtx, name, &lagCount)
		if dx <= 0 {
			break
		}
	}
	h.tester.ReleaseButton(startPt, 0)
	if tx, sx, ok := checkActiveTabFrame(t, h, m, ctx+"/release", name, &st, true); ok {
		lastTabX, lastScrollX = tx, sx
	}
	checkActionFrameMatchesNext(t, h, m, ctx+"/release", name, &lagCount)
	checkSettledNoDrift(t, h, m, ctx, name, lastTabX, lastScrollX)
}

type dragFrameSnap struct {
	hasTL, hasTab, hasClose, hasAdd, hasComp bool
	tl, tab, closeB, addB, comp              ui.Rect
	tabScrolling                             bool
}

// accessFinder 只取一次当前帧的无障碍树供多次按角色与名字查找；AccessByRole 每次都会重建整棵树。
func accessFinder(h *harness) func(ui.AccessRole, string) (ui.AccessInfo, bool) {
	all := h.tester.AccessAll()
	return func(role ui.AccessRole, name string) (ui.AccessInfo, bool) {
		for _, info := range all {
			if info.Role == role && info.Name == name {
				return info, true
			}
		}
		return ui.AccessInfo{}, false
	}
}

func captureDragFrameSnap(h *harness, m locales.Messages, activeTabName string) dragFrameSnap {
	var sn dragFrameSnap
	rectOf := func(info ui.AccessInfo) ui.Rect {
		if info.UnclippedBounds.W > 0 && info.UnclippedBounds.H > 0 {
			return info.UnclippedBounds
		}
		return info.Bounds
	}
	find := accessFinder(h)
	if tl, ok := find(ui.RoleTabList, m.PanelTabListLabel()); ok {
		sn.hasTL, sn.tl = true, tl.Bounds
	}
	if activeTabName != "" {
		if tab, ok := find(ui.RoleTab, activeTabName); ok {
			sn.hasTab, sn.tab = true, rectOf(tab)
		}
		if cb, ok := find(ui.RoleButton, m.PanelCloseTabLabel(activeTabName)); ok {
			sn.hasClose, sn.closeB = true, rectOf(cb)
		}
	}
	if ab, ok := find(ui.RoleButton, m.PanelAddLabel()); ok {
		sn.hasAdd, sn.addB = true, rectOf(ab)
	}
	if cp := h.app.ActivePane(); cp != nil && cp.EnsureComposer().ComposerHandle.Valid() {
		sn.hasComp, sn.comp = true, cp.EnsureComposer().ComposerHandle.Bounds()
	}
	if ts := h.app.panelCtrl.TabScroll(); ts != nil {
		sn.tabScrolling = ts.Scrolling()
	}
	return sn
}

func diffDragFrameSnap(a, b dragFrameSnap) string {
	const tol = float64(0.5)
	rectDiff := func(name string, ra, rb ui.Rect) string {
		if math.Abs(float64(ra.X-rb.X)) > tol || math.Abs(float64(ra.Y-rb.Y)) > tol ||
			math.Abs(float64(ra.W-rb.W)) > tol || math.Abs(float64(ra.H-rb.H)) > tol {
			return fmt.Sprintf("%s[%.1f,%.1f %.1fx%.1f -> %.1f,%.1f %.1fx%.1f]",
				name, ra.X, ra.Y, ra.W, ra.H, rb.X, rb.Y, rb.W, rb.H)
		}
		return ""
	}
	var diffs []string
	if !a.tabScrolling && !b.tabScrolling {
		if a.hasTL != b.hasTL {
			diffs = append(diffs, fmt.Sprintf("tabList(%v->%v)", a.hasTL, b.hasTL))
		} else if a.hasTL {
			if d := rectDiff("tabList", a.tl, b.tl); d != "" {
				diffs = append(diffs, d)
			}
		}
		if a.hasTab != b.hasTab {
			diffs = append(diffs, fmt.Sprintf("tab(%v->%v)", a.hasTab, b.hasTab))
		} else if a.hasTab {
			if d := rectDiff("tab", a.tab, b.tab); d != "" {
				diffs = append(diffs, d)
			}
		}
		if a.hasClose != b.hasClose {
			diffs = append(diffs, fmt.Sprintf("×(%v->%v)", a.hasClose, b.hasClose))
		} else if a.hasClose {
			if d := rectDiff("×", a.closeB, b.closeB); d != "" {
				diffs = append(diffs, d)
			}
		}
		if a.hasAdd != b.hasAdd {
			diffs = append(diffs, fmt.Sprintf("＋(%v->%v)", a.hasAdd, b.hasAdd))
		} else if a.hasAdd {
			if d := rectDiff("＋", a.addB, b.addB); d != "" {
				diffs = append(diffs, d)
			}
		}
	}
	if a.hasComp != b.hasComp {
		diffs = append(diffs, fmt.Sprintf("composer(%v->%v)", a.hasComp, b.hasComp))
	} else if a.hasComp {
		if d := rectDiff("composer", a.comp, b.comp); d != "" {
			diffs = append(diffs, d)
		}
	}
	return strings.Join(diffs, " ")
}

func checkActionFrameMatchesNext(t *testing.T, h *harness, m locales.Messages, ctx, activeTabName string, reported *int) {
	t.Helper()
	a := captureDragFrameSnap(h, m, activeTabName)
	pumpHarnessUpdates(h)
	h.tester.Frame()
	b := captureDragFrameSnap(h, m, activeTabName)
	if d := diffDragFrameSnap(a, b); d != "" && *reported < 4 {
		*reported++
		t.Errorf("%s: 动作自带帧与下一帧不一致: %s", ctx, d)
	}
}

func TestActiveTabPinnedWhileResizingMac(t *testing.T) {
	checkActiveTabPinnedWhileResizing(t, mainChromeProfiles[0])
}

func TestActiveTabPinnedWhileResizingWindows(t *testing.T) {
	checkActiveTabPinnedWhileResizing(t, mainChromeProfiles[2])
}

func TestActiveTabPinnedWhileResizingLinuxRight(t *testing.T) {
	checkActiveTabPinnedWhileResizing(t, mainChromeProfiles[3])
}

func checkActiveTabPinnedWhileResizing(t *testing.T, profiles ...chromeTestProfile) {
	t.Helper()
	m := locales.In("zh-Hans")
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
						h.app.Prefs.SetPanelSessions(map[string]state.SavedPanelState{sc.Key: {Width: startW}})
					}
					h.tester.Resize(1240, 760)
					h.syncLayoutSignals()
					h.app.Signals.Notify(kit.DomainPanel)
					h.settle()
					for _, step := range []float32{1, 7} {
						var st tabResizeFrameStats
						var lastTabX, lastScrollX float32
						var prevStacked bool
						var lagCount int
						for w := float32(1240); w >= 1000; w -= step {
							h.tester.Resize(w, 760)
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
							checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/tab%d/win-step%.0f/w%.0f", prof.name, idx+1, step, w), name, &lagCount)
						}
						h.tester.Resize(1000, 760)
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
						h.app.Prefs.SetPanelSessions(map[string]state.SavedPanelState{sc.Key: {Width: startW}})
					}
					h.tester.Resize(1240, 760)
					h.syncLayoutSignals()
					h.app.Signals.Notify(kit.DomainPanel)
					h.settle()
					sp, ok := findVerticalSplitter(h, false)
					if !ok || sp.X >= 400 {
						t.Fatalf("%s/tab%d: 找不到侧栏分隔条 ok=%v sp=%+v", prof.name, idx+1, ok, sp)
					}
					startPt := ui.Point{X: sp.X + sp.W/2, Y: 420}
					for _, step := range []float32{1, 7} {
						h.tester.MoveTo(startPt)
						h.tester.PressButton(startPt, 0, 1)
						var st tabResizeFrameStats
						var lastTabX, lastScrollX float32
						var lagCount int
						for d := step; d <= 120; d += step {
							h.tester.MoveTo(ui.Point{X: startPt.X + d, Y: startPt.Y})
							if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/d%.0f", prof.name, idx+1, step, d), name, &st, true); ok {
								lastTabX, lastScrollX = tx, sx
							}
							checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/d%.0f", prof.name, idx+1, step, d), name, &lagCount)
						}
						for d := float32(120) - step; d >= 0; d -= step {
							h.tester.MoveTo(ui.Point{X: startPt.X + d, Y: startPt.Y})
							if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/back%.0f", prof.name, idx+1, step, d), name, &st, true); ok {
								lastTabX, lastScrollX = tx, sx
							}
							checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/back%.0f", prof.name, idx+1, step, d), name, &lagCount)
						}
						h.tester.MoveTo(startPt)
						if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/back0", prof.name, idx+1, step), name, &st, true); ok {
							lastTabX, lastScrollX = tx, sx
						}
						h.tester.ReleaseButton(startPt, 0)
						pumpHarnessUpdates(h)
						if tx, sx, ok := checkActiveTabFrame(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f/release", prof.name, idx+1, step), name, &st, true); ok {
							lastTabX, lastScrollX = tx, sx
						}
						checkSettledNoDrift(t, h, m, fmt.Sprintf("%s/tab%d/side-step%.0f", prof.name, idx+1, step), name, lastTabX, lastScrollX)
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
	h.app.Prefs.SetReduceMotion("off")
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
	h.app.SetSidebarOpen(true)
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
	h.app.panels.frame.BuildPluginPanelBody = func(req stateplugins.PanelBodyReq) {
		if req.Kind == inlineKind {
			return
		}
		if origBody != nil {
			origBody(req)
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
	h.syncLayoutSignals()
	h.app.Signals.Notify(kit.DomainPanel, kit.DomainComposer)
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
			h.app.Prefs.SetPanelSessions(map[string]state.SavedPanelState{sc.Key: {Width: startW}})
		}
		h.syncLayoutSignals()
		h.app.Signals.Notify(kit.DomainPanel)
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
				h.app.Prefs.SetReduceMotion("off")
				h.app.SetSidebarOpen(true)
				h.tester.Resize(1240, 760)
				h.notifyAll()
				h.settle()

				if page == "group" {
					h.app.actions.OpenRailPage(botsPageSurface)
					h.syncLayoutSignals()
					h.app.Signals.Notify(kit.DomainSidebar)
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

func findHorizontalSplitter(h *harness) (ui.Rect, bool) {
	for _, info := range h.tester.AccessAll() {
		if info.Role == ui.RoleSplitter && info.Bounds.W > info.Bounds.H && info.Bounds.H > 0 {
			return info.Bounds, true
		}
	}
	return ui.Rect{}, false
}

func TestDragFramesNoLateFrameMac(t *testing.T) {
	checkDragFramesNoLateFrame(t, mainChromeProfiles[0])
}

func TestDragFramesNoLateFrameWindows(t *testing.T) {
	checkDragFramesNoLateFrame(t, mainChromeProfiles[2])
}

func TestDragFramesNoLateFrameLinuxRight(t *testing.T) {
	checkDragFramesNoLateFrame(t, mainChromeProfiles[3])
}

func TestDragFramesNoLateFrameLinuxLeft(t *testing.T) {
	checkDragFramesNoLateFrame(t, mainChromeProfiles[4])
}

// checkDragFramesNoLateFrame 逐帧核对一个平台；各平台分成独立用例，好让 CI 分片时摊开耗时。
func checkDragFramesNoLateFrame(t *testing.T, profiles ...chromeTestProfile) {
	t.Helper()
	m := locales.In("zh-Hans")
	findFirstTab := func(h *harness) string {
		for _, info := range h.tester.AccessAll() {
			if info.Role == ui.RoleTab && info.Name != "" {
				return info.Name
			}
		}
		return ""
	}
	for _, prof := range profiles {
		for _, page := range []string{"chat", "new-chat", "group"} {
			for _, pState := range []string{"open", "closed", "max"} {
				name := prof.name + "/" + page + "/" + pState
				t.Run(name, func(t *testing.T) {
					h, chat1, _, groupName := setupChromeHarness(t, prof)
					h.app.Prefs.SetReduceMotion("off")
					h.app.SetSidebarOpen(true)
					h.tester.Resize(1240, 760)
					h.notifyAll()
					h.settle()

					switch page {
					case "group":
						h.app.actions.OpenRailPage(botsPageSurface)
						h.syncLayoutSignals()
						h.app.Signals.Notify(kit.DomainSidebar)
						h.applyUntil("群出现在侧栏", func() bool {
							h.tester.Frame()
							return h.tester.HasText(groupName)
						})
						if err := h.tester.Click(groupName); err != nil {
							t.Fatalf("%s: 进入群聊页失败: %v", name, err)
						}
						h.applyUntil("群聊页面板开关就绪", func() bool {
							h.tester.Frame()
							_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
							return ok
						})
					case "new-chat":
						h.app.AgentRuntime.LeaveExtensions()
						h.app.LeavePluginRailPage()
						h.app.sessions.OpenSession("")
						h.settle()
					default:
						h.app.sessions.OpenSession(chat1)
						h.applyUntil("对话加载完成", func() bool {
							v := h.app.Views[chat1]
							return v != nil && !v.Loading
						})
					}
					switch pState {
					case "closed":
						h.setPanelOpen(false)
					case "max":
						h.setPanelOpen(true)
						panelframe.SetPanelMaximized(&h.app.panels.frame, true)
						h.syncLayoutSignals()
						h.app.Signals.Notify(kit.DomainPanel)
					default:
						h.setPanelOpen(true)
					}
					h.settle()

					activeTab := findFirstTab(h)
					var reported int
					// 拖窗口：1240 -> 764 -> 1240（步长 14），来回经过并排↔堆叠切换点。
					for w := float32(1240); w >= 764; w -= 14 {
						h.tester.Resize(w, 760)
						var scrollInfoA string
						if page == "chat" && pState == "open" && w >= 900 && w <= 980 {
							if cp := h.app.ActivePane(); cp != nil {
								if vp := h.app.TranscriptViewportFor(cp, h.app.CurrentView()); vp != nil && vp.ScrollState != nil && vp.ListEl != nil {
									lr := vp.ListEl.Bounds()
									scrollInfoA = fmt.Sprintf("y=%.1f maxY=%.1f listH=%.1f", vp.ScrollState.Y(), vp.ScrollState.MaxY(), lr.H)
								}
							}
						}
						a := captureDragFrameSnap(h, m, activeTab)
						pumpHarnessUpdates(h)
						h.tester.Frame()
						b := captureDragFrameSnap(h, m, activeTab)
						if scrollInfoA != "" {
							if cp := h.app.ActivePane(); cp != nil {
								if vp := h.app.TranscriptViewportFor(cp, h.app.CurrentView()); vp != nil && vp.ScrollState != nil && vp.ListEl != nil {
									lr := vp.ListEl.Bounds()
									scrollInfoB := fmt.Sprintf("y=%.1f maxY=%.1f listH=%.1f", vp.ScrollState.Y(), vp.ScrollState.MaxY(), lr.H)
									if scrollInfoA != scrollInfoB {
										t.Logf("%s/win-shrink-%.0f 滚动状态变化: A[%s] -> B[%s]", name, w, scrollInfoA, scrollInfoB)
									}
								}
							}
						}
						if d := diffDragFrameSnap(a, b); d != "" && reported < 4 {
							reported++
							t.Errorf("%s/win-shrink-%.0f: 动作自带帧与下一帧不一致: %s", name, w, d)
						}
					}
					for w := float32(764); w <= 1240; w += 14 {
						h.tester.Resize(w, 760)
						checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/win-grow-%.0f", name, w), activeTab, &reported)
					}

					// 新对话页追加三组垂直/对角测试。
					if page == "new-chat" && pState == "open" {
						// 1. 上下堆叠时拖面板高度（窗口宽 930）。
						h.tester.Resize(930, 760)
						h.settle()
						if sp, ok := findHorizontalSplitter(h); !ok {
							t.Fatalf("%s: 930 宽未找到堆叠水平分隔条", name)
						} else {
							startPt := ui.Point{X: sp.X + sp.W/2, Y: sp.Y + sp.H/2}
							h.tester.MoveTo(startPt)
							h.tester.PressButton(startPt, 0, 1)
							var vRep int
							for d := float32(7); d <= 140; d += 7 {
								h.tester.MoveTo(ui.Point{X: startPt.X, Y: startPt.Y - d})
								checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/stack-drag-up-%.0f", name, d), activeTab, &vRep)
							}
							for d := float32(140) - 7; d >= 0; d -= 7 {
								h.tester.MoveTo(ui.Point{X: startPt.X, Y: startPt.Y - d})
								checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/stack-drag-down-%.0f", name, d), activeTab, &vRep)
							}
							h.tester.ReleaseButton(startPt, 0)
							h.settle()
						}
						// 2. 改窗口高度（760 -> 520 -> 760，每步 12）。
						h.tester.Resize(1240, 760)
						h.settle()
						var hRep int
						for wh := float32(760); wh >= 520; wh -= 12 {
							h.tester.Resize(1240, wh)
							checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/win-h-shrink-%.0f", name, wh), activeTab, &hRep)
						}
						for wh := float32(520); wh <= 760; wh += 12 {
							h.tester.Resize(1240, wh)
							checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/win-h-grow-%.0f", name, wh), activeTab, &hRep)
						}
						// 3. 拖窗口角（每步宽 13、高 9）。
						h.tester.Resize(1240, 760)
						h.settle()
						var cRep int
						for step := 1; step <= 26; step++ {
							w := 1240 - float32(step)*13
							wh := 760 - float32(step)*9
							h.tester.Resize(w, wh)
							checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/corner-shrink-%.0fx%.0f", name, w, wh), activeTab, &cRep)
						}
						for step := 25; step >= 0; step-- {
							w := 1240 - float32(step)*13
							wh := 760 - float32(step)*9
							h.tester.Resize(w, wh)
							checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/corner-grow-%.0fx%.0f", name, w, wh), activeTab, &cRep)
						}
					}
				})
			}
		}
	}

	// 诊断对话页在宽 932 附近（并排↔堆叠切换）是否出现滚动条闪现一帧。
	t.Run("chat-long-scrollbar-932", func(t *testing.T) {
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
				msgs := make([]llm.Message, 0, 36)
				now := time.Now().UnixMilli()
				for i := range 18 {
					msgs = append(msgs,
						llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("第 %d 轮问题：请详细说明窗口缩放时滚动条的显示时机。", i+1)}}, Timestamp: now - int64((40-2*i)*1000)},
						llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("第 %d 轮回复：这是一段较长的说明内容，用于撑满对话视口并触发真实滚动溢出，便于核查并排与上下堆叠切换时右侧滚动条是否误闪现一帧。\n\n- 要点一：视口高度变化\n- 要点二：滚动位置保持", i+1)}}, StopReason: llm.StopDone, Timestamp: now - int64((39-2*i)*1000)},
					)
				}
				sess := seedTestSession(t, h, "宽932滚动条诊断长会话", msgs)
				h.app.sessions.OpenSession(sess.ID)
				h.applyUntil("长对话加载完成", func() bool {
					v := h.app.Views[sess.ID]
					return v != nil && !v.Loading
				})
				h.setPanelOpen(true)
				h.settle()
				// 等滚动条唤醒（若有）自然淡出，再开始拖动窗口观察视口/内容高度是否晚一帧或滚动条闪现。
				h.tester.Advance(1500 * time.Millisecond)
				pumpHarnessUpdates(h)
				h.tester.Frame()

				hasRightBar := func() bool {
					img := h.tester.Image()
					cp := h.app.ActivePane()
					if cp == nil {
						return false
					}
					vp := h.app.TranscriptViewportFor(cp, h.app.CurrentView())
					if vp == nil || vp.ListEl == nil {
						return false
					}
					r := vp.ListEl.Bounds()
					if r.W < 24 || r.H < 40 {
						return false
					}
					// 跳过最外侧 3px 容器边框，仅检查列表右缘 Overlay 滚动条滑块所在列。
					bg := img.RGBAAt(int(r.X+r.W)-24, int(r.Y+r.H/2))
					hits := 0
					for y := int(r.Y) + 12; y < int(r.Y+r.H)-20; y += 4 {
						for x := int(r.X+r.W) - 10; x < int(r.X+r.W)-3; x++ {
							if img.RGBAAt(x, y) != bg {
								hits++
								break
							}
						}
					}
					return hits >= 4
				}
				trace := func(dir string, w float32) {
					cp := h.app.ActivePane()
					vp := h.app.TranscriptViewportFor(cp, h.app.CurrentView())
					if vp == nil || vp.ScrollState == nil || vp.ListEl == nil {
						return
					}
					yA, maxA, hA := vp.ScrollState.Y(), vp.ScrollState.MaxY(), vp.ListEl.Bounds().H
					// 截整张图很慢，只在真正核对滚动条的宽度取。
					check := w >= 900 && w <= 980
					barA := check && hasRightBar()
					pumpHarnessUpdates(h)
					h.tester.Frame()
					yB, maxB, hB := vp.ScrollState.Y(), vp.ScrollState.MaxY(), vp.ListEl.Bounds().H
					barB := check && hasRightBar()
					if check {
						if math.Abs(float64(yA-yB)) > 0.5 || math.Abs(float64(maxA-maxB)) > 0.5 || math.Abs(float64(hA-hB)) > 0.5 || barA != barB {
							t.Errorf("%s/%s/w%.0f: 滚动状态或滚动条晚一帧变化: bar=%v->%v y=%.1f->%.1f maxY=%.1f->%.1f listH=%.1f->%.1f",
								prof.name, dir, w, barA, barB, yA, yB, maxA, maxB, hA, hB)
						}
					}
				}
				for w := float32(1240); w >= 764; w -= 7 {
					h.tester.Resize(w, 760)
					trace("shrink", w)
				}
				for w := float32(764); w <= 1240; w += 7 {
					h.tester.Resize(w, 760)
					trace("grow", w)
				}
			})
		}
	})
}

func TestWelcomeBannersHeightAndDragFrames(t *testing.T) {
	m := locales.In("zh-Hans")
	findFirstTab := func(h *harness) string {
		for _, info := range h.tester.AccessAll() {
			if info.Role == ui.RoleTab && info.Name != "" {
				return info.Name
			}
		}
		return ""
	}
	cases := []struct {
		name   string
		apply  func(h *harness)
		clear  func(h *harness)
		findFn func(h *harness) (bannerBotY float32, ok bool)
	}{
		{
			name:  "error-banner",
			apply: func(h *harness) { h.app.ErrorText = "内置组件初始化失败测试报错" },
			clear: func(h *harness) { h.app.ErrorText = "" },
			findFn: func(h *harness) (float32, bool) {
				if !h.tester.HasText("内置组件初始化失败测试报错") {
					return 0, false
				}
				btn, ok := h.tester.AccessByRole(ui.RoleButton, m.CommonDismissToast())
				if !ok {
					return 0, false
				}
				return btn.Bounds.Y + btn.Bounds.H + 8, true
			},
		},
		{
			name: "steward-banner",
			apply: func(h *harness) {
				h.app.SetStewardBanner(state.StewardBannerState{
					Active: true, PluginID: "com.example.steward", DisplayName: "Steward",
				})
			},
			clear: func(h *harness) { h.app.SetStewardBanner(state.StewardBannerState{}) },
			findFn: func(h *harness) (float32, bool) {
				btn, ok := h.tester.AccessByRole(ui.RoleButton, m.StewardStopButton())
				if !ok {
					return 0, false
				}
				return btn.Bounds.Y + btn.Bounds.H + 8 + 1, true
			},
		},
	}

	assertCentered := func(t *testing.T, h *harness, tag string, vpTop float32) {
		t.Helper()
		maxY := kit.ScrollMaxY(h.app.Composer.WelcomeScroll)
		if maxY > 0.5 {
			t.Errorf("%s: 欢迎页出现多余可滚动空间 MaxY=%.2f (应 <= 0.5)", tag, maxY)
		}
		cp := h.app.ActivePane()
		if cp == nil || !cp.PaneHandle.Valid() || !cp.EnsureComposer().ComposerHandle.Valid() {
			t.Fatalf("%s: 缺少 PaneHandle 或 ComposerHandle", tag)
		}
		paneR := cp.PaneHandle.Bounds()
		logoR, ok := h.tester.Find("Plume Logo")
		if !ok {
			t.Fatalf("%s: 找不到 Plume Logo", tag)
		}
		compR := cp.EnsureComposer().ComposerHandle.Bounds()
		topSpacer := logoR.Y - vpTop
		// welcome.go 根列底部带 24px 内边距，扣掉后才是 Grow(11) 弹性留白。
		botSpacer := (paneR.Y + paneR.H - 24) - (compR.Y + compR.H)
		if topSpacer <= 24 || botSpacer <= 24 {
			t.Fatalf("%s: 留白被 MinHeight 夹住 top=%.2f bot=%.2f", tag, topSpacer, botSpacer)
		}
		expectedTop := (topSpacer + botSpacer) * 9.0 / 20.0
		if diff := math.Abs(float64(topSpacer - expectedTop)); diff > 1.5 {
			t.Errorf("%s: 输入框上下留白未按 9:11 分配 top=%.2f bot=%.2f expectedTop=%.2f diff=%.2f (vpTop=%.2f paneBot=%.2f logoY=%.2f compBot=%.2f)",
				tag, topSpacer, botSpacer, expectedTop, diff, vpTop, paneR.Y+paneR.H, logoR.Y, compR.Y+compR.H)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _, _ := setupChromeHarness(t, mainChromeProfiles[0])
			h.app.Prefs.SetReduceMotion("off")
			h.app.SetSidebarOpen(true)
			h.tester.Resize(1240, 760)
			h.app.AgentRuntime.LeaveExtensions()
			h.app.LeavePluginRailPage()
			h.app.sessions.OpenSession("")
			h.setPanelOpen(true)
			tc.apply(h)
			h.notifyAll()
			h.settle()

			bannerBotY, ok := tc.findFn(h)
			if !ok {
				t.Fatalf("%s: 提示条未渲染", tc.name)
			}
			assertCentered(t, h, tc.name+"/initial", bannerBotY)

			activeTab := findFirstTab(h)
			// 带着提示条改窗口高度（760 -> 520 -> 760，每步 12）。
			var hRep int
			for wh := float32(760); wh >= 520; wh -= 12 {
				h.tester.Resize(1240, wh)
				checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/win-h-shrink-%.0f", tc.name, wh), activeTab, &hRep)
			}
			for wh := float32(520); wh <= 760; wh += 12 {
				h.tester.Resize(1240, wh)
				checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/win-h-grow-%.0f", tc.name, wh), activeTab, &hRep)
			}
			h.settle()
			bannerBotY, ok = tc.findFn(h)
			if !ok {
				t.Fatalf("%s: 改窗高后提示条丢失", tc.name)
			}
			assertCentered(t, h, tc.name+"/after-win-h", bannerBotY)

			// 930 宽上下堆叠时带着提示条拖面板高度。
			h.tester.Resize(930, 760)
			h.settle()
			sp, ok := findHorizontalSplitter(h)
			if !ok {
				t.Fatalf("%s: 930 宽未找到堆叠水平分隔条", tc.name)
			}
			startPt := ui.Point{X: sp.X + sp.W/2, Y: sp.Y + sp.H/2}
			h.tester.MoveTo(startPt)
			h.tester.PressButton(startPt, 0, 1)
			var vRep int
			for d := float32(7); d <= 140; d += 7 {
				h.tester.MoveTo(ui.Point{X: startPt.X, Y: startPt.Y - d})
				checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/stack-drag-up-%.0f", tc.name, d), activeTab, &vRep)
			}
			for d := float32(140) - 7; d >= 0; d -= 7 {
				h.tester.MoveTo(ui.Point{X: startPt.X, Y: startPt.Y - d})
				checkActionFrameMatchesNext(t, h, m, fmt.Sprintf("%s/stack-drag-down-%.0f", tc.name, d), activeTab, &vRep)
			}
			h.tester.ReleaseButton(startPt, 0)
			h.settle()
			bannerBotY, ok = tc.findFn(h)
			if !ok {
				t.Fatalf("%s: 拖面板高后提示条丢失", tc.name)
			}
			assertCentered(t, h, tc.name+"/after-stack-drag", bannerBotY)

			// 清除提示条后恢复完整高度居中，不残留旧扣减。
			h.tester.Resize(1240, 760)
			tc.clear(h)
			h.notifyAll()
			h.settle()
			cp := h.app.ActivePane()
			if cp == nil || !cp.PaneHandle.Valid() {
				t.Fatalf("%s: 清除提示条后缺少 PaneHandle", tc.name)
			}
			assertCentered(t, h, tc.name+"/after-clear", cp.PaneHandle.Bounds().Y)
		})
	}
}

// TestMarketFiltersNoLateFrameWhileResizing 验证市场页筛选条「已安装」「全部分类」跨折叠宽度（760 / 960）时不晚一帧。
func TestMarketFiltersNoLateFrameWhileResizing(t *testing.T) {
	m := locales.In("zh-Hans")
	h, _, _, _ := setupChromeHarness(t, mainChromeProfiles[0])
	h.app.Prefs.SetReduceMotion("off")
	h.app.SetSidebarOpen(true)
	hub := &h.app.AgentRuntime.ExtensionsHub
	hub.EnsureInit()
	cats := []string{"开发", "效率", "设计", "数据", "协作", "运维"}
	var entries []coremarket.Entry
	for i, cat := range cats {
		entries = append(entries, coremarket.Entry{
			ID: fmt.Sprintf("mkt-%d", i), Kind: coremarket.KindPlugin,
			Name: fmt.Sprintf("Plugin %d", i+1), Description: "测试筛选折叠", Author: "Plume", Category: cat, Version: "1.0.0",
		})
	}
	hub.Market.Catalog = coremarket.CatalogSnapshot{Entries: entries, Loaded: true}
	hub.Market.SetFilter(stateext.TabPlugins, stateext.FilterAll)
	h.app.AgentRuntime.SidebarNav.OpenExtensions(hub, stateext.TabPlugins)
	h.tester.Resize(1240, 760)
	h.notifyAll()
	h.settle()

	snapFilter := func() string {
		var parts []string
		for _, label := range []string{m.ExtFilterInstalled(), m.ExtFilterAll(), "开发", "效率", "设计", "数据", "协作", "运维"} {
			if info, ok := h.tester.AccessByRole(ui.RoleTab, label); ok {
				parts = append(parts, fmt.Sprintf("%s:%.0f", label, info.Bounds.X))
			} else if info, ok := h.tester.AccessByRole(ui.RoleButton, label); ok {
				parts = append(parts, fmt.Sprintf("%s(b):%.0f", label, info.Bounds.X))
			}
		}
		return strings.Join(parts, "|")
	}
	var rep int
	for w := float32(1240); w >= 720; w -= 14 {
		h.tester.Resize(w, 760)
		a := snapFilter()
		pumpHarnessUpdates(h)
		h.tester.Frame()
		b := snapFilter()
		if a != b && rep < 6 {
			rep++
			t.Errorf("market/win-%.0f: 筛选条晚一帧变化\n  A=%s\n  B=%s", w, a, b)
		}
	}
	h.tester.Resize(1240, 760)
	// 窗口缩到 720 时 view.go 会自动收起独立页窄抽屉侧栏，测拖侧栏前显式重新展开。
	h.app.SetSidebarOpen(true)
	h.notifyAll()
	h.settle()
	if sp, ok := findVerticalSplitter(h, false); !ok {
		t.Fatalf("market-filters: 未找到侧栏分隔条")
	} else {
		startPt := ui.Point{X: sp.X + sp.W/2, Y: 420}
		h.tester.MoveTo(startPt)
		h.tester.PressButton(startPt, 0, 1)
		for d := float32(0); d <= 180; d += 12 {
			h.tester.MoveTo(ui.Point{X: startPt.X + d, Y: startPt.Y})
			a := snapFilter()
			pumpHarnessUpdates(h)
			h.tester.Frame()
			b := snapFilter()
			if a != b && rep < 12 {
				rep++
				t.Errorf("market/side-%.0f: 筛选条晚一帧变化\n  A=%s\n  B=%s", d, a, b)
			}
		}
		h.tester.ReleaseButton(startPt, 0)
	}
}
