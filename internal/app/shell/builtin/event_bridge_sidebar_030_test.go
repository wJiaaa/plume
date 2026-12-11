package builtin

import (
	"testing"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
)

func TestPublishTurnFinishedNotifiesSidebarDomain(t *testing.T) {
	reg := stateplugins.NewRegistry()
	var gotEvents []stateplugins.SessionEvent
	unsub := reg.Subscribe(func(ev stateplugins.SessionEvent) {
		gotEvents = append(gotEvents, ev)
	})
	defer unsub()

	a := &state.App{
		Sessions: []session.Summary{{ID: "s-1", Title: "会话一"}},
		RT:       &state.Runtime{Ext: &state.ExtensionHub{Plugins: reg}},
	}
	before := a.Signals.Signal(kit.DomainSidebar).Peek()
	PublishTurnFinished(a, "s-1", "completed")
	after := a.Signals.Signal(kit.DomainSidebar).Peek()
	if after <= before {
		t.Fatalf("PublishTurnFinished 必须同步通知 kit.DomainSidebar：before=%d after=%d", before, after)
	}
	if len(gotEvents) != 1 || gotEvents[0].Kind != stateplugins.EventTurnFinished || gotEvents[0].Outcome != "completed" {
		t.Fatalf("PublishTurnFinished 应广播 EventTurnFinished，got=%+v", gotEvents)
	}
}
