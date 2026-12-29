// segmented_textarea_test.go 回归验证 SegmentedWithSpec（ReadIndex 同步、OnReselect、液态滑块零 OwnedWrites）、
// TextArea（Input 表面与输入回调）与 Select（浅色 Input 纯白底）。
package form

import (
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestSegmentedWithSpecReadIndexSyncAndReselect(t *testing.T) {
	extIdx := ui.NewSignal(0)
	var changed []int
	var reselected []int
	p := theme.Compute(false, theme.AccentBlue, 0.5)

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return p })
		theme.Bind(pal)
		ui.Box().Style(s.Width(360), s.Padding(12)).Children(func() {
			SegmentedWithSpec(SegmentedSpec{
				Key:              "demo-seg",
				Label:            func() string { return "模式" },
				ItemKeyPrefix:    "demo-item-",
				ReadIndex:        extIdx.Get,
				FillWidth:        true,
				AccentActiveIcon: true,
				Options: []SegmentedOption{
					{Key: "a", Label: func() string { return "清透" }, Icon: icons.Sparkles},
					{Key: "b", Label: func() string { return "轻息" }, Icon: icons.Activity},
					{Key: "c", Label: func() string { return "瞬切" }, Icon: icons.Zap},
				},
				OnChange: func(i int) {
					changed = append(changed, i)
					extIdx.Set(i)
				},
				OnReselect: func(i int) {
					reselected = append(reselected, i)
				},
			})
		})
	}, 400, 100)
	tt.Frame()
	assertCleanFormReactive(t, tt)

	if err := tt.Click("清透"); err != nil {
		t.Fatalf("点击已选分段失败：%v", err)
	}
	tt.Frame()
	if len(reselected) != 1 || reselected[0] != 0 || len(changed) != 0 {
		t.Fatalf("复点已选项应仅触发 OnReselect(0)，got reselected=%v changed=%v", reselected, changed)
	}

	if err := tt.Click("瞬切"); err != nil {
		t.Fatalf("点击新分段失败：%v", err)
	}
	tt.Frame()
	if len(changed) != 1 || changed[0] != 2 || extIdx.Peek() != 2 {
		t.Fatalf("切换分段应触发 OnChange(2)，got changed=%v ext=%d", changed, extIdx.Peek())
	}

	extIdx.Set(1)
	tt.Frame()
	for range 20 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	assertCleanFormReactive(t, tt)
}

func TestTextFieldAndTextAreaUndoRedoNotifyOnce(t *testing.T) {
	for _, name := range []string{"TextField", "TextArea"} {
		t.Run(name, func(t *testing.T) {
			value := ui.NewSignal("")
			var changes []string
			changed := func(text string) { changes = append(changes, text) }
			label := func() string { return name }
			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
				if name == "TextField" {
					TextField(TextFieldSpec{InputKey: name, Value: value, Label: label, OnChange: changed})
				} else {
					TextArea(TextAreaSpec{InputKey: name, Value: value, Label: label, OnChange: changed})
				}
			}, 320, 180)
			defer tt.Close()
			if err := tt.Focus(name); err != nil {
				t.Fatal(err)
			}
			tt.Type("hello")
			tt.Key(ui.Cmd, ui.KeyZ)
			if value.Peek() != "" || !slices.Equal(changes, []string{"hello", ""}) {
				t.Fatalf("撤销后文本为 %q，收到变更 %q", value.Peek(), changes)
			}
			tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
			if value.Peek() != "hello" || !slices.Equal(changes, []string{"hello", "", "hello"}) {
				t.Fatalf("重做后文本为 %q，收到变更 %q", value.Peek(), changes)
			}
			assertCleanFormReactive(t, tt)
		})
	}
}

