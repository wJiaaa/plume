// bots_group_bottom_gap_test.go 真渲染测量群聊 A3 滚到底时最后一条消息（含占位操作行）底边到输入框顶边的净距（34px，对齐主对话），
// 覆盖长对话、窄窗、输入框换行变高、请求卡出现与退场；同时用同一段对话在主对话和群聊输出浅色/深色并排对比截图。
package shell

import (
	"context"
	"encoding/json"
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

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
)

func openScriptedBotsGroup(t *testing.T, groupName string) (h *harness, m locales.Messages, call func(string, any, any), gid, foxID, catID string, waitUI func(string, func() bool)) {
	t.Helper()
	m = locales.In("zh-Hans")
	h = newHarness(t)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	h.applyUntil("拍档插件就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == botsPluginID {
				return e.Phase == "ready"
			}
		}
		return false
	})
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()
	active, ok := h.app.ActiveModel()
	if !ok {
		t.Fatal("测试网关没给出可用的文本模型")
	}
	modelID := active.Id
	waitUI = func(what string, cond func() bool) {
		t.Helper()
		h.applyUntil(what, func() bool {
			h.tester.Frame()
			return cond()
		})
	}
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
	call = func(method string, args any, out any) {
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
				t.Fatalf("%s 返回解析失败：%v %s", method, err, res)
			}
		}
	}
	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("建拍档 %s 没拿到 ID", name)
		}
		return res.Bot.ID
	}
	foxID, catID = newBot("小狐", "fox"), newBot("小猫", "cat")
	var gRes struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": groupName, "members": []string{foxID, catID}, "owner": foxID}, &gRes)
	gid = gRes.Group.ID
	waitUI("群出现在侧栏", func() bool { return h.tester.HasText(groupName) })
	if err := h.tester.Click(groupName); err != nil {
		t.Fatal(err)
	}
	return h, m, call, gid, foxID, catID, waitUI
}

func sendScriptedTurn(t *testing.T, h *harness, m locales.Messages, call func(string, any, any), gid, userText, reply string, waitUI func(string, func() bool), marker string) {
	t.Helper()
	h.model = &scriptedModel{next: make(chan string, 1)}
	h.model.next <- reply
	close(h.model.next)
	call("bots.group.send", map[string]any{"id": gid, "text": userText}, nil)
	waitUI("回复完成:"+marker, func() bool {
		return h.tester.HasText(marker) && !h.tester.HasText(m.BotsJobRunning())
	})
	h.settle()
}

