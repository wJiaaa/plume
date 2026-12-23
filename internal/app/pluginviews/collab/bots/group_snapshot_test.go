// group_snapshot_test.go 回归验证离开群聊再回来时，视图缓存完整保留选中群的全部消息与 msgEpoch，避免截断丢历史或误触发 Replace。
package bots

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func mountBotsWithCache(t *testing.T, winID string, bridge *fakeBridge, host *fakeHost, cache *pluginsurface.ViewCache) (*botsEnv, func()) {
	t.Helper()
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })
	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false)}
	mkView := func(slotID, surfaceID string) pluginsurface.View {
		v := e.view(slotID, surfaceID, cache)
		v.WindowID = winID
		return v
	}
	sideView := mkView("bots-sidebar", "ext:plume.bots:bots-sidebar")
	pageView := mkView("bots", "ext:plume.bots:bots")
	native := host.native()
	e.tt = ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
		}))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(260), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
				BuildSidebar(sideView, native)
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				BuildPage(pageView, native)
			})
		})
	}, 1100, 760)
	e.tt.SetLocale("zh-Hans")
	closed := false
	closeOnce := func() {
		if !closed {
			closed = true
			e.tt.Close()
		}
	}
	t.Cleanup(closeOnce)
	e.settle()
	return e, closeOnce
}

func seedGroupMessages(g *groupFake, gid string, count int, epoch int64) {
	msgs := make([]groupMessage, 0, count)
	for i := 1; i <= count; i++ {
		msgs = append(msgs, groupMessage{
			Seq:    int64(i),
			Author: "user",
			Text:   fmt.Sprintf("msg-%d", i),
			At:     testNow.UnixMilli() - int64(count-i)*1000,
		})
	}
	g.msgs[gid] = msgs
	g.nextSeq[gid] = int64(count)
	g.epoch[gid] = epoch
}

func TestGroupSnapshotPreservesFullMessagesAndEpoch(t *testing.T) {
	cases := []struct {
		name  string
		epoch int64
	}{
		{name: "epoch_zero_120_msgs", epoch: 0},
		{name: "epoch_positive_120_msgs", epoch: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const (
				gid   = "g000000000001"
				count = 120
			)
			winID := "w-snap-" + tc.name
			wsKey := "win:" + winID
			botA := seedBot("b000000000001", "小狐", "fox", "s1", testNow.UnixMilli())
			botB := seedBot("b000000000002", "小猫", "cat", "s2", testNow.UnixMilli())
			bridge := newFakeBridge(botA, botB)
			bridge.groups = newGroupFake(seedGroup(gid, "长历史群", botA.ID, botB.ID))
			seedGroupMessages(bridge.groups, gid, count, tc.epoch)
			host := newFakeHost()
			cache := pluginsurface.NewMemoryViewCache()

			// 首次挂载并选中群聊，拉完 120 条消息后卸载以触发 saveSnapshot。
			e1, close1 := mountBotsWithCache(t, winID, bridge, host, cache)
			e1.click("长历史群")
			c1 := botsWorkspaces[wsKey].conv(gid)
			if len(c1.msgs) != count || c1.msgs[0].Seq != 1 || c1.msgs[0].Text != "msg-1" {
				t.Fatalf("首次挂载后消息不完整: len=%d first=%+v", len(c1.msgs), c1.msgs[:min(1, len(c1.msgs))])
			}
			if c1.msgEpoch != tc.epoch {
				t.Fatalf("首次挂载后 msgEpoch=%d, want %d", c1.msgEpoch, tc.epoch)
			}
			close1()

			// 压住 rpcGroupMessages，先核对重挂载首帧恢复状态。
			bridge.hold = rpcGroupMessages
			prevCalls := len(bridge.args[rpcGroupMessages])
			e2, close2 := mountBotsWithCache(t, winID, bridge, host, cache)
			defer close2()

			// 首帧检查：不依赖补拉返回，120 条历史和 msgEpoch 已完整恢复。
			c2 := botsWorkspaces[wsKey].conv(gid)
			if len(c2.msgs) != count || c2.msgs[0].Seq != 1 || c2.msgs[0].Text != "msg-1" {
				t.Fatalf("重挂载首帧消息被截断: len=%d first=%+v", len(c2.msgs), c2.msgs[:min(1, len(c2.msgs))])
			}
			if c2.msgEpoch != tc.epoch {
				t.Fatalf("重挂载首帧 msgEpoch=%d, want %d", c2.msgEpoch, tc.epoch)
			}

			rawReqs := bridge.args[rpcGroupMessages][prevCalls:]
			if len(rawReqs) == 0 {
				t.Fatal("重挂载后未发出 rpcGroupMessages 补拉请求")
			}
			var gotReq groupReq
			if err := json.Unmarshal(rawReqs[0], &gotReq); err != nil {
				t.Fatalf("解析补拉请求失败: %v", err)
			}
			resRaw, err, handled := bridge.groups.dispatch(bridge, rpcGroupMessages, rawReqs[0])
			if !handled || err != nil {
				t.Fatalf("计算补拉响应失败: handled=%v err=%v", handled, err)
			}
			var gotResp messagesResult
			if err := json.Unmarshal(resRaw, &gotResp); err != nil {
				t.Fatalf("解析补拉响应失败: %v", err)
			}

			bridge.release()
			e2.settle()

			if len(c2.msgs) != count || c2.msgs[0].Seq != 1 || c2.msgs[0].Text != "msg-1" {
				t.Fatalf("补拉结束后消息不完整: len=%d first=%+v", len(c2.msgs), c2.msgs[:min(1, len(c2.msgs))])
			}
			if gotReq.After != count {
				t.Fatalf("重挂载补拉 after=%d, want %d", gotReq.After, count)
			}
			if gotReq.Epoch != tc.epoch {
				t.Fatalf("重挂载补拉 epoch=%d, want %d", gotReq.Epoch, tc.epoch)
			}
			if gotResp.Replace {
				t.Fatalf("epoch 未变化时重挂载不应收到 Replace: req=%+v resp=%+v", gotReq, gotResp)
			}
		})
	}
}
