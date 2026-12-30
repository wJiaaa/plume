// ask_card_motion_test.go 逐帧验证提问卡对勾缩放淡入（单选右侧、多选键帽、「其他」多选）、
// 对勾固定槽位不挤文字不换行、数字键帽 150ms 按压反馈（含重按续时、快速换键、重复按已选键、
// 8/9 选项自定义映射、焦点保护、切卡清理）以及减少动效首帧直达终态。
package shell

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
)

func makeAskCardPA(id, sid, question, mode string, allowCustom bool, opts []workflow.AskOption) *state.PendingApproval {
	return &state.PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		Req:         agent.ApprovalRequest{ID: id, SessionID: sid, Title: question, ToolName: "ask_user"},
		HumanRespCh: make(chan workflow.HumanResponse, 1),
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				Question:         question,
				SelectionMode:    mode,
				AllowCustomInput: allowCustom,
				Options:          opts,
			}},
		},
	}
}

func makeAskWizardSinglePA(id, sid, question string, opts []workflow.AskOption) *state.PendingApproval {
	return &state.PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		Req:         agent.ApprovalRequest{ID: id, SessionID: sid, Title: question, ToolName: "ask_user"},
		HumanRespCh: make(chan workflow.HumanResponse, 1),
		AskPayload: &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{
				{
					ID:            "q1",
					Question:      question,
					SelectionMode: "single",
					Options:       opts,
				},
				{
					ID:            "q2",
					Question:      "确认第二题",
					SelectionMode: "single",
					Options:       []workflow.AskOption{{Label: "继续"}},
				},
			},
		},
	}
}

func askRowKeycapRect(btnBounds ui.Rect) image.Rectangle {
	midY := int(btnBounds.Y + btnBounds.H/2)
	return image.Rect(int(btnBounds.X)+8, midY-15, int(btnBounds.X)+40, midY+15)
}

func askRowRightCheckRect(btnBounds ui.Rect) image.Rectangle {
	midY := int(btnBounds.Y + btnBounds.H/2)
	return image.Rect(int(btnBounds.X+btnBounds.W)-28, midY-10, int(btnBounds.X+btnBounds.W)-8, midY+10)
}

func askRowKeycapInnerRect(btnBounds ui.Rect) image.Rectangle {
	// 避开居中 18×18 复选框四边圆角与按压缩放抗锯齿边缘，只采样复选框深底内部；中心按四舍五入取，舍去小数会偏高到上边缘。
	midY := int(btnBounds.Y + btnBounds.H/2 + 0.5)
	return image.Rect(int(btnBounds.X)+18, midY-6, int(btnBounds.X)+30, midY+6)
}

func inkAndArea(img image.Image, r image.Rectangle, bg color.Color) (ink, area int) {
	r = r.Intersect(img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if d := swapColorDiff(img.At(x, y), bg); d > 0 {
				ink += d
				if d >= 32 {
					area++
				}
			}
		}
	}
	return ink, area
}

