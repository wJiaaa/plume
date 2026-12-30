// resize_perf_test.go 验证五万字 Markdown 块级虚拟化、20000 行软换行代码拖拽实时跟宽、右侧面板与顶行拖拽 0 重建及窄顶栏末尾标签滚入可视区。
package frame

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/panel/preview"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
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

func drainPerfUIQueueUntil(t *testing.T, queue chan func(), tester *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		for {
			select {
			case fn := <-queue:
				fn()
			default:
				goto drained
			}
		}
	drained:
		tester.Frame()
		if cond() {
			return
		}
		select {
		case fn := <-queue:
			fn()
		case <-deadline:
			t.Fatalf("等待超时：%s（当前 texts 数量=%d）", what, len(tester.Texts()))
		}
	}
}

func findCodeEditorRectMaybe(tester *ui.Tester) (ui.Rect, bool) {
	var best ui.Rect
	found := false
	for _, acc := range tester.AccessAll() {
		if acc.Role == ui.RoleTextField && acc.Bounds.H >= 200 {
			if acc.Bounds.H > best.H {
				best = acc.Bounds
				found = true
			}
		}
	}
	return best, found
}

func findCodeEditorRect(t *testing.T, tester *ui.Tester) ui.Rect {
	t.Helper()
	best, found := findCodeEditorRectMaybe(tester)
	if !found {
		t.Fatalf("未在可访问性树中定位到代码编辑器节点，access=%+v", tester.AccessAll())
	}
	return best
}

func TestLargeMarkdownPreviewVirtualizesAndSurvives60Resizes(t *testing.T) {
	mdText := buildLargeChineseMarkdown(176 * 1024)
	prep := markdown.PrepareDocument(mdText, parser.Default|parser.ExtDollarMath, 8*1024, 8, 1)
	if prep.ChunkCount() < 20 {
		t.Fatalf("五万字 Markdown 应启用块级虚拟化（>=20 块），实际 chunks=%d", prep.ChunkCount())
	}

	dir := t.TempDir()
	mdPath := filepath.Join(dir, "spec_50k.md")
	if err := os.WriteFile(mdPath, []byte(mdText), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 64)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  dir,
		Dispatch: func(fn func()) { uiQueue <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{
		RT:        rt,
		DataDir:   dir,
		CurrentID: "sess-ui11-md",
		Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 520}),
		Sessions:  []session.Summary{{ID: "sess-ui11-md", Title: "UI-11 大文档"}},
	}
	h := &Host{
		Preview: &preview.Host{
			Deps: preview.Deps{
				ReplyMarkdownTheme: func(p theme.Palette) *markdown.Theme { return markdown.DefaultTheme(ui.Current().Theme()) },
			},
		},
		PopoutPanelTab: func(int) {},
	}
	ctrl := NewController(a, h)
	preview.OpenFilePreview(a, h.Preview, mdPath)

	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	panelWSig := ui.NewSignal(float32(520))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelLive(h, PanelLiveLayout{
				InnerPanelW:    panelWSig.Get,
				PanelProgress:  func() float32 { return 1 },
				MaxProgress:    func() float32 { return 0 },
				Compact:        func() bool { return false },
				ToggleRightPad: func() float32 { return 42 },
			})
		})
	}, 1280, 760)
	tester.SetLocale("zh-Hans")
	drainPerfUIQueueUntil(t, uiQueue, tester, "176KB Markdown 渲染完成", func() bool {
		return tester.HasText("第 1 章")
	})
	tester.Frame()

	// 虚拟化校验：视口顶部已挂载第 1 章，但远端章节不得一次性全量挂载。
	if tester.HasText("第 120 章") {
		t.Fatal("五万字 Markdown 应按可视视口虚拟化分块挂载，远端「第 120 章」不应全量挂载")
	}

	initialShell := ctrl.PanelHandle()
	if !initialShell.Valid() {
		t.Fatalf("初始 panel-shell 句柄应有效")
	}
	tester.Remakes()

	start := time.Now()
	for i := 0; i < 60; i++ {
		w := float32(380 + (i%30)*12)
		panelWSig.Set(w)
		tester.Frame()
		if ctrl.PanelHandle() != initialShell {
			t.Fatalf("第 %d 次横向拖拽改宽不应销毁重建 panel-shell", i)
		}
	}
	elapsed := time.Since(start)
	t.Logf("UI-11 176KB Markdown 60次横向拖拽总耗时=%v (均值=%.2fms/帧, chunks=%d)", elapsed, float64(elapsed.Milliseconds())/60.0, prep.ChunkCount())

	gotW := ctrl.PanelHandle().Bounds().W
	wantW := float32(380 + (59%30)*12)
	if gotW < wantW-2 || gotW > wantW+2 {
		t.Fatalf("最终面板宽应贴合目标 %.1f，实际=%.1f", wantW, gotW)
	}
}

