// reply_action_v210_test.go 验证 SlotReplyAction 的会话作用域隔离、Disabled 彻底隐藏与点击手势令牌签发。
package pluginsurface

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestReplyActionSessionScopeDisabledHiddenAndGestureIssued(t *testing.T) {
	var submissions []recordedSubmission
	st := NewState(func(owner, gen, surfID, sid string, ev uischema.ActionEvent) error {
		submissions = append(submissions, recordedSubmission{
			owner: owner, gen: gen, surfaceID: surfID, sessionID: sid, ev: ev,
		})
		return nil
	})
	gestureCount := attachTestGestureIssuer(st)

	st.SetSurfaces([]Surface{
		{
			Owner: "com.plumeai.hooks", Generation: "g1", SurfaceID: "session:sess-a:hooks-runs-action", SessionID: "sess-a", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotReplyAction,
				ID:            "hooks-runs-action",
				Tooltip:       "Hook Runs",
				Icon:          "webhook",
				Subtitle:      "warning",
			},
		},
		{
			Owner: "com.plumeai.hooks", Generation: "g1", SurfaceID: "session:sess-b:hooks-runs-action", SessionID: "sess-b", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotReplyAction,
				ID:            "hooks-runs-action",
				Tooltip:       "Hook Runs",
				Disabled:      true,
			},
		},
	})

	// 1. sess-a 可见且点击自动签发宿主手势令牌。
	ttA := ui.NewTester(func() {
		p := testPalette(false)
		ui.Current().Root().Style(s.Background(p.Shell))
		st.BuildSlotForSession(uischema.SlotReplyAction, "sess-a")
	}, 240, 80)
	ttA.Frame()
	assertCleanReactive(t, ttA)
	if err := ttA.Click("Hook Runs"); err != nil {
		t.Fatalf("expected enabled reply_action button for sess-a: %v", err)
	}
	ttA.Frame()
	if len(submissions) != 1 || *gestureCount != 1 {
		t.Fatalf("expected 1 click submission with 1 issued gesture token, got subs=%d gestures=%d", len(submissions), *gestureCount)
	}
	if submissions[0].ev.GestureToken != "host-gesture-hooks-runs-action" || submissions[0].sessionID != "sess-a" {
		t.Fatalf("unexpected reply_action submission: %+v", submissions[0])
	}

	// 2. sess-b 标记 Disabled=true 时必须彻底隐藏（零按钮渲染）。
	ttB := ui.NewTester(func() {
		p := testPalette(false)
		ui.Current().Root().Style(s.Background(p.Shell))
		st.BuildSlotForSession(uischema.SlotReplyAction, "sess-b")
	}, 240, 80)
	ttB.Frame()
	if _, found := ttB.Find("Hook Runs"); found {
		t.Fatal("disabled reply_action must be completely hidden")
	}
}
