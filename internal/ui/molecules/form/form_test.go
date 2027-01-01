package form

import (
	"image"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestFormComponentsRenderAndInteract(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	name := ui.NewSignal("Plume")
	query := ui.NewSignal("abc")
	popQuery := ui.NewSignal("xyz")
	checked := ui.NewSignal(false)
	switchChanged := false
	seg := ui.NewSignal(0)
	segChanged := false
	iconSeg := ui.NewSignal(0)
	escaped := false

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
			Field(FieldSpec{
				Key:      "f-name",
				Label:    "项目名称",
				Required: true,
				Error:    func() string { return "名称不能为空" },
			}, func() {
				TextField(TextFieldSpec{
					InputKey:    "tf-name",
					Value:       name,
					Label:       func() string { return "项目名称" },
					Placeholder: func() string { return "输入名称" },
					Clearable:   true,
					ClearLabel:  func() string { return "清空名称" },
					Invalid:     true,
				})
			})
			SearchBox(SearchBoxSpec{
				BoxKey:      "sb-box",
				InputKey:    "sb-input",
				ClearKey:    "sb-clear",
				Query:       query,
				Label:       func() string { return "搜索文件" },
				Placeholder: func() string { return "搜索" },
				ClearLabel:  func() string { return "清空搜索" },
			})
			PopoverSearchBar(PopoverSearchSpec{
				BarKey:      "ps-bar",
				InputKey:    "ps-input",
				ClearKey:    "ps-clear",
				Query:       popQuery,
				Placeholder: func() string { return "筛选模型" },
				ClearLabel:  func() string { return "清空浮层搜索" },
				OnEscape:    func() { escaped = true },
			})
			Switch("sw-auto", "自动保存", checked, func(v bool) { switchChanged = v })
			Segmented("seg-view", seg, []string{"列表", "网格", "树形"}, false, func(int) {
				segChanged = true
			})
			SegmentedOptions("seg-diff-layout", iconSeg, []SegmentedOption{
				{Label: func() string { return "统一视图" }, Icon: icons.Rows3, IconOnly: true},
				{Label: func() string { return "分栏视图" }, Icon: icons.Columns, IconOnly: true},
			}, true)
		})
	}, 520, 460)
	tester.Frame()

	for _, want := range []string{"项目名称", "*", "名称不能为空"} {
		if !tester.HasText(want) {
			t.Fatalf("表单字段缺少预期文案 %q，实际=%q", want, tester.Texts())
		}
	}
	if err := tester.Click("清空名称"); err != nil {
		t.Fatalf("点击 TextField 清除按钮失败：%v", err)
	}
	if err := tester.Click("清空搜索"); err != nil {
		t.Fatalf("点击 SearchBox 清除按钮失败：%v", err)
	}
	if err := tester.Click("清空浮层搜索"); err != nil {
		t.Fatalf("点击 PopoverSearchBar 清除按钮失败：%v", err)
	}
	if err := tester.Click("自动保存"); err != nil {
		t.Fatalf("点击 Switch 失败：%v", err)
	}
	if err := tester.Click("网格"); err != nil {
		t.Fatalf("点击 Segmented 选项失败：%v", err)
	}
	if err := tester.Click("分栏视图"); err != nil {
		t.Fatalf("点击图标 SegmentedOptions 失败：%v", err)
	}
	tester.Frame()

	if name.Peek() != "" || query.Peek() != "" || popQuery.Peek() != "" {
		t.Fatalf("清空按钮未重置绑定值：name=%q query=%q popQuery=%q", name.Peek(), query.Peek(), popQuery.Peek())
	}
	if !checked.Peek() || !switchChanged {
		t.Fatalf("Switch 状态未切换：checked=%v onChange=%v", checked.Peek(), switchChanged)
	}
	if seg.Peek() != 1 || !segChanged {
		t.Fatalf("Segmented 状态未切换：seg=%d changed=%v", seg.Peek(), segChanged)
	}
	if iconSeg.Peek() != 1 {
		t.Fatalf("SegmentedOptions 图标分段器未切换：iconSeg=%d", iconSeg.Peek())
	}
	if escaped {
		t.Fatal("未按 Esc 时不应触发 OnEscape")
	}
	assertNoReactiveIssues(t, tester)
}