func TestBotsGroupBottomGapMatchesMainChat(t *testing.T) {
	const groupName = "留白群"
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, groupName)
	for i := range 6 {
		userMsg := fmt.Sprintf("@小狐 第 %d 轮", i+1)
		reply := fmt.Sprintf("第 %d 轮回复，包含足够内容用于撑满滚动视口并测试滚到底净距。", i+1)
		if i == 5 {
			// 最后一轮须填满发消息触发的锚定留白，测的才是填满贴底后的真实净距。
			reply += "\n\n" + strings.Repeat("补齐锚定留白用于验证贴底净距。\n\n", 10)
		}
		marker := fmt.Sprintf("第 %d 轮回复", i+1)
		sendScriptedTurn(t, h, m, call, gid, userMsg, reply, waitUI, marker)
	}
	// 等长消息流滚动稳定贴底。
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	assertGap := func(scene string, targetY float32, wantMin, wantMax float32) {
		t.Helper()
		copyBtn, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			t.Fatalf("%s 找不到最后一条复制按钮", scene)
		}
		gap := targetY - (copyBtn.Y + copyBtn.H)
		t.Logf("%s: copyBot=%.2f targetY=%.2f gap=%.2f", scene, copyBtn.Y+copyBtn.H, targetY, gap)
		if gap < wantMin || gap > wantMax {
			t.Fatalf("%s 净距不符：got=%.2f want=[%.1f,%.1f] (copyBot=%.2f targetY=%.2f)", scene, gap, wantMin, wantMax, copyBtn.Y+copyBtn.H, targetY)
		}
	}
	// 1. 常规窗口滚到底：从 TextField 上方纯白内部往上跳过空白，找到输入框外框的 1px 顶描边线。
	cardTop := func() float32 {
		t.Helper()
		info, ok := h.tester.AccessByRole(ui.RoleTextField, m.BotsGroupPlaceholder(groupName))
		if !ok {
			t.Fatal("找不到群输入框")
		}
		img := h.tester.Image()
		x := int(info.Bounds.X + info.Bounds.W/2)
		inner := img.At(x, int(info.Bounds.Y)-1)
		y := int(info.Bounds.Y) - 1
		// 先跳过文本框上方的卡片内白底，命中 1px 顶描边线。
		for y > 100 && swapColorDiff(img.At(x, y), inner) == 0 {
			y--
		}
		if y <= 100 {
			t.Fatalf("未找到群输入框外框顶边线（tfY=%.1f）", info.Bounds.Y)
		}
		return float32(y)
	}
	cTop := cardTop()
	assertGap("standard", cTop, 33, 35)
	if shotDir != "" {
		dumpMenuShot(t, shotDir, "a3-group-scroll-light", h.tester)
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
		h.tester.SetDark(true)
		h.notifyAll()
		h.settle()
		dumpMenuShot(t, shotDir, "a3-group-scroll-dark", h.tester)
		appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeLight)
		h.tester.SetDark(false)
		h.notifyAll()
		h.settle()
	}

	// 2. 窄窗
	h.tester.Resize(560, 760)
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	assertGap("narrow-560", cardTop(), 33, 35)
	h.tester.Resize(1280, 760)
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}

	// 3. 输入框换行变高
	if err := h.tester.Focus(m.BotsGroupPlaceholder(groupName)); err == nil {
		h.tester.Type("第一行\n第二行\n第三行\n第四行")
		for range 12 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		assertGap("multiline-input", cardTop(), 33, 35)
	}

	// 4. 请求卡出现与退场
	var gState struct {
		Rounds []struct {
			Jobs []struct {
				SessionID string `json:"sessionId"`
			} `json:"jobs"`
		} `json:"rounds"`
	}
	call("bots.group.state", map[string]any{"id": gid}, &gState)
	var botSID string
	for _, r := range gState.Rounds {
		for _, j := range r.Jobs {
			if j.SessionID != "" {
				botSID = j.SessionID
			}
		}
	}
	if botSID == "" {
		t.Fatal("找不到成员会话 ID")
	}
	h.app.AgentRuntime.Approvals = []*state.PendingApproval{{
		Kind: statewf.RequestKindApproval,
		Req: agent.ApprovalRequest{
			ID: "a3-gap-req", SessionID: botSID, ToolName: "bash",
			Title: m.ToolAskBashTitle(), Summary: "echo gap", Detail: "echo gap",
		},
		RespCh: make(chan agent.ApprovalDecision, 1),
	}}
	h.app.BumpApprovals()
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	for range 20 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	dlg, ok := h.tester.AccessByRole(ui.RoleDialog, m.ApprovalDialogLabel(m.ToolAskBashTitle()))
	if !ok {
		t.Fatal("请求卡应出现在群输入框上方")
	}
	assertGap("with-request-card", dlg.Bounds.Y, 33, 35)
	if gapCard := cardTop() - (dlg.Bounds.Y + dlg.Bounds.H); gapCard < 7 || gapCard > 9 {
		t.Fatalf("请求卡底边到输入框顶边应为 8px，实际 %.2f", gapCard)
	}
	// 请求卡退场后恢复 34px。
	h.app.AgentRuntime.Approvals = nil
	h.app.BumpApprovals()
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	for range 25 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	assertGap("after-request-exit", cardTop(), 33, 35)
}

