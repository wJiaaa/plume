// effort_footer_test.go 验证共享内联 4 格信号柱与浮层底部 25×3 点阵分档滑杆的量化点击、刻度直选与零脏信号契约。
package overlay

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestBuildEffortFooterAndInlineBars(t *testing.T) {
	if got := EffortInlineBarLitCount(0, 5, true); got != 0 {
		t.Fatalf("EffortInlineBarLitCount(off) = %d, want 0", got)
	}
	if got := EffortInlineBarLitCount(0, 5, false); got != 1 {
		t.Fatalf("EffortInlineBarLitCount(first non-off) = %d, want 1", got)
	}
	if got := EffortInlineBarLitCount(4, 5, false); got != 4 {
		t.Fatalf("EffortInlineBarLitCount(max) = %d, want 4", got)
	}

	curSig := ui.NewSignal(2)
	var pickedID string
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	stops := []EffortStop{
		{ID: "low", Label: func() string { return "低" }},
		{ID: "medium", Label: func() string { return "中" }},
		{ID: "high", Label: func() string { return "高" }},
		{ID: "xhigh", Label: func() string { return "超高" }},
		{ID: "max", Label: func() string { return "最高" }},
	}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		pal := theme.Reader()
		ui.Column().Style(s.Width(380), s.Padding(12), s.Gap(8)).Children(func() {
			InlineEffortBars(
				pal,
				func() int { return EffortInlineBarLitCount(curSig.Get(), len(stops), false) },
				func() bool { return curSig.Get() == len(stops)-1 },
			)
			BuildEffortFooter(EffortFooterSpec{
				Key:          "shared-effort",
				Title:        func() string { return "推理强度" },
				SliderLabel:  func() string { return "调整推理强度" },
				Stops:        stops,
				CurrentIndex: curSig.Get,
				Reduced:      func() bool { return true },
				OnSelect: func(idx int, id string) {
					pickedID = id
					curSig.Set(idx)
				},
			})
		})
	}, 420, 220)
	defer tt.Close()

	tt.Frame()
	if err := tt.Click("最高"); err != nil {
		t.Fatalf("直点刻度「最高」失败：%v", err)
	}
	tt.Frame()
	if pickedID != "max" || curSig.Peek() != 4 {
		t.Fatalf("直点「最高」后应切至 max(4)，got id=%q idx=%d", pickedID, curSig.Peek())
	}

	sliderRect, ok := tt.Find("调整推理强度")
	if !ok {
		t.Fatalf("未找到推理强度滑杆，texts=%q", tt.Texts())
	}
	targetX := sliderRect.X + effortSliderInsetX + 0.24*(sliderRect.W-effortSliderInsetX*2)
	tt.ClickAt(ui.Point{X: targetX, Y: sliderRect.Y + sliderRect.H/2})
	tt.Frame()
	if pickedID != "medium" || curSig.Peek() != 1 {
		t.Fatalf("点击轨道 0.24 处应量化落定 medium(1)，got id=%q idx=%d", pickedID, curSig.Peek())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Fatalf("unexpected static effects: %v", s)
	}
}

func assertVisibleStopLabelsDoNotOverlap(t *testing.T, tt *ui.Tester, sliderRect ui.Rect, labels []string) []int {
	t.Helper()
	type foundRect struct {
		idx   int
		label string
		rect  ui.Rect
	}
	var visible []foundRect
	for i, lbl := range labels {
		if r, ok := tt.Find(lbl); ok {
			if r.X < sliderRect.X-1 || r.X+r.W > sliderRect.X+sliderRect.W+1 {
				t.Fatalf("刻度 %q 超出滑杆横界：rect=%+v slider=%+v", lbl, r, sliderRect)
			}
			visible = append(visible, foundRect{idx: i, label: lbl, rect: r})
		}
	}
	for k := 1; k < len(visible); k++ {
		prev, cur := visible[k-1], visible[k]
		if prev.rect.X+prev.rect.W > cur.rect.X-1 {
			t.Fatalf("相邻可见刻度 %q(%+v) 与 %q(%+v) 重叠或紧贴", prev.label, prev.rect, cur.label, cur.rect)
		}
	}
	out := make([]int, len(visible))
	for i, v := range visible {
		out[i] = v.idx
	}
	return out
}

