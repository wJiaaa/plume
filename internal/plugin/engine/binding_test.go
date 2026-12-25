// binding_test.go 验证外部引擎运行期双向热切档（OpEngineTurnPermission）与收紧超时/不支持/拒收时的 Fail-Closed 强取消护栏。
package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

type livePermTestRunner struct {
	*testRunner
	permMu    sync.Mutex
	permCalls []pluginapi.EngineTurnPermissionRequest
	onPerm    func(ctx context.Context, pluginID string, req pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, error)
}

func newLivePermTestRunner() *livePermTestRunner {
	return &livePermTestRunner{testRunner: newTestRunner()}
}

func (r *livePermTestRunner) UpdateEnginePermission(
	ctx context.Context,
	pluginID string,
	req pluginapi.EngineTurnPermissionRequest,
) (pluginapi.EngineTurnPermissionResponse, error) {
	r.permMu.Lock()
	r.permCalls = append(r.permCalls, req)
	fn := r.onPerm
	r.permMu.Unlock()
	if fn != nil {
		return fn(ctx, pluginID, req)
	}
	return pluginapi.EngineTurnPermissionResponse{Accepted: true, Generation: req.Generation}, nil
}

func TestLivePermissionTightenCancelsUnresponsiveExternalEngine(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	cwd := t.TempDir()
	sess, err := st.CreateInProject(ctx, "p-live-perm", cwd)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 放宽档位但引擎不支持 LivePermissionSwitch：不中断在途回合，返回 DeferredNotice=true。
	t.Run("relax_without_live_switch_defers_without_cancel", func(t *testing.T) {
		runner := newLivePermTestRunner()
		turnCtx, cancelTurn := context.WithCancel(ctx)
		defer cancelTurn()
		run := ActiveRun{
			TurnID: "turn-defer", PluginID: "plug.a", EngineID: "coder-a", SessionID: sess.ID,
			PermissionMode: string(agent.PermissionAsk),
			Capabilities:   pluginapi.EngineCapabilities{LivePermissionSwitch: false},
			LiveState:      NewActiveRunPermissionState(agent.PermissionAsk, false, 2, cancelTurn),
		}
		res := SyncExternalTurnPermission(ctx, runner, run, approval.PermissionResolution{Mode: agent.PermissionBypass}, 3)
		if res.Applied || !res.DeferredNotice || res.TurnCancelled {
			t.Fatalf("relax without LivePermissionSwitch should defer cleanly: %+v", res)
		}
		if turnCtx.Err() != nil || len(runner.cancelCalls) != 0 {
			t.Fatalf("relax must not cancel running turn: ctxErr=%v cancels=%v", turnCtx.Err(), runner.cancelCalls)
		}
	})

	// 2. 放宽/收紧且引擎支持 LivePermissionSwitch 并 ACK：返回 Applied=true 并推进单调代际。
	t.Run("live_switch_ack_applies_and_advances_generation", func(t *testing.T) {
		runner := newLivePermTestRunner()
		turnCtx, cancelTurn := context.WithCancel(ctx)
		defer cancelTurn()
		run := ActiveRun{
			TurnID: "turn-ack", PluginID: "plug.a", EngineID: "coder-a", SessionID: sess.ID,
			PermissionMode: string(agent.PermissionBypass),
			Capabilities:   pluginapi.EngineCapabilities{LivePermissionSwitch: true},
			LiveState:      NewActiveRunPermissionState(agent.PermissionBypass, false, 4, cancelTurn),
		}
		res := SyncExternalTurnPermission(ctx, runner, run, approval.PermissionResolution{Mode: agent.PermissionAuto}, 5)
		if !res.Applied || res.DeferredNotice || res.TurnCancelled || res.Generation != 5 {
			t.Fatalf("expected ACKed live tighten with gen=5: %+v", res)
		}
		mode, ro, gen := run.LiveState.Snapshot()
		if mode != agent.PermissionAuto || ro || gen != 5 || turnCtx.Err() != nil {
			t.Fatalf("unexpected live state after ACK: mode=%s ro=%v gen=%d err=%v", mode, ro, gen, turnCtx.Err())
		}
		if len(runner.permCalls) != 1 || runner.permCalls[0].PermissionMode != string(agent.PermissionAuto) || runner.permCalls[0].Generation != 5 {
			t.Fatalf("unexpected wire request: %+v", runner.permCalls)
		}
	})

	// 3. 收紧档位且引擎不支持 LivePermissionSwitch：立即 Fail-Closed 取消在途回合。
	t.Run("tighten_without_live_switch_cancels_fail_closed", func(t *testing.T) {
		runner := newLivePermTestRunner()
		turnCtx, cancelTurn := context.WithCancel(ctx)
		defer cancelTurn()
		run := ActiveRun{
			TurnID: "turn-no-cap", PluginID: "plug.a", EngineID: "coder-a", SessionID: sess.ID,
			PermissionMode: string(agent.PermissionBypass),
			Capabilities:   pluginapi.EngineCapabilities{LivePermissionSwitch: false},
			LiveState:      NewActiveRunPermissionState(agent.PermissionBypass, false, 1, cancelTurn),
		}
		res := SyncExternalTurnPermission(ctx, runner, run, approval.PermissionResolution{Mode: agent.PermissionAsk}, 2)
		if !res.TurnCancelled || res.Applied {
			t.Fatalf("tighten without capability must fail-closed cancel: %+v", res)
		}
		if turnCtx.Err() == nil || len(runner.cancelCalls) != 1 {
			t.Fatalf("expected turnCtx canceled and CancelEngineTurn invoked: ctxErr=%v cancels=%v", turnCtx.Err(), runner.cancelCalls)
		}
	})

	// 4. 收紧档位且引擎返回 Accepted=false 或错误：立即 Fail-Closed 取消在途回合。
	t.Run("tighten_rejected_or_error_cancels_fail_closed", func(t *testing.T) {
		runner := newLivePermTestRunner()
		runner.onPerm = func(context.Context, string, pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, error) {
			return pluginapi.EngineTurnPermissionResponse{Accepted: false, Message: "busy"}, nil
		}
		turnCtx, cancelTurn := context.WithCancel(ctx)
		defer cancelTurn()
		run := ActiveRun{
			TurnID: "turn-reject", PluginID: "plug.a", EngineID: "coder-a", SessionID: sess.ID,
			PermissionMode: string(agent.PermissionAuto),
			Capabilities:   pluginapi.EngineCapabilities{LivePermissionSwitch: true},
			LiveState:      NewActiveRunPermissionState(agent.PermissionAuto, false, 2, cancelTurn),
		}
		res := SyncExternalTurnPermission(ctx, runner, run, approval.PermissionResolution{Mode: agent.PermissionAsk}, 3)
		if !res.TurnCancelled || turnCtx.Err() == nil || len(runner.cancelCalls) != 1 {
			t.Fatalf("rejected tighten must fail-closed cancel: res=%+v ctxErr=%v cancels=%v", res, turnCtx.Err(), runner.cancelCalls)
		}
	})

	// 5. 端到端验证：PluginTurnEngine.RunTurn 正在执行外部引擎回合，用户热收紧（bypass -> ask），
	//    但远端引擎卡死不回 ACK，超时后宿主自动 Fail-Closed 取消 RunEngineTurn 并将回合收敛为 Cancelled。
	t.Run("end_to_end_unresponsive_engine_cancelled_on_tighten_timeout", func(t *testing.T) {
		runner := newLivePermTestRunner()
		started := make(chan ActiveRun, 1)
		runner.onPerm = func(pctx context.Context, _ string, _ pluginapi.EngineTurnPermissionRequest) (pluginapi.EngineTurnPermissionResponse, error) {
			// 模拟远端进程卡死无响应，直到调用方超时。
			<-pctx.Done()
			return pluginapi.EngineTurnPermissionResponse{}, pctx.Err()
		}
		runner.onRun = func(rctx context.Context, _ string, req pluginapi.EngineTurnRequest, _ func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
			if req.PermissionMode != string(agent.PermissionBypass) || req.PermissionGen != 7 || !req.Interactive {
				return pluginapi.EngineTurnResult{}, errors.New("unexpected initial EngineTurnRequest permission fields")
			}
			<-rctx.Done()
			return pluginapi.EngineTurnResult{StopReason: "cancelled"}, rctx.Err()
		}

		eng := NewPluginTurnEngine(PluginEngineConfig{
			AgentID:      "eng-a",
			Runner:       runner,
			Capabilities: pluginapi.EngineCapabilities{LivePermissionSwitch: true},
			Deps:         Deps{Store: st},
			LivePermission: func(string) (approval.PermissionResolution, uint64) {
				return approval.PermissionResolution{Mode: agent.PermissionBypass}, 7
			},
			ActiveHooks: ActiveRunHooks{
				Register: func(run ActiveRun) { started <- run },
			},
		})

		type turnOutcome struct {
			res agent.TurnResult
			err error
		}
		doneCh := make(chan turnOutcome, 1)
		go func() {
			r, e := eng.RunTurn(ctx, agent.NewKernel(st, agent.NewRegistry()), agent.TurnRequest{
				SessionID:  sess.ID,
				Text:       "long running task",
				Scope:      workspace.Scope{CWD: cwd},
				Permission: agent.PermissionBypass,
				Attendance: approval.AttendanceInteractive,
			}, agent.TurnCallbacks{})
			doneCh <- turnOutcome{res: r, err: e}
		}()

		var active ActiveRun
		select {
		case active = <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for external turn to register ActiveRun")
		}

		tightenCtx, cancelTighten := context.WithTimeout(ctx, 80*time.Millisecond)
		defer cancelTighten()
		syncRes := SyncExternalTurnPermission(tightenCtx, runner, active, approval.PermissionResolution{Mode: agent.PermissionAsk}, 8)
		if !syncRes.TurnCancelled || syncRes.Applied {
			t.Fatalf("unresponsive engine tighten must time out and cancel turn fail-closed: %+v", syncRes)
		}

		select {
		case out := <-doneCh:
			if out.res.Stop.Reason != session.StopReasonAborted {
				t.Fatalf("expected external turn to settle as Aborted after fail-closed abort, got stop=%+v err=%v", out.res.Stop, out.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("RunTurn did not abort promptly after SyncExternalTurnPermission fail-closed cancel")
		}
		runner.mu.Lock()
		cancels := append([]string(nil), runner.cancelCalls...)
		runner.mu.Unlock()
		if len(cancels) == 0 {
			t.Fatal("expected CancelEngineTurn to be called on fail-closed tighten timeout")
		}
	})
}
