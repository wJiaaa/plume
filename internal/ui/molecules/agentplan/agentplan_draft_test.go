// agentplan_draft_test.go 无头真渲染验证 Draft 态完整 Arc Agent Plan 交互与微动效：
// 顶栏模型名、原地标题编辑（Enter 保存不失焦/Esc 撤销/空行 Backspace 删步移焦）、
// + Add step 260ms 临界阻尼弹簧滑入、悬停删除 ×、指针拖拽重排与中断清态、
// 手柄 ↑/↓ 与编辑态 Alt+↑/↓ 键盘调序、SelectedStepID 联动高亮、
// Suggested 34ms/chunk 流式浮现 + 1.8s 洗入停钟 0 CPU、以及 Keep planning / Approve plan 双按钮。
package agentplan

import (
	"fmt"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func reorderSlice[T any](items []T, from, to int) []T {
	out := append([]T(nil), items...)
	if from < 0 || from >= len(out) || to < 0 || to >= len(out) || from == to {
		return out
	}
	item := out[from]
	out = append(out[:from], out[from+1:]...)
	out = slices.Insert(out, to, item)
	return out
}

func TestAgentPlanDraftHeaderEditingAddDeleteAndKeyboardReorder(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	keepCount, approveCount := 0, 0
	nextID := 4

	snapSig := ui.NewSignal(&Snapshot{
		Goal:      "Unify plan mode and execution tracker",
		Status:    StatusDraft,
		ModelName: "Claude Sonnet 4.6",
		Steps: []Step{
			{ID: "s1", Title: "Audit existing plan card", HasDetail: true},
			{ID: "s2", Title: "Build draft reorder interactions", HasDetail: true},
			{ID: "s3", Title: "Wire completion report summary"},
		},
	})

	updateSnap := func(fn func(*Snapshot)) {
		cur := *snapSig.Peek()
		cur.Steps = append([]Step(nil), cur.Steps...)
		fn(&cur)
		snapSig.Set(&cur)
	}

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
				Card(Options{
					Key:      "draft-plan",
					Snapshot: func() Snapshot { return *snapSig.Get() },
					Callbacks: Callbacks{
						OnEditStep: func(stepID, newTitle string) {
							updateSnap(func(sn *Snapshot) {
								for i := range sn.Steps {
									if sn.Steps[i].ID == stepID {
										sn.Steps[i].Title = newTitle
									}
								}
							})
						},
						OnAddStep: func(title string) {
							updateSnap(func(sn *Snapshot) {
								sn.Steps = append(sn.Steps, Step{ID: fmt.Sprintf("s%d", nextID), Title: title})
								nextID++
							})
						},
						OnDeleteStep: func(stepID string) {
							updateSnap(func(sn *Snapshot) {
								sn.Steps = slices.DeleteFunc(sn.Steps, func(st Step) bool { return st.ID == stepID })
							})
						},
						OnReorderStep: func(from, to int) {
							updateSnap(func(sn *Snapshot) {
								sn.Steps = reorderSlice(sn.Steps, from, to)
							})
						},
						OnSelectStep: func(stepID string) {
							updateSnap(func(sn *Snapshot) { sn.SelectedStepID = stepID })
						},
						OnKeepPlanning: func() { keepCount++ },
						OnApprove:      func() { approveCount++ },
					},
				})
			})
		})
	}, 560, 560)
	tt.Frame()
	tt.Frame()

	// 1. Draft 顶栏与底部双按钮校验（零 Exec 计数残留）。
	for _, want := range []string{
		"Plan", "3 steps", "Unify plan mode and execution tracker", "Claude Sonnet 4.6",
		"Audit existing plan card", "Add step", "Keep planning", "Approve plan",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Draft 初始态缺少文案 %q，画面=%q", want, tt.Texts())
		}
	}
	if tt.HasText("0 of 3") {
		t.Fatalf("Draft 稳态顶栏不应显示执行计数 0 of 3，画面=%q", tt.Texts())
	}

	// 2. 点击节点详情指示选中右侧联动，不误进编辑态。
	inspectBtn, ok := tt.AccessByRole(ui.RoleButton, "Inspect step: Build draft reorder interactions")
	if !ok {
		t.Fatalf("未找到步骤 2 选中热区，Access=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: inspectBtn.Bounds.X + inspectBtn.Bounds.W/2, Y: inspectBtn.Bounds.Y + inspectBtn.Bounds.H/2})
	tt.Frame()
	if got := snapSig.Peek().SelectedStepID; got != "s2" {
		t.Fatalf("点击步骤 2 应触发 OnSelectStep(s2)，实际=%q", got)
	}
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("仅点击节点详情热区不应自动弹出文本编辑框")
	}

	// 3. 点击步骤标题原地编辑：Enter 保存不失焦、Esc 撤销修改、Alt+↓ 原地调序。
	if err := tt.Click("Audit existing plan card"); err != nil {
		t.Fatalf("点击步骤 1 标题进入编辑失败: %v", err)
	}
	tt.Frame()
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("点击步骤标题应立即进入原地文本编辑态")
	}
	if got := snapSig.Peek().SelectedStepID; got != "s1" {
		t.Fatalf("点击标题编辑应同步联动选中 s1，实际=%q", got)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Audit unified plan card")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := snapSig.Peek().Steps[0].Title; got != "Audit unified plan card" {
		t.Fatalf("按 Enter 应保存修改后的标题，实际=%q", got)
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("按 Enter 保存后应保持聚焦不失焦")
	}

	// 编辑态 Alt+↓ 向下调序（s1: 0 -> 1）且保持编辑焦点。
	tt.Key(ui.Alt, ui.KeyDown)
	tt.Frame()
	if snapSig.Peek().Steps[1].ID != "s1" {
		t.Fatalf("Alt+↓ 应将 s1 移至索引 1，实际顺序=%v", stepIDsOf(snapSig.Peek().Steps))
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("编辑态 Alt+↓ 调序后输入框应保持聚焦")
	}

	// 键入临时文字后按 Esc 撤销，还原为上次保存的标题并退出编辑态。
	tt.Type(" temporary")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := snapSig.Peek().Steps[1].Title; got != "Audit unified plan card" {
		t.Fatalf("按 Esc 应撤销未提交修改并还原标题，实际=%q", got)
	}
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("按 Esc 应退出原地编辑态")
	}

	// 4. 手柄聚焦后按 ↑ 调序（s1: 1 -> 0）。
	handleBtn, ok := tt.AccessByRole(ui.RoleButton, "Drag to reorder: Audit unified plan card")
	if !ok {
		t.Fatalf("未找到 s1 拖拽手柄，画面=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: handleBtn.Bounds.X + handleBtn.Bounds.W/2, Y: handleBtn.Bounds.Y + handleBtn.Bounds.H/2})
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if snapSig.Peek().Steps[0].ID != "s1" {
		t.Fatalf("手柄聚焦按 ↑ 应将 s1 移回索引 0，实际顺序=%v", stepIDsOf(snapSig.Peek().Steps))
	}

	// 5. 指针拖拽重排（拖动 s1 手柄向下超过 s3 并释放 -> s1 移至索引 2）。
	h0, _ := tt.AccessByRole(ui.RoleButton, "Drag to reorder: Audit unified plan card")
	rLast, _ := tt.Find("Wire completion report summary")
	fromPt := ui.Point{X: h0.Bounds.X + h0.Bounds.W/2, Y: h0.Bounds.Y + h0.Bounds.H/2}
	toPt := ui.Point{X: fromPt.X, Y: rLast.Y + rLast.H + 10}
	tt.PressButton(fromPt, 0, 1)
	tt.Frame()
	for step := 1; step <= 6; step++ {
		frac := float32(step) / 6.0
		tt.MoveTo(ui.Point{X: fromPt.X, Y: fromPt.Y + (toPt.Y-fromPt.Y)*frac})
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	tt.ReleaseButton(toPt, 0)
	tt.Frame()
	if got := stepIDsOf(snapSig.Peek().Steps); !slices.Equal(got, []string{"s2", "s3", "s1"}) {
		t.Fatalf("指针拖拽 s1 至尾部后顺序应为 [s2 s3 s1]，实际=%v", got)
	}

	// 6. + Add step：260ms 临界阻尼弹簧滑入输入框 -> Enter 连续添加 -> × 取消收起。
	if err := tt.Click("Add step"); err != nil {
		t.Fatalf("点击 Add step 失败: %v", err)
	}
	tt.Frame()
	var prevH float32
	for i := 0; i < 16; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if inpRect, ok := tt.Find("Describe the step"); ok && inpRect.H > 0 {
			if inpRect.H+1 < prevH {
				t.Fatalf("+ Add step 临界阻尼弹簧展开不应出现回弹收缩：prev=%.1f cur=%.1f", prevH, inpRect.H)
			}
			prevH = inpRect.H
		}
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Describe the step"); !ok {
		t.Fatalf("展开 + Add step 后应呈现占位文案为 Describe the step 的输入框，Access=%v", tt.AccessAll())
	}
	tt.Type("Verify zero-flicker frame timing")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(snapSig.Peek().Steps) != 4 || snapSig.Peek().Steps[3].Title != "Verify zero-flicker frame timing" {
		t.Fatalf("Enter 提交新步骤失败，steps=%+v", snapSig.Peek().Steps)
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("+ Add step 提交一条后应保持输入框聚焦便于继续添加")
	}
	cancelBtn, ok := tt.AccessByRole(ui.RoleButton, "Cancel")
	if !ok {
		t.Fatalf("未找到 + Add step 右侧取消按钮")
	}
	tt.ClickAt(ui.Point{X: cancelBtn.Bounds.X + cancelBtn.Bounds.W/2, Y: cancelBtn.Bounds.Y + cancelBtn.Bounds.H/2})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Describe the step"); ok {
		t.Fatal("点击取消 320ms 后输入框应弹簧收起卸载")
	}

	// 7. 空行 Backspace 删除当前步并将焦点平滑移交至相邻步骤。
	if err := tt.Click("Verify zero-flicker frame timing"); err != nil {
		t.Fatalf("点击第 4 步标题进入编辑失败: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(snapSig.Peek().Steps) != 3 {
		t.Fatalf("空行再按 Backspace 应删除该步，剩余=%d", len(snapSig.Peek().Steps))
	}
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("空行 Backspace 删步后应自动将编辑焦点移交至相邻步骤")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 8. 悬停步骤行点击柔和删除按钮 × 删除步骤。
	s3Rect, ok := tt.Find("Wire completion report summary")
	if !ok {
		t.Fatal("未找到 s3 文本")
	}
	tt.MoveTo(ui.Point{X: s3Rect.X + 20, Y: s3Rect.Y + s3Rect.H/2})
	tt.Frame()
	delBtn, ok := tt.AccessByRole(ui.RoleButton, "Remove step: Wire completion report summary")
	if !ok {
		t.Fatalf("悬停步骤行应呈现柔和删除按钮 ×")
	}
	tt.ClickAt(ui.Point{X: delBtn.Bounds.X + delBtn.Bounds.W/2, Y: delBtn.Bounds.Y + delBtn.Bounds.H/2})
	tt.Frame()
	if len(snapSig.Peek().Steps) != 2 {
		t.Fatalf("点击 × 按钮应删除 s3，剩余=%d", len(snapSig.Peek().Steps))
	}

	// 9. Keep planning -> Reviewing 柔态禁用 -> Approve plan。
	if err := tt.Click("Keep planning"); err != nil {
		t.Fatalf("点击 Keep planning 失败: %v", err)
	}
	if keepCount != 1 {
		t.Fatalf("keepCount=%d want 1", keepCount)
	}
	updateSnap(func(sn *Snapshot) { sn.Reviewing = true })
	tt.Frame()
	if !tt.HasText("Reviewing…") {
		t.Fatalf("Reviewing=true 时应展示 Reviewing… 状态文案，画面=%q", tt.Texts())
	}
	updateSnap(func(sn *Snapshot) { sn.Reviewing = false })
	tt.Frame()
	if err := tt.Click("Approve plan"); err != nil {
		t.Fatalf("点击 Approve plan 失败: %v", err)
	}
	if approveCount != 1 {
		t.Fatalf("approveCount=%d want 1", approveCount)
	}
	assertCleanReactive(t, tt)
}

func TestAgentPlanSuggestedStreamRevealWashAndZeroCPUSettle(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	fullTitle := "Add burst stress benchmark and race checks"

	snapSig := ui.NewSignal(&Snapshot{
		Goal:      "Harden rate limiter",
		Status:    StatusDraft,
		ModelName: "Claude Sonnet 4.6",
		Steps: []Step{
			{ID: "s1", Title: "Implement token bucket"},
		},
	})

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
				Card(Options{
					Key:      "suggest-plan",
					Snapshot: func() Snapshot { return *snapSig.Get() },
				})
			})
		})
	}, 520, 400)
	tt.Frame()
	tt.Frame()

	next := *snapSig.Peek()
	next.Steps = append(append([]Step(nil), next.Steps...), Step{
		ID:        "s2",
		Title:     fullTitle,
		Suggested: true,
	})
	snapSig.Set(&next)
	tt.Frame()

	if !tt.HasText("Suggested") {
		t.Fatalf("Suggested 步骤应展示 Suggested 徽标，画面=%q", tt.Texts())
	}
	if tt.HasText(fullTitle) {
		t.Fatalf("Suggested 步骤首帧应处于 34ms/chunk 流式浮现初期而非瞬间全文出现，chunks=%q 画面=%q", splitRevealChunks(fullTitle), tt.Texts())
	}

	tt.Advance(68 * time.Millisecond)
	tt.Frame()
	midTexts := tt.Texts()
	if tt.HasText(fullTitle) {
		t.Fatalf("68ms 时仅推进前几块，不应已完成全文流现，画面=%q", midTexts)
	}

	tt.Advance(340 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(fullTitle) {
		t.Fatalf("408ms 后 Suggested 完整文案应全部浮现，画面=%q", tt.Texts())
	}
	sugRect, ok := tt.Find(fullTitle)
	if !ok {
		t.Fatal("未找到 Suggested 步骤文本几何")
	}
	washStrip := ui.Rect{X: sugRect.X + sugRect.W - 36, Y: sugRect.Y + 1, W: 32, H: 14}
	pxWashMid := sampleRegionHash(tt.Image(), washStrip)

	tt.Advance(1700 * time.Millisecond)
	tt.Frame()
	pxSettled1 := sampleRegionHash(tt.Image(), washStrip)
	if avgDiff(pxWashMid, pxSettled1) < 1.0 {
		t.Fatalf("Suggested 1.8s 渐消洗入前后底色应有明显变化（diff=%.2f）", avgDiff(pxWashMid, pxSettled1))
	}

	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	pxSettled2 := sampleRegionHash(tt.Image(), washStrip)
	if avgDiff(pxSettled1, pxSettled2) != 0 {
		t.Fatalf("Suggested 流现与 1.8s 洗入停稳后不应再发生像素漂移（diff=%.3f）", avgDiff(pxSettled1, pxSettled2))
	}
	assertCleanReactive(t, tt)
}

func stepIDsOf(steps []Step) []string {
	out := make([]string, len(steps))
	for i, st := range steps {
		out[i] = st.ID
	}
	return out
}
