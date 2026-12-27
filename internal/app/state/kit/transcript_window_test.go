package kit

import "testing"

func TestTranscriptWindowBoundsAndHideCounts(t *testing.T) {
	var zero TranscriptWindow
	if s, e := zero.Bounds(0); s != 0 || e != 0 {
		t.Fatalf("total=0 应返回 (0,0)，got (%d,%d)", s, e)
	}
	if s, e := zero.Bounds(-3); s != 0 || e != 0 {
		t.Fatalf("total<0 应返回 (0,0)，got (%d,%d)", s, e)
	}
	if s, e := zero.Bounds(6); s != 0 || e != 6 {
		t.Fatalf("total=6 应全量返回 (0,6)，got (%d,%d)", s, e)
	}
	if s, e := zero.Bounds(10); s != 0 || e != 10 {
		t.Fatalf("total=10 应全量返回 (0,10)，got (%d,%d)", s, e)
	}
	if s, e := zero.Bounds(25); s != 15 || e != 25 {
		t.Fatalf("total=25 默认应展示末尾 10 轮 (15,25)，got (%d,%d)", s, e)
	}
	if zero.HiddenLater(25) != 0 || zero.HasLater(25) {
		t.Fatalf("默认末尾窗口隐藏计数异常：later=%d hasLater=%v",
			zero.HiddenLater(25), zero.HasLater(25))
	}

	pinned := TranscriptWindow{Size: 10, End: 14}
	if s, e := pinned.Bounds(25); s != 4 || e != 14 {
		t.Fatalf("固定右边界 End=14 应返回 (4,14)，got (%d,%d)", s, e)
	}
	if pinned.HiddenLater(25) != 11 || !pinned.HasLater(25) {
		t.Fatalf("固定右边界隐藏计数异常：later=%d hasLater=%v",
			pinned.HiddenLater(25), pinned.HasLater(25))
	}

	// 撤回缩容边界：总轮数缩到小于 End 与 Size 时自动夹紧且不越界。
	if s, e := pinned.Bounds(8); s != 0 || e != 8 {
		t.Fatalf("撤回缩容到 8 轮应夹紧为 (0,8)，got (%d,%d)", s, e)
	}
	if pinned.HasLater(8) || pinned.HiddenLater(8) != 0 {
		t.Fatalf("撤回缩容后不应残留后向隐藏计数")
	}
}

func TestTranscriptWindowEarlierAndLater(t *testing.T) {
	var w TranscriptWindow
	w.Earlier(25)
	if s, e := w.Bounds(25); s != 5 || e != 25 || w.Size != 20 || w.End != 0 {
		t.Fatalf("第 1 次 Earlier 应展至 (5,25)，got (%d,%d) w=%+v", s, e, w)
	}
	w.Earlier(25)
	if s, e := w.Bounds(25); s != 0 || e != 25 || w.Size != 25 || w.End != 0 {
		t.Fatalf("第 2 次 Earlier 应展至 (0,25)，got (%d,%d) w=%+v", s, e, w)
	}
	// 已达第 0 轮再调 Earlier 保持不变。
	before := w
	w.Earlier(25)
	if w != before {
		t.Fatalf("已到顶部再调 Earlier 不应修改状态：before=%+v after=%+v", before, w)
	}

	// 固定中间窗口时，Earlier 保持 End 不变，Later 逐步推向末尾并在触底时归一 End=0。
	mid := TranscriptWindow{Size: 10, End: 12}
	mid.Earlier(25)
	if s, e := mid.Bounds(25); s != 0 || e != 12 || mid.End != 12 || mid.Size != 12 {
		t.Fatalf("中间窗 Earlier 应展满左侧至 (0,12)，got (%d,%d) w=%+v", s, e, mid)
	}
	mid.Later(25)
	if s, e := mid.Bounds(25); s != 0 || e != 22 || mid.End != 22 || mid.Size != 22 {
		t.Fatalf("第 1 次 Later 应后翻 10 轮至 (0,22)，got (%d,%d) w=%+v", s, e, mid)
	}
	mid.Later(25)
	if s, e := mid.Bounds(25); s != 0 || e != 25 || mid.End != 0 || mid.Size != 25 {
		t.Fatalf("第 2 次 Later 触底应归一 End=0 并覆全量 (0,25)，got (%d,%d) w=%+v", s, e, mid)
	}

	// 剩余不足 10 轮时调用 Later：右边界触底归零，且左边界必须保持原地，不得反向多挂更早旧轮。
	nearTail := TranscriptWindow{Size: 10, End: 22}
	nearTail.Later(25)
	if s, e := nearTail.Bounds(25); s != 12 || e != 25 || nearTail.End != 0 || nearTail.Size != 13 {
		t.Fatalf("剩余不足 10 轮 Later 应保持 start=12 并触底至 (12,25)，got (%d,%d) w=%+v", s, e, nearTail)
	}

	// 已在末尾或撤回导致 End >= total 时调用 Later / Earlier 应将 End 归一为 0。
	shrunk := TranscriptWindow{Size: 10, End: 20}
	shrunk.Earlier(15)
	if shrunk.End != 0 || shrunk.Size != 15 {
		t.Fatalf("撤回后 Earlier 应将越界 End 归一为 0，got %+v", shrunk)
	}
	shrunkLater := TranscriptWindow{Size: 10, End: 20}
	shrunkLater.Later(15)
	if shrunkLater.End != 0 {
		t.Fatalf("撤回后 Later 应将越界 End 归一为 0，got %+v", shrunkLater)
	}
}