func TestTextAreaAndSelectUsePureInputSurfaceInLightMode(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	val := ui.NewSignal("")
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return p })
		theme.Bind(pal)
		c := ui.Current()
		c.Root().Style(s.Background(p.SettingsBg))
		ui.Column().Style(s.Width(320), s.Padding(16), s.Gap(12)).Children(func() {
			Select(SelectSpec{
				Key:   "sel-light",
				Label: "编辑器",
				Value: func() string { return "Zed" },
				Width: 180,
			})
			TextArea(TextAreaSpec{
				InputKey:    "ta-light",
				Label:       func() string { return "自定义指令" },
				Placeholder: func() string { return "输入指令" },
				Value:       val,
				MinLines:    4,
				MaxLines:    8,
			})
		})
	}, 380, 260)
	tt.Frame()

	img := tt.Image()
	if box, ok := tt.Find("编辑器"); !ok {
		t.Fatalf("未找到 Select 元素")
	} else {
		px := img.RGBAAt(int(box.X+box.W-36), int(box.Y+box.H/2))
		if px.R < 252 || px.G < 252 || px.B < 252 {
			t.Fatalf("浅色 Select 应使用纯白 Input 底色，实测 RGB=(%d,%d,%d)", px.R, px.G, px.B)
		}
	}
	if box, ok := tt.Find("自定义指令"); !ok {
		t.Fatalf("未找到 TextArea 元素")
	} else {
		px := img.RGBAAt(int(box.X+box.W-12), int(box.Y+box.H-12))
		if px.R < 252 || px.G < 252 || px.B < 252 {
			t.Fatalf("浅色 TextArea 应使用纯白 Input 底色，实测 RGB=(%d,%d,%d)", px.R, px.G, px.B)
		}
	}
	assertCleanFormReactive(t, tt)
}

func TestSegmentedCompactHugsContentInColumnAndRespectsAlignment(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	colSig := ui.NewSignal(0)
	fieldSig := ui.NewSignal(1)
	centerSig := ui.NewSignal(0)
	fillSig := ui.NewSignal(0)
	overrideSig := ui.NewSignal(0)

	var (
		colTrack      ui.Element
		fieldTrack    ui.Element
		centerTrack   ui.Element
		fillTrack     ui.Element
		overrideTrack ui.Element
	)

	const containerW float32 = 480
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return p })
		theme.Bind(pal)
		ui.Column().Style(s.Width(containerW), s.Gap(10)).Children(func() {
			colTrack = Segmented("seg-col-compact", colSig, []string{"Shell", "进程"}, false)

			Field(FieldSpec{
				Key:   "fld-seg-mode",
				Label: "执行模式",
			}, func() {
				fieldTrack = Segmented("seg-field-compact", fieldSig, []string{"本地", "远程"}, false)
			})

			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				centerTrack = Segmented("seg-col-center", centerSig, []string{"浅色", "深色"}, false)
			})

			fillTrack = SegmentedWithSpec(SegmentedSpec{
				Key:       "seg-col-fill",
				Selected:  fillSig,
				FillWidth: true,
				Options: []SegmentedOption{
					{Label: func() string { return "均分左" }},
					{Label: func() string { return "均分右" }},
				},
			})

			overrideTrack = Segmented("seg-col-override", overrideSig, []string{"覆写左", "覆写右"}, false)
			overrideTrack.Style(s.Width(s.Fill))
		})
	}, 520, 320)
	defer tt.Close()
	tt.Frame()

	// 1. 默认 Column（Align=Stretch）下非满宽分段器必须贴合内容，不得拉成整行空白轨道。
	colBounds := colTrack.LayoutBounds()
	optShell, okShell := tt.Find("Shell")
	optProc, okProc := tt.Find("进程")
	if !okShell || !okProc {
		t.Fatalf("未找到分段选项 Shell/进程：ok=(%v,%v)", okShell, okProc)
	}
	contentSpan := (optProc.X + optProc.W) - optShell.X
	if colBounds.W >= containerW*0.6 || colBounds.W > contentSpan+20 {
		t.Fatalf("Column 中非满宽分段器不应被拉宽：trackW=%.1f contentSpan=%.1f containerW=%.1f", colBounds.W, contentSpan, containerW)
	}

	// 2. form.Field 内部满宽 Column 中同样贴合内容宽度。
	fieldBounds := fieldTrack.LayoutBounds()
	if fieldBounds.W >= containerW*0.6 {
		t.Fatalf("form.Field 中非满宽分段器不应被拉宽：fieldTrackW=%.1f containerW=%.1f", fieldBounds.W, containerW)
	}

	// 3. 父 Column 显式 Align(Center) 时仍应保持居中，不得被锁死在左侧。
	centerBounds := centerTrack.LayoutBounds()
	centerDelta := (centerBounds.X + centerBounds.W/2) - containerW/2
	if centerDelta < -2 || centerDelta > 2 {
		t.Fatalf("居中 Column 中的分段器应保持居中：bounds=%+v containerW=%.1f", centerBounds, containerW)
	}

	// 4. FillWidth=true 仍按整行等宽均分。
	fillBounds := fillTrack.LayoutBounds()
	if fillBounds.W < containerW-2 {
		t.Fatalf("FillWidth=true 应撑满父宽：fillTrackW=%.1f want~%.1f", fillBounds.W, containerW)
	}
	fillL, okL := tt.Find("均分左")
	fillR, okR := tt.Find("均分右")
	if !okL || !okR {
		t.Fatalf("未找到 FillWidth 选项：ok=(%v,%v)", okL, okR)
	}
	if diff := fillL.W - fillR.W; diff < -2 || diff > 2 {
		t.Fatalf("FillWidth=true 选项应等宽均分：left=%+v right=%+v", fillL, fillR)
	}

	// 5. 后置覆写 .Style(s.Width(s.Fill)) 仍可覆盖默认贴合宽度。
	if overrideW := overrideTrack.LayoutBounds().W; overrideW < containerW-2 {
		t.Fatalf("后置 Style(Width(Fill)) 应覆盖默认贴合宽度：got=%.1f want~%.1f", overrideW, containerW)
	}

	// 点击切选项后交互正常。
	if err := tt.Click("进程"); err != nil {
		t.Fatalf("点击进程选项失败：%v", err)
	}
	tt.Frame()
	if colSig.Peek() != 1 {
		t.Fatalf("点击进程后选中索引应为 1，got=%d", colSig.Peek())
	}
	assertCleanFormReactive(t, tt)
}

