package sidechat

import (
	"encoding/json"
	"testing"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
)

func makeSideChatRef(tabID int, sessionID string) statewf.PanelTabRef {
	return statewf.PanelTabRef{
		ID:   tabID,
		Kind: PanelKind,
		Owner: statewf.PanelOwnerKey{
			WindowID:  "main",
			PaneID:    "pane-1",
			SessionID: sessionID,
		},
		Key: "sidechat-tab",
	}
}

func TestSideChatLeafLifecyclePopoutAndMetadata(t *testing.T) {
	var visEvents []bool
	var persistCount int
	unread := true
	liveTitle := "Auth Discussion"

	host := &Host{
		Deps: Deps{
			Snapshot: func(_ int, _, childID string) collabdata.SideChatPanelSnapshot {
				return collabdata.SideChatPanelSnapshot{
					ChildSessionID: childID,
					Title:          liveTitle,
					Unread:         unread,
				}
			},
			OnVisibilityChange: func(_ int, _ string, visible bool) {
				visEvents = append(visEvents, visible)
			},
			OnPersistNeeded: func(int) {
				persistCount++
			},
		},
	}
	leaf := NewLeaf(nil, host)

	ref := makeSideChatRef(21, "sess-parent")
	if err := leaf.Restore(statewf.PanelTabRef{}, 0, nil); err == nil {
		t.Fatal("Restore must reject invalid PanelTabRef")
	}
	if err := leaf.Restore(statewf.PanelTabRef{ID: 21, Kind: "browser", Owner: ref.Owner}, 0, nil); err == nil {
		t.Fatal("Restore must reject foreign PanelKind")
	}
	if err := leaf.Restore(ref, 99, nil); err == nil {
		t.Fatal("Restore must reject unknown version")
	}

	blob := json.RawMessage(`{"childSessionId":"child-21","title":"Initial Title","tabIndex":2}`)
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, blob); err != nil {
		t.Fatalf("Restore v1 failed: %v", err)
	}

	snap, ok := leaf.Snapshot(21)
	if !ok || snap.Title != "Auth Discussion" || snap.RestoreVersion != statewf.PanelRestoreVersionV1 {
		t.Fatalf("unexpected Snapshot result: ok=%v snap=%+v", ok, snap)
	}
	if BoundChildSessionID(host, 21) != "child-21" {
		t.Fatalf("unexpected bound child: %q", BoundChildSessionID(host, 21))
	}
	if !TabUnread(host, ref) {
		t.Fatal("expected TabUnread=true from live snapshot")
	}
	if TabIcon() == nil {
		t.Fatal("TabIcon must not be nil")
	}

	zh := locales.In("zh-Hans")
	if got := TabLabel(host, ref, zh); got != "Auth Discussion" {
		t.Fatalf("expected live title, got %q", got)
	}
	liveTitle = ""
	if got := TabLabel(host, ref, zh); got != "Initial Title" {
		t.Fatalf("expected persisted title fallback, got %q", got)
	}

	// Visibility callback only fires on state changes.
	leaf.SetVisible(21, true)
	if len(visEvents) != 0 {
		t.Fatalf("duplicate SetVisible(true) should not fire callback, got %v", visEvents)
	}
	leaf.SetVisible(21, false)
	leaf.SetVisible(21, true)
	if len(visEvents) != 2 || visEvents[0] || !visEvents[1] {
		t.Fatalf("unexpected visibility sequence: %v", visEvents)
	}

	// Popout window handoff.
	seqBefore := host.tab(21).MountSeq
	ResetPopoutState(host, 21, "popout-7")
	if !IsPopoutTab(host, 21) || host.tab(21).MountSeq <= seqBefore {
		t.Fatalf("ResetPopoutState did not update popout state or MountSeq: %+v", host.tab(21))
	}
	UpdateTabOwner(host, 21, statewf.PanelOwnerKey{WindowID: "main", SessionID: "sess-parent-2"})
	if IsPopoutTab(host, 21) || host.tab(21).Owner.SessionID != "sess-parent-2" {
		t.Fatalf("UpdateTabOwner did not update owner: %+v", host.tab(21))
	}

	BindChildSession(host, 21, "child-22", "Renamed")
	if persistCount != 1 || BoundChildSessionID(host, 21) != "child-22" {
		t.Fatalf("BindChildSession did not update child or notify persist: count=%d child=%q", persistCount, BoundChildSessionID(host, 21))
	}

	// Dispose is idempotent and clears tab state.
	leaf.Dispose(21)
	leaf.Dispose(21)
	if _, ok := leaf.Snapshot(21); ok {
		t.Fatal("Snapshot should return false after Dispose")
	}
	if got := TabLabel(host, ref, zh); got != zh.SideChatPanelTitle() {
		t.Fatalf("disposed tab should fall back to panel title, got %q", got)
	}
}