func TestTranscriptWindowLatestKeepLastAndReveal(t *testing.T) {
	// Latest 仅钉回末尾，不猛然卸掉已展开的容量。
	w := TranscriptWindow{Size: 20, End: 15}
	w.Latest()
	if w.End != 0 || w.Size != 20 {
		t.Fatalf("Latest 应清零 End 并保留已展开 Size=20，got %+v", w)
	}
	small := TranscriptWindow{Size: 3, End: 8}
	small.Latest()
	if small.End != 0 || small.Size != DefaultTranscriptWindowTurns {
		t.Fatalf("Latest 应将低于默认值的 Size 恢复为 %d，got %+v", DefaultTranscriptWindowTurns, small)
	}

	// KeepLastWithMin 传 <=0 下限时按下限 10 收回容量并清零 End。
	w.End = 18
	w.KeepLastWithMin(14, 0)
	if w.End != 0 || w.Size != 14 {
		t.Fatalf("KeepLastWithMin(14, 0) 结果异常：%+v", w)
	}
	w.KeepLastWithMin(4, 0)
	if w.End != 0 || w.Size != DefaultTranscriptWindowTurns {
		t.Fatalf("KeepLastWithMin(4, 0) 应夹紧到 %d，got %+v", DefaultTranscriptWindowTurns, w)
	}

	// Reveal：空会话或已在窗内返回 false。
	var rv TranscriptWindow
	if rv.Reveal(0, 0) {
		t.Fatal("total=0 时 Reveal 应返回 false")
	}
	if rv.Reveal(18, 25) {
		t.Fatal("已在默认窗口 [15,25) 内的回合 Reveal 应返回 false")
	}
	// 跨窗跳到第 0 轮：定位到 [0,10)。
	if !rv.Reveal(0, 25) {
		t.Fatal("窗外第 0 轮 Reveal 应返回 true")
	}
	if s, e := rv.Bounds(25); s != 0 || e != 10 || rv.End != 10 || rv.Size != 10 {
		t.Fatalf("Reveal(0,25) 应定位到 (0,10)，got (%d,%d) w=%+v", s, e, rv)
	}
	// 跳到中间第 10 轮：右侧延展 8 轮，上方留出 2 轮上下文 -> [8,18)。
	if !rv.Reveal(10, 25) {
		t.Fatal("窗外第 10 轮 Reveal 应返回 true")
	}
	if s, e := rv.Bounds(25); s != 8 || e != 18 || rv.End != 18 || rv.Size != 10 {
		t.Fatalf("Reveal(10,25) 应定位到 (8,18)，got (%d,%d) w=%+v", s, e, rv)
	}
	// 跳到末尾附近（含越界正数）：自动将 End 归一为 0 并钉回末尾 [15,25)。
	if !rv.Reveal(99, 25) {
		t.Fatal("跨窗跳末尾 Reveal 应返回 true")
	}
	if s, e := rv.Bounds(25); s != 15 || e != 25 || rv.End != 0 || rv.Size != 10 {
		t.Fatalf("Reveal(99,25) 应夹紧到末尾且 End=0，got (%d,%d) w=%+v", s, e, rv)
	}
	// 负数索引夹紧到第 0 轮。
	if !rv.Reveal(-5, 25) {
		t.Fatal("负数索引夹紧到窗外第 0 轮应返回 true")
	}
	if s, e := rv.Bounds(25); s != 0 || e != 10 {
		t.Fatalf("Reveal(-5,25) 应定位到 (0,10)，got (%d,%d)", s, e)
	}
}

