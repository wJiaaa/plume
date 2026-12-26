// approval_card_interaction_test.go 验收批准卡的按键与滚动计数，以及嵌入式子会话在较矮窗口下展示多行审批卡与问答卡时的布局稳定性：
// 1. 卡片展开、无输入框获焦时 Enter 允许一次、Esc 拒绝；输入框获焦时按键归输入框；折叠后放开全局 Esc；
// 2. 队首后面再排进请求时，头部「还有 N 条」中间数字平滑滚动换数；
// 3. 嵌入式子会话（!FloatingApprovalHost）展示多行命令审批卡与多选项问答卡时零高度震荡。
package shell

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestApprovalCardEnterEscKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  ui.Key
		want agent.ApprovalVerdict
	}{
		{"enter", ui.KeyEnter, agent.VerdictAllowOnce},
		{"esc", ui.KeyEscape, agent.VerdictDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			m := locales.In("zh-Hans")
			applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
			sess, err := h.app.RT.Data.Store.Create(context.Background())
			if err != nil {
				t.Fatalf("create session: %v", err)
			}
			h.app.ReplaceSessionList([]session.Summary{sess})
			attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{Id: sess.ID})
			h.app.CommitActiveSession(sess.ID)
			h.app.SyncStageNav()
			notifyTestChatSignals(&h.app.App)
			h.app.Signals.Notify()
			h.settle()

			// 先在输入框里，卡片再出来：焦点留在输入框。
			if err := h.tester.Focus("消息"); err != nil {
				t.Fatalf("聚焦主输入框失败: %v", err)
			}
			respCh := make(chan agent.ApprovalDecision, 1)
			const reqID = "approve-keys-1"
			h.app.AgentRuntime.Approvals = append(h.app.AgentRuntime.Approvals, &state.PendingApproval{
				Kind: statewf.RequestKindApproval,
				Req: agent.ApprovalRequest{
					ID: reqID, SessionID: sess.ID, ToolName: "bash",
					Title: m.ToolAskBashTitle(), Summary: "echo hi", Detail: "echo hi",
				},
				RespCh:    respCh,
				ExpiresAt: time.Now().Add(5 * time.Minute),
			})
			h.app.BumpApprovals()
			notifyTestChatSignals(&h.app.App)
			h.app.Signals.Notify()
			h.settle()
			if !h.tester.HasText(m.ApprovalAllowOnce()) {
				t.Fatalf("应出批准卡：%q", h.tester.Texts())
			}
			if !h.tester.Focused("消息") {
				t.Fatalf("批准卡出来时不该挪走输入框的焦点")
			}
			if chattools.HasActiveHumanCardForCurrent(&h.app.App) {
				t.Fatalf("输入框有焦点时批准卡不该挡住全局 Esc：照旧停下这一轮，和输入框里写的「Esc 取消」一致")
			}

			// 输入框获焦时按键归输入框，卡片不回应。
			h.tester.Key(0, tc.key)
			h.settle()
			select {
			case dec := <-respCh:
				t.Fatalf("输入框获焦时卡片不该回应：%v", dec)
			default:
			}
			if len(h.app.AgentRuntime.Approvals) != 1 {
				t.Fatalf("输入框获焦时请求应还在")
			}

			// 点一下卡片上方的对话区空白，离开输入框；这时按键归卡片。
			card, ok := h.tester.AccessByRole(ui.RoleDialog, m.ApprovalDialogLabel(m.ToolAskBashTitle()))
			if !ok {
				t.Fatalf("找不到批准卡")
			}
			h.tester.ClickAt(ui.Point{X: card.Bounds.X + card.Bounds.W/2, Y: card.Bounds.Y - 40})
			h.settle()
			if h.tester.Focused("消息") {
				t.Fatalf("点对话区空白后输入框应失焦")
			}
			if !chattools.HasActiveHumanCardForCurrent(&h.app.App) {
				t.Fatalf("输入框没有焦点时展开的批准卡应挡住全局 Esc 停机，Esc 归卡片")
			}
			h.tester.Key(0, tc.key)
			h.settle()
			select {
			case dec := <-respCh:
				if dec.Verdict != tc.want {
					t.Fatalf("按键回应应是 %v，实际 %+v", tc.want, dec)
				}
			default:
				t.Fatalf("没有输入框获焦时按键应回应批准卡")
			}
			if len(h.app.AgentRuntime.Approvals) != 0 {
				t.Fatalf("回应后请求应移出队列")
			}
		})
	}
}

