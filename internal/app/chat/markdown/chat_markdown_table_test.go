package markdown

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func colorDiffMax(aR, aG, aB, bR, bG, bB uint8) int {
	dr := int(aR) - int(bR)
	if dr < 0 {
		dr = -dr
	}
	dg := int(aG) - int(bG)
	if dg < 0 {
		dg = -dg
	}
	db := int(aB) - int(bB)
	if db < 0 {
		db = -db
	}
	return max(dr, max(dg, db))
}

// countBottomStripThumbPixels 统计表格底边内侧滑块带（严格位于 1px 底边框上方 2..7px）与背景色显著不同的像素数，
// 用于在真渲染图像上直接判定底部横向滚动条滑块是否绘制。
func countBottomStripThumbPixels(img *image.RGBA, tblRect ui.Rect, bg s.Color) int {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Round(float64(tblRect.X+12))))
	x1 := min(b.Max.X, int(math.Round(float64(tblRect.X+tblRect.W-12))))
	y0 := max(b.Min.Y, int(math.Round(float64(tblRect.Y+tblRect.H-8))))
	y1 := min(b.Max.Y, int(math.Round(float64(tblRect.Y+tblRect.H-2))))
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			if colorDiffMax(img.Pix[off], img.Pix[off+1], img.Pix[off+2], bg.R, bg.G, bg.B) >= 12 {
				count++
			}
		}
	}
	return count
}

func tableWrapRectFromHost(hostRect ui.Rect) ui.Rect {
	// hostEl 内边距为 16px，wrapBox 外边距为 Margin(2, 0)。
	return ui.Rect{
		X: hostRect.X + 16,
		Y: hostRect.Y + 18,
		W: hostRect.W - 32,
		H: hostRect.H - 36,
	}
}

