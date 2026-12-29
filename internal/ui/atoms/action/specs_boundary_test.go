// specs_boundary_test.go 覆盖 action 包全部 5 个单入口控件结构体（ButtonSpec、ChipSpec、CopySpec、CopyPillSpec、IconSpec）的静态、热更新、nil、空串与 false 边界。
package action

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func assertCleanTester(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}

func TestActionSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	btnLabel := ui.NewSignal("保存")
	btnTip := ui.NewSignal("保存修改")
	btnDis := ui.NewSignal(false)
	chipSel := ui.NewSignal(false)
	copyLabel := ui.NewSignal("复制主文本")
	copyTip := ui.NewSignal("复制提示")
	copyDoneTip := ui.NewSignal("已复制提示")
	copyText := ui.NewSignal("first-copy")
	pillLabel := ui.NewSignal("复制代码")
	pillTip := ui.NewSignal("点击复制")
	pillCopy := ui.NewSignal("复制")
	pillCopied := ui.NewSignal("已复制")
	pillPayload := ui.NewSignal("payload-1")
	iconLabel := ui.NewSignal("菜单")
	iconTip := ui.NewSignal("打开菜单")
	iconActive := ui.NewSignal(false)
	iconBadge := ui.NewSignal(0)
	iconDis := ui.NewSignal(false)
	iconExp := ui.NewSignal(false)

	var btnClicks, chipClicks, iconClicks int
	var copiedBuf, pillCopiedBuf string

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(320), s.Gap(4)).Children(func() {
			// 1. ButtonSpec: 动态热更新 + nil/空串/false 边界
			Button(ButtonSpec{
				Key:      "t3-btn-dyn",
				Label:    btnLabel.Get,
				Tooltip:  btnTip.Get,
				Disabled: btnDis.Get,
				OnClick:  func() { btnClicks++ },
			})
			Button(ButtonSpec{
				Key:     "t3-btn-nil",
				Icon:    icons.Check,
				OnClick: func() {},
			})
			// 2. ChipSpec: Selected 动态 + nil 边界
			Chip(ChipSpec{
				Key:      "t3-chip-dyn",
				Label:    func() string { return "筛选" },
				Selected: chipSel.Get,
				OnClick:  func() { chipClicks++ },
			})
			Chip(ChipSpec{Key: "t3-chip-nil", Label: func() string { return "默认芯片" }})
			// 3. CopySpec: Label/Tooltip/CopiedTooltip/Text 动态 + nil 边界
			CopyButton(CopySpec{
				Key:           "t3-copy-dyn",
				Label:         copyLabel.Get,
				Tooltip:       copyTip.Get,
				CopiedTooltip: copyDoneTip.Get,
				Text:          copyText.Get,
				OnWrite:       func(v string) { copiedBuf = v },
			})
			CopyButton(CopySpec{
				Key:     "t3-copy-nil",
				OnWrite: func(v string) { copiedBuf = v },
			})
			// 4. CopyPillSpec: 5 组动态 + nil 边界
			CopyPillButton(CopyPillSpec{
				Key:        "t3-pill-dyn",
				Label:      pillLabel.Get,
				Tooltip:    pillTip.Get,
				CopyText:   pillCopy.Get,
				CopiedText: pillCopied.Get,
				Text:       pillPayload.Get,
				OnWrite:    func(v string) { pillCopiedBuf = v },
			})
			CopyPillButton(CopyPillSpec{
				Key:     "t3-pill-nil",
				OnWrite: func(v string) { pillCopiedBuf = v },
			})
			// 5. IconSpec: 6 组动态 + nil 边界
			IconButton(IconSpec{
				Key:      "t3-icon-dyn",
				Icon:     icons.Search,
				Label:    iconLabel.Get,
				Tooltip:  iconTip.Get,
				Active:   iconActive.Get,
				Badge:    iconBadge.Get,
				Disabled: iconDis.Get,
				Expanded: iconExp.Get,
				OnClick:  func() { iconClicks++ },
			})
			IconButton(IconSpec{Key: "t3-icon-nil", Icon: icons.Search})
		})
	}, 360, 420)
	defer tt.Close()
	tt.Frame()

	// 验证初始渲染与点击
	if !tt.HasText("保存") || !tt.HasText("复制") {
		t.Fatalf("初始按钮与复制胶囊文案未命中: %v", tt.Texts())
	}
	if err := tt.Click("保存"); err != nil || btnClicks != 1 {
		t.Fatalf("点击未禁用按钮失败: err=%v clicks=%d", err, btnClicks)
	}
	if err := tt.Click("筛选"); err != nil || chipClicks != 1 {
		t.Fatalf("点击芯片失败: err=%v clicks=%d", err, chipClicks)
	}
	if err := tt.Click("复制主文本"); err != nil || copiedBuf != "first-copy" {
		t.Fatalf("CopySpec 动态文本复制异常: err=%v got=%q", err, copiedBuf)
	}
	if err := tt.Click("Copy"); err != nil || copiedBuf != "" {
		t.Fatalf("CopySpec nil Label/Text 应回退默认 Copy 并复制空串: err=%v got=%q", err, copiedBuf)
	}
	if err := tt.Click("复制代码"); err != nil || pillCopiedBuf != "payload-1" {
		t.Fatalf("CopyPillSpec 复制异常: err=%v got=%q", err, pillCopiedBuf)
	}
	tt.Frame()
	if !tt.HasText("已复制") {
		t.Fatalf("CopyPillSpec 点击后应切换 CopiedText，got=%v", tt.Texts())
	}
	if err := tt.Click("菜单"); err != nil || iconClicks != 1 {
		t.Fatalf("IconButton 初始点击失败: err=%v clicks=%d", err, iconClicks)
	}

	// 热更新全部字段：文案切换、禁用阻断、Active/Badge/Expanded/Selected 切换
	btnLabel.Set("Save")
	btnTip.Set("")
	btnDis.Set(true)
	chipSel.Set(true)
	copyLabel.Set("Copy Primary")
	copyTip.Set("Copy tip")
	copyDoneTip.Set("Copied tip")
	copyText.Set("second-copy")
	pillLabel.Set("Copy Code")
	pillTip.Set("Click to copy")
	pillCopy.Set("Copy")
	pillCopied.Set("Copied")
	pillPayload.Set("payload-2")
	iconLabel.Set("Menu")
	iconTip.Set("Open Menu")
	iconActive.Set(true)
	iconBadge.Set(3)
	iconDis.Set(true)
	iconExp.Set(true)
	tt.Frame()

	if !tt.HasText("Save") || !tt.HasText("Copied") {
		t.Fatalf("热更新后按钮/胶囊文案未同步: %v", tt.Texts())
	}
	_ = tt.Click("Save")
	if btnClicks != 1 {
		t.Fatalf("ButtonSpec Disabled 热更新为 true 后不应触发点击，clicks=%d", btnClicks)
	}
	_ = tt.Click("Menu")
	if iconClicks != 1 {
		t.Fatalf("IconSpec Disabled 热更新为 true 后不应触发点击，clicks=%d", iconClicks)
	}
	if err := tt.Click("Copy Primary"); err != nil || copiedBuf != "second-copy" {
		t.Fatalf("CopySpec Label/Text 热更新后点击或复制值异常: err=%v got=%q", err, copiedBuf)
	}
	if n, ok := tt.AccessByRole(ui.RoleButton, "Menu"); !ok || !n.Disabled {
		t.Fatalf("IconSpec 热更新后无障碍标签或禁用位未生效: ok=%v node=%+v", ok, n)
	}
	assertCleanTester(t, tt)
}