func TestApprovalCardCollapsedReleasesGlobalEsc(t *testing.T) {
	h := newHarness(t)
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{Id: sess.ID})
	h.app.CommitActiveSession(sess.ID)
	h.app.SyncStageNav()
	h.app.AgentRuntime.Approvals = append(h.app.AgentRuntime.Approvals, &state.PendingApproval{
		Req:    agent.ApprovalRequest{ID: "approve-collapsed-1", SessionID: sess.ID, ToolName: "bash", Title: locales.In("zh-Hans").ToolAskBashTitle()},
		RespCh: make(chan agent.ApprovalDecision, 1),
	})
	h.app.BumpApprovals()
	notifyTestChatSignals(&h.app.App)
	h.app.Signals.Notify()
	h.settle()
	m := locales.In("zh-Hans")
	card, ok := h.tester.AccessByRole(ui.RoleDialog, m.ApprovalDialogLabel(m.ToolAskBashTitle()))
	if !ok {
		t.Fatalf("找不到批准卡")
	}
	h.tester.ClickAt(ui.Point{X: card.Bounds.X + card.Bounds.W/2, Y: card.Bounds.Y - 40})
	h.settle()
	if h.tester.Focused("消息") {
		t.Fatalf("这条用例要在输入框没有焦点时看")
	}
	if !chattools.HasActiveHumanCardForCurrent(&h.app.App) {
		t.Fatalf("没写类型的请求按批准卡算，展开时应挡住全局 Esc")
	}
	h.app.ActivePane().CollapsedApprovalID = "approve-collapsed-1"
	if chattools.HasActiveHumanCardForCurrent(&h.app.App) {
		t.Fatalf("折叠后的批准卡不该挡住全局 Esc")
	}
}

// TestApprovalCardQueuedMoreRolls 看「还有 N 条」换数：前后的字逐帧不挪、像素不变，只有中间的数字滚动换上新的；
// 开了「减少动效」数字第一帧就直接换好，文字一直都在。设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时存换数帧。
func TestApprovalCardQueuedMoreRolls(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		name := "motion"
		if reduced {
			name = "reduced"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			m := locales.In("zh-Hans")
			if dumpTheme() == "dark" {
				h.app.Prefs.SetTheme("dark")
				h.tester.SetDark(true)
			}
			if reduced {
				h.app.Prefs.SetReduceMotion("on")
			}
			sess, err := h.app.RT.Data.Store.Create(context.Background())
			if err != nil {
				t.Fatalf("create session: %v", err)
			}
			h.app.ReplaceSessionList([]session.Summary{sess})
			attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{Id: sess.ID})
			h.app.CommitActiveSession(sess.ID)
			h.app.SyncStageNav()
			add := func(id string) {
				h.app.AgentRuntime.Approvals = append(h.app.AgentRuntime.Approvals, &state.PendingApproval{
					Kind: statewf.RequestKindApproval,
					Req: agent.ApprovalRequest{
						ID: id, SessionID: sess.ID, ToolName: "bash",
						Title: m.ToolAskBashTitle(), Summary: "echo " + id, Detail: "echo " + id,
					},
					RespCh:    make(chan agent.ApprovalDecision, 1),
					ExpiresAt: time.Now().Add(5 * time.Minute),
				})
				h.app.BumpApprovals()
				notifyTestChatSignals(&h.app.App)
				h.app.Signals.Notify()
			}
			add("q1")
			add("q2")
			h.settle()
			if !queuedMoreShown(h.tester.Texts(), m.ApprovalQueuedMore(1)) {
				t.Fatalf("应写「%s」：%q", m.ApprovalQueuedMore(1), h.tester.Texts())
			}
			pre, suf, ok := strings.Cut(m.ApprovalQueuedMore(1), "1")
			preBox, okPre := h.tester.Find(pre)
			sufBox, okSuf := h.tester.Find(suf)
			if !ok || !okPre || !okSuf {
				t.Fatalf("「%s」应拆成前后两段字和中间的数字：%q", m.ApprovalQueuedMore(1), h.tester.Texts())
			}
			pxOf := func(r ui.Rect) image.Rectangle {
				return image.Rect(int(r.X), int(r.Y), int(r.X+r.W+0.5), int(r.Y+r.H+0.5))
			}
			numPx := image.Rect(int(preBox.X+preBox.W), int(preBox.Y), int(sufBox.X+0.5), int(preBox.Y+preBox.H+0.5))
			base := h.tester.Image()
			add("q3")
			dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
			var frames []image.Image
			for i := range 20 {
				h.tester.Frame()
				img := h.tester.Image()
				frames = append(frames, img)
				if b, ok := h.tester.Find(pre); !ok || b != preBox {
					t.Fatalf("第 %d 帧前面的字挪了：%+v → %+v", i, preBox, b)
				}
				if b, ok := h.tester.Find(suf); !ok || b != sufBox {
					t.Fatalf("第 %d 帧后面的字挪了：%+v → %+v", i, sufBox, b)
				}
				if d := slotDiff(base, img, pxOf(preBox)) + slotDiff(base, img, pxOf(sufBox)); d != 0 {
					t.Fatalf("第 %d 帧前后的字应一个像素都不变：%d", i, d)
				}
				if reduced && !queuedMoreShown(h.tester.Texts(), m.ApprovalQueuedMore(2)) {
					t.Fatalf("减少动效时第 %d 帧就该直接写「%s」：%q", i, m.ApprovalQueuedMore(2), h.tester.Texts())
				}
				if dir != "" && slices.Contains([]int{0, 1, 2, 3, 4, 5, 6, 8, 12, 19}, i) {
					dumpMenuShot(t, dir, fmt.Sprintf("approval-queued-more-%s-f%02d-%s", name, i, dumpTheme()), h.tester)
				}
				h.tester.Advance(16 * time.Millisecond)
			}
			h.settle()
			if !queuedMoreShown(h.tester.Texts(), m.ApprovalQueuedMore(2)) || queuedMoreShown(h.tester.Texts(), m.ApprovalQueuedMore(1)) {
				t.Fatalf("排进第三条后应只写「%s」：%q", m.ApprovalQueuedMore(2), h.tester.Texts())
			}
			final := h.tester.Image()
			if slotDiff(base, final, numPx) == 0 {
				t.Fatal("数字应换成新的")
			}
			// 有动效时中间有几帧数字既不是原来的也不是新的（在滚）；减少动效时第一帧就是最后的样子。
			mid := 0
			for _, img := range frames {
				if slotDiff(base, img, numPx) > 0 && slotDiff(final, img, numPx) > 0 {
					mid++
				}
			}
			if reduced && (mid != 0 || slotDiff(final, frames[0], numPx) != 0) {
				t.Fatalf("减少动效时数字应直接换：中间帧 %d", mid)
			}
			if !reduced && mid == 0 {
				t.Fatal("数字应滚动换上，不该一下子跳")
			}
		})
	}
}

