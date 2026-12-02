package action

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/icons"
	"plume/internal/ui/theme"
)

func TestActionComponentsLightDarkAndInteractions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, ui.Hex("#339cff"), 0.5)
		iconClicks := 0
		disabledClicks := 0
		primaryClicks := 0
		chipSelected := false
		written := ""
		copiedNow := false

		tester := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(p.Shell)
			ui.Column(c).Padding(16).Gap(10).Children(func() {
				IconButton(c, p, IconSpec{
					Key:      "ic-ok",
					Icon:     icons.Settings,
					Label:    "设置图标",
					Tone:     IconToneMuted,
					Emphasis: true,
					Badge:    3,
					OnClick:  func() { iconClicks++ },
				})
				IconButton(c, p, IconSpec{
					Key:      "ic-dis",
					Icon:     icons.Trash2,
					Label:    "禁用图标",
					Disabled: true,
					OnClick:  func() { disabledClicks++ },
				})
				Button(c, p, ButtonSpec{
					Key:     "btn-primary",
					Label:   "保存改动",
					Icon:    icons.Check,
					Tone:    TonePrimary,
					Size:    SizeMD,
					OnClick: func() { primaryClicks++ },
				})
				_, copiedNow = CopyButton(c, p, CopySpec{
					Key:     "btn-copy",
					Label:   "复制文本",
					Text:    "hello plume",
					OnWrite: func(text string) { written = text },
				})
				Chip(c, p, ChipSpec{
					Key:      "chip-a",
					Label:    "Tokyo Night",
					Selected: chipSelected,
					Accent:   true,
					OnClick:  func() { chipSelected = !chipSelected },
				})
			})
		}, 480, 320)
		tester.SetDark(dark)
		tester.Frame()

		if err := tester.Click("设置图标"); err != nil {
			t.Fatalf("dark=%v 点击 IconButton 失败：%v", dark, err)
		}
		_ = tester.Click("禁用图标")
		if err := tester.Click("保存改动"); err != nil {
			t.Fatalf("dark=%v 点击 ActionButton 失败：%v", dark, err)
		}
		if err := tester.Click("复制文本"); err != nil {
			t.Fatalf("dark=%v 点击 CopyButton 失败：%v", dark, err)
		}
		if err := tester.Click("Tokyo Night"); err != nil {
			t.Fatalf("dark=%v 点击 Chip 失败：%v", dark, err)
		}
		tester.Frame()

		if iconClicks != 1 || primaryClicks != 1 || disabledClicks != 0 {
			t.Fatalf("dark=%v 按钮计数异常：icon=%d primary=%d disabled=%d", dark, iconClicks, primaryClicks, disabledClicks)
		}
		if written != "hello plume" || !copiedNow {
			t.Fatalf("dark=%v 复制按钮状态异常：written=%q copied=%v", dark, written, copiedNow)
		}
		if !chipSelected {
			t.Fatalf("dark=%v Chip 选中态未切换", dark)
		}

		// 超过 CopyFeedbackDuration 后应自动退出已复制对勾态。
		tester.Advance(CopyFeedbackDuration + 50*time.Millisecond)
		tester.Frame()
		if copiedNow {
			t.Fatalf("dark=%v 复制反馈超时后未恢复默认态", dark)
		}
	}
}