func TestBotsGroupSideBySideComparisonShots(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if shotDir == "" {
		t.Skip("未设置 PLUME_DUMP_BOTS_GROUP_SHOTS")
	}
	// 1. 主对话：同一段 5 条对话（浅色、深色）。
	for _, tc := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		h, _, _ := setupParityMainChat(t, tc.dark)
		dumpMenuShot(t, shotDir, "side-main-"+tc.name, h.tester)
		h.tester.Close()
	}
	// 2. 群聊：同一段 5 条对话（含连续两句合并、占位操作行、34px 底部留白）。
	h, m, call, gid, _, _, waitUI := openScriptedBotsGroup(t, "对照群")
	sendScriptedTurn(t, h, m, call, gid, "@小狐 请看看登录页在哪", "登录页在 `internal/auth/login.go`，我顺便整理了入口。", waitUI, "login.go")
	sendScriptedTurn(t, h, m, call, gid, "@小狐 再补充一句", "另外表单校验已经抽成纯函数。", waitUI, "纯函数")
	sendScriptedTurn(t, h, m, call, gid, "@小狐 好的，给出一段示例说明。", botsShotReply, waitUI, "partners")
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	dumpMenuShot(t, shotDir, "side-group-light", h.tester)
	appearancehost.SetThemeSource(&h.app.App, &h.app.appearanceHost, mygo.ThemeDark)
	h.tester.SetDark(true)
	h.notifyAll()
	h.settle()
	dumpMenuShot(t, shotDir, "side-group-dark", h.tester)
}

func findGroupComposerCardTop(t *testing.T, h *harness, placeholder string) float32 {
	t.Helper()
	info, ok := h.tester.AccessByRole(ui.RoleTextField, placeholder)
	if !ok {
		t.Fatalf("找不到群输入框 %q", placeholder)
	}
	img := h.tester.Image()
	x := int(info.Bounds.X + info.Bounds.W/2)
	inner := img.At(x, int(info.Bounds.Y)-1)
	y := int(info.Bounds.Y) - 1
	// 先跳过文本框上方的卡片内白底，命中 1px 顶描边线。
	for y > 100 && swapColorDiff(img.At(x, y), inner) == 0 {
		y--
	}
	if y <= 100 {
		t.Fatalf("未找到群输入框外框顶边线（tfY=%.1f）", info.Bounds.Y)
	}
	return float32(y)
}

func assertGroupBottomGap(t *testing.T, h *harness, m locales.Messages, scene string, targetY, wantMin, wantMax float32) float32 {
	t.Helper()
	copyBtn, ok := findMainLastCopy(h.tester, m.CommonCopy())
	if !ok {
		t.Fatalf("%s 找不到最后一条复制按钮", scene)
	}
	gap := targetY - (copyBtn.Y + copyBtn.H)
	t.Logf("%s: copyBot=%.2f targetY=%.2f gap=%.2f", scene, copyBtn.Y+copyBtn.H, targetY, gap)
	if gap < wantMin || gap > wantMax {
		t.Errorf("%s 净距不符：got=%.2f want=[%.1f,%.1f] (copyBot=%.2f targetY=%.2f)", scene, gap, wantMin, wantMax, copyBtn.Y+copyBtn.H, targetY)
	}
	return copyBtn.Y + copyBtn.H
}

func findRightTextRect(tt *ui.Tester, text string, minX float32) (ui.Rect, bool) {
	if r, ok := tt.Find(text); ok && r.X >= minX {
		return r, true
	}
	for _, a := range tt.AccessAll() {
		if a.Bounds.X >= minX && (a.Name == text || strings.Contains(a.Name, text)) {
			return a.Bounds, true
		}
	}
	return ui.Rect{}, false
}

func findBubbleBounds(img *image.RGBA, textRect ui.Rect, fallbackBg color.Color) (top, bot float32) {
	if img == nil {
		return textRect.Y - 9, textRect.Y + textRect.H + 9
	}
	b := img.Bounds()
	scale := float32(b.Dx()) / 1080.0
	if scale < 1 {
		scale = 1
	}
	x := int(math.Round(float64((textRect.X + textRect.W/2) * scale)))
	yStart := int(math.Round(float64((textRect.Y + textRect.H/2) * scale)))
	if x < b.Min.X || x >= b.Max.X || yStart < b.Min.Y || yStart >= b.Max.Y {
		return textRect.Y - 9, textRect.Y + textRect.H + 9
	}
	// 先跳过文本墨水找到气泡内纯底色，再向上/向下找到与外层背景的交界。
	bg := fallbackBg
	for y := int(math.Round(float64((textRect.Y - 4) * scale))); y >= b.Min.Y && y >= yStart-int(20*scale); y-- {
		bg = img.At(x, y)
		break
	}
	ty := int(math.Round(float64((textRect.Y - 4) * scale)))
	for ty > b.Min.Y && int(math.Round(float64(textRect.Y*scale)))-ty < int(24*scale) && swapColorDiff(img.At(x, ty-1), bg) <= 6 {
		ty--
	}
	by := int(math.Round(float64((textRect.Y + textRect.H + 4) * scale)))
	for by < b.Max.Y-1 && by-int(math.Round(float64((textRect.Y+textRect.H)*scale))) < int(24*scale) && swapColorDiff(img.At(x, by+1), bg) <= 6 {
		by++
	}
	return float32(ty) / scale, float32(by+1) / scale
}

