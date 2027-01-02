package markdown

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestReadHighlightFeatheredRibbonSummaryBlockAndDragSeek(t *testing.T) {
	src := "第一句是开场介绍，用来测试往回拖拽跳转。\n\n" +
		"第二句正在朗读中，可以清楚看到左右虚化与词级焦点变化。\n\n" +
		"| 项目 | 命令 |\n| --- | --- |\n| 保存退出 | `:wq` |\n| 强制退出 | `:q!` |\n"

	anchors := []ReadAnchor{
		{ID: "seg:0", MessageSeq: 2, Sentence: "第一句是开场介绍，用来测试往回拖拽跳转。", Occurrence: 0},
		{ID: "seg:1", MessageSeq: 2, Sentence: "第二句正在朗读中，可以清楚看到左右虚化与词级焦点变化。", Occurrence: 0},
		{ID: "seg:2", MessageSeq: 2, BlockKind: "table", BlockIndex: 0, Summary: true, Badge: "正在概括表格"},
	}

	lightPal := theme.Palette{
		Shell: style.RGB(255, 255, 255), Ink: style.RGB(26, 26, 26),
		Accent: style.RGB(37, 99, 235), Warning: style.RGB(217, 119, 6), DarkMix: 0,
	}
	darkPal := theme.Palette{
		Shell: style.RGB(25, 25, 25), Ink: style.RGB(245, 245, 245),
		Accent: style.RGB(96, 165, 250), Warning: style.RGB(245, 158, 11), DarkMix: 1,
	}

	var seeked []ReadAnchor
	hub := NewReadScrubHub(func(a ReadAnchor) { seeked = append(seeked, a) })
	hlSig := ui.NewSignalFunc(ReadHighlight{}, readHighlightVisualEqual)
	var ve *ViewElement

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(style.Background(lightPal.Shell), style.Padding(20))
		opts := &Options{
			ReadHighlight: hlSig.Get,
			ReadScrub:     hub,
		}
		ve = View(src, opts)
	}, 560, 320)
	defer tt.Close()
	tt.Frame()

	// 1. 静态无朗读态基线截图（确保高亮开启后确实绘出可见色彩）。
	baseImg := tt.Image()

	// 2. 激活第二句朗读高亮（含词级焦点 + 语气能量），验证像素显著着色（蓝色通道相对无高亮增加）。
	hlSig.Set(ReadHighlight{
		Active:     true,
		MessageSeq: 2,
		Sentence:   anchors[1].Sentence,
		Focus:      "左右虚化",
		Energy:     0.85,
		Seekable:   true,
		DragTip:    "拖动可跳转到任意位置朗读",
		Anchors:    anchors,
		Colors:     theme.ResolveReadHighlightColors(lightPal, false),
	})
	tt.Frame()
	if !ve.st.readTarget.active || !ve.st.readTarget.hasFocus {
		t.Fatalf("应精确命中第二句及词级焦点，got=%+v", ve.st.readTarget)
	}
	activeImg := tt.Image()
	diffPx := 0
	for y := 0; y < baseImg.Bounds().Dy(); y++ {
		for x := 0; x < baseImg.Bounds().Dx(); x++ {
			if baseImg.RGBAAt(x, y) != activeImg.RGBAAt(x, y) {
				diffPx++
			}
		}
	}
	if diffPx < 800 {
		t.Fatalf("朗读高亮开启后应绘出清晰可见的左右羽化高光带，diffPx=%d", diffPx)
	}

	// 3. 验证直接拖拽高亮：定位第二句与第一句在窗口中的真实坐标，确认句首左侧无多余竖线装饰，再从第二句拖回第一句松手 -> OnSeek(seg:0)。
	row1 := ve.st.rowOfBlock(ve.st.root, ve.st.readTarget.blockIdx)
	if row1 == nil || !row1.textEl.Valid() {
		t.Fatal("未找到第二句渲染块")
	}
	b1 := row1.textEl.Bounds()
	gutterX := int(math.Round(float64(b1.X))) - 8
	if gutterX >= 0 {
		for y := int(b1.Y); y < int(b1.Y+b1.H); y++ {
			got := activeImg.RGBAAt(gutterX, y)
			base := baseImg.RGBAAt(gutterX, y)
			if math.Abs(float64(int(got.R)-int(base.R))) > 6 ||
				math.Abs(float64(int(got.G)-int(base.G))) > 6 ||
				math.Abs(float64(int(got.B)-int(base.B))) > 6 {
				t.Fatalf("句首左侧留白区不应出现多余竖线装饰：x=%d y=%d got=%+v base=%+v", gutterX, y, got, base)
			}
		}
	}
	idx0, _, _, ok0 := ve.st.findSentenceInDoc(anchors[0].Sentence, 0, ve.st.readSearchOptions())
	if !ok0 {
		t.Fatal("未定位到第一句块索引")
	}
	row0 := ve.st.rowOfBlock(ve.st.root, idx0)
	if row0 == nil || !row0.textEl.Valid() {
		t.Fatal("未找到第一句渲染块")
	}
	b0 := row0.textEl.Bounds()

	startPt := ui.Point{X: b1.X + 40, Y: b1.Y + b1.H/2}
	endPt := ui.Point{X: b0.X + 40, Y: b0.Y + b0.H/2}
	tt.MoveTo(startPt)
	tt.Frame()
	if tt.Cursor() != style.CursorGrab {
		t.Fatalf("悬停当前朗读高亮区光标应切为 CursorGrab，got=%v", tt.Cursor())
	}
	tt.Press(startPt, 0)
	tt.Frame()
	tt.MoveTo(endPt)
	tt.Frame()
	if !hub.isDragging() || !hub.hasPrev || hub.preview.ID != "seg:0" {
		t.Fatalf("拖拽至第一句时应实时吸附预览 seg:0，dragging=%v hasPrev=%v preview=%+v", hub.isDragging(), hub.hasPrev, hub.preview)
	}
	tt.Release(endPt)
	tt.Frame()
	if len(seeked) != 1 || seeked[0].ID != "seg:0" {
		t.Fatalf("松手后应触发精准跳转 OnSeek(seg:0)，got=%+v", seeked)
	}

	// 4. 切换至特殊总结块（表格）深色主题高亮，验证命中表格块并支持从表格特殊块直接拖回第一句。
	hlSig.Set(ReadHighlight{
		Active:     true,
		MessageSeq: 2,
		BlockKind:  "table",
		BlockIndex: 0,
		BlockBadge: "正在概括表格",
		Summary:    true,
		Energy:     0.65,
		Seekable:   true,
		DragTip:    "拖动可跳转到任意位置朗读",
		Anchors:    anchors,
		Colors:     theme.ResolveReadHighlightColors(darkPal, false),
	})
	tt.Frame()
	if !ve.st.readTarget.active || !ve.st.readTarget.isBlockOnly || !ve.st.readTarget.summary {
		t.Fatalf("应精确命中第 0 个表格特殊总结块，got=%+v", ve.st.readTarget)
	}
	tblRow := ve.st.rowOfBlock(ve.st.root, ve.st.readTarget.blockIdx)
	if tblRow == nil || !tblRow.el.Valid() {
		t.Fatal("未找到表格渲染块")
	}
	tb := tblRow.el.Bounds()
	tblStart := ui.Point{X: tb.X + tb.W/2, Y: tb.Y + tb.H/2}
	tt.MoveTo(tblStart)
	tt.Frame()
	if tt.Cursor() != style.CursorGrab {
		t.Fatalf("悬停表格特殊高亮块光标应切为 CursorGrab，got=%v", tt.Cursor())
	}
	tt.Press(tblStart, 0)
	tt.Frame()
	tt.MoveTo(endPt)
	tt.Frame()
	if !hub.isDragging() || !hub.hasPrev || hub.preview.ID != "seg:0" {
		t.Fatalf("从表格特殊块拖回第一句时应实时吸附预览 seg:0，dragging=%v hasPrev=%v preview=%+v", hub.isDragging(), hub.hasPrev, hub.preview)
	}
	tt.Release(endPt)
	tt.Frame()
	if len(seeked) != 2 || seeked[1].ID != "seg:0" {
		t.Fatalf("从表格特殊块拖回第一句松手后应触发 OnSeek(seg:0)，got=%+v", seeked)
	}
	// 松手后在插件推送确认高亮前，Hub 应乐观锁定目标位置避免弹回旧表格闪烁。
	if !hub.isHoldingPreview() || !ve.st.readTarget.active || ve.st.readTarget.isBlockOnly || ve.st.readTarget.blockIdx != idx0 {
		t.Fatalf("松手后应乐观锁定在第一句避免回弹闪烁：holding=%v target=%+v wantBlock=%d", hub.isHoldingPreview(), ve.st.readTarget, idx0)
	}
	// 验证短行垂直拖动直觉：水平在右侧空白、纵向落在第一行时优先吸中该行而非下方更宽行。
	sameRowRight := rectPointDistance(ui.Rect{X: 20, Y: 40, W: 110, H: 24}, ui.Point{X: 480, Y: 52})
	lowerWideRow := rectPointDistance(ui.Rect{X: 20, Y: 72, W: 520, H: 24}, ui.Point{X: 480, Y: 52})
	if sameRowRight >= lowerWideRow {
		t.Fatalf("同一水平行右侧空白应优先吸中该行：sameRowRight=%.2f lowerWideRow=%.2f", sameRowRight, lowerWideRow)
	}
	// 验证图表（mermaid/ui图）、交互卡（ui卡）与普通代码块的精准独立分类与索引隔离。
	if got := classifySpecialCodeBlock("mermaid", "flowchart LR\nA-->B"); got != "chart" {
		t.Fatalf("mermaid 应归类为 chart，got=%q", got)
	}
	if got := classifySpecialCodeBlock("ui", "type: chart\nseries: [1,2,3]"); got != "chart" {
		t.Fatalf("含图表元素的 ui 块应归类为 chart，got=%q", got)
	}
	if got := classifySpecialCodeBlock("ui", "title: 快速表单\ninputs: []"); got != "card" {
		t.Fatalf("非图表交互 ui 块应归类为 card，got=%q", got)
	}
	if got := classifySpecialCodeBlock("go", "fmt.Println(\"chart\")"); got != "code" {
		t.Fatalf("普通 Go 代码块即使正文含 chart 字样也应归类为 code，got=%q", got)
	}

	// 5. 减动效 + 暂停/关闭后必须稳态停钟 0fps。
	tt.SetReduceMotion(true)
	hlSig.Set(ReadHighlight{})
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() || tt.Animating() {
		t.Fatalf("关闭朗读高亮后必须停钟 0fps：requested=%v animating=%v", tt.FrameRequested(), tt.Animating())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("检测到未追踪信号读取: %v", u)
	}
}

