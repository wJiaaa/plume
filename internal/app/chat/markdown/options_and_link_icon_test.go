// options_and_link_icon_test.go 验证同窗格多消息 Markdown 选项与表格滚动隔离，以及行内文件引用图标垂直对齐。
package markdown

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

// TestSamePaneMultiMessageOptionsAndTableScrollIsolated 回归验证 P0 串号根治：
// 同窗格内挂载多条消息后，各条消息拥有独立不可变 *markdown.Options：
// 1. 点击旧消息图片必须命中旧消息的 msgID，而非被最后一条消息覆写；
// 2. 同字节偏移的多条消息表格各自持有独立横向滚动状态，互不劫持；
// 3. 后续新消息流式输出触发会话消息信号时，旧消息中的 ```ui 交互块输入框保持焦点不被销毁重建。
func TestSamePaneMultiMessageOptionsAndTableScrollIsolated(t *testing.T) {
	uiMD := "```ui\n<Card title=\"旧消息表单\"><Input name=\"note\" placeholder=\"备注输入框\" value=\"init\" /></Card>\n```"
	tblMD := "| ColA | ColB | ColC | ColD | ColE |\n|---|---|---|---|---|\n| 111111111111 | 222222222222 | 333333333333 | 444444444444 | 555555555555 |"

	sv := &state.SessionView{
		Id: "sess-iso",
		Messages: []*statetranscript.ChatMessage{
			{Id: 10, Seq: 1, Mine: false, Text: uiMD, Done: true},
			{Id: 20, Seq: 2, Mine: false, Text: tblMD, Done: true},
			{Id: 30, Seq: 3, Mine: false, Text: tblMD, Done: true},
		},
	}
	var gotMsgIDs []int
	app := &state.App{
		CurrentID: "sess-iso",
		Sessions:  []session.Summary{{ID: "sess-iso", CWD: "/tmp/proj"}},
		Views:     map[string]*state.SessionView{"sess-iso": sv},
	}
	host := &Host{Deps: Deps{
		OpenMarkdownImageLightbox: func(_, _, _ string, msgID int, _, _ string) {
			gotMsgIDs = append(gotMsgIDs, msgID)
		},
	},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-iso"
	pal := theme.Compute(false, s.RGB(37, 99, 235), 0.5)

	var opts10, opts20, opts30 *uimd.Options
	tt := ui.NewTester(func() {
		opts10 = OptionsForPane(app, host, cp, pal, "/tmp/proj", 10, KindReply)
		opts20 = OptionsForPane(app, host, cp, pal, "/tmp/proj", 20, KindReply)
		opts30 = OptionsForPane(app, host, cp, pal, "/tmp/proj", 30, KindReply)
		ui.Column().Style(s.Width(320), s.Gap(8)).Children(func() {
			uimd.View(uiMD, opts10).Key("m-10")
			uimd.View(tblMD, opts20).Key("m-20")
			uimd.View(tblMD, opts30).Key("m-30")
		})
	}, 420, 700)
	tt.Frame()
	tt.Frame()

	if opts10 == opts20 || opts20 == opts30 || opts10 == opts30 {
		t.Fatal("同窗格多条消息必须分配彼此独立的 *markdown.Options 实例")
	}

	// 1. 逆序触发旧消息图片灯箱，不得串到最后一条消息 msgID=30。
	opts10.OpenImage(uimd.ImageInfo{URL: "old.png", Alt: "old"})
	opts20.OpenImage(uimd.ImageInfo{URL: "mid.png", Alt: "mid"})
	opts30.OpenImage(uimd.ImageInfo{URL: "new.png", Alt: "new"})
	if len(gotMsgIDs) != 3 || gotMsgIDs[0] != 10 || gotMsgIDs[1] != 20 || gotMsgIDs[2] != 30 {
		t.Fatalf("跨消息 OpenImage 发生串号，got=%v want=[10 20 30]", gotMsgIDs)
	}

	// 2. 同字节偏移（start=0）的两张表格拥有完全独立的横向滚动状态。
	rt20 := lookupTableRuntime(formatTableKey(cp.ID, "sess-iso", 20, 0), 20, opts20)
	rt30 := lookupTableRuntime(formatTableKey(cp.ID, "sess-iso", 30, 0), 30, opts30)
	if rt20 == rt30 || rt20.scroll == rt30.scroll {
		t.Fatal("不同消息同偏移表格不得共享 tableRuntimeState / ScrollState")
	}
	rt20.scroll.ScrollTo(80, 0)
	if rt30.scroll.X() != 0 {
		t.Fatalf("滚动消息 20 表格不应串改消息 30 表格横滚位置，got=%v", rt30.scroll.X())
	}

	// 3. 聚焦旧消息 ```ui 表单内的输入框，随后模拟新消息流式输出频繁通知会话消息信号，焦点与输入不得丢失。
	if err := tt.Focus("备注输入框"); err != nil {
		t.Fatalf("聚焦旧消息 ui 块输入框失败：%v", err)
	}
	sv.Messages = append(sv.Messages, &statetranscript.ChatMessage{Id: 40, Seq: -1, Mine: false, Text: "流式", Done: false})
	for range 5 {
		sv.Messages[len(sv.Messages)-1].Text += " token"
		app.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Frame()
	}
	if !tt.Focused("备注输入框") {
		t.Fatal("新消息流式广播消息信号不应销毁重建旧消息的 ui 交互块并踢掉焦点")
	}
	tt.Type("-ok")
	if got := sv.NativeUI.Live["seq:1:idx:1"].Values["note"]; got != "init-ok" {
		t.Fatalf("流式期间旧消息 ui 块输入应保持有效，got=%v", got)
	}

	assertCleanReactive(t, tt)
}

// TestMarkdownLinkIconVerticalAlignment2x 回归验证正文行内文件引用图标与同行中英文视觉中线对齐，
// 防止图标因 Depth 过大下沉并掉出英文基线下方。
func TestMarkdownLinkIconVerticalAlignment2x(t *testing.T) {
	dir := t.TempDir()
	readmePath := filepath.Join(dir, "README.md")
	if err := os.WriteFile(readmePath, []byte("# Plume\n"), 0o600); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	sv := &state.SessionView{Id: "sess-link-align"}
	app := &state.App{
		CurrentID: "sess-link-align",
		Sessions:  []session.Summary{{ID: "sess-link-align", CWD: dir}},
		Views:     map[string]*state.SessionView{"sess-link-align": sv},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-link-align"
	pal := theme.Compute(false, s.RGB(37, 99, 235), 0.5)

	// 因为文件签图标依赖后台工作区索引（首帧只发起查询并返回未就绪），CI 等慢机上首两帧内常未建完索引，
	// 所以首两帧期间占满扫描槽确定性复现「索引晚于首帧」，随后释放并有界等待索引就绪再重绘，不赌后台协程赶在两帧内完成。
	for range filelink.WorkspaceScanConcurrency {
		filelink.MarkdownWorkspaceIndexes.AcquireScanSlot()
	}
	slotsHeld := true
	releaseScanSlots := func() {
		if !slotsHeld {
			return
		}
		slotsHeld = false
		for range filelink.WorkspaceScanConcurrency {
			filelink.MarkdownWorkspaceIndexes.ReleaseScanSlot()
		}
	}
	t.Cleanup(releaseScanSlots)

	var opts *uimd.Options
	mdSrc := "已修改 [README.md:20](README.md#L20) 和 [README.md:100](README.md#L100)"
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts = OptionsForPane(app, &Host{}, cp, pal, dir, 1, KindReply)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(pal.Shell)).Children(func() {
			uimd.View(mdSrc, opts).Key("md-align")
		})
	}, 520, 140)
	tt.SetScale(2)
	tt.Frame()
	tt.Frame()
	releaseScanSlots()
	waitIndexed(t, app, nil, dir, "sess-link-align", "README.md#L20")
	waitIndexed(t, app, nil, dir, "sess-link-align", filelink.EncodeFileLinkDest(readmePath, 20))
	tt.Frame()
	tt.Frame()

	// 1. 核验 InlineObject 几何中心与 0.29*size 中英文混排光学中线精确吻合。
	for _, sz := range []float32{12, 14, 16} {
		obj, ok := opts.LinkIcon(filelink.EncodeFileLinkDest(readmePath, 20), sz)
		if !ok {
			t.Fatalf("size=%.0f 应返回 README.md 的行内文件图标", sz)
		}
		iconCenter := (obj.Height - obj.Depth) / 2
		wantCenter := sz * 0.29
		if math.Abs(float64(iconCenter-wantCenter)) > 0.15 {
			t.Fatalf("size=%.0f LinkIcon 几何中心=%.3f 偏离正文视觉中线=%.3f（Height=%.3f Depth=%.3f）",
				sz, iconCenter, wantCenter, obj.Height, obj.Depth)
		}
	}

	// 2. 在 2x 真实渲染图像上按 x 区间核验「已修改」、文档小图标与「README」三者墨水垂直中线对齐。
	img := tt.Image()
	bg := img.RGBAAt(2, 2)
	colHasInk := func(x int) (minY, maxY int, ok bool) {
		minY, maxY = 99999, -1
		for y := 20; y < img.Bounds().Dy()-20; y++ {
			px := img.RGBAAt(x, y)
			dr := int(px.R) - int(bg.R)
			dg := int(px.G) - int(bg.G)
			db := int(px.B) - int(bg.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if max(dr, max(dg, db)) > 24 {
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
		return minY, maxY, maxY >= minY
	}
	type seg struct{ x0, x1, minY, maxY int }
	var segs []seg
	inSeg := false
	var cur seg
	for x := 30; x < img.Bounds().Dx()-30; x++ {
		y0, y1, has := colHasInk(x)
		if has {
			if !inSeg {
				cur = seg{x0: x, x1: x, minY: y0, maxY: y1}
				inSeg = true
			} else {
				cur.x1 = x
				cur.minY = min(cur.minY, y0)
				cur.maxY = max(cur.maxY, y1)
			}
		} else if inSeg {
			if len(segs) > 0 && cur.x0-segs[len(segs)-1].x1 <= 5 {
				last := &segs[len(segs)-1]
				last.x1 = cur.x1
				last.minY = min(last.minY, cur.minY)
				last.maxY = max(last.maxY, cur.maxY)
			} else {
				segs = append(segs, cur)
			}
			inSeg = false
		}
	}
	if inSeg {
		segs = append(segs, cur)
	}
	if len(segs) < 3 {
		t.Fatalf("正文行应至少分出「已修改」、文档图标与「README」三段，实际 segs=%+v", segs)
	}
	// segs[0]=已修改, segs[1]=文档图标（宽度约 16..28px @2x）, segs[2]=README
	hanMid := float64(segs[0].minY+segs[0].maxY) / 2.0
	iconSeg := segs[1]
	if w := iconSeg.x1 - iconSeg.x0 + 1; w < 12 || w > 34 {
		t.Fatalf("第 2 段应为文档图标而非正文，实际 segs=%+v", segs[:min(len(segs), 4)])
	}
	iconMid := float64(iconSeg.minY+iconSeg.maxY) / 2.0
	linkMid := float64(segs[2].minY+segs[2].maxY) / 2.0
	if math.Abs(iconMid-hanMid) > 1.5 || math.Abs(iconMid-linkMid) > 1.5 {
		t.Fatalf("行内文件图标 2x 中线=%.2f 未与「已修改」(%.2f) 和「README」(%.2f) 对齐，segs=%+v",
			iconMid, hanMid, linkMid, segs[:3])
	}
	assertCleanReactive(t, tt)
}

// TestMarkdownLinkIconUsesFileLookDistinctVisuals 验证 Markdown 文件签复用 FileLookFor：
// 同属 TS 家族的 .tsx / .ts / .test.ts 及特殊文件名（package.json、Dockerfile）各自渲染出互异图标像素。
func TestMarkdownLinkIconUsesFileLookDistinctVisuals(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		"TodoPanel.tsx",
		"filterTodos.ts",
		"filterTodos.test.ts",
		"package.json",
		"Dockerfile",
		"main.go",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("ok\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	for _, sub := range []string{"pkgA", "pkgB"} {
		subDir := filepath.Join(dir, sub)
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
		if err := os.WriteFile(filepath.Join(subDir, "dup.tsx"), []byte("export {}\n"), 0o600); err != nil {
			t.Fatalf("write %s/dup.tsx: %v", sub, err)
		}
	}
	sv := &state.SessionView{Id: "sess-link-icons"}
	app := &state.App{
		CurrentID: "sess-link-icons",
		Sessions:  []session.Summary{{ID: "sess-link-icons", CWD: dir}},
		Views:     map[string]*state.SessionView{"sess-link-icons": sv},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-link-icons"
	pal := theme.Compute(true, s.RGB(37, 99, 235), 0.5)

	renderIconSample := func(name string) []byte {
		var opts *uimd.Options
		var box ui.Element
		dest := filelink.EncodeFileLinkDest(filepath.Join(dir, name), 0)
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			opts = OptionsForPane(app, &Host{}, cp, pal, dir, 1, KindReply)
			box = ui.Box().Style(s.Width(40), s.Height(40), s.Background(pal.Shell)).Draw(func(p *ui.Painter, r ui.Rect) {
				if obj, ok := opts.LinkIcon(dest, 16); ok && obj.Draw != nil {
					obj.Draw(p, ui.Rect{X: 4, Y: 4, W: obj.Width, H: obj.Height + obj.Depth})
				}
			})
		}, 40, 40)
		defer tt.Close()
		tt.SetScale(2)
		tt.Frame()
		waitIndexed(t, app, nil, dir, "sess-link-icons", dest)
		box.Repaint()
		tt.Frame()
		assertCleanReactive(t, tt)
		img := tt.Image()
		return append([]byte(nil), img.Pix...)
	}

	samples := make(map[string][]byte, len(files))
	for _, name := range files {
		pix := renderIconSample(name)
		// 确认图标确实绘制了非背景色像素，且色调跟随 markdownstyle.LinkColor（不再出现绿色测试瓶等跳脱多色）。
		bg := pix[:4]
		wantInk := markdownstyle.LinkColor(pal)
		hasInk := false
		maxInkB, maxInkG := uint8(0), uint8(0)
		for i := 0; i+3 < len(pix); i += 4 {
			if pix[i] != bg[0] || pix[i+1] != bg[1] || pix[i+2] != bg[2] {
				hasInk = true
				if pix[i+2] > maxInkB {
					maxInkB = pix[i+2]
				}
				if pix[i+1] > maxInkG {
					maxInkG = pix[i+1]
				}
			}
		}
		if !hasInk {
			t.Fatalf("%s 的 Markdown 行内图标未绘制出可见像素", name)
		}
		if wantInk.B > wantInk.G && maxInkB < maxInkG {
			t.Fatalf("%s 的正文文件签图标应跟随蓝色链接主色而非独立彩色：maxG=%d maxB=%d want=%+v", name, maxInkG, maxInkB, wantInk)
		}
		samples[name] = pix
	}

	// 验证关键组合的渲染结果彼此不同，杜绝全部退化为同一图标。
	pairs := [][2]string{
		{"TodoPanel.tsx", "filterTodos.ts"},
		{"filterTodos.ts", "filterTodos.test.ts"},
		{"TodoPanel.tsx", "filterTodos.test.ts"},
		{"package.json", "Dockerfile"},
		{"main.go", "filterTodos.ts"},
	}
	for _, pair := range pairs {
		aPix, bPix := samples[pair[0]], samples[pair[1]]
		diff := 0
		for i := 0; i < len(aPix) && i < len(bPix); i++ {
			if aPix[i] != bPix[i] {
				diff++
			}
		}
		if diff < 40 {
			t.Fatalf("%s 与 %s 的渲染图标差异过小（diff=%d），疑似退化为同一图标", pair[0], pair[1], diff)
		}
	}

	// 验证同名候选菜单项保留真实文件路径 Path（而非仅父目录 Label），确保候选菜单图标与行内图标一致。
	var dupOpts *uimd.Options
	ttDup := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		dupOpts = OptionsForPane(app, &Host{}, cp, pal, dir, 2, KindReply)
	}, 200, 80)
	defer ttDup.Close()
	ttDup.Frame()
	waitIndexed(t, app, nil, dir, "sess-link-icons", "dup.tsx")
	fl, ok := dupOpts.FileLink("dup.tsx", "dup.tsx")
	if !ok || len(fl.Choices) != 2 {
		t.Fatalf("同名文件 dup.tsx 应返回 2 个候选，ok=%v choices=%+v", ok, fl.Choices)
	}
	for _, ch := range fl.Choices {
		if filepath.Base(ch.Path) != "dup.tsx" {
			t.Fatalf("候选项 Path 应保留真实文件名以解析类型图标，got label=%q path=%q", ch.Label, ch.Path)
		}
	}
	assertCleanReactive(t, ttDup)
}