func saveSideBySideLightPNG(t *testing.T, outPath string, left, right *image.RGBA, cropX int) {
	t.Helper()
	if left == nil || right == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}
	lb, rb := left.Bounds(), right.Bounds()
	scale := float64(lb.Dx()) / 1080.0
	if scale < 1 {
		scale = 1
	}
	sx := max(0, int(math.Round(float64(cropX)*scale)))
	lw, lh := lb.Dx()-sx, lb.Dy()
	rw, rh := rb.Dx()-sx, rb.Dy()
	const gap = 8
	sheet := image.NewRGBA(image.Rect(0, 0, lw+gap+rw, max(lh, rh)))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{color.RGBA{208, 213, 221, 255}}, image.Point{}, draw.Src)
	draw.Draw(sheet, image.Rect(0, 0, lw, lh), left, image.Pt(lb.Min.X+sx, lb.Min.Y), draw.Src)
	draw.Draw(sheet, image.Rect(lw+gap, 0, lw+gap+rw, rh), right, image.Pt(rb.Min.X+sx, rb.Min.Y), draw.Src)
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, sheet); err != nil {
		t.Fatal(err)
	}
}

func setupMainShortTurn(t *testing.T, userText, reply string) (*harness, session.Summary, *state.TranscriptViewport) {
	t.Helper()
	h := newHarness(t)
	h.tester.Resize(1080, 760)
	h.app.Prefs.SetReduceMotion("off")
	h.notifyAll()
	h.settle()
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()

	isTitleReq := func(history []llm.Message) bool {
		for _, msg := range history {
			for _, p := range msg.Content {
				if strings.Contains(p.Text, "标题") || strings.Contains(p.Text, "title") || strings.Contains(p.Text, "Title") {
					return true
				}
			}
		}
		return false
	}
	now := time.Now().Add(-20 * time.Minute)
	var msgs []llm.Message
	for i := 1; i <= 10; i++ {
		msgs = append(msgs,
			llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("历史上第 %02d 轮提问记录", i)}}, Timestamp: now.Add(time.Duration(i*2-1) * time.Second).UnixMilli()},
			llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: fmt.Sprintf("历史第 %02d 轮回复：这里留一段自然长度的中文说明，用于撑起一屏以上的聊天历史并稳定定位。\n\n包含第二段补充信息，让画面停在底部。", i)}}, StopReason: llm.StopDone, Timestamp: now.Add(time.Duration(i*2) * time.Second).UnixMilli()},
		)
	}
	sess := seedTestSession(t, h, "主对话短回复基准", msgs)
	h.app.sessions.OpenSession(sess.ID)
	h.applyUntil("加载主对话历史", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 20
	})
	h.settle()
	for range 8 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	vp := h.app.TranscriptViewportFor(h.app.ActivePane(), h.app.CurrentView())
	vp.ScrollState.ScrollTo(0, math.MaxFloat32)
	for range 4 {
		h.tester.Frame()
	}
	rm := newPacedRelayModel([]string{reply})
	h.app.NewProviderModel = func(state.ComposerModel) agent.Model {
		return smoothModelFunc(func(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
			if isTitleReq(history) {
				return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "短回复基准"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli()}, nil
			}
			return rm.Stream(ctx, history, onText)
		})
	}
	h.app.turns.SendMessage(userText, nil, "")
	for range 6 {
		h.tester.Frame()
	}
	rm.gate <- len([]rune(reply))
	close(rm.gate)
	h.applyUntil("主对话短回复完成", func() bool {
		h.tester.Frame()
		v := h.app.CurrentView()
		return v != nil && v.Cancel == nil && h.tester.HasText(reply)
	})
	for range 20 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	return h, sess, vp
}

