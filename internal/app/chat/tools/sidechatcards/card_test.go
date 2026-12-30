package sidechatcards

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newCardPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.5)
	p.Reduced = true
	return p
}

func assertCardClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("unexpected static effects: %v", got)
	}
}

func TestSideChatCardStreamingAndMatch(t *testing.T) {
	if !MatchToolCard(stateplugins.ToolCardReq{ToolName: "dispatch_task"}) {
		t.Fatal("expected MatchToolCard to match dispatch_task")
	}
	if !MatchToolCard(stateplugins.ToolCardReq{ToolName: "plume.side-chat/dispatch_task"}) {
		t.Fatal("expected MatchToolCard to match namespaced dispatch_task")
	}
	if MatchToolCard(stateplugins.ToolCardReq{ToolName: "spawn_session"}) {
		t.Fatal("unexpected match for unrelated tool")
	}

	palSig := ui.NewSignal(newCardPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(CardSpec{
				ToolCardReq: stateplugins.ToolCardReq{
					PaneID:   "main",
					CallID:   "call-stream",
					ToolName: ToolDispatchTask,
					Pending:  true,
					Partial:  `{"title":"Audit caching`,
				},
			}, Host{})
		})
	}, 520, 320)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if !slices.Contains(tt.Texts(), "Audit caching") {
		t.Fatalf("expected streamed title preview, texts=%q", tt.Texts())
	}
	assertCardClean(t, tt)
}