func TestSearchControlsAccessSearchAndPopoverEscape(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	sbQuery := ui.NewSignal("")
	popQuery := ui.NewSignal("hello")
	expQuery := ui.NewSignal("active")
	var changeLog []string
	clearCount := 0
	escapeCount := 0

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			SearchBox(SearchBoxSpec{
				BoxKey:      "srch-box",
				InputKey:    "srch-in",
				ClearKey:    "srch-clr",
				Query:       sbQuery,
				Label:       func() string { return "搜索代码" },
				Placeholder: func() string { return "关键词" },
			})
			PopoverSearchBar(PopoverSearchSpec{
				BarKey:      "pop-srch-bar",
				InputKey:    "pop-srch-in",
				ClearKey:    "pop-srch-clr",
				Query:       popQuery,
				Placeholder: func() string { return "筛选条目" },
				OnChange:    func(v string) { changeLog = append(changeLog, v) },
				OnClear:     func() { clearCount++ },
				OnEscape:    func() { escapeCount++ },
			})
			ExpandingSearch(ExpandingSearchSpec{
				Key:         "exp-srch",
				Query:       expQuery,
				Label:       func() string { return "展开搜索" },
				Placeholder: func() string { return "展开搜索" },
			})
		})
	}, 480, 260)
	defer tt.Close()
	tt.Frame()

	for _, name := range []string{"搜索代码", "筛选条目", "展开搜索"} {
		node, ok := tt.AccessNamed(name)
		if !ok {
			t.Fatalf("找不到搜索输入框无障碍节点 %q", name)
		}
		if !node.Search {
			t.Fatalf("搜索输入框 %q 应启用原生 .Search() 无障碍语义", name)
		}
	}

	if err := tt.Focus("筛选条目"); err != nil {
		t.Fatalf("聚焦 PopoverSearchBar 失败: %v", err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if popQuery.Peek() != "" {
		t.Fatalf("首次按 Esc 应清空查询词，got=%q", popQuery.Peek())
	}
	if len(changeLog) != 1 || changeLog[0] != "" || clearCount != 1 || escapeCount != 0 {
		t.Fatalf("首次按 Esc 回调计数异常：changes=%v clear=%d escape=%d", changeLog, clearCount, escapeCount)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if escapeCount != 1 {
		t.Fatalf("查询为空后再按 Esc 应触发 OnEscape，got=%d", escapeCount)
	}
	assertNoReactiveIssues(t, tt)
}

func TestSegmentedUnselectedMinusOneCanPickFirstOption(t *testing.T) {
	selected := ui.NewSignal(-1)
	changed := false
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			Segmented("seg-unselected", selected, []string{"关闭", "低", "中", "高"}, false, func(int) {
				changed = true
			})
		})
	}, 400, 120)

	tester.Frame()
	if selected.Peek() != -1 {
		t.Fatalf("未命中项不应被强行改写成 0，got=%d", selected.Peek())
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("点击第 0 项失败：%v", err)
	}
	tester.Frame()
	if !changed || selected.Peek() != 0 {
		t.Fatalf("无选中态(-1)点击第 0 项应成功触发变更：selected=%d changed=%v", selected.Peek(), changed)
	}
	assertNoReactiveIssues(t, tester)
}

func avgHorizontalLuma(img *image.RGBA, x0, x1, y int) float64 {
	b := img.Bounds()
	if y < b.Min.Y {
		y = b.Min.Y
	}
	if y >= b.Max.Y {
		y = b.Max.Y - 1
	}
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if x1 <= x0 {
		return 0
	}
	var sum float64
	for x := x0; x < x1; x++ {
		c := img.RGBAAt(x, y)
		sum += (float64(c.R) + float64(c.G) + float64(c.B)) / 3.0
	}
	return sum / float64(x1-x0)
}

