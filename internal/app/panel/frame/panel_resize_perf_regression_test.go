// panel_resize_perf_regression_test.go 验证 UI-11：五万字 Markdown 块级虚拟化、20000 行软换行代码拖拽冻结宽、右侧面板与顶行/侧栏拖拽 0 重建及帧耗时预算。
package frame

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/panel/preview"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func buildLargeChineseMarkdown(targetBytes int) string {
	var sb strings.Builder
	sb.Grow(targetBytes + 2048)
	sb.WriteString("# 超大中文技术规格书性能基准\n\n")
	sec := 1
	for sb.Len() < targetBytes {
		fmt.Fprintf(&sb, "## 第 %d 章 分布式调度与渲染管线设计\n\n", sec)
		sb.WriteString("本章节详细阐述大规模文档在桌面端保留模式界面中的流式解析、块级虚拟化、离屏缓存复用与横向分屏拖拽重排策略。当文档字数达到五万中文字符以上时，全量单节点排版在每像素拖拽改宽下会引发剧烈掉帧。\n\n")
		sb.WriteString("- 要点一：顶层块按权重分组并仅挂载可视视口附近的少量分块。\n")
		sb.WriteString("- 要点二：外层分屏面板与顶栏采用响应式样式更新，禁止拖拽期整树销毁重建。\n")
		sb.WriteString("- 要点三：超大软换行代码文件在拖拽中冻结排版宽度，松手瞬间一次性重折行。\n\n")
		sb.WriteString("```go\nfunc stepLayout(width float32, chunk int) float32 {\n\treturn max(float32(320), min(width, 896))\n}\n```\n\n")
		sec++
	}
	return sb.String()
}

func buildLargeGoSource(lines int) string {
	var sb strings.Builder
	sb.Grow(lines * 96)
	sb.WriteString("package perfbench\n\n")
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&sb, "// line %05d: 这是一行用于验证两万行开启软换行代码文件横向分屏拖拽性能的长注释与表达式计算样本\n", i+1)
	}
	return sb.String()
}

func TestUI11LargeMarkdownPreviewVirtualizesAndSurvives60Resizes(t *testing.T) {
	mdText := buildLargeChineseMarkdown(176 * 1024)
	a := &state.App{
		CurrentID: "sess-ui11-md",
		Prefs:     state.Preferences{PanelWidth: 520},
		Sessions:  []session.Summary{{ID: "sess-ui11-md", Title: "UI-11 大文档"}},
		Panels: state.PanelHostState{
			PanelOpen:        true,
			ActivePanelTabID: 1,
			NextPanelTabID:   1,
		},
	}
	st := &state.PreviewPanelState{
		Path:       "/tmp/spec_50k.md",
		RelPath:    "spec_50k.md",
		Mode:       state.PreviewMarkdown,
		Wrap:       true,
		Text:       mdText,
		SizeBytes:  int64(len(mdText)),
		ContentGen: 1,
	}
	tab := &state.PanelTab{Id: 1, Kind: state.PanelPreview, Preview: st}
	a.Panels.PanelTabs = []*state.PanelTab{tab}
	h := &Host{
		Preview: &preview.Host{
			ReplyMarkdownTheme: func(p theme.Palette) *markdown.Theme { return markdown.DefaultTheme(ui.Current().Theme()) },
		},
		SyncCurrentSessionPanelPersistence: func() {},
		PopoutPanelTab:                     func(int) {},
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	panelWSig := ui.NewSignal(float32(520))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelLive(a, h, p, PanelLiveLayout{
				InnerPanelW:    panelWSig.Get,
				PanelProgress:  func() float32 { return 1 },
				MaxProgress:    func() float32 { return 0 },
				InCardHeader:   true,
				Compact:        func() bool { return false },
				ToggleRightPad: func() float32 { return 42 },
			})
		})
	}, 1280, 760)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	if st.MdPrepared == nil || st.MdPrepared.ChunkCount() < 20 {
		got := 0
		if st.MdPrepared != nil {
			got = st.MdPrepared.ChunkCount()
		}
		t.Fatalf("五万字 Markdown 应启用块级虚拟化（>=20 块），实际 chunks=%d", got)
	}
	initialShell := a.Panels.PanelHandle
	if !initialShell.Valid() {
		t.Fatalf("初始 panel-shell 句柄应有效")
	}

	start := time.Now()
	for i := 0; i < 60; i++ {
		w := float32(380 + (i%30)*12)
		panelWSig.Set(w)
		tester.Frame()
		if a.Panels.PanelHandle != initialShell {
			t.Fatalf("第 %d 次横向拖拽改宽不应销毁重建 panel-shell", i)
		}
	}
	elapsed := time.Since(start)
	t.Logf("UI-11 176KB Markdown 60次横向拖拽总耗时=%v (均值=%.2fms/帧, chunks=%d)", elapsed, float64(elapsed.Milliseconds())/60.0, st.MdPrepared.ChunkCount())

	gotW := a.Panels.PanelHandle.Bounds().W
	wantW := float32(380 + (59%30)*12)
	if gotW < wantW-2 || gotW > wantW+2 {
		t.Fatalf("最终面板宽应贴合目标 %.1f，实际=%.1f", wantW, gotW)
	}
}

