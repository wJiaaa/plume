// bots_group_fade_shots_test.go 在真实壳下验证拍档群聊顶栏无分隔线、上下渐隐及「回到底部」浮钮可点，
// 并在设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时输出 bots-mid-light/dark、bots-top-light 与 main-mid-light 对照截图。
package shell

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestBotsGroupFadeAndHeaderShots(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	const groupName = "渐隐验收群"
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, groupName)
	for i := range 9 {
		reply := fmt.Sprintf("第 %d 轮回复：这里是一段足够长的说明文字，用来把消息区撑出明显的上下溢出，便于检查顶栏下面与输入框上方的渐隐过渡效果。\n\n- 顶部内容在顶栏下方平滑淡出\n- 底部内容在输入框上方平滑淡出", i+1)
		sendScriptedTurn(t, h, m, call, gid, fmt.Sprintf("@小狐 第 %d 轮验收", i+1), reply, waitUI, fmt.Sprintf("第 %d 轮回复", i+1))
	}
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}

	// 找到消息区中心用于发送真实滚轮事件；dy < 0 向上滚（减小 scrollY），dy > 0 向下滚。
	scrollPt := ui.Point{X: 700, Y: 360}
	scrollUntil := func(what string, dy float32, maxSteps int, stop func() bool) {
		t.Helper()
		for range maxSteps {
			if stop() {
				return
			}
			h.tester.Wheel(scrollPt, 0, dy, false, 0)
			for range 4 {
				h.tester.Advance(16 * time.Millisecond)
				h.tester.Frame()
			}
		}
		if !stop() {
			t.Fatalf("%s 未达预期状态，texts=%q", what, h.tester.Texts())
		}
	}

	// 找到群聊顶栏（已并入主窗口 40px 顶行），计算顶栏下沿像素坐标用于验证无分隔线。
	hdrInfo, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
	if !ok {
		t.Fatal("群页顶栏应有配置按钮")
	}
	hdrBottomY := int(hdrInfo.Bounds.Y + hdrInfo.Bounds.H + (kit.MainToolbarHeight-hdrInfo.Bounds.H)/2 - 1)
	headerTopY := int(hdrInfo.Bounds.Y - (kit.MainToolbarHeight-hdrInfo.Bounds.H)/2)

	// 1. 滚到中间：找一条回复刚好穿过顶栏下沿、底部「回到底部」浮钮出现且底部也有内容淡出。
	// 顶栏收矮至 40px 后，第 7 轮贴到顶栏下沿时下方已不足以触发「回到底部」阈值，改为定位第 6 轮回复。
	scrollUntil("滚到群聊中间", -40, 45, func() bool {
		_, hasBack := h.tester.AccessByRole(ui.RoleButton, m.ChatScrollBottomLabel())
		r, ok := h.tester.Find("第 6 轮回复：这里是一段足够长的说明文字，用来把消息区撑出明显的上下溢出，便于检查顶栏下面与输入框上方的渐隐过渡效果。")
		return hasBack && ok && r.Y < float32(hdrBottomY+6) && r.Y+r.H > float32(hdrBottomY+8)
	})
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	// 验证顶栏底边像素与其内部空白处完全同色（无 1px LineSoft 分隔线）。
	img := h.tester.Image()
	bgRef := img.RGBAAt(int(hdrInfo.Bounds.X)-24, headerTopY+8)
	for _, x := range []int{int(hdrInfo.Bounds.X) - 24, int(hdrInfo.Bounds.X) - 60, int(hdrInfo.Bounds.X) - 120} {
		px := img.RGBAAt(x, hdrBottomY)
		if px != bgRef {
			t.Fatalf("群聊顶栏底边 x=%d y=%d 应无分隔线（ref=%+v），实际 %+v", x, hdrBottomY, bgRef, px)
		}
	}
	if shotDir != "" {
		dumpMenuShot(t, shotDir, "bots-mid-light", h.tester)
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
		h.tester.SetDark(true)
		h.notifyAll()
		h.settle()
		for range 8 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		dumpMenuShot(t, shotDir, "bots-mid-dark", h.tester)
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
		h.tester.SetDark(false)
		h.notifyAll()
		h.settle()
	}

	// 2. 点击真实「回到底部」浮钮，确认在渐隐之上可点并回到最底端。
	backBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.ChatScrollBottomLabel())
	if !ok {
		t.Fatal("滚到中间时应显示「回到底部」浮钮")
	}
	h.tester.ClickAt(backBtn.Bounds.Center())
	waitUI("点击回到底部后按钮收起", func() bool {
		_, hasBack := h.tester.AccessByRole(ui.RoleButton, m.ChatScrollBottomLabel())
		return !hasBack
	})

	// 3. 滚到最顶：第 1 轮完整可见并额外多推几格确保贴死 y=0，顶栏下无分隔线。
	scrollUntil("滚到群聊最顶", -260, 40, func() bool {
		firstR, okFirst := h.tester.Find("@小狐 第 1 轮验收")
		return okFirst && firstR.Y >= float32(hdrBottomY+10)
	})
	for range 6 {
		h.tester.Wheel(scrollPt, 0, -260, false, 0)
		for range 4 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
	}
	h.tester.MoveTo(ui.Point{X: 10, Y: 10})
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	imgTop := h.tester.Image()
	topBgRef := imgTop.RGBAAt(int(hdrInfo.Bounds.X)-24, headerTopY+8)
	if px := imgTop.RGBAAt(int(hdrInfo.Bounds.X)-24, hdrBottomY); px != topBgRef {
		t.Fatalf("滚到顶时顶栏底边应无分隔线（ref=%+v），实际 %+v", topBgRef, px)
	}
	if shotDir != "" {
		dumpMenuShot(t, shotDir, "bots-top-light", h.tester)
	}
}