func TestEffortFooterStopLabelsAvoidOverlapAcrossWidths(t *testing.T) {
	cases := []struct {
		name       string
		cardW      float32
		title      string
		labels     []string
		initialIdx int
		switchIdx  int
	}{
		{
			name:       "railed_380_long_custom_tail",
			cardW:      380,
			title:      "推理强度",
			labels:     []string{"低", "中", "高", "超高", "最高", "极致", "persistent"},
			initialIdx: 4,
			switchIdx:  6,
		},
		{
			name:       "narrow_272_seven_zh_stops",
			cardW:      272,
			title:      "推理强度",
			labels:     []string{"关", "极简", "低", "中", "高", "超高", "最高"},
			initialIdx: 4,
			switchIdx:  1,
		},
		{
			name:       "narrow_272_seven_en_stops",
			cardW:      272,
			title:      "Reasoning",
			labels:     []string{"Off", "Minimal", "Low", "Medium", "High", "X-high", "Max"},
			initialIdx: 3,
			switchIdx:  5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			curSig := ui.NewSignal(tc.initialIdx)
			p := theme.Compute(false, theme.AccentBlue, 0.5)
			p.Reduced = true
			palSig := ui.NewSignal(p)

			stops := make([]EffortStop, len(tc.labels))
			for i, lbl := range tc.labels {
				text := lbl
				stops[i] = EffortStop{
					ID:    text,
					Label: func() string { return text },
					IsOff: i == 0 && (text == "关" || text == "Off"),
				}
			}

			tt := ui.NewTester(func() {
				theme.Bind(palSig)
				ui.Column().Style(s.Width(tc.cardW)).Children(func() {
					BuildEffortFooter(EffortFooterSpec{
						Key:          "overlap-" + tc.name,
						Title:        func() string { return tc.title },
						SliderLabel:  func() string { return "调整推理强度" },
						Stops:        stops,
						CurrentIndex: curSig.Get,
						Reduced:      func() bool { return true },
						OnSelect: func(idx int, _ string) {
							curSig.Set(idx)
						},
					})
				})
			}, tc.cardW+40, 140)
			defer tt.Close()

			tt.Frame()
			sliderRect, ok := tt.Find("调整推理强度")
			if !ok {
				t.Fatalf("未找到推理强度滑杆，texts=%q", tt.Texts())
			}
			visible := assertVisibleStopLabelsDoNotOverlap(t, tt, sliderRect, tc.labels)
			if len(visible) < 2 {
				t.Fatalf("至少应展示 2 个不重叠刻度，got=%v", visible)
			}
			if _, ok := tt.Find(tc.labels[tc.initialIdx]); !ok {
				t.Fatalf("当前激活档 %q 必须完整可见，texts=%q", tc.labels[tc.initialIdx], tt.Texts())
			}

			var tailBefore ui.Rect
			if tc.name == "railed_380_long_custom_tail" {
				var hasTail bool
				tailBefore, hasTail = tt.Find("persistent")
				if !hasTail {
					t.Fatalf("Tier 2 场景下未聚焦长末档应在非重叠槽内可见，texts=%q", tt.Texts())
				}
				if _, hasPrev := tt.Find("极致"); !hasPrev {
					t.Fatalf("Tier 2 场景下未聚焦长末档时「极致」应保留完整可见，texts=%q", tt.Texts())
				}
			}

			curSig.Set(tc.switchIdx)
			tt.Frame()
			assertVisibleStopLabelsDoNotOverlap(t, tt, sliderRect, tc.labels)
			tailAfter, ok := tt.Find(tc.labels[tc.switchIdx])
			if !ok {
				t.Fatalf("切至目标档 %q 后该档必须可见，texts=%q", tc.labels[tc.switchIdx], tt.Texts())
			}
			if tc.name == "railed_380_long_custom_tail" {
				if tailAfter.W <= tailBefore.W+4 {
					t.Fatalf("聚焦超长末档后应完整展开（beforeW=%.1f afterW=%.1f）", tailBefore.W, tailAfter.W)
				}
				if _, stillPrev := tt.Find("极致"); stillPrev {
					t.Fatalf("聚焦超长末档完整展开时，紧邻冲突的「极致」应柔和让位隐藏")
				}
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Fatalf("unexpected untracked reads: %v", u)
			}
			if st := tt.StaticEffects(); len(st) > 0 {
				t.Fatalf("unexpected static effects: %v", st)
			}
		})
	}
}