func TestUI11LargeSoftWrapCodePreviewFreezesWidthDuring60Resizes(t *testing.T) {
	code := buildLargeGoSource(20000)
	buf := editor.NewBuffer(code)
	ed := &editor.State{
		Buffer:          buf,
		ReadOnly:        true,
		SoftWrap:        true,
		NoScrollPastEnd: true,
	}
	a := &state.App{
		CurrentID: "sess-ui11-code",
		Prefs:     state.Preferences{PanelWidth: 500},
		Sessions:  []session.Summary{{ID: "sess-ui11-code", Title: "UI-11 大代码"}},
		Panels: state.PanelHostState{
			PanelOpen:        true,
			ActivePanelTabID: 1,
			NextPanelTabID:   1,
			SessionPanels: map[string]*state.SessionPanelState{
				"sess-ui11-code": {Width: 500},
			},
		},
	}
	st := &state.PreviewPanelState{
		Path:       "/tmp/huge_20k.go",
		RelPath:    "huge_20k.go",
		Mode:       state.PreviewCode,
		Wrap:       true,
		Text:       code,
		SizeBytes:  int64(len(code)),
		Ed:         ed,
		ContentGen: 1,
	}
	tab := &state.PanelTab{Id: 1, Kind: state.PanelPreview, Preview: st}
	a.Panels.PanelTabs = []*state.PanelTab{tab}
	h := &Host{
		Preview:                            &preview.Host{},
		SyncCurrentSessionPanelPersistence: func() {},
		PopoutPanelTab:                     func(int) {},
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	panelWSig := ui.NewSignal(float32(500))
	edgeSig := ui.NewSignal(false)
	var resizerEl ui.Element
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelLive(a, h, p, PanelLiveLayout{
				InnerPanelW: func() float32 {
					_ = panelWSig.Get()
					pw, _, _ := PanelWidthFor(a, 1280, 0)
					return pw
				},
				PanelProgress:  func() float32 { return 1 },
				MaxProgress:    func() float32 { return 0 },
				InCardHeader:   true,
				Compact:        func() bool { return false },
				ToggleRightPad: func() float32 { return 42 },
			})
			resizerEl = BuildPanelResizer(a, h, 1280, 0, 500, kit.PanelMinWidth, 860, 1, 0, 0, panelWSig, edgeSig)
		})
	}, 1280, 760)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	initialEd := tab.Handle
	if !initialEd.Valid() {
		t.Fatalf("初始 editor 句柄应有效")
	}
	beforeW := initialEd.Bounds().W
	if beforeW < 450 {
		t.Fatalf("初始编辑器宽度应接近 499px，实际=%.1f", beforeW)
	}

	// 真实按下 panel-resizer 并连续 60 次横向拖拽：验证编辑器宽度冻结、0 重建、不触发每像素全缓冲重折行
	rb := resizerEl.Bounds()
	startX, startY := rb.X+rb.W/2, rb.Y+rb.H/2
	tester.MoveTo(ui.Point{X: startX, Y: startY})
	tester.Press(ui.Point{X: startX, Y: startY}, 0)
	tester.Frame()
	if !a.Panels.PanelResizer.Dragging {
		t.Fatalf("按下 panel-resizer 后应进入 Dragging 态")
	}

	start := time.Now()
	for i := 1; i <= 60; i++ {
		dx := float32(-i * 3) // 向左拉宽 180px
		tester.MoveTo(ui.Point{X: startX + dx, Y: startY})
		tester.Frame()
		if tab.Handle != initialEd {
			t.Fatalf("第 %d 次横向拖拽改宽不应销毁重建 20,000 行代码编辑器", i)
		}
		if curEdW := tab.Handle.Bounds().W; curEdW > beforeW+2 || curEdW < beforeW-2 {
			t.Fatalf("第 %d 次拖拽期间 20,000 行软换行编辑器宽度应保持冻结 %.1f，实际=%.1f", i, beforeW, curEdW)
		}
	}
	elapsed := time.Since(start)
	t.Logf("UI-11 20000行 SoftWrap 代码 60次真实拖拽总耗时=%v (均值=%.2fms/帧)", elapsed, float64(elapsed.Milliseconds())/60.0)

	// 松手提交：解除冻结并一次性重排贴合最终宽
	tester.Release(ui.Point{X: startX - 180, Y: startY})
	tester.Frame()
	tester.Frame()
	if a.Panels.PanelResizer.Dragging {
		t.Fatalf("松手后 PanelResizer.Dragging 应归零")
	}
	afterW := tab.Handle.Bounds().W
	if afterW < beforeW+150 {
		t.Fatalf("松手后编辑器应重排贴合拉宽后的最终宽度（>=%.1f），实际=%.1f", beforeW+150, afterW)
	}
}