func TestLargeSoftWrapCodePreviewReflowsLiveDuring60Resizes(t *testing.T) {
	code := buildLargeGoSource(20000)
	dir := t.TempDir()
	codePath := filepath.Join(dir, "huge_20k.go")
	if err := os.WriteFile(codePath, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 64)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  dir,
		Dispatch: func(fn func()) { uiQueue <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{
		RT:        rt,
		DataDir:   dir,
		CurrentID: "sess-ui11-code",
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelWidth: 500,
			PanelSessions: map[string]prefs.SavedPanelState{
				"sess-ui11-code": {Open: true, Width: 500},
			},
		}),
		Sessions: []session.Summary{{ID: "sess-ui11-code", Title: "UI-11 大代码"}},
	}
	h := &Host{
		Preview:        &preview.Host{},
		PopoutPanelTab: func(int) {},
	}
	ctrl := NewController(a, h)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-ui11-code"})
	preview.OpenFilePreview(a, h.Preview, codePath)

	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	panelWSig := ui.NewSignal(float32(500))
	edgeSig := ui.NewSignal(false)
	var resizerEl ui.Element
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelLive(h, PanelLiveLayout{
				InnerPanelW: func() float32 {
					_ = panelWSig.Get()
					pw, _, _ := PanelWidthFor(h, 1280, 0, 0)
					return pw
				},
				PanelProgress:  func() float32 { return 1 },
				MaxProgress:    func() float32 { return 0 },
				Compact:        func() bool { return false },
				ToggleRightPad: func() float32 { return 42 },
			})
			resizerEl = BuildPanelResizer(h, 1280, 0, 500, kit.PanelMinWidth, 860, 1, 0, 0, 0, panelWSig, edgeSig)
		})
	}, 1280, 760)
	defer tester.Close()
	defer assertNoReactiveIssues(t, tester)
	tester.SetLocale("zh-Hans")
	drainPerfUIQueueUntil(t, uiQueue, tester, "20000 行代码预览加载完成", func() bool {
		if tester.HasText("正在读取文件...") {
			return false
		}
		r, ok := findCodeEditorRectMaybe(tester)
		return ok && r.W >= 450
	})
	tester.Frame()

	initialShell := ctrl.PanelHandle()
	if !initialShell.Valid() {
		t.Fatal("初始 panel-shell 句柄应有效")
	}
	beforeRect := findCodeEditorRect(t, tester)
	beforeW := beforeRect.W
	if beforeW < 450 {
		t.Fatalf("初始编辑器宽度应接近 499px，实际=%.1f", beforeW)
	}

	// 真实按下 panel-resizer 并连续 60 次双向拖拽（前 30 帧拉宽、后 30 帧缩窄）：
	// 验证 20,000 行软换行编辑器每帧实时跟随面板宽度更新且零重建。
	rb := resizerEl.Bounds()
	startX, startY := rb.X+rb.W/2, rb.Y+rb.H/2
	tester.MoveTo(ui.Point{X: startX, Y: startY})
	tester.Press(ui.Point{X: startX, Y: startY}, 0)
	tester.Frame()
	if !ctrl.IsDraggingResizer() {
		t.Fatalf("按下 panel-resizer 后应进入 Dragging 态")
	}
	baseRemakes := len(tester.Remakes())
	prevEdW := beforeW
	lastX := startX

	start := time.Now()
	for i := 1; i <= 60; i++ {
		var dx float32
		widening := i <= 30
		if widening {
			dx = float32(-i * 6) // 向左拉宽 180px
		} else {
			dx = float32(-180 + (i-30)*8) // 再向右缩窄 240px（比初始窄 60px）
		}
		lastX = startX + dx
		tester.MoveTo(ui.Point{X: lastX, Y: startY})
		tester.Frame()
		if ctrl.PanelHandle() != initialShell {
			t.Fatalf("第 %d 次横向拖拽改宽不应销毁重建 panel-shell", i)
		}
		if curRemakes := tester.Remakes(); len(curRemakes) != baseRemakes {
			t.Fatalf("第 %d 次横向拖拽改宽不应销毁重建 20,000 行代码编辑器，新增 remakes=%v", i, curRemakes[baseRemakes:])
		}
		shellW := ctrl.PanelHandle().Bounds().W
		wantEdW := shellW - kit.MainFrameBorder
		curEdW := findCodeEditorRect(t, tester).W
		if curEdW < wantEdW-2 || curEdW > wantEdW+2 {
			t.Fatalf("第 %d 次拖拽期间 20,000 行软换行编辑器应实时贴合面板宽 %.1f，实际=%.1f（shellW=%.1f）", i, wantEdW, curEdW, shellW)
		}
		if widening && curEdW <= prevEdW {
			t.Fatalf("第 %d 次拉宽期间编辑器宽度应单调增大：prev=%.1f cur=%.1f", i, prevEdW, curEdW)
		}
		if !widening && curEdW >= prevEdW {
			t.Fatalf("第 %d 次缩窄期间编辑器宽度应单调减小：prev=%.1f cur=%.1f", i, prevEdW, curEdW)
		}
		prevEdW = curEdW
	}
	elapsed := time.Since(start)
	t.Logf("20000行 SoftWrap 代码 60次真实实时跟宽拖拽总耗时=%v (均值=%.2fms/帧)", elapsed, float64(elapsed.Milliseconds())/60.0)

	// 松手提交：状态归零且编辑器宽度保持与面板一致，不发生二次跳变。
	tester.Release(ui.Point{X: lastX, Y: startY})
	tester.Frame()
	tester.Frame()
	if ctrl.IsDraggingResizer() {
		t.Fatalf("松手后 IsDraggingResizer 应归零")
	}
	wantFinalW := ctrl.PanelHandle().Bounds().W - kit.MainFrameBorder
	afterW := findCodeEditorRect(t, tester).W
	if afterW < wantFinalW-2 || afterW > wantFinalW+2 {
		t.Fatalf("松手后编辑器应保持贴合最终面板宽 %.1f，实际=%.1f", wantFinalW, afterW)
	}
}

