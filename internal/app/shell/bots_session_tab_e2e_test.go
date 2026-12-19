// bots_session_tab_e2e_test.go 在真实壳里验收拍档的会话页签：成员会话要批准时，群里点「等待批准」在右侧面板打开那位拍档的页签，
// 页签里显示审批横幅，点允许后工具接着执行；面板开合逐帧平滑。
package shell

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/core/agent"
	"plume/internal/core/providers/magpie"
	"plume/internal/infra/locales"
)

func TestBotsAwaitingApprovalOpensSessionTabAndApproves(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	call, modelID := openBotsShell(t, h)
	h.app.Prefs.PermissionMode = string(agent.PermissionAsk)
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
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	var created struct {
		Group struct {
			ID      string `json:"id"`
			Members []struct {
				BotID     string `json:"botId"`
				SessionID string `json:"sessionId"`
			} `json:"members"`
		} `json:"group"`
	}
	call("bots.groups.create", map[string]any{"name": "审批群", "members": []string{fox, cat}, "owner": fox}, &created)
	g := created.Group
	var catSID string
	for _, mem := range g.Members {
		if mem.BotID == cat {
			catSID = mem.SessionID
		}
	}
	if g.ID == "" || catSID == "" {
		t.Fatalf("建群应给小猫开会话：%+v", g)
	}

	h.applyUntil("群出现在左栏", func() bool {
		h.tester.Frame()
		return h.tester.HasText("审批群")
	})
	if err := h.tester.Click("审批群"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("群页借用右侧面板", func() bool {
		h.tester.Frame()
		return h.app.PanelSessionID() != h.app.CurrentID
	})

	// 小猫要跑命令：问询模式下等批准，群时间线出现「等待批准」。
	h.app.NewModel = func(magpie.Gateway, string) agent.Model { return &approvalTestModel{} }
	call("bots.group.send", map[string]any{"id": g.ID, "text": "@小猫 跑一下"}, nil)
	var awaiting ui.AccessInfo
	h.applyUntil("群里出现「等待批准」", func() bool {
		h.tester.Frame()
		info, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsStatusAwaiting())
		awaiting = info
		return ok
	})
	h.tester.ClickAt(awaiting.Bounds.Center())
	h.settle()

	if !h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("点「等待批准」应展开右侧面板")
	}
	tab, ok := h.findPanelTab("ext:plume.bots:session")
	if !ok {
		t.Fatalf("右侧面板应出现拍档会话页签：%+v", h.panelTabs())
	}
	if meta, _ := h.app.panelTabMeta(tab.ID, tab.Kind, m); meta.Title != "小猫" {
		t.Fatalf("页签标题应是拍档名：%+v", meta)
	}
	// 等面板滑开到位再找按钮，免得点在动画途中的旧位置上。
	for range 40 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	var allow ui.AccessInfo
	h.applyUntil("页签里出现审批横幅", func() bool {
		h.tester.Frame()
		info, ok := h.tester.AccessByRole(ui.RoleButton, m.ApprovalAllowOnce())
		allow = info
		return ok
	})
	if dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS")); dir != "" {
		dumpBotsLightDark(t, h, dir, "bots-panel-approval")
		info, ok := h.tester.AccessByRole(ui.RoleButton, m.ApprovalAllowOnce())
		if !ok {
			t.Fatal("换过主题后审批横幅应还在")
		}
		allow = info
	}
	// 审批只在页签里出现一次：页签认领了这个会话的审批，底部的全局审批条不再重复显示。
	allows := 0
	for _, info := range h.tester.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.ApprovalAllowOnce() {
			allows++
		}
	}
	if allows != 1 {
		t.Fatalf("「允许一次」应只在页签里出现一次，实际 %d 处", allows)
	}
	h.tester.ClickAt(allow.Bounds.Center())

	// 批准后工具接着执行：命令跑完、这一轮收尾。
	h.applyUntil("批准后命令执行完", func() bool {
		h.tester.Frame()
		return !h.app.IsRunning(catSID) && !chattools.HasPendingApprovalForSession(&h.app.App, catSID)
	})
	var ran bool
	for _, msg := range h.app.Views[catSID].Messages {
		for _, tc := range msg.ToolCalls {
			ran = ran || (tc.Name == "bash" && tc.Done && strings.Contains(tc.Result, "hi"))
		}
	}
	if !ran {
		t.Fatal("批准后命令应真的跑起来（输出里有 hi）")
	}

	// 逐帧：收起面板时宽度只减不增直到收起，再展开时只增不减。
	clickToggle := func(label string) {
		t.Helper()
		info, ok := h.tester.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("找不到面板开关 %q", label)
		}
		h.tester.ClickAt(info.Bounds.Center())
	}
	var closing []float32
	clickToggle(m.PanelToggleClose())
	for range 40 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		closing = append(closing, h.app.panelCtrl.LastPanelBodyWidth())
	}
	if h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("收起后面板应关上")
	}
	assertMonotonicShrink(t, closing)
	var opening []float32
	clickToggle(m.PanelToggleOpen())
	for range 40 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		opening = append(opening, h.app.panelCtrl.LastPanelBodyWidth())
	}
	assertMonotonicGrowth(t, opening)
	if _, ok := h.findPanelTab("ext:plume.bots:session"); !ok {
		t.Fatal("重新展开后拍档会话页签应还在")
	}
}

// assertMonotonicShrink 断言逐帧宽度只减不增，且经历了中间帧（不是一步关上）。
func assertMonotonicShrink(t *testing.T, widths []float32) {
	t.Helper()
	mid := 0
	for i := 1; i < len(widths); i++ {
		if widths[i] > widths[i-1]+0.5 {
			t.Fatalf("第 %d 帧面板宽度回弹：%v", i, widths)
		}
		if widths[i] > 1 && widths[i] < widths[0]-1 {
			mid++
		}
	}
	if mid == 0 {
		t.Fatalf("面板应逐帧收起而不是一步关上：%v", widths)
	}
}