func TestTranscriptWindowWeightBudgetAndSteps(t *testing.T) {
	// 1. 短对话（每轮 200 字）：10 轮共 2000 字 <= 24000，默认与步进均保持 10 轮。
	shortWeights := make([]int, 25)
	for i := range shortWeights {
		shortWeights[i] = 200
	}
	var sw TranscriptWindow
	if s, e := sw.BoundsForWeights(shortWeights); s != 15 || e != 25 {
		t.Fatalf("短对话默认应为 (15,25)，got (%d,%d)", s, e)
	}
	if step := EarlierStepForWeights(shortWeights, 15); step != 10 {
		t.Fatalf("短对话向前步进应为 10，got %d", step)
	}

	// 2. 中等长文（每轮 6000 字）：4 轮恰好 24000 字，自动收紧为 4 轮。
	medWeights := make([]int, 25)
	for i := range medWeights {
		medWeights[i] = 6000
	}
	if got := DefaultWindowSizeForWeights(medWeights); got != 4 {
		t.Fatalf("每轮 6000 字默认应为 4 轮，got %d", got)
	}

	// 3. 3 轮超长回复会话：保底加载全部 3 轮，不再腰斩为 1 轮。
	threeHuge := []int{12000, 12000, 12000}
	var tw TranscriptWindow
	if s, e := tw.BoundsForWeights(threeHuge); s != 0 || e != 3 {
		t.Fatalf("3 轮超长对话应完整加载 (0,3)，got (%d,%d)", s, e)
	}

	// 4. 25 轮超长回复（每轮 12000 字）：按保底 3 轮收紧，翻页、跨窗跳与收回均遵守预算。
	hugeWeights := make([]int, 25)
	for i := range hugeWeights {
		hugeWeights[i] = 12000
	}
	var hw TranscriptWindow
	if s, e := hw.BoundsForWeights(hugeWeights); s != 22 || e != 25 {
		t.Fatalf("25 轮超长回复会话默认应自动收紧至末尾 3 轮 (22,25)，got (%d,%d)", s, e)
	}
	step := EarlierStepForWeights(hugeWeights, 22)
	if step != DefaultTranscriptWindowMinTurns {
		t.Fatalf("超长回复会话向前步进应为保底 %d 轮，got %d", DefaultTranscriptWindowMinTurns, step)
	}
	hw.EarlierWithStep(hugeWeights, step)
	if s, e := hw.BoundsForWeights(hugeWeights); s != 19 || e != 25 {
		t.Fatalf("超长会话展开一次应为 (19,25)，got (%d,%d)", s, e)
	}
	hw.KeepLastWithMin(1, DefaultWindowSizeForWeights(hugeWeights))
	if s, e := hw.BoundsForWeights(hugeWeights); s != 22 || e != 25 {
		t.Fatalf("超长会话回底收回后应回到末尾 3 轮 (22,25)，got (%d,%d)", s, e)
	}
	if !hw.RevealForWeights(0, hugeWeights) {
		t.Fatal("跨窗跳到第 0 轮应返回 true")
	}
	if s, e := hw.BoundsForWeights(hugeWeights); s != 0 || e != 3 {
		t.Fatalf("超长会话 RevealForWeights(0) 应重定位为 (0,3)，got (%d,%d)", s, e)
	}
	hw.LaterWithStep(hugeWeights, LaterStepForWeights(hugeWeights, 3))
	if s, e := hw.BoundsForWeights(hugeWeights); s != 0 || e != 6 {
		t.Fatalf("超长会话后翻一步应为 (0,6)，got (%d,%d)", s, e)
	}
}
