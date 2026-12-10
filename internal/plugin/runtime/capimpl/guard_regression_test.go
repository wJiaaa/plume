// guard_regression_test.go 覆盖 capimpl 接入 capgate.ContextError 与 capgate.RejectSymlinkNode 后的生产入口回归。
package capimpl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

func TestCapimplContextDeadlineAndStorageSymlinkRegression(t *testing.T) {
	dataDir := t.TempDir()
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.capimpl.guard"}

	// 1. Router.Invoke 上下文取消与超时映射。
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.Invoke(cancelCtx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Action:     "get",
		Payload:    json.RawMessage(`{"key":"k"}`),
	})
	assertPluginErrCode(t, err, pluginapi.CodeCancelled)

	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	_, err = r.Invoke(deadlineCtx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Action:     "get",
		Payload:    json.RawMessage(`{"key":"k"}`),
	})
	assertPluginErrCode(t, err, pluginapi.CodeDeadlineExceeded)

	// 2. store.write 路径包含符号链接节点时由 verifyStorageHierarchy -> capgate.RejectSymlinkNode 拒绝。
	outside := t.TempDir()
	pluginDir := filepath.Join(dataDir, pluginDataDirName, caller.PluginID)
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		t.Fatal(err)
	}
	storeFile := filepath.Join(pluginDir, "store.json")
	if err := os.Symlink(filepath.Join(outside, "evil.json"), storeFile); err != nil {
		t.Skip("symlink unavailable")
	}
	_, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreWrite,
		Action:     "set",
		Payload:    json.RawMessage(`{"key":"k","value":"v"}`),
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
}