func TestMainChatMidFadeShot(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	h := newHarness(t)
	m := locales.In("zh-Hans")
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.Title = "渐隐对照会话"
	base := h.now().Add(-20 * time.Minute)
	msgs := make([]*state.ChatMessage, 0, 20)
	for i := range 10 {
		msgs = append(msgs,
			&state.ChatMessage{Id: i*2 + 1, Seq: i * 2, Mine: true, Text: fmt.Sprintf("第 %d 轮主对话对照提问", i+1), Done: true, CreatedAt: base.Add(time.Duration(i*2) * time.Second)},
			&state.ChatMessage{Id: i*2 + 2, Seq: i*2 + 1, Mine: false, Text: fmt.Sprintf("第 %d 轮主对话回复：这里是一段用于对比上下边缘渐隐效果的较长说明文本。\n\n- 顶部内容在顶栏下方淡出\n- 底部内容在输入框上方淡出", i+1), Done: true, CreatedAt: base.Add(time.Duration(i*2+1) * time.Second)},
		)
	}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{Id: sess.ID, Messages: msgs})
	h.app.CommitActiveSession(sess.ID)
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	for range 14 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	vp := &h.app.Views[sess.ID].TranscriptViewport
	midY := vp.ScrollState.MaxY() / 2
	vp.ListEl.HoldPlace()
	vp.ListEl.Element.ScrollTo(0, midY)
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	scrollPt := ui.Point{X: 700, Y: 360}
	for range 20 {
		hit := false
		for i := 1; i <= 10; i++ {
			r, ok := h.tester.Find(fmt.Sprintf("第 %d 轮主对话回复：这里是一段用于对比上下边缘渐隐效果的较长说明文本。", i))
			if ok && r.Y < 58 && r.Y+r.H > 54 {
				hit = true
				break
			}
		}
		if hit {
			break
		}
		h.tester.Wheel(scrollPt, 0, -24, false, 0)
		for range 3 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
	}
	h.tester.MoveTo(ui.Point{X: 10, Y: 10})
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if _, hasBack := h.tester.AccessByRole(ui.RoleButton, m.ChatScrollBottomLabel()); !hasBack {
		t.Fatalf("主对话滚到中间后应显示「回到底部」浮钮，texts=%q", h.tester.Texts())
	}
	if shotDir != "" {
		dumpMenuShot(t, shotDir, "main-mid-light", h.tester)
	}
}