func TestSegmentedIndicatorAlignedUnderEffectAndScale(t *testing.T) {
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	langSel := ui.NewSignal(0)
	permSel := ui.NewSignal(2)
	useEffect := ui.NewSignal(true)
	var permTrack ui.Element

	// 对齐设置页 1512pt 窗口 + 1280pt 居中弹窗（cardX=116, DialogEffectMargin.X=44 → 旧代码右偏 +72 DIP）
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
		card := ui.Column().Key("settings-card-sim").Style(
			s.Width(1280), s.Height(220), s.Background(p.Shell),
			s.Align(s.Center), s.Justify(s.Center), s.Gap(20),
		)
		var tr theme.DialogMotionTrack
		tr.Sync(time.Now(), true, true)
		ui.Effect(func() {
			if useEffect.Get() {
				card.Effect(theme.DialogScaleFadeEffect(&tr, theme.DialogEffectMargin))
			} else {
				card.Effect(nil)
			}
		})
		card.Children(func() {
			Segmented("sim-lang", langSel, []string{"跟随系统", "简体中文", "English"}, false)
			permTrack = Segmented("sim-perm", permSel, []string{"请求批准", "帮我批准", "完全访问"}, false)
		})
	}, 1512, 400)

	assertPillAligned := func(phase string) {
		t.Helper()
		img := tester.Image()
		b0, ok0 := tester.Find("跟随系统")
		b1, ok1 := tester.Find("简体中文")
		if !ok0 || !ok1 {
			t.Fatalf("%s: 未找到语言分段选项", phase)
		}
		yLang := int(b0.Y) + 2
		l0 := avgHorizontalLuma(img, int(b0.X)+8, int(b0.X+b0.W)-8, yLang)
		l1 := avgHorizontalLuma(img, int(b1.X)+8, int(b1.X+b1.W)-8, yLang)
		if l0 <= l1+10 {
			t.Fatalf("%s: 语言分段器胶囊未对齐到第 0 项（luma opt0=%.1f opt1=%.1f）", phase, l0, l1)
		}

		p1, okP1 := tester.Find("帮我批准")
		p2, okP2 := tester.Find("完全访问")
		if !okP1 || !okP2 {
			t.Fatalf("%s: 未找到权限分段选项", phase)
		}
		yPerm := int(p2.Y) + 2
		lp1 := avgHorizontalLuma(img, int(p1.X)+8, int(p1.X+p1.W)-8, yPerm)
		lp2 := avgHorizontalLuma(img, int(p2.X)+8, int(p2.X+p2.W)-8, yPerm)
		trBox := permTrack.Bounds()
		outside := avgHorizontalLuma(img, int(trBox.X+trBox.W)+6, int(trBox.X+trBox.W)+56, yPerm)
		if lp2 <= lp1+10 {
			t.Fatalf("%s: 权限分段器胶囊未对齐到第 2 项（luma opt1=%.1f opt2=%.1f）", phase, lp1, lp2)
		}
		if outside > lp1+4 {
			t.Fatalf("%s: 权限分段器胶囊越界溢出轨道右侧（outside=%.1f trackBg=%.1f）", phase, outside, lp1)
		}
	}

	// 1. 入场挂 Effect 期间（首帧离屏烘焙）
	tester.Frame()
	assertPillAligned("enter-with-effect")

	// 2. 落定卸载 Effect(nil)
	useEffect.Set(false)
	tester.Frame()
	assertPillAligned("settled-no-effect")

	// 3. 退场重新挂回 Effect
	useEffect.Set(true)
	tester.Frame()
	assertPillAligned("exit-with-effect")
	assertNoReactiveIssues(t, tester)

	// 4. 外层带 Pose Scale 时，胶囊不得因 Bounds 二次缩放而偏移
	scaleSel := ui.NewSignal(1)
	scaleTester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
		ui.Box().Style(s.Scale(0.85), s.Padding(12)).Children(func() {
			Segmented("sim-scale", scaleSel, []string{"左项", "中项", "右项"}, false)
		})
	}, 600, 180)
	scaleTester.Frame()
	sImg := scaleTester.Image()
	s0, okS0 := scaleTester.Find("左项")
	s1, okS1 := scaleTester.Find("中项")
	s2, okS2 := scaleTester.Find("右项")
	if !okS0 || !okS1 || !okS2 {
		t.Fatal("scale 场景下未找到分段选项")
	}
	yS := int(s1.Y) + 2
	ls0 := avgHorizontalLuma(sImg, int(s0.X)+6, int(s0.X+s0.W)-6, yS)
	ls1 := avgHorizontalLuma(sImg, int(s1.X)+6, int(s1.X+s1.W)-6, yS)
	ls2 := avgHorizontalLuma(sImg, int(s2.X)+6, int(s2.X+s2.W)-6, yS)
	if ls1 <= ls0+10 || ls1 <= ls2+10 {
		t.Fatalf("外层 Scale 下胶囊未对齐到中项（opt0=%.1f opt1=%.1f opt2=%.1f）", ls0, ls1, ls2)
	}
	assertNoReactiveIssues(t, scaleTester)
}