func TestTextAreaFixedHeightClipsWithinFrame(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	longJSON := strings.Join([]string{
		"{",
		`  "name": "云屿 · 流光玻璃",`,
		`  "base": "light",`,
		`  "colors": {`,
		`    "bgRoot": "#E1EBFC",`,
		`    "bgMain": "#F8FAFE",`,
		`    "bgSidebar": "#EBF1FB",`,
		`    "bgElevated": "#FFFFFF",`,
		`    "bgHover": "#E4ECF9",`,
		`    "bgActive": "#D4E5FF",`,
		`    "textPrimary": "#1A2233",`,
		`    "textSecondary": "#52607A",`,
		`    "accent": "#2563EB",`,
		`    "border": "#D5E2F5"`,
		"  }",
		"}",
	}, "\n")

	t.Run("FixedHeightMatchesFrameAndNeverPaintsBelowBorder", func(t *testing.T) {
		val := ui.NewSignal(longJSON)
		var box, input ui.Element
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Current().Root().Style(s.Background(p.Input))
			ui.Column().Style(s.Width(420), s.Padding(20), s.Background(p.Input)).Children(func() {
				box, input = TextArea(TextAreaSpec{
					InputKey:    "ta-fixed-json",
					Label:       func() string { return "导入配色 JSON" },
					Value:       val,
					MinLines:    6,
					MaxLines:    10,
					Height:      148,
					FocusAccent: true,
					AutoFocus:   true,
				})
			})
		}, 460, 280)
		defer tt.Close()
		tt.Frame()

		bb, ib := box.Bounds(), input.Bounds()
		if bb.H < 147.5 || bb.H > 148.5 {
			t.Fatalf("固定高度外框应保持 148px，got box=%+v", bb)
		}
		if ib.Y < bb.Y-0.5 || ib.Y+ib.H > bb.Y+bb.H+0.5 {
			t.Fatalf("内层输入节点越出外框边界：box=%+v input=%+v", bb, ib)
		}
		img := tt.Image()
		yStart := int(bb.Y+bb.H) + 2
		yEnd := min(img.Bounds().Max.Y, yStart+48)
		leaked := 0
		for y := yStart; y < yEnd; y++ {
			for x := int(bb.X); x < int(bb.X+bb.W); x++ {
				px := img.RGBAAt(x, y)
				if px.R < 245 || px.G < 245 || px.B < 245 {
					leaked++
				}
			}
		}
		if leaked > 0 {
			t.Fatalf("固定高度 TextArea 底框外（y=%d..%d）存在 %d 个溢出文字/滚动条像素，box=%+v input=%+v", yStart, yEnd, leaked, bb, ib)
		}
		assertCleanFormReactive(t, tt)
	})

	t.Run("ExternalHeightStyleAndMinHeightClickSurface", func(t *testing.T) {
		longVal := ui.NewSignal(longJSON)
		emptyVal := ui.NewSignal("")
		var extBox, extIn, minBox, minIn ui.Element
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(400), s.Padding(16), s.Gap(12)).Children(func() {
				extBox, extIn = TextArea(TextAreaSpec{
					InputKey: "ta-ext-h",
					Label:    func() string { return "外部定高" },
					Value:    longVal,
					MinLines: 3,
					MaxLines: 10,
				})
				extBox.Style(s.Height(110))

				minBox, minIn = TextArea(TextAreaSpec{
					InputKey:  "ta-min-h",
					Label:     func() string { return "最小高度" },
					Value:     emptyVal,
					MinLines:  3,
					MaxLines:  10,
					MinHeight: 180,
				})
			})
		}, 440, 380)
		defer tt.Close()
		tt.Frame()

		ebb, eib := extBox.Bounds(), extIn.Bounds()
		if ebb.H < 109.5 || ebb.H > 110.5 || eib.Y+eib.H > ebb.Y+ebb.H+0.5 {
			t.Fatalf("外部 box.Style(Height(110)) 应同步约束输入区：box=%+v input=%+v", ebb, eib)
		}

		mbb := minBox.Bounds()
		if mbb.H < 179.5 {
			t.Fatalf("MinHeight(180) 应生效，got box=%+v", mbb)
		}
		// 点击 MinHeight 空输入框靠近底部的空白区，应直接聚焦输入节点而非命中死区。
		tt.ClickAt(ui.Point{X: mbb.X + mbb.W/2, Y: mbb.Y + mbb.H - 20})
		tt.Frame()
		if !minIn.Focused() {
			t.Fatalf("点击 MinHeight 空框下半区应聚焦 TextArea：box=%+v input=%+v", mbb, minIn.Bounds())
		}
		assertCleanFormReactive(t, tt)
	})

	t.Run("AutoLinesStillGrowAndCap", func(t *testing.T) {
		val := ui.NewSignal("line 1")
		var box ui.Element
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(360), s.Padding(12)).Children(func() {
				box, _ = TextArea(TextAreaSpec{
					InputKey: "ta-auto-lines",
					Label:    func() string { return "自动撑高" },
					Value:    val,
					MinLines: 3,
					MaxLines: 6,
				})
			})
		}, 400, 320)
		defer tt.Close()
		tt.Frame()
		h1 := box.Bounds().H
		val.Set(strings.Repeat("line\n", 4) + "line5")
		tt.Frame()
		h5 := box.Bounds().H
		val.Set(strings.Repeat("line\n", 9) + "line10")
		tt.Frame()
		h10 := box.Bounds().H
		val.Set(strings.Repeat("line\n", 15) + "line16")
		tt.Frame()
		h16 := box.Bounds().H
		if !(h1 < h5 && h5 < h10) {
			t.Fatalf("未定高 TextArea 应按行数自动撑高：h1=%.1f h5=%.1f h10=%.1f", h1, h5, h10)
		}
		if h16-h10 > 0.5 || h10-h16 > 0.5 {
			t.Fatalf("超出 MaxLines 后高度应封顶：h10=%.1f h16=%.1f", h10, h16)
		}
		assertCleanFormReactive(t, tt)
	})
}
