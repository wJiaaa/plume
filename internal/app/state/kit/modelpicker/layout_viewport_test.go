// layout_viewport_test.go 验证共享模型选择器迁移至 viewport 几何包后的虚拟窗口、折叠组、键盘滚动、搜索收缩与孤立模型契约。
package modelpicker

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func makeLargePickerOptions(n int) []kit.ModelPickerOption {
	opts := make([]kit.ModelPickerOption, 0, n)
	for i := range n {
		prov := "OpenAI"
		provID := "openai"
		if i >= n/2 {
			prov = "Anthropic"
			provID = "anthropic"
		}
		opts = append(opts, kit.ModelPickerOption{
			ID:       fmt.Sprintf("%s/model-%02d", provID, i),
			ModelID:  fmt.Sprintf("model-%02d", i),
			Name:     fmt.Sprintf("model-%02d", i),
			Provider: prov,
			Window:   "256K",
		})
	}
	return opts
}

func TestModelPickerViewportGeometryAndScrollContract(t *testing.T) {
	opts := makeLargePickerOptions(30)
	cat := buildCatalog(opts, "legacy/orphan-saved")
	if cat.matchedSaved {
		t.Fatal("不在目录中的已保存模型不应标记为 matchedSaved")
	}

	// 折叠 OpenAI 组：保留跟随默认项、孤立模型项、分隔线、两处组标题与 Anthropic 展开行。
	layout := buildPickerLayout(true, true, cat.groups, func(g pickerGroup) bool {
		return g.provider != "OpenAI"
	})
	if got := len(layout.reachable); got != 17 {
		t.Fatalf("跟随默认(1)+孤立模型(1)+Anthropic(15) 可达行数应为 17，got=%d", got)
	}
	// items: [0]=followDefault, [1]=orphan, [2]=separator, [3]=OpenAI head(folded), [4]=Anthropic head, ...
	if layout.items[2].kind != itemSeparator || layout.items[2].height != pickerSeparatorH {
		t.Fatalf("顶部特殊项后应有 9px 分隔线，got=%+v", layout.items[2])
	}
	if layout.items[3].kind != itemSectionHead || !layout.items[3].folded || layout.items[3].height != pickerSectionHeadH {
		t.Fatalf("折叠的 OpenAI 组头应保留 24px 布局高度，got=%+v", layout.items[3])
	}
	if layout.items[4].top != layout.items[3].top+pickerSectionHeadH {
		t.Fatalf("折叠组头后下一组头 top 应紧接其下沿，got=%.1f want=%.1f",
			layout.items[4].top, layout.items[3].top+pickerSectionHeadH)
	}

	snap := pickerSnapshot{
		cat:         cat,
		shownGroups: cat.groups,
		layout:      layout,
		followLabel: "跟随默认模型",
		selectedID:  "legacy/orphan-saved",
	}

	if emptyWin := buildVisibleWindow(pickerSnapshot{}, "pop", 0, 120); len(emptyWin.rows) != 0 || emptyWin.topSpacer != 0 {
		t.Fatalf("空布局应返回零窗口，got=%+v", emptyWin)
	}

	winMid := buildVisibleWindow(snap, "pop", 160, 100)
	if len(winMid.rows) == 0 || len(winMid.rows) >= len(layout.items) {
		t.Fatalf("中部虚拟窗口应仅渲染局部可见行，got=%d total=%d", len(winMid.rows), len(layout.items))
	}
	if winMid.topSpacer <= 0 || winMid.bottomSpacer <= 0 {
		t.Fatalf("中部滚动时首尾占位均应 > 0，top=%.1f bot=%.1f", winMid.topSpacer, winMid.bottomSpacer)
	}

	winEnd := buildVisibleWindow(snap, "pop", 99999, 100)
	if len(winEnd.rows) == 0 || winEnd.bottomSpacer != 0 {
		t.Fatalf("越界偏移应钳制至底部且 bottomSpacer=0，got len=%d bot=%.1f", len(winEnd.rows), winEnd.bottomSpacer)
	}

	// 最小视口回退策略仍归 modelpicker 独立拥有。
	if got := viewportHeightFromCard(70, true); got != pickerRowHeight {
		t.Fatalf("短卡片 searchable 视口高应回退至单行高 %.1f，got=%.1f", pickerRowHeight, got)
	}
	if got := viewportHeightFromCard(0, true); got != pickerMaxHeight-49 {
		t.Fatalf("默认 searchable 视口高应为 %.1f，got=%.1f", pickerMaxHeight-49, got)
	}

	// 通过挂载真实 ScrollView 验证 scrollActiveIntoView 驱动 ScrollTo 的全链路行为。
	st := &State{}
	st.SetActive(len(layout.reachable)-1, false)
	scroll := st.EnsureScroll()
	viewH := ui.NewSignal(float32(100))
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(
			s.Width(280),
			s.Height(func() s.Length { return s.Px(viewH.Get()) }),
		).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Px(layout.totalH)))
		})
	}, 320, 200)
	tt.Frame()

	scrollActiveIntoView(st, layout, viewH.Peek())
	tt.Frame()
	wantBottom := layout.totalH - 100
	if got := scroll.Y(); got != wantBottom {
		t.Fatalf("高亮末行后应滚至底部 %.1f，got=%.1f", wantBottom, got)
	}

	// 目标行已在视口内时偏移保持不变。
	scrollActiveIntoView(st, layout, viewH.Peek())
	tt.Frame()
	if got := scroll.Y(); got != wantBottom {
		t.Fatalf("目标行已在视口内时偏移应保持 %.1f，got=%.1f", wantBottom, got)
	}

	// 高于视口行（viewH=16 < pickerRowHeight=28）：跨越上下沿时上沿优先，上沿对齐后下沿对齐。
	viewH.Set(16)
	targetItem := layout.items[layout.activeToItem[5]]
	st.SetActive(5, false)
	scroll.ScrollTo(0, targetItem.top+6)
	tt.Frame()
	scrollActiveIntoView(st, layout, 16)
	tt.Frame()
	if got := scroll.Y(); got != targetItem.top {
		t.Fatalf("高于视口且跨越上下沿时应优先对齐上沿 %.1f，got=%.1f", targetItem.top, got)
	}
	scrollActiveIntoView(st, layout, 16)
	tt.Frame()
	wantTallBottom := targetItem.top + targetItem.height - 16
	if got := scroll.Y(); got != wantTallBottom {
		t.Fatalf("高于视口且上沿已对齐时应滚至下沿对齐 %.1f，got=%.1f", wantTallBottom, got)
	}
}