// TestMarkdownTableHorizontalScrollThumbWrapModeAndDrag 回归验证精致卡片表格的默认折行与横滚切换：
// 1. 常规 4 列宽表默认以自动折行态展示，无横向溢出时底边不残留幽灵横滚条；
// 2. 点击右上角切入单行横滚模式后显示底部横向滚动条，且可直接在 Selectable 宿主内拖拽滚动；
// 3. 切回自动折行模式后，ScrollState.X 归零且底边横滚滑块彻底隐藏。
func TestMarkdownTableHorizontalScrollThumbWrapModeAndDrag(t *testing.T) {
	tblMD := strings.Join([]string{
		"| 任务 ID | 角色 | 任务 | 产出 |",
		"| --- | --- | --- | --- |",
		"| `sa-746e8c8798fd` | @explore | 普查 internal/app/chat/ 的手写文件数、行数余量、单包文件数、非法跨域 import | 表格 + 文件:行 依据 |",
		"| `sa-16e2a186fcf5` | @verify | 实跑 make check-fast L1 门禁 | 逐项 PASS/FAIL + 失败原文 + 耗时 |",
	}, "\n")

	sv := &state.SessionView{
		Id: "sess-tbl-thumb",
		Messages: []*statetranscript.ChatMessage{
			{Id: 101, Seq: 1, Mine: false, Text: tblMD, Done: true},
		},
	}
	app := &state.App{
		CurrentID: "sess-tbl-thumb",
		Sessions:  []session.Summary{{ID: "sess-tbl-thumb", CWD: "/tmp/proj"}},
		Views:     map[string]*state.SessionView{"sess-tbl-thumb": sv},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-tbl-thumb"
	pal := theme.Compute(true, s.RGB(51, 156, 255), 0.5)

	var opts *uimd.Options
	var hostEl ui.Element
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Current().Root().Style(s.Background(pal.Shell))
		opts = OptionsForPane(app, nil, cp, pal, "/tmp/proj", 101, KindReply)
		hostEl = ui.Column().Style(s.Width(520), s.Padding(16)).Selectable()
		hostEl.Children(func() {
			uimd.View(tblMD, opts).Key("tbl-thumb-md")
		})
	}, 600, 420)
	tt.Frame()
	tt.Frame()

	tableKey := formatTableKey(cp.ID, "sess-tbl-thumb", 101, 0)
	rt := lookupTableRuntime(tableKey, 101, opts)
	if maxX := ui.Untrack(rt.scroll.MaxX); maxX > 1 {
		t.Fatalf("520px 宽容器下 4 列表格默认折行态不应横向溢出，实际 MaxX=%.1f", maxX)
	}

	tblRect := tableWrapRectFromHost(hostEl.Bounds())
	// 表格块会延迟挂载，表头仍应采用正文所在的深色卡片表面色。
	header := tt.Image().RGBAAt(int(tblRect.X)+14, int(tblRect.Y)+8)
	wantHeader := markdownstyle.ResolveTableSurface(pal, markdownstyle.DefaultProfile()).HeaderBg
	if colorDiffMax(header.R, header.G, header.B, wantHeader.R, wantHeader.G, wantHeader.B) > 2 {
		t.Fatalf("深色表头底色不符：实际 %v，期望 %v", header, wantHeader)
	}

	// 1. 默认折行态悬停表格与底边时，不得残留幽灵横滚滑块。
	tt.MoveTo(ui.Point{X: tblRect.X + 40, Y: tblRect.Y + tblRect.H/2})
	tt.Frame()
	tt.MoveTo(ui.Point{X: tblRect.X + 40, Y: tblRect.Y + tblRect.H - 4})
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if px := countBottomStripThumbPixels(tt.Image(), tblRect, pal.Shell); px > 0 {
		t.Fatalf("默认折行态无横向溢出时底边不得残留横向滚动条滑块，实际检测到 %d 个滑块像素", px)
	}

	// 2. 点击右上角切入单行横滚模式：底边应绘制横向滚动条滑块且支持拖拽滚动。
	scrollTip := locales.In("").MdTableScrollX()
	scrollBtn, ok := tt.Find(scrollTip)
	if !ok {
		t.Fatalf("未找到表格右上角横向滚动切换按钮 %q，texts=%q", scrollTip, tt.Texts())
	}
	tt.ClickAt(ui.Point{X: scrollBtn.X + scrollBtn.W/2, Y: scrollBtn.Y + scrollBtn.H/2})
	tt.Frame()
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if maxX := ui.Untrack(rt.scroll.MaxX); maxX <= 20 {
		t.Fatalf("切入单行横滚态后应存在横向溢出，实际 MaxX=%.1f", maxX)
	}
	scrollRect := tableWrapRectFromHost(hostEl.Bounds())
	tt.MoveTo(ui.Point{X: scrollRect.X + 40, Y: scrollRect.Y + scrollRect.H/2})
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if px := countBottomStripThumbPixels(tt.Image(), scrollRect, pal.Shell); px < 40 {
		t.Fatalf("单行横滚态悬停时表格底边应绘制横向滚动条滑块，实际像素数=%d", px)
	}

	dragStart := ui.Point{X: scrollRect.X + 36, Y: scrollRect.Y + scrollRect.H - 4}
	dragEnd := ui.Point{X: dragStart.X + 120, Y: dragStart.Y}
	tt.Press(dragStart, 0)
	tt.MoveTo(dragEnd)
	tt.Release(dragEnd)
	tt.Frame()
	if gotX := ui.Untrack(rt.scroll.X); gotX <= 20 {
		t.Fatalf("单行横滚态拖拽底部滚动条后 ScrollState.X 应正向滚动，实际 %.1f", gotX)
	}

	// 3. 再次点击右上角切回自动折行模式：ScrollState.X 归零且底边横滚滑块彻底隐藏。
	wrapTip := locales.In("").PreviewWrapTooltip()
	wrapBtn, ok := tt.Find(wrapTip)
	if !ok {
		t.Fatalf("未找到表格右上角切回自动换行按钮 %q", wrapTip)
	}
	tt.ClickAt(ui.Point{X: wrapBtn.X + wrapBtn.W/2, Y: wrapBtn.Y + wrapBtn.H/2})
	tt.Frame()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if gotX := ui.Untrack(rt.scroll.X); gotX != 0 {
		t.Fatalf("切回折行态后 ScrollState.X 应归零，实际 %.1f", gotX)
	}
	if maxX := ui.Untrack(rt.scroll.MaxX); maxX > 1 {
		t.Fatalf("切回折行态后不应横向溢出，实际 MaxX=%.1f", maxX)
	}
	wrapTblRect := tableWrapRectFromHost(hostEl.Bounds())
	tt.MoveTo(ui.Point{X: wrapTblRect.X + 40, Y: wrapTblRect.Y + wrapTblRect.H - 4})
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if px := countBottomStripThumbPixels(tt.Image(), wrapTblRect, pal.Shell); px > 0 {
		t.Fatalf("切回折行态无溢出时底边不得残留横向滚动条滑块，实际检测到 %d 个滑块像素", px)
	}

	assertCleanReactive(t, tt)
}

