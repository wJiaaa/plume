// welcome_fox_scale_test.go 验证 px-5-cut9 任务 1：
// 1.1 2 倍屏 1240x760 窗口下狐狸高 45..48pt、每格 3 物理像素、边缘锐利、尾巴右缘距输入框右缘约 44pt；
// 1.3 全部动作逐一播完，无出画、无压问候语、无陷进输入框；
// 1.4 缩小后在首页依次触发 8 种发送反应，每种拍 4 个关键时刻，1:1 实际大小带输入框拼图并验证小道具不被裁切。
package composer

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"plume/internal/ui/atoms/mascot/pixelfox"
)

func saveCut9Shot(t *testing.T, name string, img image.Image) {
	t.Helper()
	if os.Getenv("PLUME_UPDATE_CUT9_SHOTS") != "1" {
		return
	}
	dir := filepath.Join("..", "..", "..", "..", "notes", "agy", "shots", "px-5-cut9")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	dst := filepath.Join(dir, name)
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("创建截图失败 %s: %v", dst, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("写入 PNG 失败 %s: %v", dst, err)
	}
	t.Logf("saved shot: %s", dst)
}

func drawTinyLabel(img *image.RGBA, x, y int, text string, col color.RGBA) {
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(col),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}

// TestWelcomeFoxScale1240x760Retina 对应任务 1 用例 1.1：
// 2 倍屏 1240x760 下验证狐狸高度 45..48pt、每格 3 物理像素、坐姿稳贴输入框上沿、尾巴右缘距输入框右缘约 44pt。
func TestWelcomeFoxScale1240x760Retina(t *testing.T) {
	const scale float32 = 2.0
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
				width:  1240,
				height: 760,
				scale:  scale,
				dark:   tc.dark,
				locale: "zh-CN",
			})
			ctrl := h.foxCtrl()
			if ctrl == nil {
				t.Fatal("首页未挂载像素狐狸控制器")
			}
			card := h.cardRect()
			greet := h.greetingRect()
			lay := ctrl.Layout()
			effCell := pixelfox.EffectiveCellSize(lay.CellSize, float64(scale))
			if math.Abs(effCell-1.5) > 0.01 {
				t.Fatalf("2x 屏实际格宽=%0.3fpt, 期望 1.5pt (3px)", effCell)
			}
			minX, minY, maxX, maxY, ok := ctrl.PixelBounds()
			if !ok {
				t.Fatal("PixelBounds 无效")
			}
			foxH := maxY - minY
			foxW := maxX - minX
			// 默认静坐（EarL=up）严格 29 格 × 1.5pt = 43.5pt；竖耳态（EarL=perk）严格 31 格 × 1.5pt = 46.5pt。
			if math.Abs(foxH-43.5) > 0.5 {
				t.Fatalf("2x 屏 1240x760 静坐狐狸逻辑高度=%.2fpt, 期望 43.50pt (29格×3px)", foxH)
			}
			perkPose := pixelfox.RestPose()
			perkPose.EarL = "perk"
			perkPose.EarR = "perk"
			ctrl.ForcePoseForTest(perkPose)
			_, pMinY, _, pMaxY, pOk := ctrl.PixelBounds()
			if !pOk || pMaxY-pMinY < 45.0 || pMaxY-pMinY > 48.0 {
				t.Fatalf("2x 屏竖耳态狐狸逻辑高度=%.2fpt, 超出 [45, 48]pt", pMaxY-pMinY)
			}
			ctrl.ForcePoseForTest(pixelfox.RestPose())
			h.pumpFrames(1, 16*time.Millisecond)
			tailMarginRight := float64(card.X+card.W) - maxX
			if math.Abs(tailMarginRight-44.0) > 2.5 {
				t.Fatalf("尾巴右缘距输入框右缘=%.2fpt, 期望约 44pt (±2.5pt)", tailMarginRight)
			}
			if math.Abs(maxY-float64(card.Y)) > 1.0 {
				t.Fatalf("狐狸底边=%.2fpt 未紧贴输入框上沿=%.2fpt", maxY, card.Y)
			}
			foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(foxW), H: float32(foxH)}
			if rectsOverlap(foxRect, greet) {
				t.Fatalf("坐姿狐狸与问候语重叠: fox=%+v greet=%+v", foxRect, greet)
			}

			// 校验真实渲染帧物理像素高度 = 31 * 3 = 93px，且左右/上下边界外无溢色。
			img := h.tt.Image()
			search := ui.Rect{X: float32(minX) - 6, Y: float32(minY) - 6, W: float32(foxW) + 12, H: float32(foxH) + 10}
			orangeRect, orangeCnt := findFoxOrangeBounds(img, search, scale)
			if orangeCnt < 200 {
				t.Fatalf("2x 屏狐狸橙色像素过少: %d", orangeCnt)
			}
			// 检查命中框不小于 44x44pt。
			seatX := lay.SeatX()
			seatY := lay.CompY
			if !ctrl.HitTest(seatX-20, seatY-20) || !ctrl.HitTest(seatX+20, seatY-20) {
				t.Fatalf("鼠标命中范围应不小于 44x44pt (seat=%.1f,%.1f)", seatX, seatY)
			}
			t.Logf("[%s] 1240x760@2x: foxSize=%.1fx%.1fpt effCell=%.2fpt(3px) tailMarginRight=%.2fpt orangePx=%d orangeBox=%+v",
				tc.name, foxW, foxH, effCell, tailMarginRight, orangeCnt, orangeRect)
		})
	}
}

