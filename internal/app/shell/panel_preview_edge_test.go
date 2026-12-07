// panel_preview_edge_test.go 补充预览面板边界缺陷回归测试：
// 视口突变收敛无重绘死循环、大文件切尾段清跳行高亮、下拉树搜索防抖中断重开恢复及 Markdown 渲染态热刷新。
package shell

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

func TestPreviewImageResizeConvergesWithoutRepaintLoop(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = false
	h.app.Prefs.PanelWidth = 520
	h.app.Prefs.ReduceMotion = "on"
	h.tester.Resize(1200, 760)

	root := t.TempDir()
	bannerPath := filepath.Join(root, "resize.png")
	writeCenterBoxTransparentPNG(t, bannerPath, 1600, 900)

	h.app.Projects = []project.Project{{ID: "p-rsz", Name: "demo", Path: root}}
	h.app.Sessions = []session.Summary{{ID: "s-rsz", ProjectID: "p-rsz", CWD: root, Title: "rsz-test"}}
	h.app.CurrentID = "s-rsz"
	h.notifyAll()

	panelpreview.OpenFilePreview(&h.app.App, &h.app.panels.preview, bannerPath)
	h.applyUntil("大图加载完成", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewImage && tab.Preview.Bitmap != nil
	})
	// 推进至完全静止，验证初始态零多余重绘请求。
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if h.tester.FrameRequested() {
		t.Fatal("图片预览静止后不应持续请求 FramePending")
	}

	st := h.app.ActivePanelTab().Preview
	origW := st.ImgView.LastViewW
	origFitted := st.ImgView.FittedScale

	// 1. 一键全屏放大面板（窗口宽度不变），验证 Services.Invalidate 驱动 1 帧后底栏百分比与 LastViewW 同步收敛且停止重绘。
	panelframe.SetPanelMaximized(&h.app.App, true)
	for range 6 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if st.ImgView.LastViewW <= origW+100 {
		t.Fatalf("面板全屏后 LastViewW 应显著增大：orig=%.1f got=%.1f", origW, st.ImgView.LastViewW)
	}
	if st.ImgView.FittedScale <= origFitted+0.05 {
		t.Fatalf("面板全屏后 FittedScale 应同步增大：orig=%.3f got=%.3f", origFitted, st.ImgView.FittedScale)
	}
	wantPct := fmt.Sprintf("%d%%", int(math.Round(float64(st.ImgView.FittedScale)*100)))
	if !h.tester.HasText(wantPct) {
		t.Fatalf("面板全屏后底栏应更新为最新百分比 %s，texts=%q", wantPct, h.tester.Texts())
	}
	if h.tester.FrameRequested() {
		t.Fatal("面板全屏收敛后 FramePending 必须为 false，严禁触发永久重绘死循环")
	}

	// 2. 仅改变窗口高度（宽度不变），同样应同步收敛且无空转重绘。
	origH := st.ImgView.LastViewH
	h.tester.Resize(1200, 440)
	for range 6 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if st.ImgView.LastViewH >= origH-150 {
		t.Fatalf("窗口变矮后 LastViewH 应显著缩小：orig=%.1f got=%.1f", origH, st.ImgView.LastViewH)
	}
	wantShortPct := fmt.Sprintf("%d%%", int(math.Round(float64(st.ImgView.FittedScale)*100)))
	if !h.tester.HasText(wantShortPct) {
		t.Fatalf("窗口变矮后底栏应更新为最新百分比 %s，texts=%q", wantShortPct, h.tester.Texts())
	}
	if h.tester.FrameRequested() {
		t.Fatal("窗口改高收敛后 FramePending 必须为 false")
	}
}