// queuedMoreShown 看窗口里有没有相邻几段文字连起来正好是 want：「还有 N 条」前后的字和中间滚动的数字是相邻的三段。
func queuedMoreShown(texts []string, want string) bool {
	for i := range texts {
		joined := ""
		for _, x := range texts[i:min(i+3, len(texts))] {
			if joined += x; joined == want {
				return true
			}
		}
	}
	return false
}

func dumpApprovalStabilityShot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_DUMP_APPROVAL_STABILITY_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建审批稳态截图目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("创建审批稳态截图失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatalf("编码审批稳态截图失败: %v", err)
	}
}

func TestEmbeddedChildPaneApprovalAndAskCardNoLayoutPingPong(t *testing.T) {
	const longMultilineCmd = "echo '=== 1. OS & Kernel ==='\n" +
		"uname -a\n" +
		"cat /etc/os-release 2>/dev/null | head -n 5\n" +
		"echo '=== 2. CPU & Load ==='\n" +
		"nproc\n" +
		"uptime\n" +
		"echo '=== 3. Memory ==='\n" +
		"free -h\n" +
		"echo '=== 4. Disk Usage ==='\n" +
		"df -hT | grep -v tmpfs\n" +
		"echo '=== 5. Listening Ports ==='\n" +
		"ss -tulnp | head -n 20\n"

	heights := []float32{656, 700, 760}
	for _, winH := range heights {
		h := newHarness(t)
		applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
		sess, err := h.app.RT.Data.Store.Create(context.Background())
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		h.app.ReplaceSessionList(append(h.app.Sessions, sess))
		attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{
			Id: sess.ID,
			Messages: []*state.ChatMessage{
				{Id: 1, Seq: 0, Mine: true, Text: "帮我全面巡检这台服务器的系统、CPU、内存和磁盘占用", Done: true},
				{Id: 2, Seq: 1, Mine: false, Text: "好的，我现在先检查系统版本、负载、内存与磁盘信息，请确认执行巡检命令。", Done: true},
			},
		})

		// 精确复刻 SSH「AI 运维助手」嵌入方式：传 HeaderSlot + EmptySlot + AboveComposerSlot，
		// 命中 ChildPane.buildCustomChildPaneBody（FloatingApprovalHost == false）。
		cpHost := chattranscript.NewChildPane(&h.app.chat.transcript)
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true

		tester := ui.NewTester(func() {
			theme.Bind(ui.NewSignal(p))
			ui.Current().Root().Style(s.Background(p.Shell))
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				// 左侧模拟 SSH 终端主区（占满剩余宽）。
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(p.Card))
				// 右侧 360px 窄侧栏模拟「AI 运维助手」嵌入面板。
				ui.Column().Style(s.Width(360), s.NoShrink(true), s.Height(s.Fill)).Children(func() {
					cpHost.Build(&h.app.App, chattranscript.ChildPaneOptions{
						PaneID:         "ssh-assistant-pane",
						SessionID:      sess.ID,
						ClaimApprovals: true,
						HeaderSlot: func() {
							ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Padding(0, 12), s.Align(s.Center)).Children(func() {
								ui.Text("AI 运维助手").Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink))
							})
						},
						EmptySlot: func() {
							ui.Box().Style(s.Grow(1), s.Width(s.Fill))
						},
						AboveComposerSlot: func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(2))
						},
					})
				})
			})
		}, 1000, winH)
		tester.SetLocale("zh-Hans")
		tester.Frame()

		// 1. 推入多行 bash 命令审批卡。
		respCh := make(chan agent.ApprovalDecision, 1)
		chattools.EnqueueApproval(&h.app.App, agent.ApprovalRequest{
			ID:        "req-ssh-multiline",
			CallID:    "call-ssh-1",
			SessionID: sess.ID,
			ToolName:  "bash",
			Title:     "允许运行命令？",
			Reason:    "查看服务器当前运行状态与资源占用",
			Detail:    longMultilineCmd,
		}, respCh, time.Now().Add(5*time.Minute))
		h.app.BumpApprovals()
		h.app.Signals.Notify(kit.DomainOverlays)

		// 给 4 帧完成初始挂载与首轮尺寸测量，然后检查后续 24 帧是否出现任何高度震荡跳动。
		for range 4 {
			tester.Frame()
			tester.Advance(16 * time.Millisecond)
		}

		allowLabel := locales.In("zh-Hans").ApprovalAllowOnce()
		var minY, maxY float32
		var minTitleY, maxTitleY float32
		var minDock, maxDock float32
		var ySamples []float32
		childPane := cpHost.Pane("ssh-assistant-pane")
		if childPane == nil {
			t.Fatalf("winH=%.0f: 未获取到嵌入式 ChildPane", winH)
		}
		if childPane.FloatingApprovalHost {
			t.Fatalf("winH=%.0f: 嵌入式自定义 ChildPane 应处于 !FloatingApprovalHost 模式", winH)
		}

		for i := range 24 {
			tester.Frame()
			tester.Advance(16 * time.Millisecond)
			rect, ok := tester.Find(allowLabel)
			if !ok {
				t.Fatalf("winH=%.0f frame=%d: 未渲染审批按钮 %q，texts=%q", winH, i, allowLabel, tester.Texts())
			}
			titleRect, okTitle := tester.Find("允许运行命令？")
			if !okTitle {
				t.Fatalf("winH=%.0f frame=%d: 未渲染审批标题，texts=%q", winH, i, tester.Texts())
			}
			dockH := childPane.EnsureComposerDockH().Peek()
			if i == 0 {
				minY, maxY = rect.Y, rect.Y
				minTitleY, maxTitleY = titleRect.Y, titleRect.Y
				minDock, maxDock = dockH, dockH
			} else {
				minY, maxY = min(minY, rect.Y), max(maxY, rect.Y)
				minTitleY, maxTitleY = min(minTitleY, titleRect.Y), max(maxTitleY, titleRect.Y)
				minDock, maxDock = min(minDock, dockH), max(maxDock, dockH)
			}
			ySamples = append(ySamples, titleRect.Y)
		}

		if winH == 656 {
			dumpApprovalStabilityShot(t, tester, "approval_embedded_656_light")
		}

		if maxY-minY > 0.5 || maxTitleY-minTitleY > 0.5 || maxDock-minDock > 0.5 {
			t.Fatalf("winH=%.0f 嵌入式审批卡出现高度震荡跳动！allowY=[%.1f..%.1f] titleY=[%.1f..%.1f] dockH=[%.1f..%.1f] samples=%v",
				winH, minY, maxY, minTitleY, maxTitleY, minDock, maxDock, ySamples)
		}

		// 清理审批卡并验证同窗口下的长问答卡（ask_user）同样零震荡。
		chattools.ResolveApproval(&h.app.App, "req-ssh-multiline", agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman})
		h.app.BumpApprovals()
		h.app.Signals.Notify(kit.DomainOverlays)
		tester.Frame()

		askPayload := &workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				Question:         "请选择下一步要执行的服务器诊断方案（含多项可选配置）",
				SelectionMode:    "multi",
				AllowCustomInput: true,
				Options: []workflow.AskOption{
					{Label: "方案 1：仅采集基础 CPU、内存、磁盘与网络端口快照", Description: "只读低开销检查，不影响线上业务", Recommended: true},
					{Label: "方案 2：分析 systemd 关键服务日志与近期 OOM 记录", Description: "拉取最近 200 行 journalctl 错误摘要"},
					{Label: "方案 3：检查 Docker 容器状态与僵尸进程占用", Description: "定位容器重启与高内存占用实例"},
					{Label: "方案 4：排查数据库连接池与慢查询日志", Description: "统计连接数峰值及锁等待"},
					{Label: "方案 5：执行磁盘 IO 吞吐与 inode 耗尽扫描", Description: "定位大日志文件目录"},
					{Label: "方案 6：检查 Nginx 反向代理与证书过期时间", Description: "校验上游健康状态与 TLS 有效期"},
				},
			}},
		}
		h.app.AgentRuntime.Approvals = append(h.app.AgentRuntime.Approvals, &state.PendingApproval{
			Req: agent.ApprovalRequest{
				ID:        "req-ssh-ask",
				CallID:    "call-ssh-ask-1",
				SessionID: sess.ID,
				ToolName:  "ask_user",
				Title:     askPayload.Questions[0].Question,
			},
			Kind:       statewf.RequestKindQuestion,
			AskPayload: askPayload,
			ExpiresAt:  time.Now().Add(5 * time.Minute),
		})
		h.app.BumpApprovals()
		h.app.Signals.Notify(kit.DomainOverlays)

		for range 4 {
			tester.Frame()
			tester.Advance(16 * time.Millisecond)
		}

		submitLabel := locales.In("zh-Hans").AskUserSubmitButton()
		var askMinY, askMaxY float32
		var askMinDock, askMaxDock float32
		for i := range 24 {
			tester.Frame()
			tester.Advance(16 * time.Millisecond)
			rect, ok := tester.Find(submitLabel)
			if !ok {
				t.Fatalf("winH=%.0f frame=%d: 未渲染问答卡提交按钮 %q，texts=%q", winH, i, submitLabel, tester.Texts())
			}
			dockH := childPane.EnsureComposerDockH().Peek()
			if i == 0 {
				askMinY, askMaxY = rect.Y, rect.Y
				askMinDock, askMaxDock = dockH, dockH
			} else {
				if rect.Y < askMinY {
					askMinY = rect.Y
				}
				if rect.Y > askMaxY {
					askMaxY = rect.Y
				}
				if dockH < askMinDock {
					askMinDock = dockH
				}
				if dockH > askMaxDock {
					askMaxDock = dockH
				}
			}
		}

		if winH == 656 {
			dumpApprovalStabilityShot(t, tester, "ask_embedded_656_light")
		}

		if math.Abs(float64(askMaxY-askMinY)) > 0.5 || math.Abs(float64(askMaxDock-askMinDock)) > 0.5 {
			t.Fatalf("winH=%.0f 嵌入式问答卡出现高度震荡跳动！submitY=[%.1f..%.1f] dockH=[%.1f..%.1f]",
				winH, askMinY, askMaxY, askMinDock, askMaxDock)
		}
		if u := tester.Untracked(); len(u) > 0 {
			t.Fatalf("winH=%.0f 存在 Untracked 读取: %v", winH, u)
		}
		if w := tester.OwnedWrites(); len(w) > 0 {
			t.Fatalf("winH=%.0f 存在 OwnedWrites: %v", winH, w)
		}
		if se := tester.StaticEffects(); len(se) > 0 {
			t.Fatalf("winH=%.0f 存在 StaticEffects: %v", winH, se)
		}
		cpHost.ReleaseAll()
	}
}