func TestSideChatCloseConfirmGuardMainAndPopout(t *testing.T) {
	confirmPref := true
	hasMsgs := true
	var deletedIDs []string
	var closedTabs []int
	var overlayEvents []bool

	host := &Host{
		Deps: Deps{
			ConfirmCloseEnabled: func() bool { return confirmPref },
			SetConfirmCloseEnabled: func(enabled bool) error {
				confirmPref = enabled
				return nil
			},
			SideSessionHasMessages: func(string) bool { return hasMsgs },
			DeleteSideChat: func(childID string, done func(error)) {
				deletedIDs = append(deletedIDs, childID)
				done(nil)
			},
			ForceClosePanelTab: func(tabID int) {
				closedTabs = append(closedTabs, tabID)
			},
			NotifyOverlayOpen: func(_ int, open bool) {
				overlayEvents = append(overlayEvents, open)
			},
		},
	}
	leaf := NewLeaf(nil, host)
	ref := makeSideChatRef(31, "sess-1")
	_ = leaf.Restore(ref, statewf.PanelRestoreVersionV1, json.RawMessage(`{"childSessionId":"child-31"}`))
	ResetPopoutState(host, 31, "popout-31")

	if !NeedsCloseConfirm(host, 31) {
		t.Fatal("non-empty sidechat with confirm enabled must require close confirmation")
	}
	if closed := RequestCloseTab(host, 31); closed {
		t.Fatal("RequestCloseTab must not close immediately when confirmation is needed")
	}
	if !HasOpenCloseConfirm(host, 31) || len(closedTabs) != 0 {
		t.Fatalf("expected close confirm dialog open and tab still open")
	}

	// Cancel preserves tab & session.
	CancelCloseTab(host, 31)
	if HasOpenCloseConfirm(host, 31) || len(deletedIDs) != 0 || len(closedTabs) != 0 {
		t.Fatalf("CancelCloseTab should dismiss modal without deleting session")
	}

	// Re-open and confirm with dontAskAgain=true -> writes Prefs, deletes session, force-closes tab.
	if RequestCloseTab(host, 31) {
		t.Fatal("expected second RequestCloseTab to wait for confirm")
	}
	ConfirmCloseTab(host, 31, true)
	if confirmPref {
		t.Fatal("expected dontAskAgain=true to disable ConfirmCloseEnabled in host prefs")
	}
	if len(deletedIDs) != 1 || deletedIDs[0] != "child-31" {
		t.Fatalf("expected child-31 deleted, got %v", deletedIDs)
	}
	if len(closedTabs) != 1 || closedTabs[0] != 31 {
		t.Fatalf("expected tab 31 force-closed, got %v", closedTabs)
	}
	if len(overlayEvents) == 0 || overlayEvents[len(overlayEvents)-1] {
		t.Fatalf("expected overlay closed notification, got %v", overlayEvents)
	}

	// Once pref is disabled, subsequent non-empty tabs close immediately without prompting.
	ref2 := makeSideChatRef(32, "sess-1")
	_ = leaf.Restore(ref2, statewf.PanelRestoreVersionV1, json.RawMessage(`{"childSessionId":"child-32"}`))
	if NeedsCloseConfirm(host, 32) {
		t.Fatal("NeedsCloseConfirm must be false after user disabled close confirmation")
	}
	if !RequestCloseTab(host, 32) {
		t.Fatal("RequestCloseTab should close immediately when confirm preference is disabled")
	}
	if len(closedTabs) != 2 || closedTabs[1] != 32 {
		t.Fatalf("expected tab 32 closed immediately, got %v", closedTabs)
	}
}

func TestBindChildSessionReportsVisibilityAndMountGeneration(t *testing.T) {
	type visEv struct {
		tabID   int
		childID string
		visible bool
	}
	var events []visEv
	host := &Host{
		Deps: Deps{
			OnVisibilityChange: func(tabID int, childID string, visible bool) {
				events = append(events, visEv{tabID: tabID, childID: childID, visible: visible})
			},
		},
	}
	leaf := NewLeaf(nil, host)
	ref := makeSideChatRef(41, "parent-41")
	_ = leaf.Restore(ref, statewf.PanelRestoreVersionV1, json.RawMessage(`{}`))

	winID, seq := MountGeneration(host, 41)
	if winID != state.MainWindowID || seq != 1 {
		t.Fatalf("unexpected initial mount generation: win=%q seq=%d", winID, seq)
	}
	BindChildSession(host, 41, "side-41", "Side 41")
	if len(events) != 1 || events[0] != (visEv{tabID: 41, childID: "side-41", visible: true}) {
		t.Fatalf("BindChildSession must synchronously report visible=true: got %+v", events)
	}

	ResetPopoutState(host, 41, "panel-popout-9")
	winID2, seq2 := MountGeneration(host, 41)
	if winID2 != "panel-popout-9" || seq2 <= seq {
		t.Fatalf("ResetPopoutState must advance mount generation: win=%q seq=%d->%d", winID2, seq, seq2)
	}

	BindChildSession(host, 41, "side-42", "Side 42")
	if len(events) < 3 ||
		events[len(events)-2] != (visEv{tabID: 41, childID: "side-41", visible: false}) ||
		events[len(events)-1] != (visEv{tabID: 41, childID: "side-42", visible: true}) {
		t.Fatalf("rebinding child session must release previous visibility and report new child visible: %+v", events)
	}
}