func TestPreviewRevealHighlightClearsOnTailSlice(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = false
	h.app.Prefs.PanelWidth = 560
	h.tester.Resize(1200, 760)

	root := t.TempDir()
	bigPath := filepath.Join(root, "huge.log")
	line := strings.Repeat("a", 127) + "\n"
	count := (state.MaxPreviewFileBytes / len(line)) + 2048
	var b strings.Builder
	b.Grow(count * len(line))
	for range count {
		b.WriteString(line)
	}
	if err := os.WriteFile(bigPath, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	h.app.Projects = []project.Project{{ID: "p-big", Name: "demo", Path: root}}
	h.app.Sessions = []session.Summary{{ID: "s-big", ProjectID: "p-big", CWD: root, Title: "big-test"}}
	h.app.CurrentID = "s-big"
	h.notifyAll()

	// 跳行打开 >4 MiB 大文件（进入 PreviewSliceHead），先确认第 12 行被高亮。
	panelpreview.OpenFilePreviewAtLine(&h.app.App, &h.app.panels.preview, bigPath, 12)
	h.applyUntil("大文件首段加载完", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewCode && tab.Preview.TextTruncated && tab.Preview.Ed != nil
	})
	// 推进面板滑入动画落位（累计 ~400ms，远早于 1.4s 跳行高亮停留期结束），确认第 12 行被高亮。
	for range 25 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	st := h.app.ActivePanelTab().Preview
	if len(st.Ed.LineBackgrounds) != 1 || st.Ed.LineBackgrounds[0].First != 11 {
		t.Fatalf("首段预览应高亮第 12 行：got=%+v", st.Ed.LineBackgrounds)
	}

	// 在 1.4s 停留期内点击「查看末尾」，切换至 PreviewSliceTail 后必须清空跳行高亮，不误亮尾段第 12 行。
	m := locales.In("zh-Hans")
	if err := h.tester.Click(m.PreviewLargeTextShowTail()); err != nil {
		t.Fatalf("点击查看末尾失败：%v", err)
	}
	h.applyUntil("大文件尾段加载完", func() bool {
		return st.Mode == state.PreviewCode && st.TextSlice == state.PreviewSliceTail && st.Ed != nil
	})
	h.tester.Frame()
	if st.RevealLine != 0 || len(st.Ed.LineBackgrounds) != 0 {
		t.Fatalf("切换至 PreviewSliceTail 后必须清零跳行高亮：revealLine=%d bg=%+v", st.RevealLine, st.Ed.LineBackgrounds)
	}
}

func TestPreviewHeaderTreeSearchAbortReopenRecovers(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = false
	h.app.Prefs.PanelWidth = 520
	h.tester.Resize(1200, 760)

	root := t.TempDir()
	fileA := filepath.Join(root, "alpha.go")
	fileB := filepath.Join(root, "beta.go")
	if err := os.WriteFile(fileA, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h.app.Projects = []project.Project{{ID: "p-srch", Name: "demo", Path: root}}
	h.app.Sessions = []session.Summary{{ID: "s-srch", ProjectID: "p-srch", CWD: root, Title: "srch-test"}}
	h.app.CurrentID = "s-srch"
	h.notifyAll()

	panelpreview.OpenFilePreview(&h.app.App, &h.app.panels.preview, fileA)
	h.applyUntil("alpha.go 加载完", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewCode
	})
	h.settle()

	m := locales.In("zh-Hans")
	if err := h.tester.Click(m.MenuProjectFiles()); err != nil {
		t.Fatalf("打开顶栏下拉树失败：%v", err)
	}
	st := h.app.ActivePanelTab().Preview
	h.applyUntil("下拉树根目录加载完", func() bool {
		return st.TreeState != nil && len(st.TreeState.Roots) > 0 && st.TreeState.Roots[0].Loaded
	})
	h.settle()

	// 输入关键字进入 80ms 搜索防抖期（st.TreeState.Searching == true），在防抖完成前立刻关闭弹层。
	h.tester.Type("beta")
	h.tester.Frame()
	if !st.TreeState.Searching {
		t.Fatal("键入查询后应立即进入搜索防抖态")
	}
	h.app.ClosePreviewTreePopovers()
	h.tester.Frame()
	if st.TreeState.Searching {
		t.Fatal("关闭弹层停止搜索后 Searching 必须归 false")
	}

	// 再次点开下拉文件树：应彻底清空旧查询、不卡在「搜索中...」，恢复正常目录树展示。
	if err := h.tester.Click(m.MenuProjectFiles()); err != nil {
		t.Fatalf("重新打开下拉树失败：%v", err)
	}
	h.applyUntil("下拉树重开目录刷新完", func() bool {
		return st.TreePopoverOpen && len(st.TreeState.Roots) > 0 && st.TreeState.Roots[0].Loaded
	})
	h.settle()
	if st.TreeState.Query != "" || st.TreeState.PrevQuery != "" || st.TreeState.Searching {
		t.Fatalf("重开下拉树后搜索态应彻底清零：query=%q prev=%q searching=%v", st.TreeState.Query, st.TreeState.PrevQuery, st.TreeState.Searching)
	}
	if h.tester.HasText(m.FilesSearching()) || !h.tester.HasText("alpha.go") || !h.tester.HasText("beta.go") {
		t.Fatalf("重开下拉树不应卡在搜索中并应展示完整目录树，texts=%q", h.tester.Texts())
	}
}

