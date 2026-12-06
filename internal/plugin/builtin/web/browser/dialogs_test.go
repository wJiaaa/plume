package browser

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"
)

type dialogDrainPageHandle struct {
	calls atomic.Int32
}

func (f *dialogDrainPageHandle) Load(context.Context, ResolvedTarget) error { return nil }
func (f *dialogDrainPageHandle) URL() string                                { return "https://example.com" }
func (f *dialogDrainPageHandle) Title() string                              { return "Example" }
func (f *dialogDrainPageHandle) IsLoading() bool                            { return false }
func (f *dialogDrainPageHandle) CanGoBack() bool                            { return false }
func (f *dialogDrainPageHandle) CanGoForward() bool                         { return false }
func (f *dialogDrainPageHandle) SetAgentMode(bool)                          {}
func (f *dialogDrainPageHandle) Act(context.Context, ActRequest) (ActOutcome, error) {
	return ActOutcome{OK: true}, nil
}
func (f *dialogDrainPageHandle) SetViewport(context.Context, ViewportSpec) error { return nil }
func (f *dialogDrainPageHandle) Screenshot(context.Context) (ScreenshotResult, error) {
	return ScreenshotResult{}, nil
}
func (f *dialogDrainPageHandle) Close() {}
func (f *dialogDrainPageHandle) ReadSnapshot(context.Context, PageReadRequest) (PageSnapshot, error) {
	n := f.calls.Add(1)
	snap := PageSnapshot{URL: "https://example.com", Title: "Example", Text: "stable", TotalChars: 6}
	if n == 1 {
		snap.Dialogs = []DialogRecord{{Type: "confirm", Message: "Proceed?"}}
	}
	return snap, nil
}

func TestWaitStableAccumulatesDialogsAcrossSamples(t *testing.T) {
	mgr := NewManager(nil, nil)
	h := &dialogDrainPageHandle{}
	snap, err := mgr.WaitStable(context.Background(), h, 2*time.Second)
	if err != nil {
		t.Fatalf("WaitStable failed: %v", err)
	}
	if h.calls.Load() < 2 {
		t.Fatalf("expected multiple stability samples, got %d", h.calls.Load())
	}
	if len(snap.Dialogs) != 1 || snap.Dialogs[0].Type != "confirm" || snap.Dialogs[0].Message != "Proceed?" {
		t.Fatalf("expected first-sample confirm dialog preserved across WaitStable samples, got %+v", snap.Dialogs)
	}
}

func TestFormatPageSnapshotOutput_IncludesMergedDialogs(t *testing.T) {
	out := formatPageSnapshotOutput(
		TabInfo{ID: "tab-1", URL: "https://example.com", Title: "Example"},
		PageSnapshot{
			URL:     "https://example.com",
			Title:   "Example",
			Text:    "hello",
			Dialogs: []DialogRecord{{Type: "alert", Message: "after-read"}},
		},
		&ActOutcome{
			OK:      true,
			Message: "clicked #btn",
			Dialogs: []DialogRecord{{Type: "confirm", Message: "Delete item?"}},
		},
		"done",
	)
	var parsed struct {
		Dialogs []DialogRecord `json:"dialogs"`
	}
	if err := json.Unmarshal([]byte(out.Content), &parsed); err != nil {
		t.Fatalf("unmarshal tool output: %v", err)
	}
	if len(parsed.Dialogs) != 2 {
		t.Fatalf("expected 2 merged dialogs, got %+v", parsed.Dialogs)
	}
	if parsed.Dialogs[0].Type != "confirm" || parsed.Dialogs[0].Message != "Delete item?" {
		t.Fatalf("unexpected first dialog: %+v", parsed.Dialogs[0])
	}
	if parsed.Dialogs[1].Type != "alert" || parsed.Dialogs[1].Message != "after-read" {
		t.Fatalf("unexpected second dialog: %+v", parsed.Dialogs[1])
	}
}