// TestMarkdownFileLinkAndInlineCodeTransitionNoWhiteBlackFlash 真实渲染回归：
// 模拟 Clawd 深炭 ↔ 暖米白皮肤双向明暗切换全过程，逐帧检查文件签（含图标）与行内代码的真实像素，
// 确保过渡穿过中灰背景时不出现纯白或纯黑跳变闪烁。
func TestMarkdownFileLinkAndInlineCodeTransitionNoWhiteBlackFlash(t *testing.T) {
	dir := t.TempDir()
	testFile := filepath.Join(dir, "arc_chat_experience_test.go")
	if err := os.WriteFile(testFile, []byte("package demo\n"), 0o600); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	sv := &state.SessionView{Id: "sess-theme-flash"}
	app := &state.App{
		CurrentID: "sess-theme-flash",
		Sessions:  []session.Summary{{ID: "sess-theme-flash", CWD: dir}},
		Views:     map[string]*state.SessionView{"sess-theme-flash": sv},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-theme-flash"

	clawdDark := theme.SkinOverride{
		Key:      "clawd-dark",
		Dark:     true,
		Shell:    s.RGB(38, 38, 36),
		Ink:      s.RGB(237, 235, 230),
		InkMuted: s.RGB(168, 166, 158),
		Accent:   s.RGB(217, 119, 87),
	}
	clawdLight := theme.SkinOverride{
		Key:    "clawd-light",
		Dark:   false,
		Shell:  s.RGB(250, 249, 245),
		Ink:    s.RGB(38, 38, 36),
		Accent: s.RGB(201, 100, 66),
	}

	darkSig := ui.NewSignal(true)
	var res *theme.Resolver
	mdSrc := "测试 [arc_chat_experience_test.go](arc_chat_experience_test.go) 与 `make check-fast`"
	tt := ui.NewTesterWith(func() {
		res = theme.NewResolver(func() theme.Target {
			if darkSig.Get() {
				sk := clawdDark
				return theme.Target{Dark: true, Accent: sk.Accent, Contrast: 0.5, Skin: &sk}
			}
			sk := clawdLight
			return theme.Target{Dark: false, Accent: sk.Accent, Contrast: 0.5, Skin: &sk}
		})
		theme.Bind(res)
		opts := OptionsForPane(app, &Host{}, cp, res.Peek(), dir, 1, KindReply)
		ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(16),
			s.Background(theme.Color(func(cur theme.Palette) s.Color { return cur.Shell })),
		).Children(func() {
			uimd.View(mdSrc, opts).Key("md-theme-transition")
		})
	}, 520, 120, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	tt.Frame()
	waitIndexed(t, app, nil, dir, "sess-theme-flash", "arc_chat_experience_test.go")
	tt.Frame()
	tt.Frame()

	verifyTransition := func(label string, targetDark bool) {
		darkSig.Set(targetDark)
		midFrames := 0
		for step := 1; step <= 18; step++ {
			tt.Advance(16 * time.Millisecond)
			cur := res.Peek()
			if !cur.Animating || cur.Shell.R < 55 || cur.Shell.R > 210 {
				continue
			}
			midFrames++
			img := tt.Image()
			b := img.Bounds()
			// 扫描正文文本带（y=14..48），确认不存在被 EnsureContrast 强拉出的纯白或纯黑尖峰像素。
			for y := max(b.Min.Y, 14); y < min(b.Max.Y, 48); y++ {
				for x := max(b.Min.X, 16); x < min(b.Max.X, b.Max.X-16); x++ {
					px := img.RGBAAt(x, y)
					if px.R >= 245 && px.G >= 245 && px.B >= 245 {
						t.Fatalf("%s step=%d (darkMix=%.2f shell=%+v) 出现纯白闪帧像素 (%d,%d)=%+v",
							label, step, cur.DarkMix, cur.Shell, x, y, px)
					}
					if px.R <= 10 && px.G <= 10 && px.B <= 10 {
						t.Fatalf("%s step=%d (darkMix=%.2f shell=%+v) 出现纯黑闪帧像素 (%d,%d)=%+v",
							label, step, cur.DarkMix, cur.Shell, x, y, px)
					}
				}
			}
		}
		if midFrames == 0 {
			t.Fatalf("%s 未采样到中灰过渡帧", label)
		}
	}

	verifyTransition("dark->light", false)
	tt.Advance(120 * time.Millisecond)
	verifyTransition("light->dark", true)
	assertCleanReactive(t, tt)
}

func TestMarkdownLinkMenuFollowsLiveLocale(t *testing.T) {
	dir := t.TempDir()
	app := &state.App{
		CurrentID: "sess-md-loc",
		Views:     map[string]*state.SessionView{"sess-md-loc": {Id: "sess-md-loc"}},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-md-loc"
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	var opts *uimd.Options
	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(pal))
		opts = OptionsForPane(app, &Host{}, cp, pal, dir, 1, KindReply)
		ui.Text("link-trigger").Style(s.Padding(8)).ContextMenu(func(menu *ui.Menu) {
			opts.LinkMenu(menu, "https://example.com")
		})
	}, 480, 240)
	defer tt.Close()
	defer tt.SetLocale("")

	readMenuLabels := func() []string {
		tt.Frame()
		var out []string
		for _, acc := range tt.AccessAll() {
			if acc.Role == ui.RoleMenuItem {
				out = append(out, acc.Name)
			}
		}
		return out
	}
	contains := func(list []string, want string) bool {
		for _, item := range list {
			if item == want {
				return true
			}
		}
		return false
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if opts == nil || opts.LinkMenu == nil {
		t.Fatal("Markdown Options.LinkMenu 不应为空")
	}
	if err := tt.RightClick("link-trigger"); err != nil {
		t.Fatalf("中文态右键触发失败：%v", err)
	}
	zhLabels := readMenuLabels()
	if !contains(zhLabels, locales.In("zh-Hans").MdContextCopyLink()) {
		t.Fatalf("中文态 Markdown 链接右键菜单缺少 %q，got=%v", locales.In("zh-Hans").MdContextCopyLink(), zhLabels)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 不重建 Markdown Options，仅切换界面语言后再次触发 LinkMenu，菜单项必须即时切换为英文。
	tt.SetLocale("en")
	tt.Frame()
	if err := tt.RightClick("link-trigger"); err != nil {
		t.Fatalf("英文态右键触发失败：%v", err)
	}
	enLabels := readMenuLabels()
	if !contains(enLabels, locales.In("en").MdContextCopyLink()) {
		t.Fatalf("切至英文后 Markdown 链接右键菜单未更新为 %q，got=%v", locales.In("en").MdContextCopyLink(), enLabels)
	}
	if contains(enLabels, locales.In("zh-Hans").MdContextCopyLink()) {
		t.Fatalf("切至英文后 Markdown 链接右键菜单仍残留中文项：%v", enLabels)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切语言不应重建 Markdown 视图根，rootBuilds=%d", rootBuilds)
	}
	assertCleanReactive(t, tt)
}

func TestCachedReplyImageLoaderPerCWDBounded(t *testing.T) {
	app := &state.App{}
	h := &Host{}
	v := newView(app, h)

	dirA := filepath.Join(t.TempDir(), "proj-a")
	dirB := filepath.Join(t.TempDir(), "proj-b")
	fnA1 := v.cachedReplyImageLoader(dirA)
	fnB1 := v.cachedReplyImageLoader(dirB)
	fnA2 := v.cachedReplyImageLoader(dirA + string(filepath.Separator))
	if fnA1 == nil || fnB1 == nil || fnA2 == nil {
		t.Fatal("cachedReplyImageLoader 不应返回 nil")
	}
	if len(h.cache.replyImageLoaders) != 2 {
		t.Fatalf("双工作目录应各自缓存且不互相覆盖：got=%d want=2", len(h.cache.replyImageLoaders))
	}

	// 写入超过 maxCachedReplyImageLoaders 个工作目录后，应按 FIFO 淘汰最早条目并严格维持容量上限。
	for i := range maxCachedReplyImageLoaders + 3 {
		_ = v.cachedReplyImageLoader(filepath.Join(t.TempDir(), "extra", string(rune('a'+i))))
	}
	if len(h.cache.replyImageLoaders) != maxCachedReplyImageLoaders || len(h.cache.replyImageLoaderOrder) != maxCachedReplyImageLoaders {
		t.Fatalf("工作目录图片加载器缓存必须受上限 %d 约束：map=%d order=%d",
			maxCachedReplyImageLoaders, len(h.cache.replyImageLoaders), len(h.cache.replyImageLoaderOrder))
	}
	if _, stillHasA := h.cache.replyImageLoaders[filepath.Clean(dirA)]; stillHasA {
		t.Fatal("最早缓存的 dirA 应在超出容量上限后被淘汰")
	}
}
