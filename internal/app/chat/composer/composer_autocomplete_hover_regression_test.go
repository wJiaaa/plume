// composer_autocomplete_hover_regression_test.go 回归测试输入框 / 斜杠命令与 @/$ 补全弹层的悬停跟随及键盘防抢焦。
package composer

import (
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sampleAcRowStripe(img *image.RGBA, r ui.Rect) color.RGBA {
	y := min(img.Bounds().Max.Y-1, max(img.Bounds().Min.Y, int(r.Y)+3))
	x0 := max(img.Bounds().Min.X, int(r.X)+14)
	x1 := min(img.Bounds().Max.X-1, int(r.X+r.W)-14)
	counts := map[color.RGBA]int{}
	var best color.RGBA
	bestN := 0
	for x := x0; x <= x1; x++ {
		c := img.RGBAAt(x, y)
		counts[c]++
		if counts[c] > bestN {
			bestN = counts[c]
			best = c
		}
	}
	return best
}

func acColorDiff(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}

func assertComposerReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func runAutocompleteHoverScenario(t *testing.T, kind state.ComposerTriggerKind, items []state.AcItem, labels [3]string) {
	t.Helper()
	a := &state.App{CurrentID: "s-ac-hover"}
	a.EnsurePanes()
	cp := a.Composer.Panes.Primary
	cp.SessionID = "s-ac-hover"
	a.Composer.Ac.Open = true
	a.Composer.Ac.Trigger = state.ComposerTrigger{Kind: kind, StartRune: 0, EndRune: 1}
	a.Composer.Ac.Items = items
	a.Composer.Ac.Active = 0

	v := newView(a, nil)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Justify(s.End)).Children(func() {
			ui.Box().Key("mock-composer").Style(s.Width(s.Fill), s.Height(48), s.Background(p.Float)).Ref(&a.Composer.ComposerHandle)
		})
		v.buildComposerAutocompletePopover(p)
	}, 720, 520)

	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	rowRect := func(label string) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleMenuItem, label)
		if !ok {
			t.Fatalf("找不到补全菜单项 %q，texts=%q", label, tt.Texts())
		}
		return info.Bounds
	}
	r0 := rowRect(labels[0])
	r1 := rowRect(labels[1])
	r2 := rowRect(labels[2])

	img0 := tt.Image()
	bgActiveRef := sampleAcRowStripe(img0, r0)
	bgIdleRef := sampleAcRowStripe(img0, r1)
	if acColorDiff(bgActiveRef, bgIdleRef) < 8 {
		t.Fatalf("初始第 0 行高亮色(%v)应明显区别于非高亮第 1 行(%v)", bgActiveRef, bgIdleRef)
	}

	// 1. 鼠标依次滑过第 1、2、0 行：Active 与背景色实时跟手。
	for _, tc := range []struct {
		wantIdx int
		rect    ui.Rect
		other   ui.Rect
	}{
		{1, r1, r0},
		{2, r2, r1},
		{0, r0, r2},
	} {
		tt.MoveTo(tc.rect.Center())
		tt.Frame()
		if a.Composer.Ac.Active != tc.wantIdx {
			t.Fatalf("鼠标移至第 %d 行后 Ac.Active 应为 %d，got=%d", tc.wantIdx, tc.wantIdx, a.Composer.Ac.Active)
		}
		img := tt.Image()
		if got := sampleAcRowStripe(img, tc.rect); acColorDiff(got, bgActiveRef) > 4 {
			t.Fatalf("第 %d 行悬停后背景色应为 %v，got=%v", tc.wantIdx, bgActiveRef, got)
		}
		if got := sampleAcRowStripe(img, tc.other); acColorDiff(got, bgIdleRef) > 4 {
			t.Fatalf("离开原行后背景色应为 %v，got=%v", bgIdleRef, got)
		}
	}

	// 2. 停在第 1 行后由键盘 ↓ 切到第 2 行：静止鼠标、重绘、1px 微抖均不抢焦。
	pt1 := r1.Center()
	tt.MoveTo(pt1)
	tt.Frame()
	if a.Composer.Ac.Active != 1 {
		t.Fatalf("移至第 1 行后 Ac.Active 应为 1，got=%d", a.Composer.Ac.Active)
	}
	if !HandleAutocompleteKey(a, nil, ui.KeyDown, 0) {
		t.Fatal("键盘 ↓ 应被自动补全处理")
	}
	tt.Frame()
	if a.Composer.Ac.Active != 2 {
		t.Fatalf("按 ↓ 后 Ac.Active 应为 2，got=%d", a.Composer.Ac.Active)
	}
	a.Signals.Notify(kit.DomainOverlays)
	tt.Frame()
	tt.MoveTo(ui.Point{X: pt1.X + 1, Y: pt1.Y})
	tt.Frame()
	if a.Composer.Ac.Active != 2 {
		t.Fatalf("键盘锁定期间静止/微抖鼠标不应抢焦，Active 应保持 2，got=%d", a.Composer.Ac.Active)
	}
	imgLocked := tt.Image()
	if got := sampleAcRowStripe(imgLocked, r2); acColorDiff(got, bgActiveRef) > 4 {
		t.Fatalf("键盘锁定时第 2 行应保持高亮背景 %v，got=%v", bgActiveRef, got)
	}
	if got := sampleAcRowStripe(imgLocked, r1); acColorDiff(got, bgIdleRef) > 4 {
		t.Fatalf("键盘锁定时鼠标下方第 1 行不应双亮，应为 %v，got=%v", bgIdleRef, got)
	}

	// 3. 鼠标真实移动 >= 2px 后立刻重新跟随。
	tt.MoveTo(ui.Point{X: pt1.X + 4, Y: pt1.Y})
	tt.Frame()
	if a.Composer.Ac.Active != 1 {
		t.Fatalf("鼠标真实移动 >= 2px 后应立即恢复跟随第 1 行，got=%d", a.Composer.Ac.Active)
	}

	assertComposerReactiveClean(t, tt)
}

