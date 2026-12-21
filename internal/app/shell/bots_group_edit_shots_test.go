// bots_group_edit_shots_test.go 在真实壳与真实 plume.bots 插件下验证拍档群聊原地编辑的样式对齐、
// 禁用提示、模型实际输入隔离（含拍档早轮自己有效发言），并在设置 PLUME_DUMP_BOTS_GROUP_SHOTS 时输出关键截图。
// 回复内容由 scriptedModel mock 产生。
package shell

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/core/llm"
	uicomposer "plume/internal/ui/engines/richinput/composer"
)

func dumpShotIfSet(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if dir != "" {
		dumpMenuShot(t, dir, name, tt)
	}
}

func flattenLLMHistory(history []llm.Message) string {
	var sb strings.Builder
	for _, msg := range history {
		sb.WriteString(msg.Role)
		sb.WriteString(":")
		for _, c := range msg.Content {
			sb.WriteString(c.Text)
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func TestBotsGroupInlineEditStyleAndShots(t *testing.T) {
	const (
		groupName = "原地编辑群"
		r1User    = "@小狐 第一轮检查登录流程"
		r1Reply   = "第一轮回复：已确认刷新逻辑正常。"
		r2OldUser = "@小狐 第二轮旧问题"
		r2OldRep  = "第二轮旧回复：旧结论会被撤回。"
		r2NewUser = "@小狐 第二轮新问题"
		r2NewRep  = "第二轮新回复：已按新问题重新处理。"
	)
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, groupName)
	sendScriptedTurn(t, h, m, call, gid, r1User, r1Reply, waitUI, r1Reply)
	sendScriptedTurn(t, h, m, call, gid, r2OldUser, r2OldRep, waitUI, r2OldRep)

	// 切浅色并让操作行淡入稳定。
	setMode := func(mode string) {
		src := mygo.ThemeLight
		if mode == "dark" {
			src = mygo.ThemeDark
		}
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, src)
		h.tester.SetDark(mode == "dark")
		h.notifyAll()
		h.settle()
		h.tester.Advance(300 * time.Millisecond)
		h.tester.Frame()
	}
	setMode("light")

	// 1. 悬停非最后一条用户消息（第 1 轮），确认铅笔按钮禁用且悬停提示「只能编辑最后一条消息」。
	u1Box, ok := h.tester.Find(r1User)
	if !ok {
		t.Fatalf("找不到第一轮用户消息：%q", r1User)
	}
	h.tester.MoveTo(u1Box.Center())
	h.tester.Advance(240 * time.Millisecond)
	h.tester.Frame()
	edits := findAccessByRoleName(h.tester, ui.RoleButton, m.BotsEditAgain())
	if len(edits) != 2 {
		t.Fatalf("期望 2 个铅笔按钮，实际 %d 个：%+v", len(edits), edits)
	}
	edit1, edit2 := edits[0], edits[1]
	if edit1.Bounds.Y > edit2.Bounds.Y {
		edit1, edit2 = edit2, edit1
	}
	if !edit1.Disabled || edit2.Disabled {
		t.Fatalf("铅笔启用状态不符：edit1Disabled=%v edit2Disabled=%v", edit1.Disabled, edit2.Disabled)
	}
	h.tester.MoveTo(edit1.Bounds.Center())
	h.tester.Advance(800 * time.Millisecond)
	h.tester.Frame()
	if !h.tester.HasText(m.ChatEditDisabledNotLast()) {
		t.Fatalf("悬停非最后一条用户消息铅笔时应显示提示 %q", m.ChatEditDisabledNotLast())
	}
	dumpShotIfSet(t, shotDir, "disabled-light", h.tester)

	// 2. 悬停最后一条用户消息（第 2 轮）并点击铅笔，原地展开编辑框。
	u2Box, ok := h.tester.Find(r2OldUser)
	if !ok {
		t.Fatalf("找不到第二轮用户消息：%q", r2OldUser)
	}
	h.tester.MoveTo(u2Box.Center())
	h.tester.Advance(240 * time.Millisecond)
	h.tester.Frame()
	edits = findAccessByRoleName(h.tester, ui.RoleButton, m.BotsEditAgain())
	if len(edits) != 2 {
		t.Fatalf("再次读取铅笔按钮数量异常：%d", len(edits))
	}
	edit2 = edits[0]
	if edits[1].Bounds.Y > edit2.Bounds.Y {
		edit2 = edits[1]
	}
	h.tester.ClickAt(edit2.Bounds.Center())
	// 移开鼠标并等待悬停过渡退去，以便在「编辑框聚焦且未悬停、底部输入框失焦且未悬停」下严格对比静止态描边。
	h.tester.MoveTo(ui.Point{X: 10, Y: 10})
	h.settle()
	h.tester.Advance(300 * time.Millisecond)
	h.tester.Frame()

	assertEditMatchesComposer := func(mode string) {
		t.Helper()
		sends := findAccessByRoleName(h.tester, ui.RoleButton, m.CommonSend())
		if len(sends) != 2 {
			t.Fatalf("%s 期望画面中有 2 个「发送」按钮，实际 %d：%+v", mode, len(sends), sends)
		}
		editSend, compSend := sends[0], sends[1]
		if editSend.Bounds.Y > compSend.Bounds.Y {
			editSend, compSend = compSend, editSend
		}
		cancels := findAccessByRoleName(h.tester, ui.RoleButton, m.CommonCancel())
		if len(cancels) != 1 {
			t.Fatalf("%s 期望画面中有 1 个「取消」按钮，实际 %d", mode, len(cancels))
		}
		editCancel := cancels[0]
		assertNearFloat(t, mode+" 编辑框发送键宽度", editSend.Bounds.W, uicomposer.SendButtonSize)
		assertNearFloat(t, mode+" 编辑框发送键高度", editSend.Bounds.H, uicomposer.SendButtonSize)
		assertNearFloat(t, mode+" 编辑框与底部发送键横坐标", editSend.Bounds.X, compSend.Bounds.X)
		assertNearFloat(t, mode+" 编辑框取消键宽度", editCancel.Bounds.W, uicomposer.ToolButtonSize)
		assertNearFloat(t, mode+" 编辑框取消键高度", editCancel.Bounds.H, uicomposer.ToolButtonSize)
		assertNearFloat(t, mode+" 取消键与发送键间距", editSend.Bounds.X-(editCancel.Bounds.X+editCancel.Bounds.W), uicomposer.BarGap)

		editFields := findAccessByRoleName(h.tester, ui.RoleTextField, m.ChatEditMessageLabel())
		compFields := findAccessByRoleName(h.tester, ui.RoleTextField, m.BotsGroupPlaceholder(groupName))
		if len(editFields) != 1 || len(compFields) != 1 {
			t.Fatalf("%s 输入框数量异常：edit=%d comp=%d", mode, len(editFields), len(compFields))
		}
		if !editFields[0].Focused || compFields[0].Focused {
			t.Fatalf("%s 期望编辑框聚焦、底部失焦：edit=%v comp=%v", mode, editFields[0].Focused, compFields[0].Focused)
		}
		img := h.tester.Image()
		// 在发送键上方 10px 的卡片纯底色内部起扫，避开输入框文字与按钮行。
		probeX := int(editFields[0].Bounds.X + editFields[0].Bounds.W/2)
		editMetrics := measureCardVisual(t, img, probeX, int(editSend.Bounds.Y-10))
		compMetrics := measureCardVisual(t, img, probeX, int(compSend.Bounds.Y-10))
		if editStyleColorDiff(editMetrics.bgColor, compMetrics.bgColor) > 3 {
			t.Fatalf("%s 卡片底色不一致：edit=%v comp=%v", mode, editMetrics.bgColor, compMetrics.bgColor)
		}
		if editMetrics.borderWidth != 1 || compMetrics.borderWidth != 1 {
			t.Fatalf("%s 卡片描边宽度应均为 1px：edit=%d comp=%d", mode, editMetrics.borderWidth, compMetrics.borderWidth)
		}
		midX := (editMetrics.leftBorderX + editMetrics.rightBorderX) / 2
		editMid := img.RGBAAt(midX, editMetrics.topBorderY)
		compMid := img.RGBAAt(midX, compMetrics.topBorderY)
		if editStyleColorDiff(editMid, compMid) > 2 {
			t.Fatalf("%s 上边框中点像素不一致（静止态对齐）：edit=%v comp=%v", mode, editMid, compMid)
		}
		for dy := range editMetrics.cornerOffset {
			if editStyleAbsInt(editMetrics.cornerOffset[dy]-compMetrics.cornerOffset[dy]) > 1 {
				t.Fatalf("%s 卡片圆角不一致（dy=%d）：edit=%v comp=%v", mode, dy, editMetrics.cornerOffset, compMetrics.cornerOffset)
			}
		}
	}

	assertEditMatchesComposer("light")
	dumpShotIfSet(t, shotDir, "edit-light", h.tester)

	setMode("dark")
	assertEditMatchesComposer("dark")
	dumpShotIfSet(t, shotDir, "edit-dark", h.tester)

	setMode("light")

	// 3. 修改第二轮内容并回车提交，捕获发给 scriptedModel 的完整 history。
	captured := make(chan string, 4)
	h.model = &scriptedModel{
		next: make(chan string, 1),
		onStream: func(hist []llm.Message) {
			captured <- flattenLLMHistory(hist)
		},
	}
	h.model.next <- r2NewRep
	close(h.model.next)

	editFields := findAccessByRoleName(h.tester, ui.RoleTextField, m.ChatEditMessageLabel())
	h.tester.ClickAt(ui.Point{X: editFields[0].Bounds.X + 24, Y: editFields[0].Bounds.Y + 18})
	h.tester.Key(ui.Cmd, ui.KeyA)
	h.tester.Key(0, ui.KeyBackspace)
	h.tester.Type(r2NewUser)
	h.settle()
	h.tester.Key(0, ui.KeyEnter)

	waitUI("新回复完成", func() bool {
		return h.tester.HasText(r2NewRep) && !h.tester.HasText(m.BotsJobRunning())
	})
	h.settle()
	h.tester.Advance(240 * time.Millisecond)
	h.tester.Frame()

	// 旧问题与旧回复消失，早轮与新轮保留。
	if h.tester.HasText(r2OldUser) || h.tester.HasText(r2OldRep) {
		t.Fatalf("提交原地编辑后不应再显示旧问题或旧回复")
	}
	if !h.tester.HasText(r1User) || !h.tester.HasText(r1Reply) || !h.tester.HasText(r2NewUser) || !h.tester.HasText(r2NewRep) {
		t.Fatalf("提交原地编辑后应保留早轮并显示新轮内容")
	}

	select {
	case prompt := <-captured:
		if strings.Contains(prompt, r2OldUser) || strings.Contains(prompt, r2OldRep) {
			t.Fatalf("模型实际输入不应包含被撤回的旧问题或旧回复：%s", prompt)
		}
		if !strings.Contains(prompt, r1User) || !strings.Contains(prompt, r1Reply) {
			t.Fatalf("新会话首次补上下文应包含早轮有效内容（含该拍档自己早轮发言）：%s", prompt)
		}
		if !strings.Contains(prompt, r2NewUser) {
			t.Fatalf("模型实际输入应包含编辑后的新问题：%s", prompt)
		}
	default:
		t.Fatal("未捕获到 scriptedModel 收到的输入历史")
	}

	dumpShotIfSet(t, shotDir, "after-light", h.tester)
}