func TestAskCardCheckZoomFadeAndFixedSlot(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "提问卡勾选动效与固定槽位像素断言")
	longLabel := "启用统一的增量同步机制并在网络恢复后自动重放未确认的队列条目"
	longDesc := "用于检查固定对勾槽位后，选中前后标题和长说明不会因为右侧出现对勾而发生挤压、抖动或额外换行。"
	for _, mode := range []string{"single_click", "single_key", "multi_click", "multi_key", "reduced_single", "reduced_multi"} {
		t.Run(mode, func(t *testing.T) {
			reduced := strings.HasPrefix(mode, "reduced_")
			isMulti := strings.Contains(mode, "multi")
			selMode := "single"
			if isMulti {
				selMode = "multi"
			}
			h, sess, _ := setupSwapSession(t, true)
			if reduced {
				h.app.Prefs.SetReduceMotion("on")
			}
			opts := []workflow.AskOption{
				{Label: longLabel, Description: longDesc},
				{Label: "保持当前按需拉取策略"},
			}
			var pa *state.PendingApproval
			if isMulti {
				pa = makeAskCardPA("ask-chk-"+mode, sess.ID, "请确认同步方案", selMode, true, opts)
			} else {
				// 单题单选已改为点击直达提交；用双题向导第 1 题验收单选勾选态缩放淡入与固定槽位零回流。
				pa = makeAskWizardSinglePA("ask-chk-"+mode, sess.ID, "请确认同步方案", opts)
			}
			h.app.AgentRuntime.ClearApprovals()
			h.app.AgentRuntime.EnqueueApproval(pa)
			h.app.BumpApprovals()
			notifyTestChatSignals(&h.app.App)
			h.notifyAll()
			h.settle()

			dlgBefore, ok := h.tester.AccessByRole(ui.RoleDialog, locales.AskUserCardTitle())
			if !ok {
				t.Fatalf("应渲染提问卡：%q", h.tester.Texts())
			}
			btnBefore, ok := h.tester.AccessByRole(ui.RoleButton, longLabel)
			if !ok {
				t.Fatalf("应渲染选项按钮：%q", h.tester.Texts())
			}
			lblBefore, ok := h.tester.Find(longLabel)
			if !ok {
				t.Fatal("应找到选项标题文本")
			}
			descBefore, ok := h.tester.Find(longDesc)
			if !ok {
				t.Fatal("应找到选项说明文本")
			}
			checkRect := askRowRightCheckRect(btnBefore.Bounds)
			bgSamplePt := image.Pt(int(btnBefore.Bounds.X+btnBefore.Bounds.W)-4, int(btnBefore.Bounds.Y+btnBefore.Bounds.H/2))
			if isMulti {
				checkRect = askRowKeycapInnerRect(btnBefore.Bounds)
				bgSamplePt = image.Pt(checkRect.Min.X, checkRect.Max.Y-1)
			}

			dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_SHOTS"))
			shot := func(tag string) {
				if dir != "" && (mode == "single_key" || mode == "multi_key" || mode == "reduced_single" || mode == "reduced_multi") {
					prefix := "b2-single"
					if isMulti {
						prefix = "b2-multi"
					}
					if reduced {
						tag = "reduced-f01"
					}
					dumpMenuShot(t, dir, fmt.Sprintf("%s-%s-%s", prefix, tag, dumpTheme()), h.tester)
				}
			}

			// 触发选中：点击或按数字键 1。
			if strings.Contains(mode, "_click") || reduced {
				if err := h.tester.Click(longLabel); err != nil {
					t.Fatalf("点击选项失败：%v", err)
				}
			} else {
				h.tester.Key(0, ui.Key1)
			}

			var imgs []*image.RGBA
			for i := range 22 {
				if i > 0 {
					h.tester.Advance(16 * time.Millisecond)
				}
				img := h.tester.Image()
				imgs = append(imgs, cloneImage(img))

				dlgCur, ok := h.tester.AccessByRole(ui.RoleDialog, locales.AskUserCardTitle())
				if !ok || dlgCur.Bounds != dlgBefore.Bounds {
					t.Fatalf("第 %d 帧卡片外框位置/尺寸不应变化：before=%+v cur=%+v", i+1, dlgBefore.Bounds, dlgCur.Bounds)
				}
				lblCur, _ := h.tester.Find(longLabel)
				descCur, _ := h.tester.Find(longDesc)
				if lblCur != lblBefore || descCur != descBefore {
					t.Fatalf("第 %d 帧固定对勾槽位下文字不得挤压或换行：lbl %+v→%+v desc %+v→%+v", i+1, lblBefore, lblCur, descBefore, descCur)
				}
				if mode == "single_key" || mode == "multi_key" {
					switch i {
					case 0:
						shot("start")
					case 4:
						shot("mid")
					case 20:
						shot("end")
					}
				} else if reduced && i == 0 {
					shot("reduced-f01")
				}
			}
			finalImg := imgs[len(imgs)-1]
			finalBg := finalImg.At(bgSamplePt.X, bgSamplePt.Y)
			finalInk, finalArea := inkAndArea(finalImg, checkRect, finalBg)
			if finalInk == 0 || finalArea == 0 {
				t.Fatalf("终态对勾区域应可见：ink=%d area=%d", finalInk, finalArea)
			}

			if reduced {
				rowRect := image.Rect(int(btnBefore.Bounds.X)-2, int(btnBefore.Bounds.Y)-2, int(btnBefore.Bounds.X+btnBefore.Bounds.W)+2, int(btnBefore.Bounds.Y+btnBefore.Bounds.H)+2)
				if d := slotDiff(imgs[0], finalImg, rowRect); d != 0 {
					t.Fatalf("减少动效第一帧选项行（含键帽与对勾）应与终态完全一致：差 %d 像素", d)
				}
				return
			}

			// 用同一帧的槽位背景采样，消除选项行 HoverAttr 背景过渡对对勾淡入测量的干扰。
			sample := func(img *image.RGBA) (int, int) {
				bg := img.At(bgSamplePt.X, bgSamplePt.Y)
				return inkAndArea(img, checkRect, bg)
			}
			firstInk, firstArea := sample(imgs[0])
			if firstInk >= finalInk || firstArea >= finalArea {
				t.Fatalf("对勾应从低透明度/小缩放起步：f0=(ink:%d,area:%d) final=(ink:%d,area:%d)", firstInk, firstArea, finalInk, finalArea)
			}
			prevInk, prevArea := firstInk, firstArea
			partial := 0
			for i := 1; i < len(imgs); i++ {
				ink, area := sample(imgs[i])
				if ink < prevInk {
					t.Fatalf("第 %d 帧对勾浓度回退：%d → %d", i+1, prevInk, ink)
				}
				if area+2 < prevArea {
					t.Fatalf("第 %d 帧对勾像素面积明显回退：%d → %d", i+1, prevArea, area)
				}
				if ink > firstInk && ink < finalInk {
					partial++
				}
				prevInk, prevArea = ink, area
			}
			if partial < 4 {
				t.Fatalf("对勾应平滑缩放淡入，中间帧仅 %d (f0=%d final=%d)", partial, firstInk, finalInk)
			}

			// 校验多选「其他」行对勾同样走缩放淡入。
			if isMulti && mode == "multi_click" {
				otherBtn, ok := h.tester.AccessByRole(ui.RoleButton, "其他")
				if !ok {
					t.Fatal("多选卡应显示「其他」标签按钮")
				}
				// 「其他」按钮本身为 28×28 居中包裹 18×18 复选框。
				otherInner := image.Rect(int(otherBtn.Bounds.X)+8, int(otherBtn.Bounds.Y)+8, int(otherBtn.Bounds.X)+20, int(otherBtn.Bounds.Y)+20)
				if err := h.tester.Click("其他"); err != nil {
					t.Fatalf("点击「其他」失败：%v", err)
				}
				f0 := cloneImage(h.tester.Image())
				h.tester.Advance(240 * time.Millisecond)
				fEnd := cloneImage(h.tester.Image())
				ink0, area0 := inkAndArea(f0, otherInner, f0.At(otherInner.Min.X, otherInner.Max.Y-1))
				inkE, areaE := inkAndArea(fEnd, otherInner, fEnd.At(otherInner.Min.X, otherInner.Max.Y-1))
				if ink0 >= inkE || area0 >= areaE {
					t.Fatalf("「其他」多选键帽对勾应缩放淡入：f0=(%d,%d) end=(%d,%d)", ink0, area0, inkE, areaE)
				}
			}
		})
	}
}

