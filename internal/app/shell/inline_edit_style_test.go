// inline_edit_style_test.go 提供主对话原地编辑框与底部输入框同框的浅/深色无头截图导出。
package shell

import (
	"image"
	"image/color"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/core/llm"
	uicomposer "plume/internal/ui/engines/richinput/composer"
)

func openInlineEditStyleScene(t *testing.T, themeMode string) *harness {
	t.Helper()
	h := newHarness(t)
	h.app.Prefs.SetTheme(themeMode)
	if themeMode == "dark" {
		h.replaceTester(func() *ui.Tester {
			return ui.NewTesterWith(func() {
				h.viewRuns++
				h.ctx = ui.Current()
				h.app.view()
			}, 1240, 760, ui.TesterOptions{Dark: true})
		})
	}
	h.tester.SetLocale("zh-Hans")
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	chatmodelmenu.ChooseModel(&h.app.App, &h.app.chat.modelmenu, 0)
	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, "编辑框样式对照", []llm.Message{
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "帮我把编辑框改成底部输入框的样式"}},
			Timestamp: now - 20_000,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "好的，这就把卡片、内边距和按钮统一起来。"}},
			StopReason: llm.StopDone,
			Timestamp:  now - 10_000,
		},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("加载会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	h.settle()
	v := h.app.CurrentView()
	sessionops.BeginInlineEditFor(&h.app.App, "", v.Messages[0])
	h.notifyAll()
	h.tester.Frame()
	h.settle()
	return h
}

// TestInlineEditStyleShots 在设置 PLUME_DUMP_EDIT_STYLE_SHOTS 时输出编辑框与底部输入框同框截图。
func TestInlineEditStyleShots(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_EDIT_STYLE_SHOTS"))
	if outDir == "" {
		t.Skip("未设置 PLUME_DUMP_EDIT_STYLE_SHOTS")
	}
	phase := strings.TrimSpace(os.Getenv("PLUME_DUMP_EDIT_STYLE_PHASE"))
	if phase == "" {
		phase = "after"
	}

	light := openInlineEditStyleScene(t, "light")
	saveTesterPNG(t, outDir, phase+"-light.png", light.tester)

	if phase == "after" {
		light.tester.Key(ui.Cmd, ui.KeyA)
		light.tester.Key(0, ui.KeyBackspace)
		light.settle()
		saveTesterPNG(t, outDir, phase+"-empty-light.png", light.tester)
	}

	dark := openInlineEditStyleScene(t, "dark")
	saveTesterPNG(t, outDir, phase+"-dark.png", dark.tester)
}

func findAccessByRoleName(tt *ui.Tester, role ui.AccessRole, name string) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == role && info.Name == name {
			out = append(out, info)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bounds.Y < out[j].Bounds.Y })
	return out
}

func editStyleColorDiff(a, b color.RGBA) int {
	return editStyleAbsInt(int(a.R)-int(b.R)) + editStyleAbsInt(int(a.G)-int(b.G)) + editStyleAbsInt(int(a.B)-int(b.B))
}

func editStyleAbsInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

type cardVisualMetrics struct {
	topBorderY    int
	bottomBorderY int
	borderWidth   int
	borderColor   color.RGBA
	leftBorderX   int
	rightBorderX  int
	bgColor       color.RGBA
	cornerOffset  []int
}

