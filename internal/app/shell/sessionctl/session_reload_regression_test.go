// session_reload_regression_test.go 回归列表读盘回包与后续模型选择、属性更新的交错。
package sessionctl_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestReloadSessionsPreservesNewerSelectionsAndRefreshesOtherFields(t *testing.T) {
	for _, selection := range []struct {
		name   string
		model  bool
		effort bool
	}{
		{name: "model", model: true},
		{name: "effort", effort: true},
		{name: "both", model: true, effort: true},
	} {
		for _, completed := range []bool{false, true} {
			phase := "pending"
			if completed {
				phase = "committed"
			}
			t.Run(selection.name+"/"+phase, func(t *testing.T) {
				a, store, ctrl, updates := newSessionReloadHarness(t)
				ctx := context.Background()
				original := a.Sessions[0]
				removed, err := store.Create(ctx)
				if err != nil {
					t.Fatal(err)
				}
				ctrl.ReloadSessions()
				staleReload := nextSessionReloadUpdate(t, updates)

				// 列表已经读出旧选择，控制写队列使旧回包分别晚于乐观更新或写入确认。
				release := make(chan struct{})
				t.Cleanup(func() {
					select {
					case <-release:
					default:
						close(release)
					}
				})
				if !a.RT.Data.DBWriter.Submit(func() { <-release }) {
					t.Fatal("写队列拒绝测试屏障")
				}
				host := &modelmenu.Host{SaveSelection: ctrl.SaveSelection}
				wantModel, wantHarness, wantEffort := original.Model, original.HarnessID, original.ThinkingEffort
				if selection.model {
					modelmenu.ChooseModel(a, host, 1)
					wantModel, wantHarness = a.Models[1].Id, a.Models[1].AgentID
				}
				if selection.effort {
					modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingHigh)
					wantEffort = string(llm.ThinkingHigh)
				}
				if _, err := store.Rename(ctx, original.ID, "列表刷新后应显示的新标题"); err != nil {
					t.Fatal(err)
				}
				if _, err := store.SetPinned(ctx, original.ID, true); err != nil {
					t.Fatal(err)
				}
				if _, err := store.Create(ctx); err != nil {
					t.Fatal(err)
				}
				if err := store.Delete(ctx, removed.ID); err != nil {
					t.Fatal(err)
				}
				if completed {
					close(release)
					a.RT.FlushDB()
					for len(updates) > 0 {
						(<-updates)()
					}
				}

				staleReload()
				assertReloadSelection(t, a, original.ID, wantModel, wantHarness, wantEffort)
				if !completed {
					close(release)
				}
				a.RT.FlushDB()
				want, err := store.List(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for !reflect.DeepEqual(a.Sessions, want) {
					nextSessionReloadUpdate(t, updates)()
					assertReloadSelection(t, a, original.ID, wantModel, wantHarness, wantEffort)
				}
			})
		}
	}
}

func TestReloadSessionsKeepsLatestRequestedSnapshot(t *testing.T) {
	a, store, ctrl, updates := newSessionReloadHarness(t)
	id := a.Sessions[0].ID
	ctrl.ReloadSessions()
	older := nextSessionReloadUpdate(t, updates)
	updated, err := store.Rename(context.Background(), id, "第二次列表刷新取得的新标题")
	if err != nil {
		t.Fatal(err)
	}
	ctrl.ReloadSessions()
	nextSessionReloadUpdate(t, updates)()
	older()
	if len(a.Sessions) != 1 || a.Sessions[0].Title != updated.Title || !a.Sessions[0].TitleEdited {
		t.Fatalf("较早列表回包覆盖了较新请求: %+v", a.Sessions)
	}
}

func TestReloadSessionsReadsAfterPendingSelectionWrites(t *testing.T) {
	a, store, ctrl, updates := newSessionReloadHarness(t)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	if !a.RT.Data.DBWriter.Submit(func() { <-release }) {
		t.Fatal("写队列拒绝测试屏障")
	}
	host := &modelmenu.Host{SaveSelection: ctrl.SaveSelection}
	modelmenu.ChooseModel(a, host, 1)
	modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingHigh)
	ctrl.ReloadSessions()
	close(release)
	a.RT.FlushDB()
	for len(updates) > 0 {
		(<-updates)()
	}
	want, err := store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Sessions, want) {
		t.Fatalf("刷新未读取此前接收的模型与档位写入: got=%+v want=%+v", a.Sessions, want)
	}
	assertReloadSelection(t, a, want[0].ID, a.Models[1].Id, a.Models[1].AgentID, "high")
}

func newSessionReloadHarness(t *testing.T) (*state.App, *session.Store, *sessionctl.Controller, chan func()) {
	t.Helper()
	dir := t.TempDir()
	store, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	original, err := store.CreateWithOptions(context.Background(), session.CreateOptions{Model: "native/initial", ThinkingEffort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	updates := make(chan func(), 32)
	rt := state.NewRuntime(state.RuntimeOptions{Store: store, Dispatch: func(fn func()) { updates <- fn }})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT: rt, CurrentID: original.ID, Sessions: []session.Summary{original},
		Models: []state.ComposerModel{
			{Id: original.Model},
			{Id: "external/new", AgentID: "external", PluginID: "example.engine"},
		},
	}
	a.EnsurePanes().Primary.SessionID = original.ID
	return a, store, sessionctl.New(a), updates
}

func nextSessionReloadUpdate(t *testing.T, updates <-chan func()) func() {
	t.Helper()
	select {
	case update := <-updates:
		return update
	case <-time.After(5 * time.Second):
		t.Fatal("等待列表或选择回包超时")
		return nil
	}
}

func assertReloadSelection(t *testing.T, a *state.App, id, model, harness, effort string) {
	t.Helper()
	got, found := a.FindSession(id)
	if !found || got.Model != model || got.HarnessID != harness || got.ThinkingEffort != effort {
		t.Fatalf("列表回包覆盖了较新选择: found=%v model=%q harness=%q effort=%q want=%q/%q/%q", found, got.Model, got.HarnessID, got.ThinkingEffort, model, harness, effort)
	}
}
