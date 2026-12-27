// offer_reveal_test.go 验证另开会话询问卡（OnSpawnOfferPending）在前台流式播尾期间等待播完再入队。
package collab

import (
	"context"
	"strings"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/plugin/runtime/capext/subsessions"
)

func TestOnSpawnOfferPendingWaitsForMountedReplyReveal(t *testing.T) {
	uiCh := make(chan func(), 64)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(fn func()) { uiCh <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	prefs := state.DefaultPreferences()
	prefs.ReduceMotion = "off"
	reply := &state.ChatMessage{
		Id:             2,
		Mine:           false,
		Text:           strings.Repeat("先向用户说明新开子会话的用途，", 24),
		Streamed:       true,
		RevealedPrefix: 12,
		Pace:           &anim.StreamPace{},
	}
	reply.AcquireLiveRevealMount()
	const sid = "sess-offer-reveal"
	view := &state.SessionView{
		Id: sid,
		Messages: []*state.ChatMessage{
			{Id: 1, Mine: true, Done: true, Text: "帮我拆个子任务"},
			reply,
		},
	}
	a := &state.App{
		RT:        rt,
		CurrentID: sid,
		Prefs:     state.NewPrefsStore(prefs),
		Views:     map[string]*state.SessionView{sid: view},
	}
	host := New(Deps{App: a, Runtime: rt})
	t.Cleanup(host.Close)

	errCh := make(chan error, 1)
	go func() {
		errCh <- host.OnSpawnOfferPending(context.Background(), subsessions.SubsessionOfferPendingRequest{
			OfferID:    "offer-reveal-1",
			SessionID:  sid,
			ToolCallID: "tc-offer-1",
			Title:      "另开会话执行代码审计？",
		})
	}()

	drainUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
		for !cond() {
			select {
			case fn := <-uiCh:
				fn()
			case <-deadline.C:
				t.Fatalf("等待超时: %s", desc)
			}
		}
	}

	drainUntil("等待另开会话卡触发快收尾", func() bool {
		return reply.RevealGate.FastTail
	})
	for {
		select {
		case fn := <-uiCh:
			fn()
		default:
			goto drained
		}
	}
drained:
	if len(a.AgentRuntime.Approvals) != 0 {
		t.Fatalf("流式正文尚未播完前另开会话询问卡不应提前入队，got=%d", len(a.AgentRuntime.Approvals))
	}

	reply.Pace = nil
	reply.RevealedPrefix = len(reply.Text)
	reply.SetLiveRevealSettled(true, nil)

	drainUntil("等待播完后另开会话卡入队", func() bool {
		return len(a.AgentRuntime.Approvals) == 1 && a.AgentRuntime.Approvals[0].Kind == statewf.RequestKindOffer
	})
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("OnSpawnOfferPending 应成功返回，got=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 OnSpawnOfferPending 返回超时")
	}
}