func TestAskCardKeycapPressTimingAndMappings(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "提问卡键帽按压逐帧像素断言")
	t.Run("repeat_selected_and_extend_timer", func(t *testing.T) {
		h, sess, _ := setupSwapSession(t, true)
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeAskWizardSinglePA("ask-key-repeat", sess.ID, "请选择一项", []workflow.AskOption{
			{Label: "方案 A"},
			{Label: "方案 B"},
		}))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()

		btn1, ok := h.tester.AccessByRole(ui.RoleButton, "方案 A")
		if !ok {
			t.Fatal("应渲染方案 A")
		}
		keyRect1 := askRowKeycapRect(btn1.Bounds)
		// 先选中并稳定，此时再按 Key1 不会改变 selected（maps.Equal），必须仍触发键帽按压反馈。
		if err := h.tester.Click("方案 A"); err != nil {
			t.Fatalf("点击方案 A 失败：%v", err)
		}
		h.settle()
		settled := cloneImage(h.tester.Image())

		h.tester.Key(0, ui.Key1) // 约 t=16ms
		if d := slotDiff(h.tester.Image(), settled, keyRect1); d == 0 {
			t.Fatal("重复按已选数字键 1 应触发键帽按下反馈")
		}
		// 推进至 t=112ms 后重按 Key1，重新计时 150ms。
		h.tester.Advance(96 * time.Millisecond)
		if d := slotDiff(h.tester.Image(), settled, keyRect1); d == 0 {
			t.Fatal("112ms 时键帽 1 仍应处于按下态")
		}
		h.tester.Key(0, ui.Key1) // 约 t=128ms（新倒计时起算）
		// 推进 64ms（距第一次 192ms > 150ms，距第二次 64ms < 150ms）仍应保持按下。
		h.tester.Advance(64 * time.Millisecond)
		if d := slotDiff(h.tester.Image(), settled, keyRect1); d == 0 {
			t.Fatal("重按后旧计时器应被取消，距第二次 64ms 时仍应保持按下")
		}
		// 再推进 128ms（距第二次 192ms > 150ms），键帽应恢复。
		h.tester.Advance(128 * time.Millisecond)
		if d := slotDiff(h.tester.Image(), settled, keyRect1); d != 0 {
			t.Fatalf("重按到期后键帽应完全恢复：差 %d 像素", d)
		}
	})

	t.Run("fast_switch_keys_independent", func(t *testing.T) {
		h, sess, _ := setupSwapSession(t, true)
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeAskCardPA("ask-key-switch", sess.ID, "多选快切", "multi", false, []workflow.AskOption{
			{Label: "第一项"},
			{Label: "第二项"},
		}))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		btn1, _ := h.tester.AccessByRole(ui.RoleButton, "第一项")
		btn2, _ := h.tester.AccessByRole(ui.RoleButton, "第二项")
		kr1, kr2 := askRowKeycapRect(btn1.Bounds), askRowKeycapRect(btn2.Bounds)

		// 先记录未选中终态图（多选按 Key1/Key2 会从选中切换回未选中）。
		unselected := cloneImage(h.tester.Image())
		_ = h.tester.Click("第一项")
		_ = h.tester.Click("第二项")
		h.settle()
		settled := cloneImage(h.tester.Image())

		h.tester.Key(0, ui.Key1) // t1=16ms，取消选中第 1 项并触发键帽 1 按压
		h.tester.Advance(64 * time.Millisecond)
		h.tester.Key(0, ui.Key2) // t1=96ms, t2=16ms
		// 此时两个键帽应同时按下（与未选中终态和已选中终态都不同）。
		if slotDiff(h.tester.Image(), unselected, kr1) == 0 || slotDiff(h.tester.Image(), unselected, kr2) == 0 ||
			slotDiff(h.tester.Image(), settled, kr1) == 0 || slotDiff(h.tester.Image(), settled, kr2) == 0 {
			t.Fatal("快速换键时两个键帽应各自保持按下态")
		}
		// 再推进 80ms：t1=176ms（已过 150ms 恢复到未选中终态），t2=96ms（仍按下）。
		h.tester.Advance(80 * time.Millisecond)
		if d := slotDiff(h.tester.Image(), unselected, kr1); d != 0 {
			t.Fatalf("键帽 1 满 150ms 应恢复到未选中终态：差 %d 像素", d)
		}
		if slotDiff(h.tester.Image(), unselected, kr2) == 0 {
			t.Fatal("键帽 2 未满 150ms 仍应保持按下态")
		}
		// 再推进 80ms：t2=176ms（恢复到未选中终态）。
		h.tester.Advance(80 * time.Millisecond)
		if d := slotDiff(h.tester.Image(), unselected, kr2); d != 0 {
			t.Fatalf("键帽 2 满 150ms 应恢复到未选中终态：差 %d 像素", d)
		}
	})

	for _, tc := range []struct {
		name     string
		optCount int
		key      ui.Key
		wantTxt  string
	}{
		{"eight_options_custom_key_9", 8, ui.Key9, "I"},
		{"nine_options_custom_key_0", 9, ui.Key0, "J"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, sess, _ := setupSwapSession(t, true)
			h.tester.Resize(1200, 980)
			opts := make([]workflow.AskOption, tc.optCount)
			for i := range tc.optCount {
				opts[i] = workflow.AskOption{Label: fmt.Sprintf("选项 %d", i+1)}
			}
			h.app.AgentRuntime.ClearApprovals()
			h.app.AgentRuntime.EnqueueApproval(makeAskCardPA("ask-map-"+tc.name, sess.ID, "测试自定义映射", "single", true, opts))
			h.app.BumpApprovals()
			notifyTestChatSignals(&h.app.App)
			h.notifyAll()
			h.settle()

			otherBtn, ok := h.tester.AccessByRole(ui.RoleButton, "其他")
			if !ok {
				t.Fatal("应渲染「其他」标签")
			}
			if !h.tester.HasText(tc.wantTxt) {
				t.Fatalf("自定义行键帽应显示 %q，texts=%q", tc.wantTxt, h.tester.Texts())
			}
			otherKeyRect := image.Rect(int(otherBtn.Bounds.X)-2, int(otherBtn.Bounds.Y)-2, int(otherBtn.Bounds.X+otherBtn.Bounds.W)+2, int(otherBtn.Bounds.Y+otherBtn.Bounds.H)+2)
			// 先点击其他记录已选中终态，随后从干净状态触发数字键。
			if err := h.tester.Click("其他"); err != nil {
				t.Fatalf("点击「其他」失败: %v", err)
			}
			h.settle()
			settled := cloneImage(h.tester.Image())
			// 重新挂载卡片（未选中态）以测试按键直接聚焦「其他」卸载快捷键子树后定时器仍能复位。
			h.app.AgentRuntime.ClearApprovals()
			h.app.AgentRuntime.EnqueueApproval(makeAskCardPA("ask-map-clean-"+tc.name, sess.ID, "测试自定义映射", "single", true, opts))
			h.app.BumpApprovals()
			notifyTestChatSignals(&h.app.App)
			h.notifyAll()
			h.settle()

			h.tester.Key(0, tc.key)
			if active, _ := h.tester.TextInputActive(); !active {
				t.Fatalf("按 %q 应选中「其他」并聚焦自定义输入框", tc.wantTxt)
			}
			if slotDiff(h.tester.Image(), settled, otherKeyRect) == 0 {
				t.Fatalf("按 %q 聚焦「其他」瞬间键帽应保持按下态（即使快捷键子树即将卸载）", tc.wantTxt)
			}
			h.tester.Advance(192 * time.Millisecond)
			if d := slotDiff(h.tester.Image(), settled, otherKeyRect); d != 0 {
				t.Fatalf("快捷键子树卸载后，自定义行键帽仍应在 150ms 后复位：差 %d 像素", d)
			}
			// 聚焦期间继续按数字键应写入输入框而不是触发键帽反馈。
			h.tester.Key(0, ui.Key1)
			h.tester.Type("56")
			if got := h.tester.TextInputState().Text; got != "56" {
				t.Fatalf("自定义输入框聚焦时应正常输入数字，实际=%q", got)
			}
		})
	}

	t.Run("cleanup_on_card_switch_and_reduced_no_press", func(t *testing.T) {
		h, sess, _ := setupSwapSession(t, true)
		h.app.AgentRuntime.ClearApprovals()
		h.app.AgentRuntime.EnqueueApproval(makeAskWizardSinglePA("ask-clean-1", sess.ID, "第一张卡", []workflow.AskOption{{Label: "甲"}}))
		h.app.AgentRuntime.EnqueueApproval(makeAskWizardSinglePA("ask-clean-2", sess.ID, "第二张卡", []workflow.AskOption{{Label: "乙"}}))
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		h.tester.Key(0, ui.Key1)
		// 未到 150ms 直接换卡并推进 300ms，验证定时器安全清理无异常。
		h.app.AgentRuntime.RemoveApprovalAt(0)
		h.app.BumpApprovals()
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.tester.Advance(300 * time.Millisecond)
		if !h.tester.HasText("第二张卡") {
			t.Fatalf("换卡后应正常显示第二张卡：%q", h.tester.Texts())
		}

		// 减少动效时重复按已选数字键无键帽按下态。
		h.app.Prefs.SetReduceMotion("on")
		notifyTestChatSignals(&h.app.App)
		h.notifyAll()
		h.settle()
		btn, _ := h.tester.AccessByRole(ui.RoleButton, "乙")
		kr := askRowKeycapRect(btn.Bounds)
		_ = h.tester.Click("乙")
		h.settle()
		base := cloneImage(h.tester.Image())
		h.tester.Key(0, ui.Key1)
		if d := slotDiff(h.tester.Image(), base, kr); d != 0 {
			t.Fatalf("减少动效时键帽不应下压变化：差 %d 像素", d)
		}
	})
}
