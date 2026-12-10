// guard_regression_test.go 覆盖 procstdio 接入 capgate.ContextError 后的生产入口回归。
package procstdio

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

func TestProcstdioContextCancellationAndDeadlineRegression(t *testing.T) {
	mgr := New(Config{DataDir: t.TempDir()})
	t.Cleanup(mgr.CloseAll)

	caller := capgate.CallerIdentity{
		PluginID: "com.example.procstdio.guard",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapProcessStdio, Binaries: []string{"demo-cli"}},
		},
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()

	checkCode := func(t *testing.T, label string, err error, want pluginapi.Code) {
		t.Helper()
		var pe *pluginapi.Error
		if !errors.As(err, &pe) || pe.Code != want {
			t.Fatalf("%s err = %v, want *pluginapi.Error(%q)", label, err, want)
		}
	}

	// 1. HandleCapability 入口。
	_, err := mgr.HandleCapability(cancelCtx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProcessStdio,
		Action:     "resolve",
		Payload:    json.RawMessage(`{"binary":"demo-cli"}`),
	})
	checkCode(t, "HandleCapability(cancelled)", err, pluginapi.CodeCancelled)

	_, err = mgr.HandleCapability(deadlineCtx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapProcessStdio,
		Action:     "resolve",
		Payload:    json.RawMessage(`{"binary":"demo-cli"}`),
	})
	checkCode(t, "HandleCapability(deadline)", err, pluginapi.CodeDeadlineExceeded)

	// 2. Spawn 入口。
	_, err = mgr.Spawn(cancelCtx, caller.PluginID, SpawnRequest{Binary: "demo-cli"})
	checkCode(t, "Spawn(cancelled)", err, pluginapi.CodeCancelled)

	_, err = mgr.Spawn(deadlineCtx, caller.PluginID, SpawnRequest{Binary: "demo-cli"})
	checkCode(t, "Spawn(deadline)", err, pluginapi.CodeDeadlineExceeded)

	// 3. Write 入口（经 requireOwnedProc 校验上下文）。
	_, err = mgr.Write(cancelCtx, caller.PluginID, "proc-1", "aGk=")
	checkCode(t, "Write(cancelled)", err, pluginapi.CodeCancelled)

	_, err = mgr.Write(deadlineCtx, caller.PluginID, "proc-1", "aGk=")
	checkCode(t, "Write(deadline)", err, pluginapi.CodeDeadlineExceeded)
}