// TestIconSpecTooltipEmptySuppressesFallbackToLabel 锁定契约：
// 显式提供 IconSpec.Tooltip 且其返回空串时，表示动态抑制悬停提示（如关联菜单已展开），
// 绝不可回退展示 IconSpec.Label；仅当 Tooltip == nil 时才回退 Label。
func TestIconSpecTooltipEmptySuppressesFallbackToLabel(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	suppress := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Row().Style(s.Padding(24), s.Gap(24)).Children(func() {
			IconButton(IconSpec{
				Key:   "suppressed-tip-btn",
				Icon:  icons.MoreHorizontal,
				Label: func() string { return "会话操作" },
				Tooltip: func() string {
					if suppress.Get() {
						return ""
					}
					return "会话操作提示"
				},
				Size: 28,
			})
			IconButton(IconSpec{
				Key:   "fallback-tip-btn",
				Icon:  icons.Search,
				Label: func() string { return "仅标签回退" },
				Size:  28,
			})
		})
	}, 360, 200)
	defer tt.Close()
	tt.Frame()

	countText := func(want string) int {
		n := 0
		for _, s := range tt.Texts() {
			if s == want {
				n++
			}
		}
		return n
	}

	btnRect, ok := tt.Find("会话操作")
	if !ok {
		t.Fatalf("找不到会话操作按钮")
	}
	tt.MoveTo(ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2})
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if got := countText("会话操作"); got != 1 {
		t.Fatalf("Tooltip 显式返回空串时不应回退显示 Label Tooltip，got=%d texts=%v", got, tt.Texts())
	}

	suppress.Set(false)
	tt.MoveTo(ui.Point{X: 2, Y: 2})
	tt.Frame()
	tt.MoveTo(ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2})
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("会话操作提示") {
		t.Fatalf("Tooltip 恢复非空后应正常显示悬停提示，texts=%v", tt.Texts())
	}

	fbRect, ok := tt.Find("仅标签回退")
	if !ok {
		t.Fatalf("找不到仅标签回退按钮")
	}
	tt.MoveTo(ui.Point{X: fbRect.X + fbRect.W/2, Y: fbRect.Y + fbRect.H/2})
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if got := countText("仅标签回退"); got < 2 {
		t.Fatalf("Tooltip 为 nil 时应正常回退显示 Label Tooltip，got=%d texts=%v", got, tt.Texts())
	}
	assertCleanTester(t, tt)
}
