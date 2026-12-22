// bots_group_bottom_gap_test.go 真渲染测量群聊 A3 滚到底时最后一条消息（含占位操作行）底边到输入框顶边的净距（34px，对齐主对话），
// 覆盖长对话、窄窗、输入框换行变高、请求卡出现与退场；同时用同一段对话在主对话和群聊输出浅色/深色并排对比截图。
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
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