func TestPanelTopRowLiveZeroRebuildDuring60Resizes(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-ui11-live",
		Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 460}),
		Sessions:  []session.Summary{{ID: "sess-ui11-live", Title: "实时改宽零重建"}},
	}
	h := &Host{PopoutPanelTab: func(int) {}}
	ctrl := NewController(a, h)
	ref1, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelStart, OpenPanel: true})
	_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	ctrl.Select(ref1.ID)

	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	panelWSig := ui.NewSignal(float32(460))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(36)).Children(func() {
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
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

	initialAddBtn := ctrl.AddBtnHandle()
	if !initialAddBtn.Valid() {
		t.Fatalf("顶行面板新建按钮句柄应有效")
	}
	for i := 0; i < 60; i++ {
		panelWSig.Set(float32(360 + (i%20)*14))
		tester.Frame()
		if ctrl.AddBtnHandle() != initialAddBtn {
			t.Fatalf("第 %d 次改宽不应销毁重建 macOS 面板顶行控制区", i)
		}
	}
}

func TestActiveLastPanelTabFullyRevealedInsideNarrowHeader(t *testing.T) {
	tmpDir := t.TempDir()
	blob1 := makePreviewBlob(t, tmpDir, "临江市农产品冷链物流中心项目可研报告.md")
	blob2 := makePreviewBlob(t, tmpDir, "long_architecture_design_document.go")

	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-ui04-tabs",
		Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 340}),
		Sessions:  []session.Summary{{ID: "sess-ui04-tabs", Title: "UI-04 顶栏标签"}},
	}
	h := &Host{PopoutPanelTab: func(int) {}}
	ctrl := NewController(a, h)
	_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, RestoreVersion: statewf.PanelRestoreVersionV1, InitialBlob: blob1, OpenPanel: true})
	_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, RestoreVersion: statewf.PanelRestoreVersionV1, InitialBlob: blob2, OpenPanel: true})
	_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelTasks, OpenPanel: true})
	ctrl.HeaderState().RevealActiveTab = true

	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Background(p.Shell)).Children(func() {
			BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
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

	// 末尾激活标签（后台任务）应完整滚入可视区，右缘不得超出顶栏裁切范围。
	tabRect, ok := tester.Find("后台任务")
	if !ok {
		t.Fatalf("未找到激活标签页文本，当前 texts=%q", tester.Texts())
	}
	scrollSt := ctrl.TabScroll()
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
