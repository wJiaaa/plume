package filelink_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	chatfilelink "plume/internal/app/chat/filelink"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

// 键盘导航无需悬停等待；窗口顶边的操作栏朝下出现，以免被裁掉。
func TestFileActionsKeyboardAtTopEdge(t *testing.T) {
	fired := 0
	o := &markdown.Options{FileActionBar: testFileActionBar, FileLink: func(dest, label string) (markdown.FileLink, bool) {
		return markdown.FileLink{Actions: []markdown.FileLinkAction{{Label: "打开方式", Icon: icons.ExternalLink, OnClick: func() { fired++ }}}}, true
	}}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4, 8)).Children(func() { markdown.View("[file.go](file.go)", o) })
	}, 240, 100)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 220, Y: 90})
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	btn, ok := tt.AccessNamed("打开方式")
	file, found := tt.AccessByRole(ui.RoleLink, "file.go")
	if !ok || !found || btn.Bounds.Y < file.Bounds.Y+file.Bounds.H {
		t.Fatalf("键盘到达顶边文件签后应立即在下方显示按钮：link=%+v button=%+v", file.Bounds, btn)
	}
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if fired != 1 {
		t.Fatal("应能用 Tab 进入操作栏并用回车激活按钮")
	}
	assertCleanReactive(t, tt)
}

// 从签移过间隙悬停再点击，必须只改变当前出口的底色，不能触发下面的文件签。
func TestFileActionsPointerCrossing(t *testing.T) {
	opened, fired := 0, 0
	o := &markdown.Options{FileActionBar: testFileActionBar, FileLink: func(dest, label string) (markdown.FileLink, bool) {
		return markdown.FileLink{OnClick: func() { opened++ }, Actions: []markdown.FileLinkAction{
			{Label: "外部打开", Icon: icons.ExternalLink, OnClick: func() { fired++ }},
			{Label: "显示文件", Icon: icons.CornerUpRight, OnClick: func() { t.Error("点中了相邻按钮") }},
		}}, true
	}}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(62, 20)).Children(func() { markdown.View("[example.go](example.go)", o) })
	}, 360, 180)
	tt.Frame()
	r, ok := tt.Find("example.go")
	if !ok {
		t.Fatal("未找到文件签")
	}
	tt.MoveTo(ui.Point{X: r.X + 8, Y: r.Y + r.H/2})
	tt.Advance(250 * time.Millisecond)
	b, ok := tt.AccessNamed("外部打开")
	if !ok {
		t.Fatal("悬停文件签后按钮应可见且有读屏名")
	}
	x, y := b.Bounds.X+4, b.Bounds.Y+4
	idle := tt.Image().RGBAAt(int(x), int(y))
	tt.MoveTo(ui.Point{X: x, Y: r.Y - 2})
	tt.Frame()
	tt.MoveTo(ui.Point{X: x, Y: y})
	tt.Advance(240 * time.Millisecond)
	if hover := tt.Image().RGBAAt(int(x), int(y)); idle == hover {
		t.Errorf("移到按钮内背景没有变化：%v", hover)
	}
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.Advance(150 * time.Millisecond)
	tt.Release(ui.Point{X: x, Y: y})
	tt.Frame()
	if fired != 1 || opened != 0 {
		t.Fatalf("预期只触发目标按钮一次，实际按钮 %d，文件签 %d", fired, opened)
	}
	tt.MoveTo(ui.Point{X: 345, Y: 165})
	tt.Advance(240 * time.Millisecond)
	if _, ok := tt.AccessNamed("外部打开"); ok {
		t.Fatal("离开后隐藏按钮不应拦截正文或留在无障碍树里")
	}
	assertCleanReactive(t, tt)
}

func testFileActionBar(link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32) markdown.FileActionPlacement {
	return chatfilelink.MarkdownFileActionBar(link, actions, start, lineH, false)
}