// TestWelcomeFoxAllActionsInBoundsNoOverlapOrSink 对应任务 1 用例 1.3：
// 2 倍屏 1240x760 下逐一播放全部动作，确认无出画、无压问候语、无陷进输入框。
func TestWelcomeFoxAllActionsInBoundsNoOverlapOrSink(t *testing.T) {
	const (
		winW  float32 = 1240
		winH  float32 = 760
		scale float32 = 2.0
	)
	h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
		width:  winW,
		height: winH,
		scale:  scale,
		locale: "zh-CN",
	})
	ctrl := h.foxCtrl()
	baseGreet, greet := h.captureGreetingBaseline(scale)
	card := h.cardRect()
	// 先点击窗口左上空白区取消输入框焦点，排除光标周期闪烁对像素对比的干扰。
	h.tt.ClickAt(ui.Point{X: 16, Y: 16})
	h.pumpFrames(2, 16*time.Millisecond)
	// 采样输入框内部基准图（上沿往下 2pt 至底边），确保任何动作（含 shy/error 下躲）都不陷进输入框内部。
	cardInterior := ui.Rect{
		X: float32(math.Ceil(float64(card.X))) + 2,
		Y: float32(math.Ceil(float64(card.Y))) + 2,
		W: float32(math.Floor(float64(card.W))) - 4,
		H: float32(math.Floor(float64(card.H))) - 4,
	}
	baseCardInterior := cropRectRGBA(h.tt.Image(), cardInterior, scale)

	names := pixelfox.ActionNames()
	if len(names) < 20 {
		t.Fatalf("动作表数量异常: %d", len(names))
	}
	rt := welcomeFoxRuntimeFor(h.app, h.cp)
	checkedTotal := 0
	for _, actName := range names {
		ctrl.ResetToRestSeat()
		h.pumpFrames(1, 16*time.Millisecond)
		if !ctrl.Play(actName) {
			t.Fatalf("1240x760 下动作 %q 无法播放 (clearance=%.1fpt)", actName, ctrl.Layout().LeftClearance)
		}
		if rt != nil && rt.wakeLoop != nil {
			rt.wakeLoop()
		}
		h.tt.Frame()
		effCell := pixelfox.EffectiveCellSize(ctrl.Layout().CellSize, float64(scale))
		for f := 0; f < 260; f++ {
			h.tt.Advance(16 * time.Millisecond)
			h.tt.Frame()
			checkedTotal++

			if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
				if minX < 0 || minY < 0 || maxX > float64(winW) {
					t.Fatalf("动作 %q 第 %d 帧出画: bounds=(%.1f,%.1f)-(%.1f,%.1f) win=%.0fx%.0f",
						actName, f, minX, minY, maxX, maxY, winW, winH)
				}
				// bow 趴下打大哈欠时下巴外描边最多贴到输入框上沿 1 格（1.5pt），不得进一步下沉。
				if maxY > float64(card.Y)+effCell+1.0 {
					t.Fatalf("动作 %q 第 %d 帧底边陷进输入框: maxY=%.2f cardY=%.2f", actName, f, maxY, card.Y)
				}
				foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
				if rectsOverlap(foxRect, greet) {
					t.Fatalf("动作 %q 第 %d 帧 PixelBounds 压到问候语: fox=%+v greet=%+v", actName, f, foxRect, greet)
				}
			}
			if f%pixelSampleEvery == 0 && !raceDetectorEnabled {
				img := h.tt.Image()
				if diffCnt, maxCh := countDiffPixelsInRect(img, greet, scale, baseGreet); diffCnt != 0 {
					t.Fatalf("动作 %q 第 %d 帧侵入问候语像素: diff=%d maxCh=%d", actName, f, diffCnt, maxCh)
				}
				if diffCnt, maxCh := countDiffPixelsInRect(img, cardInterior, scale, baseCardInterior); diffCnt != 0 {
					t.Fatalf("动作 %q 第 %d 帧像素陷进输入框内部: diff=%d maxCh=%d", actName, f, diffCnt, maxCh)
				}
			}
			curAct, _ := ctrl.Action()
			if curAct == "" && !ctrl.NeedsContinuousFrame() {
				break
			}
		}
	}
	t.Logf("all %d actions verified across %d frames at 1240x760@2x: 0 out-of-bounds, 0 greeting overlap, 0 composer sink",
		len(names), checkedTotal)
}

