// panel_toggle_scroll_jump_test.go 逐帧检查群聊与主对话在停在底部跟随时开/关右侧面板：
// 最后一条操作行底边到输入框顶边的净距恒定（误差 <= 0.5pt），打开时消息纵坐标只减不增、关闭时只增不减；
// 减少动效时一步到位。设置 PLUME_DUMP_BOTS_GROUP_SHOTS 时输出打开面板过程的逐帧浅色截图。
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskbridge "plume/internal/app/desktop/bridge"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	collabbots "plume/internal/plugin/builtin/collab/bots"
)

func dumpFrameIfSet(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if dir != "" {
		dumpMenuShot(t, dir, name, tt)
	}
}

func longWrapParagraph(prefix string, idx int) string {
	return fmt.Sprintf(
		"%s第 %02d 轮回复：这里放一段足够长、在窗口右侧面板展开变窄后会自然折成多行的中文说明内容，"+
			"用来真实触发每一帧的文字重新换行与内容高度增长，检查贴底跟随是否在同一帧内保持稳定而不先掉下去再弹回。",
		prefix, idx,
	)
}

func TestBotsGroupPanelToggleKeepsBottomSteady(t *testing.T) {
	const groupName = "防跳群"
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	m := locales.In("zh-Hans")
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("off")
	h.app.Prefs.SetPanelWidth(420)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	h.applyUntil("拍档插件就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == botsPluginID {
				return e.Phase == "ready"
			}
		}
		return false
	})
	h.app.actions.OpenRailPage(botsPageSurface)
	h.notifyAll()
	env := &roundTripEnv{t: t, h: h, pluginRT: pluginRT}
	var instGen string
	var mountSeq uint64
	if err := env.runPumped("拍档页挂载", func(ctx context.Context) error {
		var wErr error
		instGen, mountSeq, _, wErr = h.app.pluginUIMgr.WaitSurfaceIdentity(ctx, botsPluginID, botsPageSurface)
		return wErr
	}); err != nil {
		t.Fatalf("拍档页没挂上：%v", err)
	}
	call := func(method string, args any, out any) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		res, err := env.invokeMountedRPC(botsPluginID, instGen, mountSeq, pluginapi.UIRPCRequest{SurfaceID: botsPageSurface, Method: method, Args: raw})
		if err != nil {
			t.Fatalf("%s 失败：%v", method, err)
		}
		if out != nil {
			if err := json.Unmarshal(res, out); err != nil {
				t.Fatalf("%s 解析失败：%v", method, err)
			}
		}
	}
	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": "test/model", "memoryOff": true}, &res)
		return res.Bot.ID
	}
	foxID, catID := newBot("大天才", "fox"), newBot("小猫", "cat")
	var gRes struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": groupName, "members": []string{foxID, catID}, "owner": foxID}, &gRes)
	gid := gRes.Group.ID

	at := time.Now().Add(-15 * time.Minute).UnixMilli()
	var msgs []collabbots.GroupMessage
	seq := int64(1)
	for i := 1; i <= 10; i++ {
		msgs = append(msgs, collabbots.GroupMessage{Seq: seq, Author: collabbots.AuthorUser, Text: fmt.Sprintf("第 %02d 轮提问", i), At: at + seq*1000})
		seq++
		author := foxID
		if i%2 == 0 {
			author = catID
		}
		msgs = append(msgs, collabbots.GroupMessage{Seq: seq, Author: author, Text: longWrapParagraph("群聊", i), At: at + seq*1000, Round: seq - 1, ReplyTo: seq - 1, By: collabbots.AuthorUser})
		seq++
	}
	seedBotsGroupTimelineFile(t, h.app.DataDir, gid, msgs)
	h.applyUntil("群出现在侧栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupName)
	})
	if err := h.tester.Click(groupName); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("长群聊加载完成", func() bool {
		h.tester.Frame()
		return h.tester.HasText("第 10 轮回复") || h.tester.HasText("群聊第 10 轮回复")
	})
	for range 20 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}

	groupCardTop := func() float32 {
		t.Helper()
		info, ok := h.tester.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder(groupName))
		if !ok {
			t.Fatal("找不到群输入框")
		}
		img := h.tester.Image()
		x := int(info.Bounds.X + info.Bounds.W/2)
		inner := img.At(x, int(info.Bounds.Y)-1)
		y := int(info.Bounds.Y) - 1
		for y > 100 && swapColorDiff(img.At(x, y), inner) == 0 {
			y--
		}
		if y <= 100 {
			t.Fatalf("未找到群输入框顶描边线（tfY=%.1f）", info.Bounds.Y)
		}
		return float32(y)
	}
	lastCopyBot := func() (float32, bool) {
		btn, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			return 0, false
		}
		return btn.Y + btn.H, true
	}
	openBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	if !ok {
		t.Fatalf("找不到打开右侧面板按钮 %q", m.PanelToggleOpen())
	}

	baseTop := groupCardTop()
	baseCopyBot, ok := lastCopyBot()
	if !ok {
		t.Fatal("找不到最后一条常显复制按钮")
	}
	anchor10 := longWrapParagraph("群聊", 10)
	anchor09 := longWrapParagraph("群聊", 9)
	findMsgY := func(txt string) (float32, bool) {
		r, ok := h.tester.Find(txt)
		if !ok {
			return 0, false
		}
		return r.Y, true
	}
	base10Y, ok10 := findMsgY(anchor10)
	base09Y, ok09 := findMsgY(anchor09)
	if !ok10 || !ok09 {
		t.Fatalf("找不到追踪消息：ok10=%v ok09=%v", ok10, ok09)
	}
	baseGap := baseTop - baseCopyBot
	t.Logf("bots initial: copyBot=%.2f inputTop=%.2f gap=%.2f msg9Y=%.2f msg10Y=%.2f", baseCopyBot, baseTop, baseGap, base09Y, base10Y)

	// 1. 打开右侧面板（逐帧检查净距、底部按钮与正文纵坐标单调只减不增）。
	h.tester.ClickAt(openBtn.Bounds.Center())
	prevBot, prev9, prev10 := baseCopyBot, base09Y, base10Y
	dumpFrameIfSet(t, shotDir, "a4-group-open-f00", h.tester)
	var pickedShots []int
	for f := 1; f <= 45; f++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		curTop := groupCardTop()
		curBot, ok := lastCopyBot()
		if !ok {
			t.Errorf("打开第 %d 帧找不到最后一条复制按钮", f)
			continue
		}
		gap := curTop - curBot
		if math.Abs(float64(gap-baseGap)) > 0.5 {
			t.Errorf("打开第 %d 帧净距变化：got=%.2f base=%.2f (delta=%.2f copyBot=%.2f inputTop=%.2f)",
				f, gap, baseGap, gap-baseGap, curBot, curTop)
		}
		if curBot > prevBot+0.5 {
			t.Errorf("打开第 %d 帧底部操作行往下跳（反向）：prevBot=%.2f curBot=%.2f (delta=+%.2f)",
				f, prevBot, curBot, curBot-prevBot)
		}
		cur9, ok9 := findMsgY(anchor09)
		cur10, ok10 := findMsgY(anchor10)
		if ok10 && cur10 > prev10+0.5 {
			t.Errorf("打开第 %d 帧第10轮正文往下跳（反向）：prev=%.2f cur=%.2f (delta=+%.2f)", f, prev10, cur10, cur10-prev10)
		}
		if ok9 && cur9 > prev9+0.5 {
			t.Errorf("打开第 %d 帧第9轮正文往下跳（反向）：prev=%.2f cur=%.2f (delta=+%.2f)", f, prev9, cur9, cur9-prev9)
		}
		if ok10 && cur10 < prev10-0.5 && len(pickedShots) < 5 {
			pickedShots = append(pickedShots, f)
			dumpFrameIfSet(t, shotDir, fmt.Sprintf("a4-group-open-f%02d", f), h.tester)
		}
		prevBot = curBot
		if ok9 {
			prev9 = cur9
		}
		if ok10 {
			prev10 = cur10
		}
	}
	dumpFrameIfSet(t, shotDir, "a4-group-open-settled", h.tester)

	// 2. 关闭右侧面板（逐帧检查净距、底部按钮与正文纵坐标单调只增不减）。
	closeBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleClose())
	if !ok {
		t.Fatalf("找不到关闭右侧面板按钮 %q", m.PanelToggleClose())
	}
	h.tester.ClickAt(closeBtn.Bounds.Center())
	for f := 1; f <= 45; f++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		curTop := groupCardTop()
		curBot, ok := lastCopyBot()
		if !ok {
			t.Errorf("关闭第 %d 帧找不到最后一条复制按钮", f)
			continue
		}
		gap := curTop - curBot
		if math.Abs(float64(gap-baseGap)) > 0.5 {
			t.Errorf("关闭第 %d 帧净距变化：got=%.2f base=%.2f (delta=%.2f)", f, gap, baseGap, gap-baseGap)
		}
		if curBot < prevBot-0.5 {
			t.Errorf("关闭第 %d 帧底部操作行往上跳（反向）：prevBot=%.2f curBot=%.2f (delta=%.2f)",
				f, prevBot, curBot, curBot-prevBot)
		}
		cur9, ok9 := findMsgY(anchor09)
		cur10, ok10 := findMsgY(anchor10)
		if ok10 && cur10 < prev10-0.5 {
			t.Errorf("关闭第 %d 帧第10轮正文往上跳（反向）：prev=%.2f cur=%.2f (delta=%.2f)", f, prev10, cur10, cur10-prev10)
		}
		if ok9 && cur9 < prev9-0.5 {
			t.Errorf("关闭第 %d 帧第9轮正文往上跳（反向）：prev=%.2f cur=%.2f (delta=%.2f)", f, prev9, cur9, cur9-prev9)
		}
		prevBot = curBot
		if ok9 {
			prev9 = cur9
		}
		if ok10 {
			prev10 = cur10
		}
	}

	// 3. 拖动窗口缩放宽度（逐帧变窄再变宽），净距恒定。
	for _, w := range []float32{1100, 960, 820, 680, 920, 1280} {
		h.tester.Resize(w, 760)
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		curTop := groupCardTop()
		curBot, ok := lastCopyBot()
		if !ok {
			t.Fatalf("Resize(%.0f) 找不到复制按钮", w)
		}
		if math.Abs(float64((curTop-curBot)-baseGap)) > 0.5 {
			t.Errorf("Resize(%.0f) 净距变化：got=%.2f base=%.2f", w, curTop-curBot, baseGap)
		}
	}

	// 4. 开关左侧边栏（逐帧检查净距恒定）。
	for _, phase := range []string{"close-sidebar", "open-sidebar"} {
		deskbridge.ToggleSidebarClean(&h.app.App)
		for f := 1; f <= 30; f++ {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
			curTop := groupCardTop()
			curBot, ok := lastCopyBot()
			if !ok {
				t.Errorf("%s 第 %d 帧找不到复制按钮", phase, f)
				continue
			}
			if math.Abs(float64((curTop-curBot)-baseGap)) > 0.5 {
				t.Errorf("%s 第 %d 帧净距变化：got=%.2f base=%.2f", phase, f, curTop-curBot, baseGap)
			}
		}
	}

	// 5. 减少动效时首帧一步到位。
	h.app.Prefs.SetReduceMotion("on")
	h.app.Signals.Notify()
	h.settle()
	openBtn, _ = h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	h.tester.ClickAt(openBtn.Bounds.Center())
	h.tester.Advance(16 * time.Millisecond)
	h.tester.Frame()
	if curTop := groupCardTop(); true {
		curBot, ok := lastCopyBot()
		if !ok {
			t.Fatal("减少动效打开首帧找不到复制按钮")
		}
		if math.Abs(float64((curTop-curBot)-baseGap)) > 0.5 {
			t.Errorf("减少动效打开首帧净距未一步到位：got=%.2f want=%.2f", curTop-curBot, baseGap)
		}
		first10, _ := findMsgY(anchor10)
		firstBot := curBot
		for range 10 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		if settledBot, _ := lastCopyBot(); math.Abs(float64(settledBot-firstBot)) > 0.5 {
			t.Errorf("减少动效打开首帧未一步到位：firstBot=%.2f settledBot=%.2f", firstBot, settledBot)
		}
		if settled10, ok := findMsgY(anchor10); ok && math.Abs(float64(settled10-first10)) > 0.5 {
			t.Errorf("减少动效打开首帧第10轮正文未一步到位：first=%.2f settled=%.2f", first10, settled10)
		}
	}
}

