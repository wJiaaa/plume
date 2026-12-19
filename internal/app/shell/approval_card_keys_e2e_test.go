// approval_card_keys_e2e_test.go 验收批准卡的按键，和提问卡一致：卡片展开、没有输入框获焦时 Enter 允许一次、Esc 拒绝；
// 在输入框里时按键归输入框，卡片不吞键、不回应，也不挪走输入框的焦点，Esc 照旧停下这一轮（输入框里写着「Esc 取消」）；
// 输入框没有焦点时展开的批准卡挡住全局 Esc 停机，折叠后放开。
package shell

import (
	"context"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestApprovalCardEnterEscKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  ui.Key
		want agent.ApprovalDecision
	}{
		{"enter", ui.KeyEnter, agent.DecisionAllowOnce},
		{"esc", ui.KeyEscape, agent.DecisionDeny},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			m := locales.In("zh-Hans")
			setproviders.SetGateway(&h.app.App, &h.app.settings.providers, testGateway)
			sess, err := h.app.RT.Data.Store.Create(context.Background())
			if err != nil {
				t.Fatalf("create session: %v", err)
			}
			h.app.Sessions = []session.Summary{sess}
			h.app.Views[sess.ID] = &state.SessionView{Id: sess.ID}
			h.app.CurrentID = sess.ID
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
				if dec != tc.want {
					t.Fatalf("按键回应应是 %v，实际 %v", tc.want, dec)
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
	h.app.Sessions = []session.Summary{sess}
	h.app.Views[sess.ID] = &state.SessionView{Id: sess.ID}
	h.app.CurrentID = sess.ID
	h.app.AgentRuntime.Approvals = append(h.app.AgentRuntime.Approvals, &state.PendingApproval{
		Req:    agent.ApprovalRequest{ID: "approve-collapsed-1", SessionID: sess.ID, ToolName: "bash", Title: locales.In("zh-Hans").ToolAskBashTitle()},
		RespCh: make(chan agent.ApprovalDecision, 1),
	})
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

// TestApprovalCardQueuedMoreRolls 队首后面又排进一条时，头部的「还有 N 条」整句滚动换上新的。
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时存换数那几帧（深色按 PLUME_DUMP_BOTS_DARK=1 跑）。
// TestApprovalCardQueuedMoreRolls 看「还有 N 条」换数：前后的字逐帧不挪、像素不变，只有中间的数字滚动换上新的；
// 开了「减少动效」数字第一帧就直接换好，文字一直都在。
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
				h.app.Prefs.Theme = "dark"
				h.tester.SetDark(true)
			}
			if reduced {
				h.app.Prefs.ReduceMotion = "on"
			}
			sess, err := h.app.RT.Data.Store.Create(context.Background())
			if err != nil {
				t.Fatalf("create session: %v", err)
			}
			h.app.Sessions = []session.Summary{sess}
			h.app.Views[sess.ID] = &state.SessionView{Id: sess.ID}
			h.app.CurrentID = sess.ID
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