func TestSideChatCardPendingDestinationsModelPickerAndRetry(t *testing.T) {
	models := []kit.ModelPickerOption{
		{
			ID: "anthropic/claude-opus", Name: "Claude Opus", Provider: "Anthropic",
			SupportsThinking: true,
			ThinkingOptions: []llm.ThinkingOption{
				{ID: "low", Label: "Low"},
				{ID: "medium", Label: "Medium", IsDefault: true},
				{ID: "high", Label: "High"},
			},
		},
		{
			ID: "openai/gpt-5", Name: "GPT-5", Provider: "OpenAI",
			SupportsThinking: true,
			ThinkingOptions: []llm.ThinkingOption{
				{ID: "low", Label: "Low"},
				{ID: "high", Label: "High", IsDefault: true},
			},
		},
	}

	detBytes, _ := json.Marshal(struct {
		collabdata.SideChatDispatchItem
		Peers []collabdata.SideChatPeerOption `json:"peers"`
	}{
		SideChatDispatchItem: collabdata.SideChatDispatchItem{
			TaskID:          "task-1",
			CallID:          "call-1",
			ParentSessionID: "parent-1",
			ChildSessionID:  "side-1",
			Title:           "Migrate tests",
			Instruction:     "Update unit tests to native contracts",
			Status:          collabdata.DispatchPending,
		},
		Peers: []collabdata.SideChatPeerOption{
			{SessionID: "peer-1", Title: "API Cleanup"},
		},
	})

	var lastReq collabdata.SideChatDispatchActionRequest
	failOnce := true
	var openedTarget string
	var overlayHistory []bool

	palSig := ui.NewSignal(newCardPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildCard(CardSpec{
				KeyPrefix: "sc-card",
				ToolCardReq: stateplugins.ToolCardReq{
					PaneID:    "main",
					SessionID: "side-1",
					CallID:    "call-1",
					ToolName:  ToolDispatchTask,
					Done:      true,
					Details:   detBytes,
				},
			}, Host{
				Models:           func() []kit.ModelPickerOption { return models },
				FallbackModelIDs: func(string) []string { return []string{"anthropic/claude-opus"} },
				DefaultModelName: func(string) string { return "Claude Opus" },
				OnOverlayChange:  func(open bool) { overlayHistory = append(overlayHistory, open) },
				OpenSession:      func(sid string) { openedTarget = sid },
				DispatchAction: func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
					lastReq = req
					if failOnce {
						failOnce = false
						done(collabdata.SideChatDispatchActionResult{}, errors.New("backend busy"))
						return
					}
					done(collabdata.SideChatDispatchActionResult{
						Item: collabdata.SideChatDispatchItem{
							TaskID:          req.TaskID,
							CallID:          req.CallID,
							Title:           req.Title,
							Status:          collabdata.DispatchRunning,
							Destination:     "new",
							TargetSessionID: "spawned-99",
							TargetTitle:     req.Title,
						},
					}, nil)
				},
			})
		})
	}, 640, 560)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	zh := locales.In("zh-Hans")
	// Verify all 4 destinations + FollowDefaultLabel="跟随主会话".
	joined := strings.Join(tt.Texts(), " | ")
	for _, want := range []string{
		zh.SideChatDispatchToMain(),
		zh.SideChatDispatchContinue("API Cleanup"),
		zh.SideChatDispatchToNew(),
		zh.SideChatDispatchDoHere(),
		zh.SettingsSideChatModelFollow(),
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected label %q in texts: %s", want, joined)
		}
	}
	if strings.Contains(joined, zh.SettingsMemoryModelFollow()) {
		t.Fatalf("model picker degraded to generic %q", zh.SettingsMemoryModelFollow())
	}

	// Open model picker, pick GPT-5, toggle reportBack off, then click New Session.
	if err := tt.Click(zh.SettingsSideChatModelFollow()); err != nil {
		t.Fatalf("open model picker: %v", err)
	}
	tt.Frame()
	if err := tt.Click("GPT-5"); err != nil {
		t.Fatalf("select GPT-5: %v", err)
	}
	tt.Frame()
	if err := tt.Click(zh.SideChatDispatchReportBack()); err != nil {
		t.Fatalf("toggle report-back: %v", err)
	}
	tt.Frame()

	// First submit fails -> shows error banner with Retry.
	if err := tt.Click(zh.SideChatDispatchToNew()); err != nil {
		t.Fatalf("click to-new: %v", err)
	}
	tt.Frame()
	if lastReq.Action != "new" || lastReq.Model != "openai/gpt-5" || lastReq.ReportBack {
		t.Fatalf("unexpected dispatch request: %+v", lastReq)
	}
	if !strings.Contains(strings.Join(tt.Texts(), " | "), "backend busy") {
		t.Fatalf("expected error banner after failure, texts=%q", tt.Texts())
	}

	// Retry succeeds -> transitions to resolved jump row.
	if err := tt.Click(zh.CommonRetry()); err != nil {
		t.Fatalf("click retry: %v", err)
	}
	tt.Frame()
	if err := tt.Click(zh.SideChatDispatchOpenSession() + ": Migrate tests"); err != nil {
		t.Fatalf("click resolved jump: %v", err)
	}
	if openedTarget != "spawned-99" {
		t.Fatalf("expected OpenSession(spawned-99), got %q", openedTarget)
	}
	if len(overlayHistory) < 2 || !overlayHistory[0] || overlayHistory[len(overlayHistory)-1] {
		t.Fatalf("expected paired overlay open/close events, got %v", overlayHistory)
	}

	// Locale + theme switch cleanliness.
	tt.SetLocale("en")
	palSig.Set(newCardPalette(true))
	tt.Frame()
	assertCardClean(t, tt)
}