func waitGroupJobsIdle(t *testing.T, h *harness, call func(string, any, any), gid string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdatesBrief(h, 20*time.Millisecond)
		h.tester.Frame()
		var st struct {
			Rounds []struct {
				Jobs []struct {
					State string `json:"state"`
				} `json:"jobs"`
			} `json:"rounds"`
		}
		call("bots.group.state", map[string]any{"id": gid}, &st)
		busy := false
		for _, r := range st.Rounds {
			for _, j := range r.Jobs {
				if j.State == "queued" || j.State == "running" {
					busy = true
				}
			}
		}
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待群聊后台任务结束超时")
}

// TestBotsGroupBottomGapAfterReopen 验证说完短回复或回复中途切走再切回后，锚定留白已被收掉：
// 最后一条复制按钮底边到输入框顶边为 33-35px，且切回后 20 帧内画面位置不动。
func TestBotsGroupBottomGapAfterReopen(t *testing.T) {
	const groupName = "切回留白群"
	const otherGroup = groupName + "-引导"
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	var groupReopenImg *image.RGBA

	t.Run("after_done", func(t *testing.T) {
		h, m, call, gid, _, _, waitUI, _ := seedLongHistoryGroup(t, groupName, false, false, 10)
		const shortReply = "你好，我在。"
		sendScriptedTurn(t, h, m, call, gid, "@小狐 你好，简单打个招呼", shortReply, waitUI, shortReply)
		for range 20 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		if err := h.tester.Click(otherGroup); err != nil {
			t.Fatal(err)
		}
		waitUI("切到另一个群", func() bool {
			return h.tester.HasText(m.BotsGroupPlaceholder(otherGroup)) && !h.tester.HasText(shortReply)
		})
		if err := h.tester.Click(groupName); err != nil {
			t.Fatal(err)
		}
		h.applyUntil("切回留白群首帧渲染", func() bool {
			h.tester.Frame()
			return h.tester.HasText(shortReply)
		})
		baseBtn, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			t.Fatal("切回首帧找不到最后一条复制按钮")
		}
		baseY := baseBtn.Y + baseBtn.H
		maxDrift := float32(0)
		for f := 1; f <= 20; f++ {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
			curBtn, ok := findMainLastCopy(h.tester, m.CommonCopy())
			if !ok {
				t.Fatalf("切回第 %d 帧找不到最后一条复制按钮", f)
			}
			d := float32(math.Abs(float64((curBtn.Y + curBtn.H) - baseY)))
			if d > maxDrift {
				maxDrift = d
			}
		}
		t.Logf("after_done reopen: baseY=%.2f maxDrift20=%.2f", baseY, maxDrift)
		if maxDrift > 0.5 {
			t.Errorf("切回后 20 帧内画面位置发生了移动：maxDrift=%.2f", maxDrift)
		}
		assertGroupBottomGap(t, h, m, "reopen-after-done", findGroupComposerCardTop(t, h, m.BotsGroupPlaceholder(groupName)), 33, 35)
		if shotDir != "" {
			groupReopenImg = cloneSmoothRGBA(h.tester.Image())
		}
	})

	t.Run("during_reply", func(t *testing.T) {
		h, m, call, gid, _, _, waitUI, _ := seedLongHistoryGroup(t, groupName, false, false, 10)
		const reply = "正在回复时切走的一句短回复内容。"
		rm := newPacedRelayModel([]string{reply})
		h.app.NewProviderModel = func(state.ComposerModel) agent.Model { return rm }
		call("bots.group.send", map[string]any{"id": gid, "text": "@小狐 回复中途切走"}, nil)
		deadline := time.Now().Add(2 * time.Second)
		for rm.currentIdx() < 1 && time.Now().Before(deadline) {
			drainUpdatesBrief(h, 5*time.Millisecond)
			time.Sleep(1 * time.Millisecond)
		}
		rm.gate <- 2
		h.applyUntil("开始流式回复", func() bool {
			h.tester.Frame()
			return h.tester.HasText("正在") || h.tester.HasText(m.BotsJobRunning())
		})
		if err := h.tester.Click(otherGroup); err != nil {
			t.Fatal(err)
		}
		waitUI("回复中切到另一个群", func() bool {
			return h.tester.HasText(m.BotsGroupPlaceholder(otherGroup))
		})
		rm.gate <- len([]rune(reply))
		close(rm.gate)
		waitGroupJobsIdle(t, h, call, gid)
		if err := h.tester.Click(groupName); err != nil {
			t.Fatal(err)
		}
		h.applyUntil("说完后切回目标群且操作行就绪", func() bool {
			h.tester.Frame()
			replyRect, ok := h.tester.Find(reply)
			if !ok {
				return false
			}
			copyBtn, ok := findMainLastCopy(h.tester, m.CommonCopy())
			return ok && copyBtn.Y > replyRect.Y
		})
		for range 20 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		assertGroupBottomGap(t, h, m, "reopen-during-reply", findGroupComposerCardTop(t, h, m.BotsGroupPlaceholder(groupName)), 33, 35)
	})

	if shotDir != "" && groupReopenImg != nil {
		const shortReply = "你好，我在。"
		h, sess, _ := setupMainShortTurn(t, "你好，简单打个招呼", shortReply)
		other := seedTestSession(t, h, "另一个会话", nil)
		h.app.sessions.OpenSession(other.ID)
		h.applyUntil("主对话切到另一个会话", func() bool {
			h.tester.Frame()
			v := h.app.CurrentView()
			return v != nil && v.Id == other.ID
		})
		h.app.sessions.OpenSession(sess.ID)
		h.applyUntil("主对话切回原会话", func() bool {
			h.tester.Frame()
			v := h.app.CurrentView()
			return v != nil && !v.Loading && h.tester.HasText(shortReply)
		})
		for range 20 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		mainReopenImg := cloneSmoothRGBA(h.tester.Image())
		saveSideBySideLightPNG(t, filepath.Join(shotDir, "reopen-light.png"), mainReopenImg, groupReopenImg, 252)
	}
}

