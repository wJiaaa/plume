// export_reveal_test.go 验证 screenhost.Service.RevealMediaFile 的三步安全顺序：
// 手势一次性核验 → media:// 跨会话授权与常规非软链文件校验 → 主线程 ShowItemInFolder 调用。
package screenhost

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capext"
)

func TestRevealMediaFileSecurityOrderAndMainThreadDispatch(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	pid := "com.plumeai.gallery"

	regularFile := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(regularFile, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkFile := filepath.Join(dir, "link.png")
	if err := os.Symlink(regularFile, symlinkFile); err != nil {
		t.Fatal(err)
	}

	var resolveCalls atomic.Int32
	var revealedPath string
	var ranOnPostUI atomic.Bool
	tokens := map[string]bool{}
	issue := func(tok string) string {
		tokens[tok] = true
		return tok
	}

	svc := New(Config{
		DataDir: dir,
		PostUI: func(fn func()) {
			ranOnPostUI.Store(true)
			fn()
		},
		VerifyGesture: func(gotPID, tok string) bool {
			if gotPID != pid || !tokens[tok] {
				return false
			}
			delete(tokens, tok)
			return true
		},
		ResolveMediaPath: func(_ context.Context, _, ref string) (string, error) {
			resolveCalls.Add(1)
			switch ref {
			case "media://_imagegen/shot.png":
				return regularFile, nil
			case "media://_imagegen/link.png":
				return symlinkFile, nil
			case "media://_imagegen/dir.png":
				return dir, nil
			case "media://_imagegen/missing.png":
				return filepath.Join(dir, "missing.png"), nil
			default:
				return "relative/path.png", nil
			}
		},
		ShowItemInFolder: func(absPath string) {
			revealedPath = absPath
		},
	})

	// 1. 无效或空手势必须在解析 media:// 前即被拒绝（不探测文件）。
	err := svc.RevealMediaFile(ctx, pid, "sess-1", capext.RevealMediaRequest{
		MediaRef:     "media://_imagegen/shot.png",
		GestureToken: "bad-tok",
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "invalid gesture")
	if resolveCalls.Load() != 0 || revealedPath != "" {
		t.Fatalf("gesture failure must short-circuit before ResolveMediaPath/ShowItemInFolder: resolves=%d path=%q", resolveCalls.Load(), revealedPath)
	}

	// 2. 跨会话 media:// 引用拒绝。
	err = svc.RevealMediaFile(ctx, pid, "sess-1", capext.RevealMediaRequest{
		MediaRef:     "media://sess-2/shot.png",
		GestureToken: issue("tok-cross"),
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "cross-session reveal")
	if resolveCalls.Load() != 0 {
		t.Fatal("cross-session ref must fail before ResolveMediaPath")
	}

	// 3. 符号链接、目录、相对路径与缺失文件全部拒载，绝不调用 ShowItemInFolder。
	err = svc.RevealMediaFile(ctx, pid, "sess-1", capext.RevealMediaRequest{
		MediaRef:     "media://_imagegen/link.png",
		GestureToken: issue("tok-sym"),
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "symlink reveal")

	err = svc.RevealMediaFile(ctx, pid, "sess-1", capext.RevealMediaRequest{
		MediaRef:     "media://_imagegen/dir.png",
		GestureToken: issue("tok-dir"),
	})
	assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "dir reveal")

	err = svc.RevealMediaFile(ctx, pid, "sess-1", capext.RevealMediaRequest{
		MediaRef:     "media://_imagegen/missing.png",
		GestureToken: issue("tok-miss"),
	})
	assertPluginErrCode(t, err, pluginapi.CodeNotFound, "missing reveal")

	err = svc.RevealMediaFile(ctx, pid, "sess-1", capext.RevealMediaRequest{
		MediaRef:     "media://_imagegen/rel.png",
		GestureToken: issue("tok-rel"),
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "relative path reveal")

	if revealedPath != "" {
		t.Fatalf("rejected reveal calls must not invoke ShowItemInFolder, got %q", revealedPath)
	}

	// 4. 合法常规文件经 PostUI 主线程定位显示，且同一手势令牌二次重放被拒绝。
	tokOK := issue("tok-ok")
	if err := svc.RevealMediaFile(ctx, pid, "", capext.RevealMediaRequest{
		MediaRef:     "media://_imagegen/shot.png",
		GestureToken: tokOK,
	}); err != nil {
		t.Fatalf("valid RevealMediaFile failed: %v", err)
	}
	wantReal, err := filepath.EvalSymlinks(regularFile)
	if err != nil {
		t.Fatal(err)
	}
	if !ranOnPostUI.Load() || revealedPath != filepath.Clean(wantReal) {
		t.Fatalf("expected PostUI ShowItemInFolder(%q), got postUI=%v path=%q", wantReal, ranOnPostUI.Load(), revealedPath)
	}
	err = svc.RevealMediaFile(ctx, pid, "", capext.RevealMediaRequest{
		MediaRef:     "media://_imagegen/shot.png",
		GestureToken: tokOK,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "replayed gesture")
}
