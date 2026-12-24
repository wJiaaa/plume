// title_summary_test.go 验证自动标题晚到回包与较新会话选择、手动标题的交错收敛。
package turnctl

import (
	"context"
	"reflect"
	"testing"
	"time"

	"plume/internal/app/chat/modelmenu"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type summaryTitleModel struct{}

func (summaryTitleModel) Stream(context.Context, []llm.Message, func(string)) (llm.Message, error) {
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "会话模型切换排查"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestLateAutoTitlePreservesNewerSessionFields(t *testing.T) {
	for _, source := range []string{"api", "engine"} {
		for _, manual := range []bool{false, true} {
			name := source + "/generated_title"
			if manual {
				name = source + "/manual_title"
			}
			t.Run(name, func(t *testing.T) {
				tc, sc, a, store, updates, external := newEngineTestHarness(t, newMockEngineRunner())
				ctx := context.Background()
				original, err := store.CreateWithOptions(ctx, session.CreateOptions{Model: "native/initial", ThinkingEffort: "low"})
				if err != nil {
					t.Fatal(err)
				}
				a.Models = []state.ComposerModel{{Id: original.Model}, external}
				a.Sessions = []session.Summary{original}
				a.CurrentID = original.ID
				a.EnsurePanes().Primary.SessionID = original.ID
				view := &state.SessionView{Id: original.ID}
				a.Views[original.ID] = view
				lateTitle := deferredTitleUpdate(t, source, tc, store, view)

				// 标题摘要已经读到旧模型，先完成用户后续选择，再放行该标题回包。
				host := &modelmenu.Host{SaveSelection: sc.SaveSelection}
				modelmenu.ChooseModel(a, host, 1)
				modelmenu.ChooseThinkingEffortForCurrent(a, host, llm.ThinkingHigh)
				a.RT.FlushDB()
				drainUpdates(updates)
				if _, err := store.SetPinned(ctx, original.ID, true); err != nil {
					t.Fatal(err)
				}
				if _, err := store.SetUnread(ctx, original.ID, true); err != nil {
					t.Fatal(err)
				}
				a.Sessions[0].Pinned, a.Sessions[0].Unread = true, true
				if manual {
					renamed, err := store.Rename(ctx, original.ID, "用户后来确定的标题")
					if err != nil {
						t.Fatal(err)
					}
					a.Sessions[0].Title, a.Sessions[0].TitleEdited = renamed.Title, renamed.TitleEdited
				}
				want, err := store.Get(ctx, original.ID)
				if err != nil {
					t.Fatal(err)
				}
				if want.Model != external.Id || want.HarnessID != external.AgentID || want.ThinkingEffort != "high" {
					t.Fatalf("后续模型选择未落盘: %+v", want)
				}

				lateTitle()
				if got := a.Sessions[0]; !reflect.DeepEqual(got, want) {
					t.Fatalf("晚到标题覆盖了较新会话字段: got=%+v want=%+v", got, want)
				}
				if a.ModelIdx != 1 || a.ThinkingEffortForSession(original.ID) != llm.ThinkingHigh {
					t.Fatal("晚到标题改变了输入框的模型或思考档位")
				}
			})
		}
	}
}

func deferredTitleUpdate(t *testing.T, source string, tc *Controller, store *session.Store, view *state.SessionView) func() {
	t.Helper()
	callbacks := make(chan func(), 2)
	update := func(fn func()) { callbacks <- fn }
	if source == "engine" {
		_, applied, err := tc.ApplyEngineSessionTitle(context.Background(), store, view, view.Id, "会话模型切换排查", update)
		if err != nil || !applied {
			t.Fatalf("生成外部引擎标题失败: applied=%v err=%v", applied, err)
		}
	} else {
		tc.StartAutoTitleAsync(view, nil, summaryTitleModel{}, view.Id, "请排查切换模型时自动标题回包覆盖较新选择的问题", "native", "title", nil, update)
		// 首个回调只登记标题取消函数，第二个回调才应用持久化摘要。
		(<-callbacks)()
	}
	select {
	case callback := <-callbacks:
		return callback
	case <-time.After(5 * time.Second):
		t.Fatal("等待自动标题回包超时")
		return nil
	}
}