func TestMainChatPanelToggleKeepsBottomSteady(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("off")
	h.app.Prefs.SetPanelWidth(420)
	m := locales.In("zh-Hans")
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	base := h.now().Add(-20 * time.Minute)
	var msgs []*state.ChatMessage
	id := 1
	for i := 1; i <= 10; i++ {
		msgs = append(msgs, &state.ChatMessage{
			Id: id, Seq: id - 1, Mine: true, Text: fmt.Sprintf("第 %02d 轮提问", i), Done: true, CreatedAt: base.Add(time.Duration(id) * time.Second),
		})
		id++
		msgs = append(msgs, &state.ChatMessage{
			Id: id, Seq: id - 1, Mine: false, Text: longWrapParagraph("主对话", i), Done: true, CreatedAt: base.Add(time.Duration(id) * time.Second),
		})
		id++
	}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{Id: sess.ID, Messages: msgs})
	h.app.CommitActiveSession(sess.ID)
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	for range 20 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	scroll := h.app.TranscriptViewportFor(h.app.ActivePane(), h.app.Views[sess.ID]).ScrollState
	scroll.ScrollTo(0, scroll.MaxY())
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	composerTop := func() float32 {
		return h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds().Y
	}
	lastCopyBot := func() (float32, bool) {
		btn, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			return 0, false
		}
		return btn.Y + btn.H, true
	}
	baseTop := composerTop()
	baseBot, ok := lastCopyBot()
	if !ok {
		t.Fatal("主对话找不到最后一条复制按钮")
	}
	anchor10 := longWrapParagraph("主对话", 10)
	anchor09 := longWrapParagraph("主对话", 9)
	findMsgY := func(txt string) (float32, bool) {
		r, ok := h.tester.Find(txt)
		if !ok {
			return 0, false
		}
		return r.Y, true
	}
	base10Y, ok10 := findMsgY(anchor10)
	base09Y, ok09 := findMsgY(anchor09)
	if !ok10 || !ok09 {
		t.Fatalf("主对话找不到追踪消息：ok10=%v ok09=%v", ok10, ok09)
	}
	baseGap := baseTop - baseBot
	t.Logf("main initial: copyBot=%.2f composerTop=%.2f gap=%.2f maxY=%.2f y=%.2f msg9Y=%.2f msg10Y=%.2f",
		baseBot, baseTop, baseGap, scroll.MaxY(), scroll.Y(), base09Y, base10Y)

	openBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	if !ok {
		t.Fatalf("找不到打开右侧面板按钮 %q", m.PanelToggleOpen())
	}
	h.tester.ClickAt(openBtn.Bounds.Center())
	prevBot, prev9, prev10 := baseBot, base09Y, base10Y
	for f := 1; f <= 45; f++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		curTop := composerTop()
		curBot, ok := lastCopyBot()
		if !ok {
			t.Errorf("主对话打开第 %d 帧找不到最后一条复制按钮", f)
			continue
		}
		gap := curTop - curBot
		if math.Abs(float64(gap-baseGap)) > 0.5 {
			t.Errorf("主对话打开第 %d 帧净距变化：got=%.2f base=%.2f (delta=%.2f copyBot=%.2f composerTop=%.2f maxY=%.2f y=%.2f)",
				f, gap, baseGap, gap-baseGap, curBot, curTop, scroll.MaxY(), scroll.Y())
		}
		if curBot > prevBot+0.5 {
			t.Errorf("主对话打开第 %d 帧底部操作行往下跳（反向）：prevBot=%.2f curBot=%.2f (delta=+%.2f)",
				f, prevBot, curBot, curBot-prevBot)
		}
		cur9, ok9 := findMsgY(anchor09)
		cur10, ok10 := findMsgY(anchor10)
		if ok10 && cur10 > prev10+0.5 {
			t.Errorf("主对话打开第 %d 帧第10轮正文往下跳（反向）：prev=%.2f cur=%.2f (delta=+%.2f)", f, prev10, cur10, cur10-prev10)
		}
		if ok9 && cur9 > prev9+0.5 {
			t.Errorf("主对话打开第 %d 帧第9轮正文往下跳（反向）：prev=%.2f cur=%.2f (delta=+%.2f)", f, prev9, cur9, cur9-prev9)
		}
		prevBot = curBot
		if ok9 {
			prev9 = cur9
		}
		if ok10 {
			prev10 = cur10
		}
	}

	closeBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleClose())
	if !ok {
		t.Fatalf("找不到关闭右侧面板按钮 %q", m.PanelToggleClose())
	}
	h.tester.ClickAt(closeBtn.Bounds.Center())
	for f := 1; f <= 45; f++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		curTop := composerTop()
		curBot, ok := lastCopyBot()
		if !ok {
			t.Errorf("主对话关闭第 %d 帧找不到最后一条复制按钮", f)
			continue
		}
		gap := curTop - curBot
		if math.Abs(float64(gap-baseGap)) > 0.5 {
			t.Errorf("主对话关闭第 %d 帧净距变化：got=%.2f base=%.2f (delta=%.2f)", f, gap, baseGap, gap-baseGap)
		}
		if curBot < prevBot-0.5 {
			t.Errorf("主对话关闭第 %d 帧底部操作行往上跳（反向）：prevBot=%.2f curBot=%.2f (delta=%.2f)",
				f, prevBot, curBot, curBot-prevBot)
		}
		cur9, ok9 := findMsgY(anchor09)
		cur10, ok10 := findMsgY(anchor10)
		if ok10 && cur10 < prev10-0.5 {
			t.Errorf("主对话关闭第 %d 帧第10轮正文往上跳（反向）：prev=%.2f cur=%.2f (delta=%.2f)", f, prev10, cur10, cur10-prev10)
		}
		if ok9 && cur9 < prev9-0.5 {
			t.Errorf("主对话关闭第 %d 帧第9轮正文往上跳（反向）：prev=%.2f cur=%.2f (delta=%.2f)", f, prev9, cur9, cur9-prev9)
		}
		prevBot = curBot
		if ok9 {
			prev9 = cur9
		}
		if ok10 {
			prev10 = cur10
		}
	}

	// 减少动效时首帧一步到位。
	h.app.Prefs.SetReduceMotion("on")
	h.app.Signals.Notify()
	h.settle()
	openBtn, _ = h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	h.tester.ClickAt(openBtn.Bounds.Center())
	h.tester.Advance(16 * time.Millisecond)
	h.tester.Frame()
	firstTop, firstBot := composerTop(), float32(0)
	if b, ok := lastCopyBot(); !ok {
		t.Fatal("主对话减少动效打开首帧找不到复制按钮")
	} else {
		firstBot = b
	}
	first10, _ := findMsgY(anchor10)
	if math.Abs(float64((firstTop-firstBot)-baseGap)) > 0.5 {
		t.Errorf("主对话减少动效打开首帧净距未一步到位：got=%.2f want=%.2f", firstTop-firstBot, baseGap)
	}
	for range 10 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if settledBot, _ := lastCopyBot(); math.Abs(float64(settledBot-firstBot)) > 0.5 {
		t.Errorf("主对话减少动效打开首帧未一步到位：firstBot=%.2f settledBot=%.2f", firstBot, settledBot)
	}
	if settled10, ok := findMsgY(anchor10); ok && math.Abs(float64(settled10-first10)) > 0.5 {
		t.Errorf("主对话减少动效打开首帧第10轮正文未一步到位：first=%.2f settled=%.2f", first10, settled10)
	}
}
