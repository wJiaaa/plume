// regression_review_p1_render_test.go 覆盖本轮深度审查 P1-1/2/3/5/10/12/13 与 P2-8/9 的渲染缓存与 UI 回归测试。
package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/markdown"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
)

// P1-1：同帧两条消息共享 mdOptionBinding，点击第一条消息的块级图片必须拿到第一条消息的 msgID（及其图片集）。
func TestMarkdownBlockImageClickUsesOwnMsgID(t *testing.T) {
	h := newHarness(t)
	cwd := t.TempDir()
	for _, name := range []string{"m1a.png", "m1b.png", "m2.png"} {
		if err := os.WriteFile(filepath.Join(cwd, name), encodeSolidPNG(t, 36, 36), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := seedTestSession(t, h, "块级图片跨消息回归", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "看图"}}, Timestamp: time.Now().UnixMilli() - 3000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "![首条图甲](m1a.png)\n\n![首条图乙](m1b.png)"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "![次条图丙](m2.png)"}}, Timestamp: time.Now().UnixMilli() - 1000},
	})
	for i := range h.app.sessions {
		if h.app.sessions[i].ID == s.ID {
			h.app.sessions[i].CWD = cwd
		}
	}
	h.app.openSession(s.ID)
	h.applyUntil("加载图片测试会话", func() bool { return !h.app.currentView().loading })

	// 等待异步图片解码完成并使按钮渲染就绪。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.tester.Frame()
		if _, ok := h.tester.Find("首条图甲"); ok {
			if err := h.tester.Click("首条图甲"); err == nil && h.app.lightbox != nil {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	if h.app.lightbox == nil {
		t.Fatal("点击第一条消息的块级图片后未打开灯箱")
	}
	// 第一条消息有 2 张图（m1a.png、m1b.png）；若误串读第二条消息的 msgID，则只会收集 1 张（或 m2.png）。
	if len(h.app.lightbox.images) != 2 {
		t.Fatalf("点击第一条消息块级图片应收集第一条消息的 2 张图，而非串读后续消息：got=%+v", h.app.lightbox.images)
	}
	if filepath.Base(h.app.lightbox.images[0].path) != "m1a.png" || filepath.Base(h.app.lightbox.images[1].path) != "m1b.png" {
		t.Fatalf("灯箱图片归属错误：got=%+v", h.app.lightbox.images)
	}
}

// P1-2 & P2-8：自动补全扫描完成后即使条数相同也必须刷新缓存，切无工作区会话必须递增版本并停掉加载态。
func TestAutocompleteCacheInvalidatesOnSameLengthAndEmptyWorkspace(t *testing.T) {
	h := newHarness(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirA, "alpha.go"), []byte("package a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "beta.go"), []byte("package b"), 0o644); err != nil {
		t.Fatal(err)
	}

	sA := seedTestSession(t, h, "会话A", nil)
	sB := seedTestSession(t, h, "会话B", nil)
	sEmpty := seedTestSession(t, h, "无目录会话", nil)
	for i := range h.app.sessions {
		switch h.app.sessions[i].ID {
		case sA.ID:
			h.app.sessions[i].CWD = dirA
		case sB.ID:
			h.app.sessions[i].CWD = dirB
		case sEmpty.ID:
			h.app.sessions[i].CWD = ""
		}
	}

	h.app.openSession(sA.ID)
	h.app.ensureWorkspaceFilesLoaded()
	h.applyUntil("目录A扫描完成", func() bool { return !h.app.ac.fileCacheLoading && len(h.app.ac.files) == 1 })
	h.app.ac.cachedItemsValid = true
	genAfterA := h.app.ac.fileCacheGen

	// 切换到目录 B（文件数同样为 1），触发扫描并在完成前把 cachedItemsValid 标为 true 模拟热缓存。
	h.app.openSession(sB.ID)
	h.app.ensureWorkspaceFilesLoaded()
	h.app.ac.cachedItemsValid = true
	h.applyUntil("目录B扫描完成", func() bool {
		return !h.app.ac.fileCacheLoading && len(h.app.ac.files) == 1 && h.app.ac.files[0].rel == "beta.go"
	})
	if h.app.ac.cachedItemsValid {
		t.Fatal("扫描完成回写新文件列表后必须使 cachedItemsValid 失效，即使条目数相等")
	}
	if h.app.ac.fileCacheGen <= genAfterA+1 {
		t.Fatalf("扫描启动与完成两阶段均应递增 fileCacheGen：before=%d after=%d", genAfterA, h.app.ac.fileCacheGen)
	}

	// 切到无工作区会话时，即使有在途扫描也必须递增版本、清 loading 与清缓存。
	h.app.ac.fileCacheLoading = true
	h.app.ac.cachedItemsValid = true
	genBeforeEmpty := h.app.ac.fileCacheGen
	h.app.openSession(sEmpty.ID)
	h.app.ensureWorkspaceFilesLoaded()
	if h.app.ac.fileCacheLoading || h.app.ac.cachedItemsValid || h.app.ac.fileCacheGen == genBeforeEmpty || len(h.app.ac.files) != 0 {
		t.Fatalf("切无工作区会话应递增 fileCacheGen 并清空 loading/files/cachedItemsValid：loading=%v valid=%v gen=%d->%d files=%d",
			h.app.ac.fileCacheLoading, h.app.ac.cachedItemsValid, genBeforeEmpty, h.app.ac.fileCacheGen, len(h.app.ac.files))
	}
}

// P1-3：最小合法三栏窗口（760px 同时开侧栏与面板）触发 Level 3 退让且发送按钮严格留在卡片内不溢出。
func TestComposerToolbarMinThreeColumn760pxNoOverflow(t *testing.T) {
	tight := composerFitMetrics{
		innerW:              214,
		permFullW:           112,
		permIconW:           28,
		hasMeter:            true,
		hasModel:            true,
		modelNameW:          180,
		modelChromeW:        composerModelChromeWidth,
		modelCompactChromeW: composerModelCompactChromeWidth,
		thinkingW:           78,
		thinkingIconW:       composerBarButtonSize,
	}
	if got := composerFitSettle(tight); got != composerFitNoThinkLabel {
		t.Fatalf("极窄三栏应退让到 Level 3（composerFitNoThinkLabel），实际 %d", got)
	}

	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.app.prefs.PermissionMode = string(agent.PermissionFull)
	h.app.models = []composerModel{{
		id:               "deepseek/deepseek-reasoner-extremely-long",
		name:             "deepseek-reasoner-extremely-long-v3",
		provider:         "DeepSeek",
		modelID:          "deepseek-reasoner-extremely-long",
		window:           "128K",
		contextTokens:    128000,
		supportsThinking: true,
	}}
	h.app.modelIdx = 0
	h.app.prefs.ThinkingEffort = string(llm.ThinkingHigh)
	h.app.sidebarOpen = true
	h.app.panelOpen = true
	h.app.prefs.PanelWidth = 260
	h.tester.SetSize(760, 640)
	h.settle()

	inputRect, ok := h.tester.Find("消息")
	if !ok || inputRect.W <= 0 {
		t.Fatalf("未找到输入框文本域，画面上是 %q", h.tester.Texts())
	}
	sendRect, ok := h.tester.Find("发送")
	if !ok || sendRect.W <= 0 {
		t.Fatalf("未找到发送按钮，画面上是 %q", h.tester.Texts())
	}
	cardRight := inputRect.X + inputRect.W + 1
	sendRight := sendRect.X + sendRect.W
	if sendRight > cardRight-6 {
		t.Fatalf("760px 最小三栏下发送按钮不应溢出卡片：sendRight=%.1f cardRight=%.1f", sendRight, cardRight)
	}
	thinkRect, ok := h.tester.Find("推理强度：高")
	if !ok || thinkRect.W > 32 {
		t.Fatalf("极窄三栏下推理强度钮应收起为 28×28 纯图标按钮，实际 ok=%v rect=%+v", ok, thinkRect)
	}
}

// P1-5：表格测量缓存必须感知 codeSize、imageRev 与 cwd 变更并重测列宽。
func TestMarkdownTableMeasureCacheInvalidatesOnCodeSizeImageRevAndCWD(t *testing.T) {
	h := newHarness(t)
	src := "| 列名 | 值 |\n| --- | --- |\n| `inline_code_sample` | 123 |\n"

	codeSize := float32(12)
	cwd := "/tmp/a"
	imageRev := uint64(1)
	var widths []float32
	var seenCWD string
	var seenImgRev uint64
	tester := ui.NewTester(func(c *ui.Context) {
		p := h.app.resolvedThemePalette(c)
		th := h.app.replyMarkdownTheme(p)
		th.CodeSize = codeSize
		var opts markdown.Options
		opts.Theme = th
		opts.BlockKinds = markdown.BlockKindMask(parser.Table)
		opts.Block = func(bc *ui.Context, d *parser.Document, idx int) bool {
			if d.Block(idx).Kind != parser.Table {
				return false
			}
			box := ui.Box(bc.Key("tbl-wrap")).FillWidth()
			mc := h.app.measureMarkdownTable(bc, box, d, idx, th, 8, 18, cwd, imageRev)
			widths = append([]float32(nil), mc.colWidths...)
			seenCWD = mc.cwd
			seenImgRev = mc.imageRev
			return true
		}
		markdown.View(c.Key("tbl-view"), src, &opts)
	}, 600, 400)

	tester.Frame()
	if len(widths) != 2 {
		t.Fatalf("预期 2 列宽，实际 %v", widths)
	}
	wSmall := widths[0]

	// 放大代码字号后必须触发重测使首列变宽。
	codeSize = 24
	tester.Frame()
	if widths[0] <= wSmall {
		t.Fatalf("放大 th.CodeSize 后表格首列应重新测量变宽：before=%.1f after=%.1f", wSmall, widths[0])
	}

	// 变更 cwd 与 imageRev 必须更新缓存元数据。
	cwd = "/tmp/b"
	imageRev = 9
	tester.Frame()
	if seenCWD != "/tmp/b" || seenImgRev != 9 {
		t.Fatalf("表格测量缓存未更新 cwd/imageRev：cwd=%q rev=%d", seenCWD, seenImgRev)
	}
}

// P1-10：overlay.ContextMenu 与设置模型浮层按 Escape 必须正常关闭。
func TestPopoverEscapeClosesContextMenuAndSettingsPopovers(t *testing.T) {
	closed := false
	tester := ui.NewTester(func(c *ui.Context) {
		if !closed {
			p := theme.Compute(false, ui.Hex("#339cff"), 1.0)
			overlay.ContextMenu(c, p, overlay.ContextMenuSpec{
				Key:     "esc-test-ctx",
				Point:   ui.Point{X: 80, Y: 80},
				Label:   "上下文测试菜单",
				OnClose: func() { closed = true },
				Body: func() {
					ui.Text(c, "菜单项一")
				},
			})
		}
	}, 400, 300)
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !closed {
		t.Fatal("overlay.ContextMenu 按 Escape 应关闭，不应因 HandleEscape 反转而失灵")
	}

	h := newHarness(t)
	h.app.settingsOpen = true
	h.app.settingsSection = secModels
	h.app.settingsModels.transferMenuOpen = true
	h.tester.Frame()
	h.tester.Key(0, ui.KeyEscape)
	h.tester.Frame()
	if h.app.settingsModels.transferMenuOpen {
		t.Fatal("模型设置更多浮层按 Escape 应关闭")
	}
}

// P1-12：侧栏悬停卡异步加载被取消后 statsLoading 必须被清理，绝不永久卡死。
func TestSidebarHoverCardCancelClearsStatsLoading(t *testing.T) {
	h := newHarness(t)
	s := seedTestSession(t, h, "悬停取消回归", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}, Timestamp: time.Now().UnixMilli() - 1000},
	})
	_, _, _, loaded := h.app.ensureSessionCardStats(s)
	if loaded {
		t.Fatal("首次调用应触发异步加载而非同步完成")
	}
	// 立即取消正在进行的加载。
	h.app.sessionList.hoverCard.cancelLoad()
	h.applyUntil("取消后 statsLoading 被清除", func() bool {
		_, busy := h.app.sessionList.hoverCard.statsLoading[s.ID]
		return !busy
	})

	// 再次悬停同一会话应能成功重新加载并拿到 stats。
	h.app.ensureSessionCardStats(s)
	h.applyUntil("二次悬停加载完成", func() bool {
		c, ok := h.app.sessionList.hoverCard.statsCache[s.ID]
		return ok && c.loaded
	})
}

