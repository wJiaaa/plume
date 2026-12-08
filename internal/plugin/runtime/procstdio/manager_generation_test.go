// manager_generation_test.go 覆盖 procstdio 按 (pluginID, instanceGen) 双代际隔离、精准投递、按代际回收与并发竞态测试。
package procstdio

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

type genEvent struct {
	pluginID string
	gen      uint64
	ev       pluginapi.ProcessStdioEvent
}

func TestDualGenerationIsolationStdioRoutingAndCloseInstance(t *testing.T) {
	_, helperPath := setupHelperBinary(t, "demo-cli")

	var (
		evMu    sync.Mutex
		events  []genEvent
		eventCh = make(chan genEvent, 64)
	)
	mgr := New(Config{
		DataDir: t.TempDir(),
		OnInstanceEvent: func(pluginID string, instanceGen uint64, ev pluginapi.ProcessStdioEvent) {
			rec := genEvent{pluginID: pluginID, gen: instanceGen, ev: ev}
			evMu.Lock()
			events = append(events, rec)
			evMu.Unlock()
			eventCh <- rec
		},
	})
	defer mgr.CloseAll()

	const pluginID = "com.example.dualgen"
	callerG1 := capgate.CallerIdentity{
		PluginID:     pluginID,
		InstanceGen:  1,
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapProcessStdio, Binaries: []string{"demo-cli"}}},
	}
	callerG2 := capgate.CallerIdentity{
		PluginID:     pluginID,
		InstanceGen:  2,
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapProcessStdio, Binaries: []string{"demo-cli"}}},
	}
	callerG0 := capgate.CallerIdentity{
		PluginID:     pluginID,
		InstanceGen:  0,
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapProcessStdio, Binaries: []string{"demo-cli"}}},
	}

	spawnFor := func(caller capgate.CallerIdentity, mode string) SpawnResult {
		t.Helper()
		raw, err := capCall(t, mgr, caller, "spawn", helperSpawnReq(helperPath, mode))
		if err != nil {
			t.Fatalf("spawn for gen=%d failed: %v", caller.InstanceGen, err)
		}
		var res SpawnResult
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatalf("unmarshal spawn result: %v", err)
		}
		return res
	}

	p1 := spawnFor(callerG1, "echo-raw")
	p2 := spawnFor(callerG2, "echo-raw")
	if mgr.ActiveCount(pluginID) != 2 || mgr.ActiveCountForGeneration(pluginID, 1) != 1 || mgr.ActiveCountForGeneration(pluginID, 2) != 1 {
		t.Fatalf("unexpected active counts: total=%d g1=%d g2=%d",
			mgr.ActiveCount(pluginID), mgr.ActiveCountForGeneration(pluginID, 1), mgr.ActiveCountForGeneration(pluginID, 2))
	}

	// 1. 同插件跨代际访问（gen2 访问 gen1，gen1 访问 gen2，gen0 越权访问 gen1）必须返回与不存在完全一致的 permission_denied。
	_, missErr := capCall(t, mgr, callerG2, "kill", map[string]any{"procId": "proc-missing", "force": true})
	missPE := assertErrCode(t, missErr, pluginapi.CodePermissionDenied)
	for _, tc := range []struct {
		caller  capgate.CallerIdentity
		action  string
		payload any
	}{
		{callerG2, "write", map[string]string{"procId": p1.ProcID, "dataBase64": base64.StdEncoding.EncodeToString([]byte("x"))}},
		{callerG2, "close_stdin", map[string]string{"procId": p1.ProcID}},
		{callerG2, "kill", map[string]any{"procId": p1.ProcID, "force": true}},
		{callerG1, "write", map[string]string{"procId": p2.ProcID, "dataBase64": base64.StdEncoding.EncodeToString([]byte("x"))}},
		{callerG0, "write", map[string]string{"procId": p1.ProcID, "dataBase64": base64.StdEncoding.EncodeToString([]byte("x"))}},
	} {
		_, err := capCall(t, mgr, tc.caller, tc.action, tc.payload)
		if pe := assertErrCode(t, err, pluginapi.CodePermissionDenied); pe.Message != missPE.Message {
			t.Fatalf("cross-gen ownership leaked existence: got %q want %q", pe.Message, missPE.Message)
		}
	}

	// 2. 双代际各自写入 stdin，OnInstanceEvent 必须带各自精准 instanceGen 投递回显。
	if _, err := capCall(t, mgr, callerG1, "write", map[string]string{
		"procId": p1.ProcID, "dataBase64": base64.StdEncoding.EncodeToString([]byte("from-g1")),
	}); err != nil {
		t.Fatalf("g1 write failed: %v", err)
	}
	if _, err := mgr.Write(capgate.WithInstanceGen(context.Background(), 2), pluginID, p2.ProcID, base64.StdEncoding.EncodeToString([]byte("from-g2"))); err != nil {
		t.Fatalf("g2 ctx write failed: %v", err)
	}

	waitStdout := func(procID string, wantGen uint64, wantText string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			evMu.Lock()
			var buf []byte
			for _, rec := range events {
				if rec.ev.ProcID != procID || rec.ev.Kind != "stdout" {
					continue
				}
				if rec.pluginID != pluginID || rec.gen != wantGen {
					evMu.Unlock()
					t.Fatalf("event for %s tagged with wrong owner (%s, %d), want (%s, %d)", procID, rec.pluginID, rec.gen, pluginID, wantGen)
				}
				b, _ := base64.StdEncoding.DecodeString(rec.ev.DataBase64)
				buf = append(buf, b...)
			}
			evMu.Unlock()
			if string(buf) == wantText {
				return
			}
			select {
			case <-eventCh:
			case <-deadline:
				t.Fatalf("timed out waiting stdout %q for %s (got %q)", wantText, procID, string(buf))
			}
		}
	}
	waitStdout(p1.ProcID, 1, "from-g1")
	waitStdout(p2.ProcID, 2, "from-g2")

	// 3. CloseInstance(pluginID, 1) 仅强杀 gen1 子进程，gen2 子进程必须继续存活并可正常写入与关闭。
	mgr.CloseInstance(pluginID, 1)
	if mgr.ActiveCountForGeneration(pluginID, 1) != 0 || mgr.ActiveCountForGeneration(pluginID, 2) != 1 || mgr.ActiveCount(pluginID) != 1 {
		t.Fatalf("CloseInstance(1) disturbed gen2: total=%d g1=%d g2=%d",
			mgr.ActiveCount(pluginID), mgr.ActiveCountForGeneration(pluginID, 1), mgr.ActiveCountForGeneration(pluginID, 2))
	}
	waitUntil(t, 3*time.Second, "gen1 pid exited", func() bool { return !isProcessAlive(p1.PID) })
	if !isProcessAlive(p2.PID) {
		t.Fatalf("gen2 pid %d was unexpectedly killed by CloseInstance(1)", p2.PID)
	}
	if _, err := capCall(t, mgr, callerG2, "write", map[string]string{
		"procId": p2.ProcID, "dataBase64": base64.StdEncoding.EncodeToString([]byte("+alive")),
	}); err != nil {
		t.Fatalf("g2 write after CloseInstance(1) failed: %v", err)
	}
	waitStdout(p2.ProcID, 2, "from-g2+alive")

	// 4. 再拉起 gen3 子进程后调用 ClosePlugin(pluginID)，必须彻底清空全部代际（gen2 + gen3）。
	callerG3 := callerG2
	callerG3.InstanceGen = 3
	p3 := spawnFor(callerG3, "hold")
	if mgr.ActiveCount(pluginID) != 2 {
		t.Fatalf("expected 2 procs across gen2+gen3, got %d", mgr.ActiveCount(pluginID))
	}
	mgr.ClosePlugin(pluginID)
	if mgr.ActiveCount(pluginID) != 0 {
		t.Fatalf("expected 0 procs after ClosePlugin, got %d", mgr.ActiveCount(pluginID))
	}
	waitUntil(t, 3*time.Second, "all generations reaped after ClosePlugin", func() bool {
		return !isProcessAlive(p2.PID) && !isProcessAlive(p3.PID)
	})
}