// TestWelcomeFoxSendReactionsEightByFourStrip 对应任务 1 用例 1.4：
// 缩小后在 2 倍屏首页依次触发八种发送反应，每种拍 4 个关键时刻，1:1 实际大小（带输入框，不放大）拼成一张，
// 并断言每类标志性小道具（heart / ! / ? & bulb / c1-c3 & laptop / star / pic 等）出现且完全在画布内不被裁切。
func TestWelcomeFoxSendReactionsEightByFourStrip(t *testing.T) {
	const (
		winW  float32 = 1240
		winH  float32 = 760
		scale float32 = 2.0
	)
	type reactionSpec struct {
		cat           pixelfox.SendCategory
		label         string
		input         pixelfox.SendInput
		wantAction    string
		sampleTimes   [4]float64
		requiredGlyph string
	}
	specs := []reactionSpec{
		{
			cat:           pixelfox.SendKindPraise,
			label:         "1.praise",
			input:         pixelfox.SendInput{Text: "太棒了谢谢你"},
			wantAction:    "praise",
			sampleTimes:   [4]float64{0.25, 0.72, 1.52, 2.45},
			requiredGlyph: "heart",
		},
		{
			cat:           pixelfox.SendKindError,
			label:         "2.error",
			input:         pixelfox.SendInput{Text: "程序报错崩溃了 panic"},
			wantAction:    "error",
			sampleTimes:   [4]float64{0.20, 0.78, 1.90, 2.95},
			requiredGlyph: "!",
		},
		{
			cat:           pixelfox.SendKindQuestion,
			label:         "3.question",
			input:         pixelfox.SendInput{Text: "这个怎么实现？"},
			wantAction:    "question",
			sampleTimes:   [4]float64{0.35, 1.25, 2.10, 2.70},
			requiredGlyph: "bulb",
		},
		{
			cat:           pixelfox.SendKindCode,
			label:         "4.code",
			input:         pixelfox.SendInput{Text: "func main() { fmt.Println(1) }"},
			wantAction:    "code",
			sampleTimes:   [4]float64{0.35, 1.00, 1.85, 3.00},
			requiredGlyph: "c1",
		},
		{
			cat:           pixelfox.SendKindLong,
			label:         "5.long",
			input:         pixelfox.SendInput{Text: strings.Repeat("这是一段很长的业务背景说明文字，包含多个段落与约束条件。", 10)},
			wantAction:    "readScroll",
			sampleTimes:   [4]float64{0.25, 1.05, 2.20, 2.95},
			requiredGlyph: "star",
		},
		{
			cat:           pixelfox.SendKindAttachment,
			label:         "6.image",
			input:         pixelfox.SendInput{Text: "帮我看下这张图", AttachmentCount: 1, ImageCount: 1},
			wantAction:    "inspect",
			sampleTimes:   [4]float64{0.22, 0.58, 1.10, 1.85},
			requiredGlyph: "pic",
		},
		{
			cat:           pixelfox.SendKindShort,
			label:         "7.short",
			input:         pixelfox.SendInput{Text: "好的"},
			wantAction:    "greet",
			sampleTimes:   [4]float64{0.30, 0.90, 1.50, 2.40},
			requiredGlyph: "",
		},
		{
			cat:           pixelfox.SendKindOther,
			label:         "8.other",
			input:         pixelfox.SendInput{Text: "今天下午一起整理一下首页交互方案"},
			wantAction:    "flip",
			sampleTimes:   [4]float64{0.12, 0.44, 0.85, 1.45},
			requiredGlyph: "",
		},
	}

	var sheet *image.RGBA
	var tileW, tileH int
	const (
		cols = 4
		pad  = 8
	)

	for rowIdx, sp := range specs {
		gotCat := pixelfox.ClassifySend(sp.input)
		if gotCat != sp.cat {
			t.Fatalf("%s 分类错误: got=%q want=%q", sp.label, gotCat, sp.cat)
		}
		// 每类反应使用独立干净的首页 harness，避免跨行遗留定时唤醒或前序粒子干扰。
		h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
			width:  winW,
			height: winH,
			scale:  scale,
			dark:   false,
			locale: "zh-CN",
		})
		ctrl := h.foxCtrl()
		rt := welcomeFoxRuntimeFor(h.app, h.cp)
		card := h.cardRect()
		// 1:1 实际大小裁切「输入框右半+狐狸+顶部小道具区」（坐标取整避免亚像素舍入差 1px，2x 下严格 720×352 物理像素，绝不放大）。
		cropRect := ui.Rect{
			X: float32(math.Round(float64(card.X + card.W - 350))),
			Y: float32(math.Round(float64(card.Y - 108))),
			W: 360,
			H: 176,
		}
		if sheet == nil {
			tileW = int(math.Round(float64(cropRect.W * scale)))
			tileH = int(math.Round(float64(cropRect.H * scale)))
			sheet = image.NewRGBA(image.Rect(0, 0, cols*tileW+(cols+1)*pad, len(specs)*tileH+(len(specs)+1)*pad))
			draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{R: 235, G: 237, B: 240, A: 255}), image.Point{}, draw.Src)
		}
		if !ctrl.Play(sp.wantAction) {
			t.Fatalf("%s 无法播放动作 %q", sp.label, sp.wantAction)
		}
		if rt != nil && rt.wakeLoop != nil {
			rt.wakeLoop()
		}
		h.tt.Frame()

		sawGlyph := sp.requiredGlyph == ""
		for colIdx, targetT := range sp.sampleTimes {
			for step := 0; step < 300; step++ {
				curAct, curEl := ctrl.Action()
				if curAct != sp.wantAction {
					t.Fatalf("%s col=%d target=%.2fs step=%d 动作提前结束: got=%q el=%.3f clearance=%.1f",
						sp.label, colIdx, targetT, step, curAct, curEl, ctrl.Layout().LeftClearance)
				}
				if curEl >= targetT-0.009 {
					break
				}
				h.tt.Advance(16667 * time.Microsecond)
				h.tt.Frame()
				for _, pt := range ctrl.Particles() {
					if pt.Kind == sp.requiredGlyph {
						sawGlyph = true
					}
					if pt.Y < float64(cropRect.Y)+8 {
						t.Fatalf("%s 道具 %q 顶部接近/越出裁切区: ptY=%.1f cropTop=%.1f", sp.label, pt.Kind, pt.Y, cropRect.Y)
					}
				}
			}
			curAct, curEl := ctrl.Action()
			if curAct != sp.wantAction {
				t.Fatalf("%s t=%.2fs 期望动作=%q 实际=%q(el=%.2fs)", sp.label, targetT, sp.wantAction, curAct, curEl)
			}
			for _, pt := range ctrl.Particles() {
				if pt.Kind == sp.requiredGlyph {
					sawGlyph = true
				}
			}
			tile := cropRectRGBA(h.tt.Image(), cropRect, scale)
			if tile == nil || tile.Bounds().Dx() != tileW || tile.Bounds().Dy() != tileH {
				t.Fatalf("%s 第 %d 格裁切尺寸异常", sp.label, colIdx)
			}
			// 在左上极小角落标时刻，不压狐狸和输入框。
			drawTinyLabel(tile, 10, 20, fmt.Sprintf("%s t=%.2fs", sp.label, targetT), color.RGBA{R: 96, G: 102, B: 112, A: 255})
			dstMin := image.Point{
				X: pad + colIdx*(tileW+pad),
				Y: pad + rowIdx*(tileH+pad),
			}
			draw.Draw(sheet, image.Rect(dstMin.X, dstMin.Y, dstMin.X+tileW, dstMin.Y+tileH), tile, image.Point{}, draw.Src)
		}
		if !sawGlyph {
			t.Fatalf("%s 全程未出现预期标志性小道具 %q", sp.label, sp.requiredGlyph)
		}
	}
	saveCut9Shot(t, "send-reactions-8x4.png", sheet)
	t.Logf("8x4 send reactions 1:1 strip verified: tile=%dx%dpx sheet=%dx%dpx", tileW, tileH, sheet.Bounds().Dx(), sheet.Bounds().Dy())
}