func TestReadHighlightFileLinkIconOffsetAndListAlignment(t *testing.T) {
	// 复现真实复杂列表项：含 CodeLink+FileLink 折叠短名 + 前置文件图标(\uFFFC\u2060) + 行内 URL，验证词焦点精确对齐无越界偏移。
	src := "- **代码位置**：`frontend/src/components/MatchList.vue`（级联组件）、`style/dialog.scss`（样式）；后端不用动。\n" +
		"- **验证入口**：本机 `http://127.0.0.1:19151/app/v2/index.html#/`，点击列表测试。\n"

	lightPal := theme.Palette{
		Shell: style.RGB(255, 255, 255), Ink: style.RGB(26, 26, 26),
		Accent: style.RGB(37, 99, 235), Warning: style.RGB(217, 119, 6), DarkMix: 0,
	}
	hlSig := ui.NewSignalFunc(ReadHighlight{}, readHighlightVisualEqual)
	var ve *ViewElement

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(style.Background(lightPal.Shell), style.Padding(20))
		opts := &Options{
			CodeLink: func(code string) (string, bool) {
				if code == "frontend/src/components/MatchList.vue" || code == "style/dialog.scss" {
					return "file:///" + code, true
				}
				return "", false
			},
			FileLink: func(dest, _ string) (FileLink, bool) {
				switch dest {
				case "file:///frontend/src/components/MatchList.vue":
					return FileLink{Label: "MatchList.vue"}, true
				case "file:///style/dialog.scss":
					return FileLink{Label: "dialog.scss"}, true
				}
				return FileLink{}, false
			},
			LinkIcon: func(_ string, _ float32) (InlineObject, bool) {
				return InlineObject{Width: 16, Height: 12}, true
			},
			ReadHighlight: hlSig.Get,
		}
		ve = View(src, opts)
	}, 680, 260)
	defer tt.Close()
	tt.Frame()

	// 1. 聚焦 MatchList.vue（即便传长路径也应折叠匹配到短文件签，且焦点精确仅框住 \uFFFC\u2060MatchList.vue 而非横跨到 dialog.scss）
	hlSig.Set(ReadHighlight{
		Active:   true,
		Sentence: "代码位置：MatchList.vue（级联组件）、dialog.scss（样式）；后端不用动。",
		Focus:    "MatchList.vue",
		Energy:   0.65,
		Seekable: true,
		Colors:   theme.ResolveReadHighlightColors(lightPal, false),
	})
	tt.Frame()
	if !ve.st.readTarget.active || !ve.st.readTarget.hasFocus {
		t.Fatalf("含文件签图标的列表项应精确命中句子与焦点词，got=%+v", ve.st.readTarget)
	}
	vis := ve.st.visibleBlockText(ve.st.readTarget.blockIdx, ve.st.readSearchOptions())
	runes := []rune(vis)
	focusGot := string(runes[ve.st.readTarget.focusStart:ve.st.readTarget.focusEnd])
	if focusGot != "\uFFFC\u2060MatchList.vue" {
		t.Fatalf("词焦点必须精确包住前置图标与 MatchList.vue，绝不漂移跨词：got=%q vis=%q", focusGot, vis)
	}

	// 1b. 静息无动画态核验：越过 1 个和 2 个带前置图标的文件签后，焦点像素位置必须与真实渲染字形 1:1 对齐（零累计右偏）！
	tt.SetReduceMotion(true)
	row := ve.st.findBlockRow(ve.st.readTarget.blockIdx)
	if row == nil || !row.textEl.Valid() {
		t.Fatal("未找到列表项文本节点")
	}
	tb := row.textEl.Bounds()
	lay := ve.st.layoutForReadPara(row, nil, tb.W)
	if lay == nil {
		t.Fatal("layoutForReadPara 返回 nil")
	}
	for _, tc := range []struct {
		focus    string
		wantText string
	}{
		{"MatchList.vue", "\uFFFC\u2060MatchList.vue"},
		{"级联组件", "级联组件"},
		{"dialog.scss", "\uFFFC\u2060dialog.scss"},
		{"样式", "样式"},
	} {
		hlSig.Set(ReadHighlight{
			Active:   true,
			Sentence: "代码位置：MatchList.vue（级联组件）、dialog.scss（样式）；后端不用动。",
			Focus:    tc.focus,
			Energy:   0.65,
			Seekable: true,
			Colors:   theme.ResolveReadHighlightColors(lightPal, false),
		})
		tt.Frame()
		if !ve.st.readTarget.hasFocus {
			t.Fatalf("未命中词焦点 %q", tc.focus)
		}
		got := string(runes[ve.st.readTarget.focusStart:ve.st.readTarget.focusEnd])
		if got != tc.wantText {
			t.Fatalf("词 %q 匹配文本不符: got=%q want=%q", tc.focus, got, tc.wantText)
		}
		sels := lay.Selection(ve.st.readTarget.focusStart, ve.st.readTarget.focusEnd)
		if len(sels) == 0 {
			t.Fatalf("词 %q Selection 为空", tc.focus)
		}
		// 对比真实屏幕 dialog.scss 链接蓝色像素右缘与 lay.Selection 右缘，确保越过首个带图标文件签后零累计偏移。
		if tc.focus == "dialog.scss" {
			hlSig.Set(ReadHighlight{})
			tt.Frame()
			plainImg := tt.Image()
			var linkMaxX = -1
			for y := int(tb.Y); y < int(tb.Y+tb.H); y++ {
				for x := int(tb.X + 180); x < plainImg.Bounds().Dx(); x++ {
					c := plainImg.RGBAAt(x, y)
					if int(c.B)-int(c.R) > 40 && x > linkMaxX {
						linkMaxX = x
					}
				}
			}
			if linkMaxX <= 0 || math.Abs(float64(tb.X+sels[0].X+sels[0].W)-float64(linkMaxX)) > 12 {
				t.Fatalf("越过第一个文件签后 dialog.scss 排版严重漂移！真实屏幕右缘=%d, lay.Selection右缘=%.1f",
					linkMaxX, tb.X+sels[0].X+sels[0].W)
			}
		}
	}

	// 2. 聚焦第二条含 URL 的列表项，验证 URL 保留后 100% 精准命中。
	hlSig.Set(ReadHighlight{
		Active:   true,
		Sentence: "验证入口：本机 http://127.0.0.1:19151/app/v2/index.html#/，点击列表测试。",
		Focus:    "http://127.0.0.1:19151/app/v2/index.html#/",
		Energy:   0.65,
		Seekable: true,
		Colors:   theme.ResolveReadHighlightColors(lightPal, false),
	})
	tt.Frame()
	if !ve.st.readTarget.active || !ve.st.readTarget.hasFocus {
		t.Fatalf("含行内 URL 的列表项应精确命中句子与 URL 焦点，got=%+v", ve.st.readTarget)
	}
}