// 常规悬停文件签时：操作条在上方，路径提示在底部，且两者绝不重叠（对齐 Electron 版）。
func TestFileActionsTooltipBelowAndNonOverlapping(t *testing.T) {
	o := &markdown.Options{
		FileActionBar: testFileActionBar,
		FileLink: func(dest, label string) (markdown.FileLink, bool) {
			return markdown.FileLink{
				Label:   "README.md",
				Tooltip: "internal/ui/README.md",
				Actions: []markdown.FileLinkAction{
					{Label: "外部打开", Icon: icons.ExternalLink},
					{Label: "显示文件", Icon: icons.CornerUpRight},
				},
			}, true
		},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(70, 40)).Children(func() {
			markdown.View("([README.md](internal/ui/README.md))", o)
		})
	}, 400, 220)
	tt.Frame()
	linkInfo, ok := tt.AccessByRole(ui.RoleLink, "README.md")
	if !ok {
		t.Fatal("未找到文件签 README.md")
	}
	link := linkInfo.Bounds
	tt.MoveTo(ui.Point{X: link.X + link.W/2, Y: link.Y + link.H/2})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
	}
	btn, ok := tt.AccessNamed("外部打开")
	if !ok {
		t.Fatal("悬停后未显示操作条按钮")
	}
	tip, ok := tt.Find("internal/ui/README.md")
	if !ok {
		t.Fatalf("悬停后未显示路径提示气泡，当前文本=%q", tt.Texts())
	}
	if btn.Bounds.Y+btn.Bounds.H > link.Y {
		t.Errorf("常规位置操作条应位于链接上方：link=%+v button=%+v", link, btn.Bounds)
	}
	if tip.Y < link.Y+link.H {
		t.Errorf("常规位置路径提示应位于链接底部：link=%+v tip=%+v", link, tip)
	}
	if rectsOverlap(btn.Bounds, tip) {
		t.Errorf("操作条与路径提示发生重叠：button=%+v tip=%+v", btn.Bounds, tip)
	}
	// 鼠标移入上方操作条按钮时，按钮提示应朝远离链接的上方展开。
	tt.MoveTo(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
	}
	btnTip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("悬停操作条按钮后未显示按钮提示，当前文本=%q", tt.Texts())
	}
	if btnTip.Bounds.Y+btnTip.Bounds.H > btn.Bounds.Y {
		t.Errorf("操作条在上方时按钮提示应位于按钮上方：button=%+v btnTip=%+v", btn.Bounds, btnTip.Bounds)
	}
	assertCleanReactive(t, tt)
}