func TestModelPickerEntryLongListKeyboardScrollSearchAndOrphan(t *testing.T) {
	opts := makeLargePickerOptions(24)
	st := &State{}
	selectedSig := ui.NewSignal("legacy/orphan-saved")
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(s.Width(s.Fill), s.Padding(24, 32), s.Justify(s.End)).Children(func() {
			BuildTrigger(st, TriggerSpec{
				Key:                "e3-picker-trigger",
				Label:              func() string { return "整理模型" },
				SelectedID:         selectedSig.Get,
				Options:            func() []kit.ModelPickerOption { return opts },
				FollowDefaultLabel: func() string { return "跟随默认模型" },
				Width:              220,
			})
		})
		BuildPopover(st, Spec{
			Key:                "e3-picker-popover",
			Label:              func() string { return "整理模型" },
			SelectedID:         selectedSig.Get,
			Options:            func() []kit.ModelPickerOption { return opts },
			FollowDefaultLabel: func() string { return "跟随默认模型" },
			Reduced:            true,
			OnSelect: func(modelID string) {
				selectedSig.Set(modelID)
			},
		})
	}, 560, 560)

	tt.Frame()
	if err := tt.Click("整理模型"); err != nil {
		t.Fatalf("打开模型选择器失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !st.IsOpen() {
		t.Fatal("模型选择器应已打开")
	}

	// 顶部特殊项（跟随默认 + 孤立已保存模型）存在，末尾离屏行 model-23 未提前挂载。
	for _, want := range []string{"跟随默认模型", "legacy/orphan-saved"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("弹层应展示 %q，texts=%v", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "整理模型 · model-23"); ok {
		t.Fatal("长列表位于顶部时末尾离屏行 model-23 不应被提前挂载")
	}

	// 连续按 ↓ 滚至底部离屏模型（0:跟随默认, 1:孤立模型, 2..25:model-00..23 -> 22 对应 model-20），按 Enter 选中。
	for range 22 {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	if st.Active() != 22 {
		t.Fatalf("连续下移 22 次后 Active 应为 22，got=%d", st.Active())
	}
	if y := st.EnsureScroll().Y(); y <= 0 {
		t.Fatalf("下移至离屏行后滚动偏移应 > 0，got=%.1f", y)
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "整理模型 · model-20"); !ok {
		t.Fatalf("滚动后目标行 model-20 应进入可见窗口，texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if st.IsOpen() || selectedSig.Peek() != "anthropic/model-20" {
		t.Fatalf("按 Enter 后应关闭弹层并选中 anthropic/model-20，got open=%v selected=%q", st.IsOpen(), selectedSig.Peek())
	}

	// 重开并测试搜索收缩与高亮重置 + 切回跟随默认。
	if err := tt.Click("整理模型"); err != nil {
		t.Fatalf("重开模型选择器失败：%v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	st.SetQuery("model-17")
	tt.Frame()
	if st.Active() != 0 {
		t.Fatalf("搜索收缩后 Active 应重置为 0，got=%d", st.Active())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if st.IsOpen() || selectedSig.Peek() != "anthropic/model-17" {
		t.Fatalf("搜索收缩后按 Enter 应选中 anthropic/model-17，got open=%v selected=%q", st.IsOpen(), selectedSig.Peek())
	}

	assertCleanReactive(t, tt)
}
