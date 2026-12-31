// guard_test.go 覆盖 capext 接入 capgate.ContextError 与 capgate.RejectSymlinkNode 后的生产入口校验。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

func TestCapextContextGuardAndRejectSymlinks(t *testing.T) {
	r := capimpl.New(capimpl.Config{DataDir: t.TempDir()})
	deps := Deps{DataDir: t.TempDir()}
	RegisterAll(r, deps)

	caller := capgate.CallerIdentity{
		PluginID: "com.example.capext.guard",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapEngineList},
			{Name: pluginapi.CapSessionsRead},
		},
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()

	for _, tc := range []struct {
		name string
		ctx  context.Context
		cap  pluginapi.Capability
		act  string
		want pluginapi.Code
	}{
		{"engine_list_cancelled", cancelCtx, pluginapi.CapEngineList, "list", pluginapi.CodeCancelled},
		{"engine_list_deadline", deadlineCtx, pluginapi.CapEngineList, "list", pluginapi.CodeDeadlineExceeded},
		{"sessions_read_cancelled", cancelCtx, pluginapi.CapSessionsRead, "list", pluginapi.CodeCancelled},
		{"sessions_read_deadline", deadlineCtx, pluginapi.CapSessionsRead, "list", pluginapi.CodeDeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.Invoke(tc.ctx, capgate.Request{
				Caller:     caller,
				Capability: tc.cap,
				Action:     tc.act,
				Payload:    json.RawMessage(`{}`),
			})
			var pe *pluginapi.Error
			if !errors.As(err, &pe) || pe.Code != tc.want {
				t.Fatalf("Invoke(%s) err = %v, want *pluginapi.Error(%q)", tc.name, err, tc.want)
			}
		})
	}

	// 直接验证 capext 处理器自身对 capgate.ContextError 的短路拦截。
	sh := &sessionHandler{deps: deps}
	for _, tc := range []struct {
		name string
		err  error
		want pluginapi.Code
	}{
		{"direct_engine_list_cancelled", func() error {
			_, e := handleEngineList(cancelCtx, deps, capgate.Request{Caller: caller, Capability: pluginapi.CapEngineList, Action: "list"})
			return e
		}(), pluginapi.CodeCancelled},
		{"direct_sessions_read_deadline", func() error {
			_, e := sh.handleRead(deadlineCtx, capgate.Request{Caller: caller, Capability: pluginapi.CapSessionsRead, Action: "list"})
			return e
		}(), pluginapi.CodeDeadlineExceeded},
	} {
		var pe *pluginapi.Error
		if !errors.As(tc.err, &pe) || pe.Code != tc.want {
			t.Fatalf("%s err = %v, want *pluginapi.Error(%q)", tc.name, tc.err, tc.want)
		}
	}

	// RejectSymlinks 生产入口：普通文件放行，直接软链与软链祖先目录拒绝并返回 CodePermissionDenied。
	root := t.TempDir()
	outside := t.TempDir()
	realSub := filepath.Join(root, "sub")
	if err := os.MkdirAll(realSub, 0o700); err != nil {
		t.Fatal(err)
	}
	normalFile := filepath.Join(realSub, "ok.txt")
	if err := os.WriteFile(normalFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RejectSymlinks(root, "sub/ok.txt", normalFile); err != nil {
		t.Fatalf("RejectSymlinks on regular file = %v, want nil", err)
	}

	outFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileLink := filepath.Join(root, "link.txt")
	if err := os.Symlink(outFile, fileLink); err != nil {
		t.Skip("symlink unavailable")
	}
	var pe *pluginapi.Error
	if err := RejectSymlinks(root, "link.txt", outFile); !errors.As(err, &pe) || pe.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("RejectSymlinks on direct symlink = %v, want CodePermissionDenied", err)
	}

	dirLink := filepath.Join(root, "linked-dir")
	if err := os.Symlink(outside, dirLink); err != nil {
		t.Fatal(err)
	}
	pe = nil
	if err := RejectSymlinks(root, "linked-dir/new.txt", filepath.Join(outside, "new.txt")); !errors.As(err, &pe) || pe.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("RejectSymlinks on symlink ancestor dir = %v, want CodePermissionDenied", err)
	}

	// ExtraRoots 中间目录软链同样必须逐段拦截，即使软链目标仍位于同一 ExtraRoot 内部。
	extraRoot := t.TempDir()
	extraRealDir := filepath.Join(extraRoot, "real")
	if err := os.MkdirAll(extraRealDir, 0o700); err != nil {
		t.Fatal(err)
	}
	extraFile := filepath.Join(extraRealDir, "doc.txt")
	if err := os.WriteFile(extraFile, []byte("extra"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RejectSymlinks(root, extraFile, extraFile, extraRoot); err != nil {
		t.Fatalf("RejectSymlinks on regular ExtraRoot file = %v, want nil", err)
	}
	extraLinkDir := filepath.Join(extraRoot, "alias-dir")
	if err := os.Symlink(extraRealDir, extraLinkDir); err != nil {
		t.Fatal(err)
	}
	viaExtraLink := filepath.Join(extraLinkDir, "doc.txt")
	pe = nil
	if err := RejectSymlinks(root, viaExtraLink, extraFile, extraRoot); !errors.As(err, &pe) || pe.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("RejectSymlinks on ExtraRoot intermediate symlink dir = %v, want CodePermissionDenied", err)
	}
}