func TestSegmentedKeyboardAndCheckedState(t *testing.T) {
	sel := ui.NewSignal(0)
	var history []int

	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			Segmented("seg-kb", sel, []string{"请求批准", "帮我批准", "完全访问"}, false, func(idx int) {
				history = append(history, idx)
			}).Label("默认权限模式")
		})
	}, 420, 120)
	tester.Frame()

	if !tester.Checked("请求批准") || tester.Checked("帮我批准") {
		t.Fatal("初始选中项 Checked 状态不匹配")
	}
	// 重复点击当前已选项不触发 onChange
	if err := tester.Click("请求批准"); err != nil {
		t.Fatalf("点击已选项失败：%v", err)
	}
	if len(history) != 0 {
		t.Fatalf("点击已选项不应触发 onChange，got=%v", history)
	}
	// 键盘方向键与 Home/End 循环切换并触发 onChange
	for _, tc := range []struct {
		key   ui.Key
		want  int
		label string
	}{
		{ui.KeyRight, 1, "帮我批准"},
		{ui.KeyRight, 2, "完全访问"},
		{ui.KeyRight, 0, "请求批准"},
		{ui.KeyLeft, 2, "完全访问"},
		{ui.KeyHome, 0, "请求批准"},
		{ui.KeyEnd, 2, "完全访问"},
	} {
		tester.Key(0, tc.key)
		if sel.Peek() != tc.want || !tester.Checked(tc.label) {
			t.Fatalf("按键 %v 后状态异常：sel=%d checked(%s)=%v", tc.key, sel.Peek(), tc.label, tester.Checked(tc.label))
		}
	}
	if len(history) != 6 {
		t.Fatalf("6 次键盘切换应触发 6 次 onChange，got=%v", history)
	}
	// 程序侧改写信号同步 Checked 状态但不回环触发 onChange
	sel.Set(1)
	tester.Frame()
	if !tester.Checked("帮我批准") || len(history) != 6 {
		t.Fatalf("程序侧改写信号异常：checked=%v history=%v", tester.Checked("帮我批准"), history)
	}
	assertNoReactiveIssues(t, tester)
}

func TestFormReactiveTextFieldAndSegmentedFuncs(t *testing.T) {
	lang := ui.NewSignal("zh")
	val := ui.NewSignal("")
	sel := ui.NewSignal(0)
	runs := 0
	tester := ui.NewTester(func() {
		runs++
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			TextField(TextFieldSpec{
				BoxKey:   "tf-dyn-box",
				InputKey: "tf-dyn-in",
				Value:    val,
				Label: func() string {
					if lang.Get() == "en" {
						return "Address"
					}
					return "地址栏"
				},
				Placeholder: func() string {
					if lang.Get() == "en" {
						return "Enter URL"
					}
					return "输入网址"
				},
			})
			SegmentedOptions("seg-dyn", sel, []SegmentedOption{
				{Label: func() string {
					if lang.Get() == "en" {
						return "Unified"
					}
					return "统一视图"
				}},
				{Label: func() string {
					if lang.Get() == "en" {
						return "Split"
					}
					return "分栏视图"
				}},
			}, true)
		})
	}, 420, 160)
	tester.Frame()
	if !tester.HasText("统一视图") || !tester.HasText("分栏视图") {
		t.Fatalf("初始分段文案缺失：%q", tester.Texts())
	}
	before := runs
	lang.Set("en")
	tester.Frame()
	if runs != before {
		t.Fatalf("切换响应式文案不应重建视图：%d -> %d", before, runs)
	}
	if !tester.HasText("Unified") || !tester.HasText("Split") {
		t.Fatalf("切换后分段文案未原地更新：%q", tester.Texts())
	}
	if _, ok := tester.AccessNamed("Address"); !ok {
		t.Fatalf("切换后输入框无障碍标签未原地更新")
	}
	assertNoReactiveIssues(t, tester)
}