func TestUI11PanelTopRowLiveZeroRebuildDuring60Resizes(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-ui11-live",
		Prefs:     state.Preferences{PanelWidth: 460},
		Sessions:  []session.Summary{{ID: "sess-ui11-live", Title: "实时改宽零重建"}},
		Panels: state.PanelHostState{
			PanelOpen:        true,
			ActivePanelTabID: 1,
			NextPanelTabID:   2,
			PanelTabs: []*state.PanelTab{
				{Id: 1, Kind: state.PanelStart},
				{Id: 2, Kind: state.PanelFiles},
			},
		},
	}
	h := &Host{SyncCurrentSessionPanelPersistence: func() {}, PopoutPanelTab: func(int) {}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	panelWSig := ui.NewSignal(float32(460))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(36)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelTopRowLive(a, h, p, PanelTopRowLiveLayout{
				PanelW:        panelWSig.Get,
				PanelProgress: func() float32 { return 1 },
				MaxProgress:   func() float32 { return 0 },
				LeftPad:       func() float32 { return 10 },
				RightPad:      func() float32 { return 42 },
				Compact:       func() bool { return false },
			})
		})
	}, 1280, 120)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	initialAddBtn := a.Panels.PanelAddBtnHandle
	if !initialAddBtn.Valid() {
		t.Fatalf("顶行面板新建按钮句柄应有效")
	}
	for i := 0; i < 60; i++ {
		panelWSig.Set(float32(360 + (i%20)*14))
		tester.Frame()
		if a.Panels.PanelAddBtnHandle != initialAddBtn {
			t.Fatalf("第 %d 次改宽不应销毁重建 macOS 面板顶行控制区", i)
		}
	}
}

func TestUI04ActiveLastPanelTabFullyRevealedInsideNarrowHeader(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-ui04-tabs",
		Prefs:     state.Preferences{PanelWidth: 340},
		Sessions:  []session.Summary{{ID: "sess-ui04-tabs", Title: "UI-04 顶栏标签"}},
		Panels: state.PanelHostState{
			PanelOpen:        true,
			ActivePanelTabID: 4,
			NextPanelTabID:   4,
			PanelTabs: []*state.PanelTab{
				{Id: 1, Kind: state.PanelPreview, Preview: &state.PreviewPanelState{Path: "/tmp/临江市农产品冷链物流中心项目可研报告.md"}},
				{Id: 2, Kind: state.PanelPreview, Preview: &state.PreviewPanelState{Path: "/tmp/long_architecture_design_document.go"}},
				{Id: 3, Kind: state.PanelFiles},
				{Id: 4, Kind: state.PanelTasks},
			},
			PanelHeader: state.PanelHeaderState{RevealActiveTab: true},
		},
	}
	h := &Host{SyncCurrentSessionPanelPersistence: func() {}, PopoutPanelTab: func(int) {}}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Background(p.Shell)).Children(func() {
			BuildPanelTopRowLive(a, h, p, PanelTopRowLiveLayout{
				PanelW:        func() float32 { return 340 },
				PanelProgress: func() float32 { return 1 },
				MaxProgress:   func() float32 { return 0 },
				LeftPad:       func() float32 { return 10 },
				RightPad:      func() float32 { return 42 },
				Compact:       func() bool { return false },
			})
		})
	}, 340, 64)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()
	tester.Frame()

	// 末尾激活标签（Id=4）应完整滚入可视区，右缘不得超出顶栏裁切范围
	tabRect, ok := tester.Find("后台任务")
	if !ok {
		t.Fatalf("未找到激活标签页文本，当前 texts=%q", tester.Texts())
	}
	scrollSt := a.Panels.PanelTabScroll
	if scrollSt == nil {
		t.Fatalf("面板标签滚动状态应已初始化")
	}
	if rem := scrollSt.MaxX() - scrollSt.X(); rem > 2 {
		t.Fatalf("末尾激活标签页应滚至最右端以消除右侧白雾遮挡，剩余未滚距离=%.1f (X=%.1f MaxX=%.1f)", rem, scrollSt.X(), scrollSt.MaxX())
	}
	if tabRect.X < 0 || tabRect.X+tabRect.W > 300 {
		t.Fatalf("末尾激活标签应完整落在可视顶栏内（右侧避让按钮区），实际 rect=%+v", tabRect)
	}
}