func measureCardVisual(t *testing.T, img *image.RGBA, probeX, insideY int) cardVisualMetrics {
	t.Helper()
	bg := img.RGBAAt(probeX, insideY)
	// 从卡片内部向上扫描，找到第一行明显不同于卡片底色的描边像素，再统计连续描边厚度。
	topBorderY := -1
	for y := insideY; y >= max(0, insideY-80); y-- {
		c := img.RGBAAt(probeX, y)
		if editStyleColorDiff(c, bg) > 20 {
			topBorderY = y
			break
		}
	}
	if topBorderY < 0 {
		t.Fatalf("未找到卡片上边框：probeX=%d insideY=%d bg=%v", probeX, insideY, bg)
	}
	// 从卡片内部向下扫描，找到第一行明显不同于卡片底色的底边框像素。
	bottomBorderY := -1
	for y := insideY; y < min(img.Bounds().Dy(), insideY+80); y++ {
		if editStyleColorDiff(img.RGBAAt(probeX, y), bg) > 20 {
			bottomBorderY = y
			break
		}
	}
	if bottomBorderY < 0 {
		t.Fatalf("未找到卡片下边框：probeX=%d insideY=%d bg=%v", probeX, insideY, bg)
	}
	borderColor := img.RGBAAt(probeX, topBorderY)
	borderWidth := 0
	for y := topBorderY; y >= max(0, topBorderY-6); y-- {
		if editStyleColorDiff(img.RGBAAt(probeX, y), borderColor) <= 6 {
			borderWidth++
		} else {
			break
		}
	}
	// 向左扫描找到内侧左边框。
	leftBorderX := -1
	for x := probeX; x >= max(0, probeX-700); x-- {
		if editStyleColorDiff(img.RGBAAt(x, insideY), bg) > 20 {
			leftBorderX = x
			break
		}
	}
	if leftBorderX < 0 {
		t.Fatalf("未找到卡片左边框：probeX=%d insideY=%d bg=%v", probeX, insideY, bg)
	}
	// 向右扫描找到内侧右边框。
	rightBorderX := -1
	for x := probeX; x < min(img.Bounds().Dx(), probeX+400); x++ {
		if editStyleColorDiff(img.RGBAAt(x, insideY), bg) > 20 {
			rightBorderX = x
			break
		}
	}
	if rightBorderX < 0 {
		t.Fatalf("未找到卡片右边框：probeX=%d insideY=%d bg=%v", probeX, insideY, bg)
	}
	// 沿左上圆角区域逐行记录首处接近描边色的横向偏移，对比两张卡片的圆角弧度是否一致。
	cornerOffset := make([]int, 15)
	for dy := range cornerOffset {
		y := topBorderY + dy
		found := -1
		for dx := 0; dx < 22; dx++ {
			c := img.RGBAAt(leftBorderX+dx, y)
			if editStyleColorDiff(c, borderColor) <= 45 {
				found = dx
				break
			}
		}
		cornerOffset[dy] = found
	}
	return cardVisualMetrics{
		topBorderY:    topBorderY,
		bottomBorderY: bottomBorderY,
		borderWidth:   borderWidth,
		borderColor:   borderColor,
		leftBorderX:   leftBorderX,
		rightBorderX:  rightBorderX,
		bgColor:       bg,
		cornerOffset:  cornerOffset,
	}
}

func assertNearFloat(t *testing.T, label string, got, want float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > 0.5 {
		t.Fatalf("%s 不一致：got=%v want=%v", label, got, want)
	}
}

