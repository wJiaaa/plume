package chat

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/design"
)

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestWelcomeComposerCenteringInChatPane(t *testing.T) {
	var state State
	palette := design.PlumePalette(false, design.AccentPresets[0].Color, 0.6)
	errorText := ""

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c.Key("welcome-test-root")).Fill().Children(func() {
			state.BuildPane(c, palette, PaneProps{
				HasModel:  true,
				CanSend:   true,
				ErrorText: errorText,
			})
		})
	}, 986, 718)

	check := func(paneW, paneH int, requireStrictVCenter bool, label string) {
		t.Helper()
		tester.SetSize(paneW, paneH)
		tester.Advance(3 * time.Second)
		tester.Frame()

		logoRect, ok := tester.Find("Plume 标志")
		if !ok {
			t.Fatalf("%s 找不到 Plume 标志", label)
		}
		greetingRect, ok := tester.Find(Greeting(tester.Now()))
		if !ok {
			t.Fatalf("%s 找不到问候语", label)
		}
		inputRect, ok := tester.Find("消息")
		if !ok {
			t.Fatalf("%s 找不到消息输入框", label)
		}
		sendRect, ok := tester.Find("发送")
		if !ok {
			t.Fatalf("%s 找不到发送按钮", label)
		}

		composerTop := inputRect.Y - 1
		composerBottom := sendRect.Y + sendRect.H + 10 + 1
		composerCenterX := inputRect.X + inputRect.W/2
		composerCenterY := (composerTop + composerBottom) / 2
		paneCenterX := float32(paneW) / 2
		paneCenterY := float32(paneH) / 2

		if diff := absFloat32(composerCenterX - paneCenterX); diff > 2 {
			t.Fatalf("%s 输入框水平居中偏差 %.2fpx > 2px", label, diff)
		}
		if requireStrictVCenter {
			if diff := absFloat32(composerCenterY - paneCenterY); diff > 2 {
				t.Fatalf("%s 输入框垂直居中偏差 %.2fpx > 2px（paneCenterY=%.1f composerCenterY=%.1f）",
					label, diff, paneCenterY, composerCenterY)
			}
		}
		if logoRect.Y < 0 {
			t.Fatalf("%s Logo 超出顶边：logoY=%.1f", label, logoRect.Y)
		}
		if composerBottom > float32(paneH) {
			t.Fatalf("%s 输入框超出底边：composerBottom=%.1f paneH=%d", label, composerBottom, paneH)
		}
		if gap := greetingRect.Y - (logoRect.Y + logoRect.H); gap < 15 || gap > 17 {
			t.Fatalf("%s Logo 与问候语间距应为 16px，实际 %.1f", label, gap)
		}
		if gap := composerTop - (greetingRect.Y + greetingRect.H); gap < 31 || gap > 33 {
			t.Fatalf("%s 问候语与输入框间距应为 32px，实际 %.1f", label, gap)
		}
	}

	check(986, 718, true, "标准画布 986x718")
	check(1186, 918, true, "高画布 1186x918")
	check(506, 458, true, "最小画布 506x458")

	// 多行撑高至 8 行上限：标准画布仍严格居中，最小画布（含错误条）仍不越界。
	state.Input = "L1\nL2\nL3\nL4\nL5\nL6\nL7\nL8"
	check(986, 718, true, "标准画布 986x718 8行输入")
	check(506, 458, false, "最小画布 506x458 8行输入")

	errorText = "连接网关失败"
	check(506, 458, false, "最小画布 506x458 8行输入+错误条")
	errRect, ok := tester.Find(errorText)
	if !ok {
		t.Fatal("找不到错误提示文案")
	}
	logoAfterErr, ok := tester.Find("Plume 标志")
	if !ok {
		t.Fatal("带错误条时找不到 Plume 标志")
	}
	if logoAfterErr.Y < errRect.Y+errRect.H {
		t.Fatalf("带错误条时 Logo 不应与错误条重叠：logoY=%.1f errBottom=%.1f", logoAfterErr.Y, errRect.Y+errRect.H)
	}
}