func TestPreviewMarkdownAutoRefreshAndNoSpuriousReload(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.SidebarOpen = false
	h.app.Prefs.PanelWidth = 560
	h.tester.Resize(1200, 760)

	root := t.TempDir()
	mdPath := filepath.Join(root, "notes.md")
	var md strings.Builder
	md.WriteString("# Notes\n\n")
	for i := range 90 {
		fmt.Fprintf(&md, "Paragraph line %d for scroll preservation check.\n\n", i)
	}
	if err := os.WriteFile(mdPath, []byte(md.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	stillPath := filepath.Join(root, "unchanged.go")
	if err := os.WriteFile(stillPath, []byte("package still\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h.app.Projects = []project.Project{{ID: "p-md", Name: "demo", Path: root}}
	h.app.Sessions = []session.Summary{{ID: "s-md", ProjectID: "p-md", CWD: root, Title: "md-test"}}
	h.app.CurrentID = "s-md"
	h.notifyAll()

	// 同时打开未改动对照文件与 Markdown 渲染态文件。
	panelpreview.OpenFilePreview(&h.app.App, &h.app.panels.preview, stillPath)
	h.applyUntil("unchanged.go 加载完", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewCode
	})
	stillSt := h.app.ActivePanelTab().Preview
	stillGen := stillSt.LoadGen

	panelpreview.OpenFilePreview(&h.app.App, &h.app.panels.preview, mdPath)
	h.applyUntil("notes.md 渲染态加载完", func() bool {
		tab := h.app.ActivePanelTab()
		return tab != nil && tab.Preview != nil && tab.Preview.Mode == state.PreviewMarkdown && !tab.Preview.ShowSource
	})
	h.settle()
	mdSt := h.app.ActivePanelTab().Preview
	kit.EnsureScroll(&mdSt.ScrollState).ScrollTo(0, 140)
	h.tester.Frame()

	// 仅改写 Markdown 文件并推进 mtime，同时对两标签派发焦点自动刷新。
	updatedMD := md.String() + "\n## External Update\n"
	if err := os.WriteFile(mdPath, []byte(updatedMD), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(4 * time.Second)
	if err := os.Chtimes(mdPath, future, future); err != nil {
		t.Fatal(err)
	}
	h.app.onMainWindowFocused()
	h.applyUntil("Markdown 渲染态热刷新出新段落", func() bool {
		return mdSt.Mode == state.PreviewMarkdown && !mdSt.ShowSource && strings.Contains(mdSt.Text, "External Update")
	})
	h.settle()
	if kit.ScrollY(mdSt.ScrollState) < 100 {
		t.Fatalf("Markdown 渲染态热刷新应保留滚动位：scrollY=%v", kit.ScrollY(mdSt.ScrollState))
	}
	if stillSt.LoadGen != stillGen {
		t.Fatalf("同批次未改动对照文件不应触发误刷新：before=%d after=%d", stillGen, stillSt.LoadGen)
	}
}