func TestComposerSlashAutocompleteHoverFollowAndKeyboardLock(t *testing.T) {
	items := []state.AcItem{
		{Id: "clear", Kind: state.AcKindClear, GroupKey: "builtin", Group: "命令", Title: "/clear", Subtitle: "开始新对话", Icon: icons.Eraser},
		{Id: "compact", Kind: state.AcKindCommand, GroupKey: "builtin", Group: "命令", Title: "/compact", Subtitle: "压缩上下文", Icon: icons.Minimize2},
		{Id: "commit", Kind: state.AcKindCommand, GroupKey: "custom", Group: "自定义", Title: "/git:commit", Subtitle: "生成提交", Icon: icons.Terminal},
	}
	runAutocompleteHoverScenario(t, state.TriggerSlash, items, [3]string{"/clear", "/compact", "/git:commit"})
}

func TestComposerAtAndDollarAutocompleteHoverFollowAndKeyboardLock(t *testing.T) {
	t.Run("AtMention", func(t *testing.T) {
		items := []state.AcItem{
			{Id: "f0", Kind: state.AcKindFile, GroupKey: "files", Group: "文件", Title: "main.go", Subtitle: "cmd/main.go", Icon: icons.FileText},
			{Id: "f1", Kind: state.AcKindFile, GroupKey: "files", Group: "文件", Title: "popover.go", Subtitle: "internal/ui/molecules/overlay/popover.go", Icon: icons.FileText},
			{Id: "f2", Kind: state.AcKindFile, GroupKey: "files", Group: "文件", Title: "menu.go", Subtitle: "internal/ui/molecules/overlay/menu.go", Icon: icons.FileText},
		}
		runAutocompleteHoverScenario(t, state.TriggerAt, items, [3]string{"main.go", "popover.go", "menu.go"})
	})
	t.Run("DollarSkill", func(t *testing.T) {
		items := []state.AcItem{
			{Id: "s0", Kind: state.AcKindSkill, GroupKey: "skills", Group: "技能", Title: "$review", Subtitle: "代码评审", Icon: icons.Sparkles},
			{Id: "s1", Kind: state.AcKindSkill, GroupKey: "skills", Group: "技能", Title: "$perf", Subtitle: "性能剖析", Icon: icons.Sparkles},
			{Id: "s2", Kind: state.AcKindSkill, GroupKey: "skills", Group: "技能", Title: "$release", Subtitle: "发版检查", Icon: icons.Sparkles},
		}
		runAutocompleteHoverScenario(t, state.TriggerDollar, items, [3]string{"$review", "$perf", "$release"})
	})
}