func TestConcurrentGenerationCloseAndSpawnRace(t *testing.T) {
	_, helperPath := setupHelperBinary(t, "demo-cli")
	mgr := New(Config{DataDir: t.TempDir(), MaxPerPlugin: 16, MaxGlobal: 32})
	defer mgr.CloseAll()

	const pluginID = "com.example.racegen"
	ctxG2 := capgate.WithInstanceGen(context.Background(), 2)
	pKeep, err := mgr.Spawn(ctxG2, pluginID, helperSpawnReq(helperPath, "hold"))
	if err != nil {
		t.Fatalf("spawn gen2 keeper failed: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctxG1 := capgate.WithInstanceGen(context.Background(), 1)
			for j := 0; j < 3; j++ {
				if res, serr := mgr.Spawn(ctxG1, pluginID, helperSpawnReq(helperPath, "hold")); serr == nil {
					_, _ = mgr.Kill(ctxG1, pluginID, res.ProcID, true)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 4; j++ {
			mgr.CloseInstance(pluginID, 1)
		}
	}()
	wg.Wait()

	// gen1 回收竞态绝不能误杀或卸载 gen2 的存活子进程。
	if mgr.ActiveCountForGeneration(pluginID, 2) != 1 || !isProcessAlive(pKeep.PID) {
		t.Fatalf("gen2 keeper disturbed by concurrent gen1 CloseInstance: count=%d alive=%v",
			mgr.ActiveCountForGeneration(pluginID, 2), isProcessAlive(pKeep.PID))
	}
	mgr.ClosePlugin(pluginID)
	if mgr.ActiveCount(pluginID) != 0 {
		t.Fatalf("expected 0 active procs after final ClosePlugin, got %d", mgr.ActiveCount(pluginID))
	}
}
