// compact_handoff_test.go 验证上下文上限一键交接（空闲直发、运行中排队、插件停用回落、失败提示及非顶层拦截）。
package turnhost

import (
	"errors"
	"strings"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/commands"
	"plume/internal/core/session"
)

func TestHandoffContextToNewSession(t *testing.T) {
	t.Run("IdleTopLevelSendsDefaultDelivery", func(t *testing.T) {
		a := &state.App{
			Sessions: []session.Summary{{ID: "sess-1", ProjectID: "proj-a"}},
			Views:    map[string]*state.SessionView{"sess-1": {Id: "sess-1"}},
		}
		var gotSID, gotText string
		var gotDeliver commands.Delivery
		HandoffContextToNewSession(ContextHandoffDeps{
			App:          a,
			SpawnEnabled: func() bool { return true },
			SendToSession: func(sid, text string, deliver commands.Delivery) (string, error) {
				gotSID, gotText, gotDeliver = sid, text, deliver
				return "turn-1", nil
			},
		}, "sess-1")
		if gotSID != "sess-1" || gotDeliver != commands.DeliveryDefault || !strings.Contains(gotText, "spawn_session") {
			t.Fatalf("unexpected handoff send: sid=%q deliver=%q text=%q", gotSID, gotDeliver, gotText)
		}
	})

	t.Run("RunningTopLevelQueuesFollowUp", func(t *testing.T) {
		a := &state.App{
			Sessions: []session.Summary{{ID: "sess-2", ProjectID: "proj-a"}},
			Views:    map[string]*state.SessionView{"sess-2": {Id: "sess-2", Cancel: func() {}}},
		}
		var gotDeliver commands.Delivery
		HandoffContextToNewSession(ContextHandoffDeps{
			App:          a,
			SpawnEnabled: func() bool { return true },
			SendToSession: func(_, _ string, deliver commands.Delivery) (string, error) {
				gotDeliver = deliver
				return "turn-2", nil
			},
		}, "sess-2")
		if gotDeliver != commands.DeliveryFollowUp {
			t.Fatalf("running session must queue follow-up delivery, got %q", gotDeliver)
		}
	})

	t.Run("PluginDisabledFallsBackToNewChatInProject", func(t *testing.T) {
		a := &state.App{
			Sessions: []session.Summary{{ID: "sess-3", ProjectID: "proj-b"}},
		}
		var newChatProj string
		HandoffContextToNewSession(ContextHandoffDeps{
			App:              a,
			SpawnEnabled:     func() bool { return false },
			NewChatInProject: func(pid string) { newChatProj = pid },
		}, "sess-3")
		if newChatProj != "proj-b" {
			t.Fatalf("expected fallback NewChatInProject(proj-b), got %q", newChatProj)
		}
		if len(a.PendingToasts) == 0 || a.PendingToasts[0].Type != "info" {
			t.Fatalf("expected info toast when falling back to blank chat, got %+v", a.PendingToasts)
		}
	})

	t.Run("SendFailurePushesErrorToast", func(t *testing.T) {
		a := &state.App{
			Sessions: []session.Summary{{ID: "sess-4", ProjectID: "proj-a"}},
		}
		HandoffContextToNewSession(ContextHandoffDeps{
			App:          a,
			SpawnEnabled: func() bool { return true },
			SendToSession: func(_, _ string, _ commands.Delivery) (string, error) {
				return "", errors.New("session busy")
			},
		}, "sess-4")
		if len(a.PendingToasts) == 0 || a.PendingToasts[0].Type != "error" {
			t.Fatalf("send failure must surface error toast, got %+v", a.PendingToasts)
		}
	})

	t.Run("ChildStandaloneAndArchivedIgnored", func(t *testing.T) {
		a := &state.App{
			Sessions: []session.Summary{
				{ID: "sess-child", ParentSessionID: "sess-1", Owner: "plume.subagents"},
				{ID: "sess-standalone", Owner: "plume.bots"},
				{ID: "sess-arch", Archived: true},
			},
		}
		called := false
		deps := ContextHandoffDeps{
			App:          a,
			SpawnEnabled: func() bool { return true },
			SendToSession: func(_, _ string, _ commands.Delivery) (string, error) {
				called = true
				return "", nil
			},
			NewChatInProject: func(string) { called = true },
		}
		HandoffContextToNewSession(deps, "sess-child")
		HandoffContextToNewSession(deps, "sess-standalone")
		HandoffContextToNewSession(deps, "sess-arch")
		if called {
			t.Fatal("child, standalone plugin-owned, or archived sessions must not trigger handoff")
		}
	})
}
