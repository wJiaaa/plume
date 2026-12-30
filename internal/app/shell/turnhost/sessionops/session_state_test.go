// session_state_test.go 验证单源五层会话权限求值：启动上限、父会话继承、单对话双向覆写与角色上限。
package sessionops

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
)

func TestResolveSessionPermissionTakesStricterLaunchMode(t *testing.T) {
	for _, tc := range []struct {
		name, global, launch string
		want                 approval.PermissionMode
	}{
		{"拍档比全局严时用拍档的", "auto", "ask", approval.PermissionAsk},
		{"拍档比全局松时用全局的", "ask", "auto", approval.PermissionAsk},
		{"全局完全访问时拍档的帮我批准生效", "bypass", "auto", approval.PermissionAuto},
		{"没给时照旧跟全局", "bypass", "", approval.PermissionBypass},
		{"不认识的档位不起作用", "bypass", "root", approval.PermissionBypass},
		{"旧 full 别名按 auto 归一化", "full", "", approval.PermissionAuto},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{
				Prefs:    prefs.NewStore(prefs.Preferences{PermissionMode: tc.global}),
				Sessions: []session.Summary{{ID: "member", PermissionMode: tc.launch}},
			}
			if got := ResolveSessionPermission(a, "member").Mode; got != tc.want {
				t.Fatalf("全局 %q、启动档位 %q 时应为 %q，got=%q", tc.global, tc.launch, tc.want, got)
			}
		})
	}

	// 单对话显式覆写（如计划批准后提到 auto）也越不过启动时给的 ask 上限。
	a := &state.App{
		Prefs:    prefs.NewStore(prefs.Preferences{PermissionMode: "ask"}),
		Sessions: []session.Summary{{ID: "member", PermissionMode: "ask"}},
	}
	a.AgentRuntime.Workflow.BeginSessionPermChange("member", approval.PermissionAuto, false)
	if got := ResolveSessionPermission(a, "member").Mode; got != approval.PermissionAsk {
		t.Fatalf("单对话覆写不应放宽启动时给的上限，got=%q", got)
	}
}

func TestSubsessionInheritsParentBypassMode(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{})
	rt.Agent = &agent.Kernel{}
	rt.Agent.SetRoleResolver(func(sessionID string) *agent.RoleBinding {
		if sessionID == "child-ro" {
			return &agent.RoleBinding{PermissionCeiling: approval.PermissionAsk}
		}
		return nil
	})
	a := &state.App{
		RT:    rt,
		Prefs: prefs.NewStore(prefs.Preferences{PermissionMode: string(approval.PermissionAuto)}),
		Sessions: []session.Summary{
			{ID: "parent", Title: "Parent"},
			{ID: "child-inherit", ParentSessionID: "parent", Owner: "subagents"},
			{ID: "child-override", ParentSessionID: "parent", Owner: "subagents"},
			{ID: "child-ro", ParentSessionID: "parent", Owner: "subagents"},
		},
	}
	// 父对话单独开启 bypass，全局仍为 auto。
	a.AgentRuntime.Workflow.BeginSessionPermChange("parent", approval.PermissionBypass, false)
	// 子对话 child-override 显式覆写为 ask。
	a.AgentRuntime.Workflow.BeginSessionPermChange("child-override", approval.PermissionAsk, false)

	if res := ResolveSessionPermission(a, "child-inherit"); res.Mode != approval.PermissionBypass || res.Attendance != approval.AttendanceDelegated {
		t.Fatalf("未显式覆写的子对话应继承父对话 bypass 且保持 AttendanceDelegated，got=%+v", res)
	}
	if res := ResolveSessionPermission(a, "child-override"); res.Mode != approval.PermissionAsk {
		t.Fatalf("显式设为 ask 的子对话应优先采用自身选择，got=%+v", res)
	}
	if res := ResolveSessionPermission(a, "child-ro"); res.Mode != approval.PermissionAsk {
		t.Fatalf("带只读/ask 角色上限的子对话必须仍受限于 ask，got=%+v", res)
	}
}

func TestSetSessionPermissionAsyncDefersUpgradeChoiceUntilSaved(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	created, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "AsyncUpgrade"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	dispatched := make(chan func(), 4)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Store:    store,
		Dispatch: func(fn func()) { dispatched <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{
		RT:       rt,
		Prefs:    prefs.NewStore(prefs.Preferences{PermissionMode: string(approval.PermissionAsk)}),
		Sessions: []session.Summary{created},
	}
	a.AgentRuntime.Workflow.HydrateSessionPerm(created.ID, approval.PermissionAsk, 0)

	appliedCount := 0
	SetSessionPermissionAsync(a, created.ID, approval.PermissionBypass, func(sid string, tightened bool) {
		if sid == created.ID && !tightened {
			appliedCount++
		}
	})

	// DBWriter 回调回到主线程确认前，新发轮次读取 ResolveSessionPermission 必须仍为 ask。
	if got := ResolveSessionPermission(a, created.ID).Mode; got != approval.PermissionAsk {
		t.Fatalf("升权落盘回主线程确认前不得提前放行 bypass，got=%q", got)
	}
	if appliedCount != 0 {
		t.Fatalf("落盘确认前不应触发 onEffective，appliedCount=%d", appliedCount)
	}

	select {
	case fn := <-dispatched:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("等待 DBWriter 完成回调超时")
	}
	if got := ResolveSessionPermission(a, created.ID).Mode; got != approval.PermissionBypass {
		t.Fatalf("落盘确认回主线程后应正式晋升为 bypass，got=%q", got)
	}
	if appliedCount != 1 {
		t.Fatalf("落盘确认后应恰好触发 1 次 onEffective，got=%d", appliedCount)
	}
}

func TestNextMsgIDAndStoredMessageMonotonic(t *testing.T) {
	first := NextMsgID()
	second := NextMsgID()
	if first <= 0 || second != first+1 {
		t.Fatalf("NextMsgID 应严格递增且为正数：first=%d second=%d", first, second)
	}

	m1 := StoredMessage(nil, session.Record{Seq: 0, Message: llm.Message{Role: llm.RoleUser}})
	m2 := StoredMessage(nil, session.Record{Seq: 1, Message: llm.Message{Role: llm.RoleAssistant}})
	if m1.Id <= second || m2.Id <= m1.Id {
		t.Fatalf("StoredMessage 应使用单调递增 NextMsgID 且不依赖 state.App：second=%d m1=%d m2=%d", second, m1.Id, m2.Id)
	}

	const workers = 4
	const perWorker = 32
	ch := make(chan int, workers*perWorker)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWorker {
				ch <- NextMsgID()
			}
		}()
	}
	wg.Wait()
	close(ch)
	seen := make(map[int]bool, workers*perWorker)
	for id := range ch {
		if id <= m2.Id || seen[id] {
			t.Fatalf("并发 NextMsgID 出现非递增或重复 ID: %d", id)
		}
		seen[id] = true
	}
}