// 顶边文件签操作条翻到下方时：路径提示须避开操作条，且操作条按钮提示朝下方展开不盖住链接。
func TestFileActionsTopEdgeTooltipAndButtonTipClearance(t *testing.T) {
	o := &markdown.Options{
		FileActionBar: testFileActionBar,
		FileLink: func(dest, label string) (markdown.FileLink, bool) {
			return markdown.FileLink{
				Label:   "README.md",
				Tooltip: "internal/ui/README.md",
				Actions: []markdown.FileLinkAction{
					{Label: "外部打开", Icon: icons.ExternalLink},
					{Label: "显示文件", Icon: icons.CornerUpRight},
				},
			}, true
		},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4, 24)).Children(func() {
			markdown.View("[README.md](internal/ui/README.md)", o)
		})
	}, 400, 180)
	tt.Frame()
	tt.MoveTo(ui.Point{X: 380, Y: 160})
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	link, ok := tt.AccessByRole(ui.RoleLink, "README.md")
	if !ok {
		t.Fatal("未找到顶边文件签")
	}
	btn, ok := tt.AccessNamed("外部打开")
	if !ok {
		t.Fatal("键盘聚焦顶边文件签后未显示操作条")
	}
	tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("键盘聚焦顶边文件签后未显示路径提示，当前文本=%q", tt.Texts())
	}
	if btn.Bounds.Y < link.Bounds.Y+link.Bounds.H {
		t.Errorf("顶边文件签的操作条应翻到链接下方：link=%+v button=%+v", link.Bounds, btn.Bounds)
	}
	if rectsOverlap(btn.Bounds, tip.Bounds) {
		t.Errorf("顶边操作条与路径提示发生重叠：button=%+v tip=%+v", btn.Bounds, tip.Bounds)
	}
	// Tab 进入操作条按钮，按钮提示应位于按钮下方（远离上方链接）。
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	btnTip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("聚焦顶边操作条按钮后未显示按钮提示，当前文本=%q", tt.Texts())
	}
	if btnTip.Bounds.Y < btn.Bounds.Y+btn.Bounds.H {
		t.Errorf("操作条在下方时按钮提示应位于按钮下方：button=%+v btnTip=%+v", btn.Bounds, btnTip.Bounds)
	}
	// 按 Esc 关闭焦点按钮提示，确认提示层已卸载而非滞留为孤儿图层。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, still := tt.AccessByRole(ui.RoleTooltip, ""); still {
		t.Fatal("按 Esc 后下方操作条按钮提示未关闭")
	}
	// 指针悬停相邻下方按钮后移开，按钮提示同样应在下方展开并在离开后干净关闭。
	secondBtn, ok := tt.AccessNamed("显示文件")
	if !ok {
		t.Fatal("未找到下方操作条第二个按钮")
	}
	tt.MoveTo(ui.Point{X: secondBtn.Bounds.X + secondBtn.Bounds.W/2, Y: secondBtn.Bounds.Y + secondBtn.Bounds.H/2})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	hoverTip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("悬停下方操作条按钮后未显示按钮提示，当前文本=%q", tt.Texts())
	}
	if hoverTip.Bounds.Y < secondBtn.Bounds.Y+secondBtn.Bounds.H {
		t.Errorf("悬停下方操作条按钮时提示应位于按钮下方：button=%+v tip=%+v", secondBtn.Bounds, hoverTip.Bounds)
	}
	tt.MoveTo(ui.Point{X: 380, Y: 160})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if _, still := tt.AccessByRole(ui.RoleTooltip, ""); still {
		t.Fatal("指针移开下方操作条按钮后提示未关闭")
	}
	assertCleanReactive(t, tt)
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// wrappedFileLinkViewportWidth 从基准宽度 440 起向两侧交替探测，返回让文件签 name 恰好折成两行的视口宽度。
// 因为折行位置取决于宿主系统字体度量（CI Runner 与开发机字体不同，同一宽度下文件签可能整段挪到下一行），
// 所以不硬编码视口宽度，避免测试前提随宿主字体漂移而失效；每档都用全新 Tester 探测，互不共享渲染状态。
func wrappedFileLinkViewportWidth(t *testing.T, newTester func(w float32) *ui.Tester, name string) float32 {
	t.Helper()
	candidates := []float32{440}
	for d := float32(4); d <= 160; d += 4 {
		candidates = append(candidates, 440-d, 440+d)
	}
	for _, w := range candidates {
		tt := newTester(w)
		tt.Frame()
		link, ok := tt.AccessByRole(ui.RoleLink, name)
		tt.Close()
		if ok && link.Bounds.H >= 30 && link.Bounds.H < 50 {
			return w
		}
	}
	t.Fatalf("测试用例前提未满足：%d 档候选视口宽度下文件签 %q 均未恰好折成两行", len(candidates), name)
	return 0
}