func TestComputeEffortStopLabelLayoutTiers(t *testing.T) {
	// 1. Tier 1：380px 净宽 290px 下 7 档短中文词全部完整展示且首档居中对齐第 0 刻度。
	zh7 := computeEffortStopLabelLayout([]float32{12, 12, 12, 23, 23, 23, 23}, 290, 4)
	if zh7.tier != effortTierFull {
		t.Fatalf("7 档短中文应命中 effortTierFull，got=%v", zh7.tier)
	}
	if hasVisibleSlotCollision(zh7.slots) {
		t.Fatalf("Tier 1 不应存在碰撞：%+v", zh7.slots)
	}
	firstCenter := zh7.slots[0].left + zh7.slots[0].width/2
	if firstCenter < effortSliderInsetX-0.5 || firstCenter > effortSliderInsetX+0.5 {
		t.Fatalf("单字首档应居中对齐第 0 刻度 %.1f，实际中心 %.1f", effortSliderInsetX, firstCenter)
	}

	// 2. Tier 2：仅末档为超长英文词时，非聚焦走局部槽宽省略，聚焦时完整展开并让开邻档。
	rawTail := []float32{12, 12, 12, 23, 23, 23, 56}
	t2Idle := computeEffortStopLabelLayout(rawTail, 290, 4)
	if t2Idle.tier != effortTierEllipsis {
		t.Fatalf("单长末档应命中 effortTierEllipsis，got=%v", t2Idle.tier)
	}
	if !t2Idle.slots[5].visible || !t2Idle.slots[6].visible || !t2Idle.slots[6].truncated {
		t.Fatalf("Tier 2 非聚焦态应同时展示「极致」与截断末档：s5=%+v s6=%+v", t2Idle.slots[5], t2Idle.slots[6])
	}
	if hasVisibleSlotCollision(t2Idle.slots) {
		t.Fatalf("Tier 2 非聚焦态不应碰撞：%+v", t2Idle.slots)
	}
	t2Focus := computeEffortStopLabelLayout(rawTail, 290, 6)
	if t2Focus.tier != effortTierEllipsis || !t2Focus.slots[6].visible || t2Focus.slots[6].truncated || t2Focus.slots[5].visible {
		t.Fatalf("Tier 2 聚焦末档应完整展开并让开邻档：s5=%+v s6=%+v", t2Focus.slots[5], t2Focus.slots[6])
	}
	if hasVisibleSlotCollision(t2Focus.slots) {
		t.Fatalf("Tier 2 聚焦态不应碰撞：%+v", t2Focus.slots)
	}

	// 3. Tier 3：272px 窄弹层（净宽 182px）8 档中文或 7 档英文自动切换稀疏关键刻度，永不碰撞。
	sparseCases := [][]float32{
		{12, 23, 12, 12, 12, 23, 23, 23},
		{18, 42, 22, 44, 25, 36, 24},
	}
	for ci, widths := range sparseCases {
		for focus := range widths {
			got := computeEffortStopLabelLayout(widths, 182, focus)
			if got.tier != effortTierSparse {
				t.Fatalf("case %d focus %d 应命中 effortTierSparse，got=%v", ci, focus, got.tier)
			}
			if !got.slots[focus].visible {
				t.Fatalf("case %d focus %d 焦点档必须可见", ci, focus)
			}
			if hasVisibleSlotCollision(got.slots) {
				t.Fatalf("case %d focus %d 稀疏态存在碰撞：%+v", ci, focus, got.slots)
			}
		}
	}
}

func TestEffortFooterLiveLabelWidthUpdateOnLocaleSwitch(t *testing.T) {
	langEn := ui.NewSignal(false)
	curSig := ui.NewSignal(3)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	zhLabels := []string{"关", "极简", "低", "中", "高", "超高", "最高"}
	enLabels := []string{"Off", "Minimal", "Low", "Medium", "High", "X-high", "Max"}
	stops := make([]EffortStop, len(zhLabels))
	for i := range zhLabels {
		idx := i
		stops[idx] = EffortStop{
			ID: zhLabels[idx],
			Label: func() string {
				if langEn.Get() {
					return enLabels[idx]
				}
				return zhLabels[idx]
			},
			IsOff: idx == 0,
		}
	}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(272)).Children(func() {
			BuildEffortFooter(EffortFooterSpec{
				Key:          "live-locale-effort",
				Title:        func() string { return "推理强度" },
				SliderLabel:  func() string { return "调整推理强度" },
				Stops:        stops,
				CurrentIndex: curSig.Get,
				Reduced:      func() bool { return true },
			})
		})
	}, 312, 140)
	defer tt.Close()

	tt.Frame()
	sliderRect, ok := tt.Find("调整推理强度")
	if !ok {
		t.Fatal("未找到滑杆")
	}
	assertVisibleStopLabelsDoNotOverlap(t, tt, sliderRect, zhLabels)

	langEn.Set(true)
	tt.Frame()
	assertVisibleStopLabelsDoNotOverlap(t, tt, sliderRect, enLabels)
	if _, ok := tt.Find("Medium"); !ok {
		t.Fatalf("切换为英文后当前激活档 Medium 应可见且无截断碰撞，texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("unexpected static effects: %v", st)
	}
}