func TestSwitchReactiveLabelUpdatesInPlace(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	lang := ui.NewSignal("zh")
	checked := ui.NewSignal(false)
	runs := 0
	tester := ui.NewTester(func() {
		runs++
		theme.Bind(theme.StaticReader(p))
		Switch("sw-live", func() string {
			if lang.Get() == "en" {
				return "Auto save"
			}
			return "自动保存"
		}, checked, nil)
	}, 240, 80)
	defer tester.Close()
	tester.Frame()
	if _, ok := tester.AccessNamed("自动保存"); !ok {
		t.Fatal("初始开关无障碍标签应为「自动保存」")
	}
	lang.Set("en")
	tester.Frame()
	if runs != 1 {
		t.Fatalf("开关标签更新不应重建根视图：runs=%d", runs)
	}
	if _, ok := tester.AccessNamed("Auto save"); !ok {
		t.Fatal("切换后开关无障碍标签应原位更新为 Auto save")
	}
	assertNoReactiveIssues(t, tester)
}

func TestFieldNativeAccessibilityBindings(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	emailSig := ui.NewSignal("")
	errSig := ui.NewSignal("")
	errOnlySig := ui.NewSignal("")
	segSig := ui.NewSignal(0)
	var errOnlyCol, plainCol ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
			Field(FieldSpec{
				Key:      "fld-email",
				Label:    "邮箱地址",
				Required: true,
				Hint:     "用于接收账单通知",
				Error:    errSig.Get,
			}, func() {
				TextField(TextFieldSpec{
					BoxKey:   "fld-email-box",
					InputKey: "fld-email-in",
					Value:    emailSig,
				})
			})
			errOnlyCol = Field(FieldSpec{
				Key:   "fld-err-only",
				Label: "接口地址",
				Error: errOnlySig.Get,
			}, func() {
				TextField(TextFieldSpec{
					BoxKey:   "fld-err-only-box",
					InputKey: "fld-err-only-in",
					Value:    ui.NewSignal(""),
				})
			})
			plainCol = Field(FieldSpec{
				Key:   "fld-plain",
				Label: "普通字段",
			}, func() {
				TextField(TextFieldSpec{
					BoxKey:   "fld-plain-box",
					InputKey: "fld-plain-in",
					Value:    ui.NewSignal(""),
				})
			})
			Field(FieldSpec{
				Key:   "fld-proto",
				Label: "协议格式",
			}, func() {
				Segmented("fld-proto-seg", segSig, []string{"OpenAI", "Anthropic"}, false)
			})
		})
	}, 460, 420)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. 无错误时：LabelledBy 命名控件（不含星标）、DescribedBy 指向 Hint、Invalid 为 false。
	emailInfo, ok := tt.AccessByRole(ui.RoleTextField, "邮箱地址")
	if !ok {
		t.Fatalf("未通过 LabelledBy 找到邮箱输入框，access=%+v", tt.AccessAll())
	}
	if emailInfo.Invalid || len(emailInfo.ErrorMessage) != 0 {
		t.Fatalf("无错误时邮箱输入框不应为 Invalid：invalid=%v errMsg=%v", emailInfo.Invalid, emailInfo.ErrorMessage)
	}
	if !slices.Equal(emailInfo.DescribedBy, []string{"用于接收账单通知"}) || emailInfo.Description != "用于接收账单通知" {
		t.Fatalf("无错误时 DescribedBy/Description 异常：describedBy=%v desc=%q", emailInfo.DescribedBy, emailInfo.Description)
	}

	// 2. 点击标签文本聚焦关联输入框并可正常输入。
	lblRect, ok := tt.Find("邮箱地址")
	if !ok {
		t.Fatal("未找到邮箱地址标签文本")
	}
	tt.ClickAt(lblRect.Center())
	tt.Frame()
	if info, ok := tt.AccessByRole(ui.RoleTextField, "邮箱地址"); !ok || !info.Focused {
		t.Fatalf("点击 Field 标签文本应聚焦关联输入框：ok=%v focused=%v", ok, info.Focused)
	}
	tt.Type("a@example.com")
	if emailSig.Peek() != "a@example.com" {
		t.Fatalf("点击标签聚焦后输入未写入信号：got=%q", emailSig.Peek())
	}

	// 3. 出现错误时：Error 覆盖 Hint，Invalid=true，ErrorMessage 与 Description 同步更新。
	errSig.Set("邮箱格式不正确")
	tt.Frame()
	emailInfo, ok = tt.AccessByRole(ui.RoleTextField, "邮箱地址")
	if !ok {
		t.Fatal("出现错误后未找到邮箱输入框")
	}
	if !emailInfo.Invalid || !slices.Equal(emailInfo.ErrorMessage, []string{"邮箱格式不正确"}) || emailInfo.Description != "邮箱格式不正确" {
		t.Fatalf("错误态无障碍属性异常：invalid=%v errMsg=%v desc=%q", emailInfo.Invalid, emailInfo.ErrorMessage, emailInfo.Description)
	}
	if len(emailInfo.DescribedBy) != 0 || tt.HasText("用于接收账单通知") {
		t.Fatalf("错误态应覆盖 Hint：describedBy=%v texts=%q", emailInfo.DescribedBy, tt.Texts())
	}

	// 4. 错误清零后恢复有效态与 Hint。
	errSig.Set("")
	tt.Frame()
	emailInfo, _ = tt.AccessByRole(ui.RoleTextField, "邮箱地址")
	if emailInfo.Invalid || len(emailInfo.ErrorMessage) != 0 || !slices.Equal(emailInfo.DescribedBy, []string{"用于接收账单通知"}) {
		t.Fatalf("错误恢复后无障碍属性异常：invalid=%v errMsg=%v describedBy=%v", emailInfo.Invalid, emailInfo.ErrorMessage, emailInfo.DescribedBy)
	}

	// 5. 隐藏错误文案不得多占布局高度或额外 Gap。
	if dh := errOnlyCol.Bounds().H - plainCol.Bounds().H; dh < -0.5 || dh > 0.5 {
		t.Fatalf("隐藏 Error 节点不应改变字段高度：errOnly=%.1f plain=%.1f", errOnlyCol.Bounds().H, plainCol.Bounds().H)
	}

	// 6. 包裹 Segmented 时 LabelledBy 命名 RoleRadioGroup，不覆写单选项文案。
	if _, ok := tt.AccessByRole(ui.RoleRadioGroup, "协议格式"); !ok {
		t.Fatalf("Segmented 外层 RoleRadioGroup 应由 Field 标签命名，access=%+v", tt.AccessAll())
	}
	if _, ok := tt.AccessByRole(ui.RoleRadio, "OpenAI"); !ok {
		t.Fatal("Segmented 选项「OpenAI」名称不应被覆写")
	}
	assertNoReactiveIssues(t, tt)
}

