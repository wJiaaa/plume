package form

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestNumberDraftValidationAndCommit(t *testing.T) {
	intBounds := NumberBounds{Min: 11, Max: 20, Step: 1}
	for _, legal := range []string{"", "1", "11", "16", "2", "20"} {
		if !IsLegalNumberDraft(legal, intBounds) {
			t.Errorf("整数边界 [11,20] 下草稿 %q 应允许保留", legal)
		}
	}
	for _, illegal := range []string{"3", "21", "01", "1.5", "-1", "1e2", "12a"} {
		if IsLegalNumberDraft(illegal, intBounds) {
			t.Errorf("整数边界 [11,20] 下草稿 %q 应被拦截", illegal)
		}
	}

	floatBounds := NumberBounds{Min: 1, Max: 3, Step: 0.05}
	for _, legal := range []string{"", "1", "1.", "1.4", "1.45", "2.05", "3"} {
		if !IsLegalNumberDraft(legal, floatBounds) {
			t.Errorf("小数边界 [1,3] step=0.05 下草稿 %q 应允许保留", legal)
		}
	}
	for _, illegal := range []string{"1.456", "3.1", "4", "1..2"} {
		if IsLegalNumberDraft(illegal, floatBounds) {
			t.Errorf("小数边界 [1,3] step=0.05 下草稿 %q 应被拦截", illegal)
		}
	}

	if got, ok := CommitNumberDraft("1.63", floatBounds); !ok || got != 1.63 {
		t.Fatalf("CommitNumberDraft(1.63) = %v, %v; want 1.63, true", got, ok)
	}
	if got, ok := CommitNumberDraft("99", intBounds); !ok || got != 20 {
		t.Fatalf("CommitNumberDraft(99) = %v, %v; want 20, true", got, ok)
	}
	if _, ok := CommitNumberDraft("", intBounds); ok {
		t.Fatal("空草稿不应提交有效数值")
	}
	if got := StepNumber(1.6, 0.05, floatBounds); got != 1.65 {
		t.Fatalf("StepNumber(1.6, +0.05) = %v; want 1.65", got)
	}
	if got := StepNumber(20, 1, intBounds); got != 20 {
		t.Fatalf("StepNumber 上界钳制失败：got=%v", got)
	}
}

func TestCanonicalHexAndContrastingInk(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"#339cff", "#339CFF", true},
		{"abc", "#AABBCC", true},
		{" #0f8 ", "#00FF88", true},
		{"#12345", "", false},
		{"#GGGGGG", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := theme.CanonicalHex(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("theme.CanonicalHex(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if ink := theme.ContrastingHexInk("#FFFFFF"); ink != s.Hex("#1a1c1f") {
		t.Fatalf("浅色底应配深字，实际=%+v", ink)
	}
	if ink := theme.ContrastingHexInk("#191919"); ink != s.Hex("#ffffff") {
		t.Fatalf("深色底应配白字，实际=%+v", ink)
	}
}

func TestNumberFieldAndColorFieldInteract(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.6)
	fontSize := ui.NewSignal(float64(14))
	lastSize := float64(14)
	accent := ui.NewSignal("#339CFF")
	lastAccent := "#339CFF"
	picked := false

	sizeLabel := ui.NewSignal("UI 字号")
	accentLabel := ui.NewSignal("强调色")

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			NumberField(NumberFieldSpec{
				Key:   "nf-size",
				Label: sizeLabel.Get,
				Value: fontSize,
				Min:   11,
				Max:   20,
				Step:  1,
				Unit:  "px",
				OnChange: func(v float64) {
					lastSize = v
				},
			})
			ColorField(ColorFieldSpec{
				Key:   "cf-accent",
				Label: accentLabel.Get,
				Value: accent,
				OnChange: func(hex string) {
					lastAccent = hex
				},
				OnPickClick: func() {
					picked = true
				},
			})
		})
	}, 420, 220)
	tester.Frame()

	if err := tester.Click("UI 字号 +"); err != nil {
		t.Fatalf("点击步进加按钮失败：%v", err)
	}
	tester.Frame()
	if fontSize.Peek() != 15 || lastSize != 15 {
		t.Fatalf("步进加后字号应为 15，实际 sig=%v cb=%v", fontSize.Peek(), lastSize)
	}

	if err := tester.Click("UI 字号 -"); err != nil {
		t.Fatalf("点击步进减按钮失败：%v", err)
	}
	tester.Frame()
	if fontSize.Peek() != 14 || lastSize != 14 {
		t.Fatalf("步进减后字号应为 14，实际 sig=%v cb=%v", fontSize.Peek(), lastSize)
	}

	swatchNode, ok := tester.AccessNamed("强调色 color")
	if !ok {
		t.Fatalf("找不到 ColorField 色块触发器无障碍节点")
	}
	// 悬停色块时 ToneBare 不应以灰底覆盖真实预览颜色 #339CFF。
	tester.MoveTo(swatchNode.Bounds.Center())
	tester.Frame()
	swatchPx := tester.Image().RGBAAt(int(swatchNode.Bounds.X+swatchNode.Bounds.W/2), int(swatchNode.Bounds.Y+swatchNode.Bounds.H/2))
	if int(swatchPx.B)-int(swatchPx.R) < 120 {
		t.Fatalf("ColorField 色块悬停时应保持 #339CFF 蓝色原色，got=%+v", swatchPx)
	}

	if err := tester.Click("强调色 color"); err != nil {
		t.Fatalf("点击 ColorField 色块触发器失败：%v", err)
	}
	tester.Frame()
	if !picked || lastAccent != "#339CFF" {
		t.Fatalf("点击色块后应触发 OnPickClick：picked=%v accent=%q", picked, lastAccent)
	}

	// 验证动态标签切换时，输入框、步进按钮与色块触发器无障碍名均原地更新、不残留旧文案。
	sizeLabel.Set("UI font size")
	accentLabel.Set("Accent")
	tester.Frame()
	if _, ok := tester.AccessNamed("UI font size +"); !ok {
		t.Fatalf("动态切换标签后步进加按钮未更新：access=%v", tester.Texts())
	}
	if _, ok := tester.AccessNamed("Accent color"); !ok {
		t.Fatalf("动态切换标签后色块触发器未更新：access=%v", tester.Texts())
	}
	if tester.HasText("UI 字号") || tester.HasText("强调色") {
		t.Fatalf("动态切换标签后不应残留旧中文标签：texts=%v", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}