// TestMarkdownTableInitialWrapModeHasNoPhantomScrollbar 验证：
// 表格初始即以折行态重建（例如虚拟列表滚出再滚回）时，无论常规宽度还是窄窗宽度，
// 只要 ScrollState 无横向溢出（MaxX <= 1），底边均不得残留或闪现无法拖拽的幽灵横滚条。
func TestMarkdownTableInitialWrapModeHasNoPhantomScrollbar(t *testing.T) {
	tblMD := strings.Join([]string{
		"| Col1 | Col2 | Col3 | Col4 | Col5 |",
		"| --- | --- | --- | --- | --- |",
		"| alpha-value-111 | beta-value-222 | gamma-value-333 | delta-value-444 | epsilon-value-555 |",
	}, "\n")

	for _, tc := range []struct {
		name  string
		msgID int
		width float32
	}{
		{name: "wide-640", msgID: 201, width: 640},
		{name: "compact-560", msgID: 202, width: 560},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessionID := "sess-init-wrap-" + tc.name
			sv := &state.SessionView{
				Id: sessionID,
				Messages: []*statetranscript.ChatMessage{
					{Id: tc.msgID, Seq: 1, Mine: false, Text: tblMD, Done: true},
				},
			}
			app := &state.App{
				CurrentID: sessionID,
				Sessions:  []session.Summary{{ID: sessionID, CWD: "/tmp/proj"}},
				Views:     map[string]*state.SessionView{sessionID: sv},
			}
			cp := app.EnsurePanes().Primary
			cp.SessionID = sessionID
			tableKey := formatTableKey(cp.ID, sessionID, tc.msgID, 0)
			host := &Host{}
			host.cache.mdTableWrap = map[string]bool{tableKey: true}
			pal := theme.Compute(true, s.RGB(51, 156, 255), 0.5)

			var opts *uimd.Options
			var hostEl ui.Element
			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(pal))
				ui.Current().Root().Style(s.Background(pal.Shell))
				opts = OptionsForPane(app, host, cp, pal, "/tmp/proj", tc.msgID, KindReply)
				hostEl = ui.Column().Style(s.Width(tc.width), s.Padding(16)).Selectable()
				hostEl.Children(func() {
					uimd.View(tblMD, opts).Key("tbl-init-wrap-" + tc.name)
				})
			}, tc.width+80, 360)
			tt.Frame()
			tt.Frame()

			rt := lookupTableRuntime(tableKey, tc.msgID, opts)
			if maxX := ui.Untrack(rt.scroll.MaxX); maxX > 1 {
				t.Fatalf("%s 初始折行态不应触发横向溢出，实际 MaxX=%.1f", tc.name, maxX)
			}
			rect := tableWrapRectFromHost(hostEl.Bounds())
			tt.MoveTo(ui.Point{X: rect.X + 40, Y: rect.Y + rect.H - 4})
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			if px := countBottomStripThumbPixels(tt.Image(), rect, pal.Shell); px > 0 {
				t.Fatalf("%s 初始折行态无溢出时底边不得绘制假横滚滑块，实际像素=%d", tc.name, px)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestMarkdownTableCardStyleCopyAndShortColumnBalance(t *testing.T) {
	tblMD := strings.Join([]string{
		"| 维度 | 倾向 | 依据 |",
		"| --- | --- | --- |",
		"| 尽责性 | 高 | 验收意识、完成主义、流程化 |",
		"| 外向性 | 偏内向，至少在工作沟通里 | 低冗余、不寒暄、信息优先 |",
	}, "\n")

	sv := &state.SessionView{
		Id: "sess-tbl-card",
		Messages: []*statetranscript.ChatMessage{
			{Id: 301, Seq: 1, Mine: false, Text: tblMD, Done: true},
		},
	}
	app := &state.App{
		CurrentID: "sess-tbl-card",
		Sessions:  []session.Summary{{ID: "sess-tbl-card", CWD: "/tmp/proj"}},
		Views:     map[string]*state.SessionView{"sess-tbl-card": sv},
	}
	cp := app.EnsurePanes().Primary
	cp.SessionID = "sess-tbl-card"
	pal := theme.Compute(true, s.RGB(51, 156, 255), 0.5)

	var hostEl ui.Element
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Current().Root().Style(s.Background(pal.Shell))
		opts := OptionsForPane(app, nil, cp, pal, "/tmp/proj", 301, KindReply)
		hostEl = ui.Column().Style(s.Width(760), s.Padding(16)).Selectable()
		hostEl.Children(func() {
			uimd.View(tblMD, opts).Key("tbl-card-md")
		})
	}, 840, 360)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 1. 短列克制配比：第 1 列「维度」不应被等比撑宽到与长列接近，占比应明显收紧。
	var colHeaders []ui.AccessInfo
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleColumnHeader {
			colHeaders = append(colHeaders, acc)
		}
	}
	if len(colHeaders) != 3 {
		t.Fatalf("应存在 3 个表头列，实际 %d", len(colHeaders))
	}
	if colHeaders[0].Bounds.W >= colHeaders[2].Bounds.W*0.55 {
		t.Fatalf("短维度列应保持克制，不应吃掉过多死白：col0=%.1f col1=%.1f col2=%.1f",
			colHeaders[0].Bounds.W, colHeaders[1].Bounds.W, colHeaders[2].Bounds.W)
	}

	// 2. 数据行悬停保持静默，不叠加背景高亮色。
	rowRect, ok := tt.Find("尽责性")
	if !ok {
		t.Fatal("未找到首行数据单元格「尽责性」")
	}
	probeX := int(hostEl.Bounds().X + hostEl.Bounds().W - 40)
	probeY := int(rowRect.Y + rowRect.H/2)
	tt.MoveTo(ui.Point{X: 8, Y: 8})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	idlePx := tt.Image().RGBAAt(probeX, probeY)

	tt.MoveTo(ui.Point{X: rowRect.X + 12, Y: rowRect.Y + rowRect.H/2})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	hoverPx := tt.Image().RGBAAt(probeX, probeY)
	if colorDiffMax(idlePx.R, idlePx.G, idlePx.B, hoverPx.R, hoverPx.G, hoverPx.B) > 1 {
		t.Fatalf("数据行悬停不应改变背景色：idle=%v hover=%v", idlePx, hoverPx)
	}

	// 3. 右上角工具条支持分别复制 Markdown 原文与制表符分隔 TSV，且未溢出短表不显示多余横滚切换钮。
	if _, found := tt.Find(locales.In("").MdTableScrollX()); found {
		t.Fatal("未溢出短表不应显示多余的横向滚动切换按钮")
	}
	copyMdBtn, ok := tt.Find(locales.In("").MdTableCopyMarkdown())
	if !ok {
		t.Fatalf("未找到复制 Markdown 按钮，texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: copyMdBtn.X + copyMdBtn.W/2, Y: copyMdBtn.Y + copyMdBtn.H/2})
	tt.Frame()
	if got := tt.Clipboard(); got != tblMD {
		t.Fatalf("复制 Markdown 结果不符：\ngot =%q\nwant=%q", got, tblMD)
	}

	copyTsvBtn, ok := tt.Find(locales.In("").MdTableCopyTSV())
	if !ok {
		t.Fatalf("未找到复制表格 TSV 按钮，texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: copyTsvBtn.X + copyTsvBtn.W/2, Y: copyTsvBtn.Y + copyTsvBtn.H/2})
	tt.Frame()
	wantTSV := "维度\t倾向\t依据\n尽责性\t高\t验收意识、完成主义、流程化\n外向性\t偏内向，至少在工作沟通里\t低冗余、不寒暄、信息优先"
	if got := tt.Clipboard(); got != wantTSV {
		t.Fatalf("复制 TSV 结果不符：\ngot =%q\nwant=%q", got, wantTSV)
	}

	assertCleanReactive(t, tt)
}

func TestMarkdownTableMeasureCacheInvalidatesOnCodeSizeImageRevAndCWD(t *testing.T) {
	a := &state.App{}
	h := &Host{}
	v := newView(a, h)
	src := "| 列名 | 值 |\n| --- | --- |\n| `inline_code_sample` | 123 |\n"

	codeSizeSig := ui.NewSignal(float32(12))
	cwdSig := ui.NewSignal("/tmp/a")
	imageRevSig := ui.NewSignal(uint64(1))
	var cache *TableMeasureCache
	var widths []float32
	var seenCWD string
	var seenImgRev uint64
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	tester := ui.NewTester(func() {
		ui.DynamicOn(func() struct {
			size float32
			cwd  string
			rev  uint64
		} {
			return struct {
				size float32
				cwd  string
				rev  uint64
			}{size: codeSizeSig.Get(), cwd: cwdSig.Get(), rev: imageRevSig.Get()}
		}, func(in struct {
			size float32
			cwd  string
			rev  uint64
		}) {
			th := ReplyMarkdownTheme(a, h, p)
			th.CodeSize = in.size
			var opts uimd.Options
			opts.Theme = func() *uimd.Theme { return th }
			opts.BlockKinds = uimd.BlockKindMask(parser.Table)
			opts.Block = func(d *parser.Document, idx int) bool {
				if d.Block(idx).Kind != parser.Table {
					return false
				}
				ui.Box().Key("tbl-wrap").Style(s.Width(s.Fill))
				cache = v.measureMarkdownTableFor(cache, d, idx, th, 8, 18, in.cwd, "", in.rev, nil)
				widths = append([]float32(nil), cache.ColWidths...)
				seenCWD = cache.Cwd
				seenImgRev = cache.ImageRev
				return true
			}
			uimd.View(src, &opts).Key("tbl-view")
		})
	}, 600, 400)
	defer tester.Close()

	tester.Frame()
	if len(widths) != 2 {
		t.Fatalf("预期 2 列宽，实际 %v", widths)
	}
	wSmall := widths[0]

	// 放大代码字号后必须触发重测使首列变宽。
	codeSizeSig.Set(24)
	tester.Frame()
	if widths[0] <= wSmall {
		t.Fatalf("放大 th.CodeSize 后表格首列应重新测量变宽：before=%.1f after=%.1f", wSmall, widths[0])
	}

	// 变更 cwd 与 imageRev 必须更新缓存元数据。
	cwdSig.Set("/tmp/b")
	imageRevSig.Set(9)
	tester.Frame()
	if seenCWD != "/tmp/b" || seenImgRev != 9 {
		t.Fatalf("表格测量缓存未更新 cwd/imageRev：cwd=%q rev=%d", seenCWD, seenImgRev)
	}
}
