package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

type stewardProbeAdapter struct{}

func (stewardProbeAdapter) Invoke(_ context.Context, call pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return pluginapi.ToolResult{Output: call.Input}, nil
}
func (stewardProbeAdapter) OnHook(_ context.Context, _ pluginapi.HookEvent) error    { return nil }
func (stewardProbeAdapter) OnAction(_ context.Context, _ uischema.ActionEvent) error { return nil }

func TestStewardProbeExclusiveControlStopAndCapabilityGate(t *testing.T) {
	host := New(Config{
		DataDir: t.TempDir(),
		HostAPI: pluginapi.V1_1Range,
	})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	// 1. 注册 3 个探针插件：一个无 manage 权、两个具备 V1.1 session.observe.all + session.manage。
	mkManifest := func(id, name string, caps []pluginapi.Capability) pluginapi.Manifest {
		return pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			Version:         "1.1.0",
			DisplayName:     name,
			API:             pluginapi.V1_1Range,
			Tools: []pluginapi.ToolDef{{
				Name:        "ping",
				Title:       "Ping",
				Description: "steward probe",
				InputSchema: pluginapi.ObjectSpec{Type: "object"},
				OutputSchema: pluginapi.ObjectSpec{
					Type: "object",
				},
			}},
			Hooks:        []pluginapi.Hook{pluginapi.HookSessionOpened, pluginapi.HookTurnFinished},
			Capabilities: caps,
		}
	}
	if err := host.RegisterBuiltin(mkManifest("plume.steward-observer", "只读观察者", []pluginapi.Capability{pluginapi.CapSessionObserveAll}), stewardProbeAdapter{}); err != nil {
		t.Fatalf("注册只读观察者失败：%v", err)
	}
	if err := host.RegisterBuiltin(mkManifest("plume.steward-probe-a", "Steward Probe A", []pluginapi.Capability{pluginapi.CapSessionObserveAll, pluginapi.CapSessionManage}), stewardProbeAdapter{}); err != nil {
		t.Fatalf("注册 Steward Probe A 失败：%v", err)
	}
	if err := host.RegisterBuiltin(mkManifest("plume.steward-probe-b", "Steward Probe B", []pluginapi.Capability{pluginapi.CapSessionManage}), stewardProbeAdapter{}); err != nil {
		t.Fatalf("注册 Steward Probe B 失败：%v", err)
	}

	// 2. 缺失 session.manage 能力的插件必须被拒绝接管。
	if _, err := host.ClaimSteward("plume.steward-observer"); err == nil {
		t.Fatal("未声明 session.manage 能力的插件绝不可接管会话")
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("期望 permission_denied，got=%v", err)
		}
	}

	var (
		cbMu   sync.Mutex
		events []pluginapi.StewardControlState
	)
	host.SetStewardCallback(func(st pluginapi.StewardControlState) {
		cbMu.Lock()
		events = append(events, st)
		cbMu.Unlock()
	})

	// 3. 授权 Probe A 接管：独占开启、未核实转话声明清晰、强制禁止「以后不再问」。
	stA, err := host.ClaimSteward("plume.steward-probe-a")
	if err != nil {
		t.Fatalf("ClaimSteward A 失败：%v", err)
	}
	if !stA.Active || stA.PluginID != "plume.steward-probe-a" || stA.ObserveScope != pluginapi.StewardObserveAll || stA.ManageScope != pluginapi.StewardManageSessions || !stA.ForbidAlwaysOK {
		t.Fatalf("Steward 状态不符合预期：%+v", stA)
	}
	if notice := stA.RelayNotice(); notice == "" || !host.IsStewardActive() {
		t.Fatalf("未生成明确代管转话未核实声明：%q", notice)
	}

	// 4. 独占语义：切换至 Probe B 时原子替换 A。
	stB, err := host.ClaimSteward("plume.steward-probe-b")
	if err != nil {
		t.Fatalf("ClaimSteward B 失败：%v", err)
	}
	if !stB.Active || stB.PluginID != "plume.steward-probe-b" || host.StewardState().PluginID != "plume.steward-probe-b" {
		t.Fatalf("独占切换失败：%+v", stB)
	}

	// 5. 停止代管立即收回全部代管权。
	stopped := host.StopSteward()
	if stopped.Active || host.IsStewardActive() {
		t.Fatalf("StopSteward 后必须立即清零：%+v", stopped)
	}

	// 6. 验证工具调用正常（确认 V1.1 不破坏现有调用链）。
	res, err := host.Call(context.Background(), "plume.steward-probe-a/ping", json.RawMessage(`{}`))
	if err != nil || string(res.Output) != "{}" {
		t.Fatalf("V1.1 插件工具调用失败：err=%v out=%s", err, string(res.Output))
	}

	cbMu.Lock()
	gotEvents := len(events)
	cbMu.Unlock()
	if gotEvents != 3 {
		t.Fatalf("期望 3 次状态变更回调（A -> B -> Stop），got=%d", gotEvents)
	}
}

func TestStewardCloseCallbackReentrantHostCallsNeverDeadlock(t *testing.T) {
	host := New(Config{
		DataDir: t.TempDir(),
		HostAPI: pluginapi.V1_1Range,
	})
	m := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.steward-reentrant",
		Version:         "1.1.0",
		DisplayName:     "Steward Reentrant",
		API:             pluginapi.V1_1Range,
		Capabilities:    []pluginapi.Capability{pluginapi.CapSessionManage},
	}
	if err := host.RegisterBuiltin(m, stewardProbeAdapter{}); err != nil {
		t.Fatal(err)
	}
	if _, err := host.ClaimSteward("plume.steward-reentrant"); err != nil {
		t.Fatal(err)
	}
	// 在回调中直接重入 host.List()/Stats()，Close() 绝不可在持 h.mu 时触发回调导致死锁（P0-3 回归）。
	reentered := make(chan struct{}, 2)
	host.SetStewardCallback(func(st pluginapi.StewardControlState) {
		_ = host.List()
		_ = host.Stats()
		if !st.Active {
			reentered <- struct{}{}
		}
	})
	if err := host.Close(context.Background()); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	select {
	case <-reentered:
	default:
		t.Fatal("Close 未在锁外派发 Steward 停止回调")
	}
	// 已关闭宿主绝不可再激活 Steward。
	if _, err := host.ClaimSteward("plume.steward-reentrant"); err == nil {
		t.Fatal("已关闭宿主应拒绝 ClaimSteward")
	}
}