// 跨行折断的文件签：悬停在第二行片段时，操作条应紧贴第二行上方、路径提示应贴近第二行下方，
// 悬停在第一行右端时紧贴第一行右端上下方，悬停在联合包围盒内的无关正文时不得误触发操作条。
func TestFileActionsWrappedLinkAnchorsToHoveredLine(t *testing.T) {
	fired := 0
	fileLink := func(dest, label string) (markdown.FileLink, bool) {
		if dest == "scripts/ci/check-plugin-sdk.sh" {
			return markdown.FileLink{
				Label:   "check-plugin-sdk.sh",
				Tooltip: "scripts/ci/check-plugin-sdk.sh",
				Actions: []markdown.FileLinkAction{
					{Label: "外部打开", Icon: icons.ExternalLink, OnClick: func() { fired++ }},
					{Label: "显示文件", Icon: icons.CornerUpRight},
				},
			}, true
		}
		return markdown.FileLink{}, false
	}
	md := "- 第一行说明文字占满上方空间，便于观察操作条是否错误盖住上一行\n" +
		"- 另有三道门禁：check-theme-transitions.sh（禁止裸写）、[scripts/ci/check-plugin-sdk.sh](scripts/ci/check-plugin-sdk.sh)（离线反例）"
	newTester := func(w float32) *ui.Tester {
		o := &markdown.Options{FileActionBar: testFileActionBar, FileLink: fileLink}
		return ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(40, 20)).Children(func() {
				markdown.View(md, o)
			})
		}, w, 260)
	}
	viewportW := wrappedFileLinkViewportWidth(t, newTester, "check-plugin-sdk.sh")
	tt := newTester(viewportW)
	tt.Frame()
	link, ok := tt.AccessByRole(ui.RoleLink, "check-plugin-sdk.sh")
	if !ok {
		t.Fatalf("未找到跨行文件签，texts=%q", tt.Texts())
	}
	if link.Bounds.H < 30 {
		t.Fatalf("测试用例前提未满足：链接应跨两行，实际 bounds=%+v", link.Bounds)
	}
	rowH := link.Bounds.H / 2
	line1Top := link.Bounds.Y
	line2Top := link.Bounds.Y + rowH
	line2Bottom := link.Bounds.Y + link.Bounds.H

	// 1. 悬停在联合包围盒内部但属于无关正文的位置（第一行中部），不应误触发操作条。
	tt.MoveTo(ui.Point{X: link.Bounds.X + link.Bounds.W/2, Y: line1Top + rowH/2})
	for range 4 {
		tt.Advance(100 * time.Millisecond)
	}
	if _, ok := tt.AccessNamed("外部打开"); ok {
		t.Fatal("悬停在跨行链接联合包围盒中的无关正文上不应误触发操作条")
	}

	// 2. 悬停在第二行左端片段（plugin-sdk.sh）：操作条在第二行上方，路径提示在第二行下方左端，且可直上点击。
	hoverX := link.Bounds.X + 24
	hoverY := line2Top + rowH/2
	tt.MoveTo(ui.Point{X: hoverX, Y: hoverY})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
	}
	btn, ok := tt.AccessNamed("外部打开")
	if !ok {
		t.Fatal("悬停跨行文件签第二行后未显示操作条")
	}
	tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("悬停跨行文件签第二行后未显示路径提示，texts=%q", tt.Texts())
	}
	if gap := line2Top - (btn.Bounds.Y + btn.Bounds.H); gap < 0 || gap > 12 {
		t.Errorf("跨行链接第二行的操作条应紧贴第二行上方：line2Top=%v button=%+v (gap=%v)", line2Top, btn.Bounds, gap)
	}
	if tip.Bounds.Y < line2Bottom {
		t.Errorf("路径提示应位于第二行下方：line2Bottom=%v tip=%+v", line2Bottom, tip.Bounds)
	}
	if tip.Bounds.X > hoverX+20 {
		t.Errorf("路径提示水平偏离悬停片段过远：hoverX=%v tip=%+v link=%+v", hoverX, tip.Bounds, link.Bounds)
	}
	// 直上穿过间隙点击操作条按钮，验证 bridge 紧贴第二行顶边。
	bx, by := btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2
	tt.MoveTo(ui.Point{X: bx, Y: line2Top - 2})
	tt.Frame()
	tt.MoveTo(ui.Point{X: bx, Y: by})
	tt.Frame()
	tt.Press(ui.Point{X: bx, Y: by}, 0)
	tt.Release(ui.Point{X: bx, Y: by})
	tt.Frame()
	if fired != 1 {
		t.Fatalf("跨行第二行直上点击操作条按钮失败：fired=%d", fired)
	}

	// 3. 移出等待收起后，悬停第一行右端片段：操作条在第一行右端上方，路径提示在第一行右端下方。
	tt.MoveTo(ui.Point{X: viewportW - 20, Y: 240})
	tt.Advance(300 * time.Millisecond)
	rightHoverX := link.Bounds.X + link.Bounds.W - 8
	rightHoverY := line1Top + rowH/2
	tt.MoveTo(ui.Point{X: rightHoverX, Y: rightHoverY})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
	}
	btn1, ok := tt.AccessNamed("外部打开")
	if !ok {
		t.Fatal("悬停跨行文件签第一行右端后未显示操作条")
	}
	tip1, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		t.Fatalf("悬停跨行文件签第一行右端后未显示路径提示，texts=%q", tt.Texts())
	}
	if gap := line1Top - (btn1.Bounds.Y + btn1.Bounds.H); gap < 0 || gap > 12 {
		t.Errorf("第一行右端操作条应紧贴第一行上方：line1Top=%v button=%+v (gap=%v)", line1Top, btn1.Bounds, gap)
	}
	if tip1.Bounds.Y < line2Top || tip1.Bounds.Y > line2Top+14 {
		t.Errorf("第一行右端路径提示应紧贴第一行下方：line1Bottom=%v tip=%+v", line2Top, tip1.Bounds)
	}
	if tip1.Bounds.X+tip1.Bounds.W < rightHoverX-20 {
		t.Errorf("第一行右端路径提示应靠右对齐悬停片段：rightHoverX=%v tip=%+v", rightHoverX, tip1.Bounds)
	}
	assertCleanReactive(t, tt)
}