func TestSideChatCardStreamingTransitionAndDirectInput(t *testing.T) {
	var watchRefresh func()
	var liveReady bool
	liveItem := collabdata.SideChatDispatchItem{
		TaskID:          "task-stream-1",
		CallID:          "call-stream-1",
		ParentSessionID: "parent-1",
		ChildSessionID:  "side-1",
		Title:           "Inspect metrics",
		Instruction:     "Summarize recent latency spikes",
		Status:          collabdata.DispatchPending,
	}

	palSig := ui.NewSignal(newCardPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(CardSpec{
				KeyPrefix: "sc-stream",
				ToolCardReq: stateplugins.ToolCardReq{
					PaneID:   "main",
					CallID:   "call-stream-1",
					ToolName: ToolDispatchTask,
					Pending:  true,
					Partial:  `{"title":"Inspect metrics`,
				},
			}, Host{
				WatchLocal: func(_ *ui.Context, fn func()) func() {
					watchRefresh = fn
					return func() { watchRefresh = nil }
				},
				GetDispatch: func(_, callID string) (collabdata.SideChatDispatchItem, bool) {
					if liveReady && callID == "call-stream-1" {
						return liveItem, true
					}
					return collabdata.SideChatDispatchItem{}, false
				},
			})
		})
	}, 520, 420)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	zh := locales.In("zh-Hans")
	if slices.Contains(tt.Texts(), zh.SideChatDispatchToMain()) {
		t.Fatalf("streaming state must not render pending destination rows yet, texts=%q", tt.Texts())
	}

	// Once GetDispatch hits an authoritative record, streaming row transitions to pending card.
	liveReady = true
	if watchRefresh != nil {
		watchRefresh()
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), zh.SideChatDispatchToMain()) {
		t.Fatalf("expected streaming card to transition to pending destinations once GetDispatch hits, texts=%q", tt.Texts())
	}
	assertCardClean(t, tt)

	// direct: true input decodes directly to resolved main destination row.
	ttDirect := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(CardSpec{
				KeyPrefix: "sc-direct",
				ToolCardReq: stateplugins.ToolCardReq{
					PaneID:   "main",
					CallID:   "call-direct",
					ToolName: ToolDispatchTask,
					Done:     true,
					Input:    json.RawMessage(`{"title":"Quick check","instruction":"Run vet","direct":true}`),
				},
			}, Host{})
		})
	}, 520, 200)
	defer ttDirect.Close()
	ttDirect.SetLocale("zh-Hans")
	ttDirect.Frame()

	if !slices.Contains(ttDirect.Texts(), zh.SideChatDispatchDoneMain()) || slices.Contains(ttDirect.Texts(), zh.SideChatDispatchToMain()) {
		t.Fatalf("direct=true input must decode as resolved main row, texts=%q", ttDirect.Texts())
	}
	assertCardClean(t, ttDirect)
}

func TestSideChatCardColdReloadFailedRecoveryAndJumpIsolation(t *testing.T) {
	palSig := ui.NewSignal(newCardPalette(false))
	zh := locales.In("zh-Hans")

	// 1. Cold-reloaded failed non-jump row (lastAttempt==nil): clicking Retry resets to pending instead of dispatching main.
	dispatchedCount := 0
	failedDet, _ := json.Marshal(collabdata.SideChatDispatchItem{
		TaskID:          "task-cold-1",
		CallID:          "call-cold-1",
		ParentSessionID: "parent-1",
		ChildSessionID:  "side-1",
		Title:           "Cold failed task",
		Instruction:     "Verify migration",
		Status:          collabdata.DispatchFailed,
		Destination:     "main",
		ErrorText:       "network reset",
	})
	ttCold := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(CardSpec{
				KeyPrefix: "sc-cold",
				ToolCardReq: stateplugins.ToolCardReq{
					PaneID:   "main",
					CallID:   "call-cold-1",
					ToolName: ToolDispatchTask,
					Done:     true,
					Details:  failedDet,
				},
			}, Host{
				DispatchAction: func(_ collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
					dispatchedCount++
					done(collabdata.SideChatDispatchActionResult{}, nil)
				},
			})
		})
	}, 520, 460)
	defer ttCold.Close()
	ttCold.SetLocale("zh-Hans")
	ttCold.Frame()

	if !slices.Contains(ttCold.Texts(), zh.SideChatDispatchStatusFailed()) {
		t.Fatalf("expected failed badge visible on cold-reloaded failed row, texts=%q", ttCold.Texts())
	}
	if err := ttCold.Click(zh.CommonRetry()); err != nil {
		t.Fatalf("click retry on cold-reloaded failed row: %v", err)
	}
	ttCold.Frame()
	if dispatchedCount != 0 {
		t.Fatalf("cold-reloaded retry must reset card to pending instead of dispatching directly, got %d calls", dispatchedCount)
	}
	if !slices.Contains(ttCold.Texts(), zh.SideChatDispatchToMain()) {
		t.Fatalf("expected card reset back to pending destination choices, texts=%q", ttCold.Texts())
	}
	assertCardClean(t, ttCold)

	// 2. Failed jumpable row exposes Retry as a sibling outside ClickableBox so jump and retry act independently.
	jumpFailedDet, _ := json.Marshal(collabdata.SideChatDispatchItem{
		TaskID:          "task-jump-fail",
		CallID:          "call-jump-fail",
		Title:           "Spawned failure",
		Status:          collabdata.DispatchFailed,
		Destination:     "new",
		TargetSessionID: "spawn-7",
		TargetTitle:     "Spawned 7",
		ErrorText:       "turn aborted",
	})
	opened := ""
	ttJump := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(CardSpec{
				KeyPrefix: "sc-jfail",
				ToolCardReq: stateplugins.ToolCardReq{
					PaneID:   "main",
					CallID:   "call-jump-fail",
					ToolName: ToolDispatchTask,
					Done:     true,
					Details:  jumpFailedDet,
				},
			}, Host{
				OpenSession: func(sid string) { opened = sid },
			})
		})
	}, 520, 420)
	defer ttJump.Close()
	ttJump.SetLocale("zh-Hans")
	ttJump.Frame()

	if err := ttJump.Click(zh.SideChatDispatchOpenSession() + ": Spawned 7"); err != nil {
		t.Fatalf("click jumpable failed row: %v", err)
	}
	if opened != "spawn-7" {
		t.Fatalf("expected OpenSession(spawn-7), got %q", opened)
	}
	opened = ""
	if err := ttJump.Click(zh.CommonRetry()); err != nil {
		t.Fatalf("expected sibling retry button on jumpable failed row: %v", err)
	}
	ttJump.Frame()
	if opened != "" {
		t.Fatalf("clicking sibling retry must not trigger OpenSession, got %q", opened)
	}
	if !slices.Contains(ttJump.Texts(), zh.SideChatDispatchToMain()) {
		t.Fatalf("expected jumpable failed row reset to pending after cold retry, texts=%q", ttJump.Texts())
	}
	assertCardClean(t, ttJump)
}