// P1-13：问题导航条在键盘聚焦（无鼠标悬停）状态下按方向键必须保留 qnavHovered 与预览卡。
func TestQuestionNavKeyboardFocusRetainsHighlightWithoutHover(t *testing.T) {
	h := newHarness(t)
	s := seedTestSession(t, h, "问题导航键盘回归", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第一个问题内容"}}, Timestamp: time.Now().UnixMilli() - 4000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "第一段回复"}}, Timestamp: time.Now().UnixMilli() - 3000},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第二个问题内容"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "第二段回复"}}, Timestamp: time.Now().UnixMilli() - 1000},
	})
	h.app.openSession(s.ID)
	h.applyUntil("加载多轮会话", func() bool { return !h.app.currentView().loading })
	h.settle()

	// 先点击第一道刻痕获取焦点，再把鼠标移远（不悬停导轨）：鼠标点击残留焦点不应导致导轨卡死在展开态。
	if err := h.tester.Click("跳转到第 1 个问题：第一个问题内容"); err != nil {
		t.Fatalf("点击第一道刻痕失败：%v，画面上是 %q", err, h.tester.Texts())
	}
	h.tester.Move(700, 300)
	h.tester.Frame()
	view := h.app.currentView()
	if view.qnavHovered != -1 || view.qnavEngaged {
		t.Fatalf("鼠标点击刻痕后移开鼠标，导轨应自动收回而非被残焦锁死：hovered=%d engaged=%v", view.qnavHovered, view.qnavEngaged)
	}

	// 在保持焦点时按 Down 方向键应切入键盘模式并稳定保留 qnavHovered 高亮与预览卡。
	h.tester.Key(0, ui.KeyDown)
	h.tester.Frame()
	h.tester.Frame()

	if view.qnavHovered < 0 {
		t.Fatalf("键盘聚焦问题导航条按方向键后，非悬停守卫不应每帧清空 qnavHovered（实际 %d）", view.qnavHovered)
	}
}

// P2-9：orbFrameWave 在 ringCount > 32 时不得越界切片 panic。
func TestOrbFrameWaveLargeRingCountNoPanic(t *testing.T) {
	pre := &orbPrecomputed{
		ringCount: 40,
		spherePts: []orbSpherePt{{x: 1, y: 0, z: 0, ringIdx: 39}},
	}
	var scratch orbRenderScratch
	frame := orbFrameWave(64, 0.5, orbOpts{rBase: 1, rDepth: 1, rMin: 0.2, rsPow: 0.5}, pre, &scratch)
	if len(frame.dots) == 0 {
		t.Fatal("ringCount=40 应正常生成思考球点阵")
	}
}