// TestBotsGroupBottomGapShrinkMatchesMain 验证说完短回复后窗口缩放：
// - 未填满区间（760 -> 560 -> 760）每步按同一锚定公式双向重算留白，误差 <= 2pt 且气泡留在视口内；
// - 压到已填满区间（480）及拉回 760 时收掉留白并贴底（净距 33-35px），气泡不再被顶出视口。
func TestBotsGroupBottomGapShrinkMatchesMain(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_SMOOTH_SHOT_DIR"))
	const mainSent = "测试变矮时气泡位置"
	const groupSent = "@小狐 测试变矮时气泡位置"
	const shortReply = "收到，一句短回复。"
	mainHeights := []int{760, 480, 760}

	// 1. 主对话基线（用于日志比对与 shrink-light.png 左栏）
	mh, _, mvp := setupMainShortTurn(t, mainSent, shortReply)
	mainDists := map[int]float32{}
	var mainShrinkImg *image.RGBA
	for i, wh := range mainHeights {
		if i > 0 {
			mh.tester.Resize(1080, float32(wh))
		}
		for range 20 {
			mh.tester.Advance(16 * time.Millisecond)
			mh.tester.Frame()
		}
		listTop := mvp.ListEl.Bounds().Y
		mr, ok := findRightTextRect(mh.tester, mainSent, 250)
		if !ok {
			t.Fatalf("主对话在窗口高 %d 时找不到用户气泡 %q", wh, mainSent)
		}
		bTop, bBot := findBubbleBounds(mh.tester.Image(), mr, color.White)
		mainDists[wh] = bTop - listTop
		t.Logf("main h=%d: listTop=%.2f bubbleTop=%.2f bubbleBot=%.2f dist=%.2f minH=%.2f rawY=%.2f maxY=%.2f",
			wh, listTop, bTop, bBot, mainDists[wh], mvp.TurnAnchor.MinHeight, kit.ScrollY(mvp.ScrollState), kit.ScrollMaxY(mvp.ScrollState))
		if shotDir != "" && wh == 480 {
			mainShrinkImg = cloneSmoothRGBA(mh.tester.Image())
		}
	}

	// 2. 群聊对照：先测未填满双向重算（760 -> 560 -> 760 -> 480），再测压矮到与旧 52px 顶栏同视口高（428）填满回收并拉回 760。
	const groupName = "变矮留白群"
	gh, gm, call, gid, _, _, waitUI, _ := seedLongHistoryGroup(t, groupName, false, false, 10)
	sendScriptedTurn(t, gh, gm, call, gid, groupSent, shortReply, waitUI, shortReply)
	steps := []struct {
		wh     int
		filled bool
	}{
		{760, false},
		{560, false},
		{760, false},
		{480, false},
		{428, true},
		{760, true},
	}
	var groupShrinkImg *image.RGBA
	for i, st := range steps {
		if i > 0 {
			gh.tester.Resize(1080, float32(st.wh))
		}
		for range 20 {
			gh.tester.Advance(16 * time.Millisecond)
			gh.tester.Frame()
		}
		cfgBtn, ok := gh.tester.AccessByRole(ui.RoleButton, gm.BotsTabConfig())
		if !ok {
			t.Fatalf("群聊在窗口高 %d 时找不到顶栏配置按钮", st.wh)
		}
		// 群聊页头已并入主窗口 40px 顶行，右侧配置按钮垂直居中于顶行，底边即列表顶边。
		groupListTop := cfgBtn.Bounds.Y + cfgBtn.Bounds.H/2 + kit.MainToolbarHeight/2
		cTop := findGroupComposerCardTop(t, gh, gm.BotsGroupPlaceholder(groupName))
		gr, ok := findRightTextRect(gh.tester, groupSent, 250)
		if !ok {
			t.Fatalf("群聊在窗口高 %d 时找不到用户气泡 %q（可能被顶出视口）", st.wh, groupSent)
		}
		bTop, bBot := findBubbleBounds(gh.tester.Image(), gr, color.White)
		groupDist := bTop - groupListTop
		// 群聊与主对话共用 40px 顶栏，段间距为 18px（主对话 24px），未填满时校验同一锚定公式误差 <= 2pt。
		groupViewH := cTop - groupListTop
		wantGroupDist := layout.TurnAnchorTopPadding + (groupViewH - layout.TurnAnchorTopPadding - 34 - layout.ComputeTurnAnchorTargetSpace(groupViewH, 34)) + 18
		formulaDiff := float32(math.Abs(float64(groupDist - wantGroupDist)))
		t.Logf("group h=%d filled=%v: listTop=%.2f cardTop=%.2f viewH=%.2f bubbleTop=%.2f bubbleBot=%.2f dist=%.2f wantFormula=%.2f formulaDiff=%.2f mainRawDist=%.2f",
			st.wh, st.filled, groupListTop, cTop, groupViewH, bTop, bBot, groupDist, wantGroupDist, formulaDiff, mainDists[st.wh])
		if bTop < groupListTop-0.5 || bBot > cTop+0.5 {
			t.Errorf("群聊在窗口高 %d 时用户气泡越出视口：bubble=[%.2f,%.2f] view=[%.2f,%.2f]", st.wh, bTop, bBot, groupListTop, cTop)
		}
		if st.filled {
			assertGroupBottomGap(t, gh, gm, fmt.Sprintf("shrink-filled-h%d", st.wh), cTop, 33, 35)
		} else if formulaDiff > 2.0 {
			t.Errorf("群聊在窗口高 %d 时气泡位置偏离同一锚定公式超过 2pt：group=%.2f want=%.2f diff=%.2f", st.wh, groupDist, wantGroupDist, formulaDiff)
		}
		if shotDir != "" && st.wh == 480 {
			groupShrinkImg = cloneSmoothRGBA(gh.tester.Image())
		}
	}
	if shotDir != "" && mainShrinkImg != nil && groupShrinkImg != nil {
		saveSideBySideLightPNG(t, filepath.Join(shotDir, "shrink-light.png"), mainShrinkImg, groupShrinkImg, 252)
	}
}