func TestSideChatCardLivePeersReplaceStaleSnapshotAndImmutableIDs(t *testing.T) {
	palSig := ui.NewSignal(newCardPalette(false))
	zh := locales.In("zh-Hans")
	var watchRefresh func()
	livePeers := []collabdata.SideChatPeerOption{
		{SessionID: "peer-live", Title: "Live Peer"},
	}
	detBytes, _ := json.Marshal(struct {
		collabdata.SideChatDispatchItem
		Peers []collabdata.SideChatPeerOption `json:"peers"`
	}{
		SideChatDispatchItem: collabdata.SideChatDispatchItem{
			CallID:          "call-immutable",
			TaskID:          "task-immutable",
			ParentSessionID: "parent-1",
			ChildSessionID:  "side-1",
			Title:           "Peer sync check",
			Instruction:     "Ensure stale peer disappears",
			Status:          collabdata.DispatchPending,
		},
		Peers: []collabdata.SideChatPeerOption{
			{SessionID: "peer-stale", Title: "Deleted Peer"},
		},
	})

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			BuildCard(CardSpec{
				KeyPrefix: "sc-peers",
				ToolCardReq: stateplugins.ToolCardReq{
					PaneID:    "main",
					SessionID: "side-1",
					CallID:    "call-immutable",
					ToolName:  ToolDispatchTask,
					Done:      true,
					Details:   detBytes,
				},
			}, Host{
				WatchLocal: func(_ *ui.Context, fn func()) func() {
					watchRefresh = fn
					return func() { watchRefresh = nil }
				},
				ListPeers: func(_, _ string) []collabdata.SideChatPeerOption {
					return livePeers
				},
			})
		})
	}, 520, 420)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	joined := strings.Join(tt.Texts(), " | ")
	if strings.Contains(joined, "Deleted Peer") || !strings.Contains(joined, "Live Peer") {
		t.Fatalf("expected live peers to replace stale snapshot peers, texts=%s", joined)
	}

	livePeers = nil
	if watchRefresh != nil {
		watchRefresh()
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), " | "), zh.SideChatDispatchContinue("Live Peer")) {
		t.Fatalf("expected empty live peer list to clear previous peers, texts=%q", tt.Texts())
	}

	merged := mergeDispatchItem(
		collabdata.SideChatDispatchItem{CallID: "call-immutable", TaskID: "task-immutable"},
		collabdata.SideChatDispatchItem{CallID: "call-other", TaskID: "pq-queue-99", QueueItemID: "pq-queue-99"},
	)
	if merged.CallID != "call-immutable" || merged.TaskID != "task-immutable" || merged.QueueItemID != "pq-queue-99" {
		t.Fatalf("mergeDispatchItem must keep CallID/TaskID immutable: got %+v", merged)
	}
	assertCardClean(t, tt)
}