func TestTextFieldNoInputMethodAndExpandingSearchEscapeBlur(t *testing.T) {
	secret := ui.NewSignal("")
	urlVal := ui.NewSignal("")
	searchQ := ui.NewSignal("hello")
	reducedSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
		})
		theme.Bind(res)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
			TextField(TextFieldSpec{
				InputKey: "tf-secret",
				Value:    secret,
				Label:    func() string { return "API 密钥" },
				Password: true,
			})
			TextField(TextFieldSpec{
				InputKey:      "tf-url",
				Value:         urlVal,
				Label:         func() string { return "服务地址" },
				NoInputMethod: true,
			})
			ExpandingSearch(ExpandingSearchSpec{
				Key:                   "es-blur",
				Query:                 searchQ,
				Label:                 func() string { return "筛选列表" },
				PreserveQueryOnEscape: true,
			})
		})
	}, 480, 320)
	defer tt.Close()
	tt.Frame()

	for _, name := range []string{"API 密钥", "服务地址"} {
		if err := tt.Focus(name); err != nil {
			t.Fatalf("聚焦 %q 失败：%v", name, err)
		}
		tt.Frame()
		active, noIME := tt.TextInputActive()
		if !active || !noIME {
			t.Fatalf("%q 聚焦后应禁用输入法组合：active=%v noInputMethod=%v", name, active, noIME)
		}
	}

	if err := tt.Focus("筛选列表"); err != nil {
		t.Fatalf("聚焦 ExpandingSearch 失败：%v", err)
	}
	tt.Frame()
	if !tt.Focused("筛选列表") {
		t.Fatal("聚焦后 ExpandingSearch 输入框应处于聚焦态")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.Focused("筛选列表") {
		t.Fatal("PreserveQueryOnEscape 按 Esc 后应经 Context.Blur() 真正失焦")
	}
	if searchQ.Peek() != "hello" {
		t.Fatalf("PreserveQueryOnEscape 按 Esc 后应保留查询词，got=%q", searchQ.Peek())
	}
	assertNoReactiveIssues(t, tt)
}