// TestInlineEditMatchesComposerStyle 断言编辑框与底部输入框卡片的圆角、底色、描边宽度一致，
// 且编辑框发送键为同尺寸圆形按钮、取消键紧邻左侧。
func TestInlineEditMatchesComposerStyle(t *testing.T) {
	for _, themeMode := range []string{"light", "dark"} {
		t.Run(themeMode, func(t *testing.T) {
			h := openInlineEditStyleScene(t, themeMode)
			sends := findAccessByRoleName(h.tester, ui.RoleButton, "发送")
			if len(sends) != 2 {
				t.Fatalf("期望画面中有 2 个「发送」按钮（编辑框与底部输入框），实际 %d：%v", len(sends), sends)
			}
			editSend, compSend := sends[0], sends[1]
			cancels := findAccessByRoleName(h.tester, ui.RoleButton, "取消")
			if len(cancels) != 1 {
				t.Fatalf("期望画面中有 1 个「取消」按钮，实际 %d：%v", len(cancels), cancels)
			}
			editCancel := cancels[0]

			assertNearFloat(t, "编辑框发送键宽度", editSend.Bounds.W, uicomposer.SendButtonSize)
			assertNearFloat(t, "编辑框发送键高度", editSend.Bounds.H, uicomposer.SendButtonSize)
			assertNearFloat(t, "编辑框与底部发送键宽度", editSend.Bounds.W, compSend.Bounds.W)
			assertNearFloat(t, "编辑框与底部发送键高度", editSend.Bounds.H, compSend.Bounds.H)
			assertNearFloat(t, "编辑框与底部发送键横坐标", editSend.Bounds.X, compSend.Bounds.X)
			assertNearFloat(t, "编辑框取消键宽度", editCancel.Bounds.W, uicomposer.ToolButtonSize)
			assertNearFloat(t, "编辑框取消键高度", editCancel.Bounds.H, uicomposer.ToolButtonSize)
			assertNearFloat(t, "取消键与发送键间距", editSend.Bounds.X-(editCancel.Bounds.X+editCancel.Bounds.W), uicomposer.BarGap)

			if editSend.Disabled {
				t.Fatal("有文字时编辑框发送键应可点击")
			}

			editFields := findAccessByRoleName(h.tester, ui.RoleTextField, "编辑消息")
			if len(editFields) != 1 {
				t.Fatalf("期望 1 个编辑消息输入框，实际 %d", len(editFields))
			}
			compFields := findAccessByRoleName(h.tester, ui.RoleTextField, "消息")
			if len(compFields) != 1 {
				t.Fatalf("期望 1 个底部输入框，实际 %d", len(compFields))
			}
			if !editFields[0].Focused || compFields[0].Focused {
				t.Fatalf("期望编辑框聚焦且底部输入框失焦：editFocused=%v compFocused=%v", editFields[0].Focused, compFields[0].Focused)
			}

			// 直接在「编辑框聚焦、底部输入框失焦」状态下对比两张卡片的底色、描边宽度、描边色、阴影与圆角弧度。
			img := h.tester.Image()
			editMetrics := measureCardVisual(t, img, 900, int(editSend.Bounds.Y+editSend.Bounds.H/2))
			compMetrics := measureCardVisual(t, img, 900, int(compSend.Bounds.Y-10))

			if editStyleColorDiff(editMetrics.bgColor, compMetrics.bgColor) > 3 {
				t.Fatalf("卡片底色不一致：edit=%v comp=%v", editMetrics.bgColor, compMetrics.bgColor)
			}
			if editMetrics.borderWidth != 1 || compMetrics.borderWidth != 1 {
				t.Fatalf("卡片描边宽度应均为 1px：edit=%d comp=%d", editMetrics.borderWidth, compMetrics.borderWidth)
			}
			midX := (editMetrics.leftBorderX + editMetrics.rightBorderX) / 2
			editMidBorder := img.RGBAAt(midX, editMetrics.topBorderY)
			compMidBorder := img.RGBAAt(midX, compMetrics.topBorderY)
			t.Logf("%s 上边框中点 x=%d: edit(y=%d)=%v comp(y=%d)=%v", themeMode, midX, editMetrics.topBorderY, editMidBorder, compMetrics.topBorderY, compMidBorder)
			if editMidBorder != compMidBorder {
				t.Fatalf("编辑框聚焦时上边框中点像素应与底部输入框静止态完全一致：edit=%v comp=%v", editMidBorder, compMidBorder)
			}
			for dy := 1; dy <= 10; dy++ {
				ec := img.RGBAAt(midX, editMetrics.topBorderY-dy)
				cc := img.RGBAAt(midX, compMetrics.topBorderY-dy)
				if ec != cc {
					t.Fatalf("上侧阴影不一致（dy=-%d）：edit=%v comp=%v", dy, ec, cc)
				}
			}
			for dy := 1; dy <= 12; dy++ {
				ec := img.RGBAAt(midX, editMetrics.bottomBorderY+dy)
				cc := img.RGBAAt(midX, compMetrics.bottomBorderY+dy)
				if ec != cc {
					t.Fatalf("下侧阴影不一致（dy=+%d）：edit=%v comp=%v", dy, ec, cc)
				}
			}
			if editMetrics.leftBorderX != compMetrics.leftBorderX {
				t.Fatalf("卡片左边框未对齐：edit=%d comp=%d", editMetrics.leftBorderX, compMetrics.leftBorderX)
			}
			if editMetrics.cornerOffset[0] < 10 {
				t.Fatalf("编辑框左上角圆角异常：corner=%v", editMetrics.cornerOffset)
			}
			for dy := range editMetrics.cornerOffset {
				if editStyleAbsInt(editMetrics.cornerOffset[dy]-compMetrics.cornerOffset[dy]) > 1 {
					t.Fatalf("卡片圆角弧度不一致（dy=%d）：edit=%v comp=%v", dy, editMetrics.cornerOffset, compMetrics.cornerOffset)
				}
			}

			// 验证编辑框发送键呈圆形：四角像素接近卡片底色，圆心附近为高对比度按钮实心色。
			cx := int(editSend.Bounds.X + editSend.Bounds.W/2)
			cy := int(editSend.Bounds.Y + editSend.Bounds.H/2)
			btnFill := img.RGBAAt(cx, cy-9)
			if editStyleColorDiff(btnFill, editMetrics.bgColor) < 80 {
				t.Fatalf("编辑框发送键填充色对比度异常：fill=%v bg=%v", btnFill, editMetrics.bgColor)
			}
			corners := [][2]int{
				{int(editSend.Bounds.X) + 1, int(editSend.Bounds.Y) + 1},
				{int(editSend.Bounds.X+editSend.Bounds.W) - 2, int(editSend.Bounds.Y) + 1},
				{int(editSend.Bounds.X) + 1, int(editSend.Bounds.Y+editSend.Bounds.H) - 2},
				{int(editSend.Bounds.X+editSend.Bounds.W) - 2, int(editSend.Bounds.Y+editSend.Bounds.H) - 2},
			}
			for _, pt := range corners {
				if editStyleColorDiff(img.RGBAAt(pt[0], pt[1]), editMetrics.bgColor) > 15 {
					t.Fatalf("编辑框发送键角落 %v 不是圆形裁切（px=%v bg=%v）", pt, img.RGBAAt(pt[0], pt[1]), editMetrics.bgColor)
				}
			}

			// 验证清空内容后发送键进入禁用淡色态，不影响原有交互。
			h.tester.ClickAt(ui.Point{X: editFields[0].Bounds.X + 24, Y: editFields[0].Bounds.Y + 20})
			h.tester.Key(ui.Cmd, ui.KeyA)
			h.tester.Key(0, ui.KeyBackspace)
			h.settle()
			sends = findAccessByRoleName(h.tester, ui.RoleButton, "发送")
			if len(sends) != 2 || !sends[0].Disabled {
				t.Fatalf("清空文字后编辑框发送键应禁用：sends=%v", sends)
			}
		})
	}
}
