package screenhost

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capext"
)

func TestSaveAsFileSecurityGuards(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	outDir := t.TempDir()
	pid := "com.plumeai.trace"
	ownedDir := filepath.Join(dataDir, "plugin-data", pid)
	if err := os.MkdirAll(ownedDir, 0o700); err != nil {
		t.Fatalf("mkdir ownedDir: %v", err)
	}
	validSrc := filepath.Join(ownedDir, "trace.json")
	if err := os.WriteFile(validSrc, []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatalf("write validSrc: %v", err)
	}

	var dialogCalls atomic.Int32
	dialogStub := func(mygo.SaveDialogOptions) (string, error) {
		dialogCalls.Add(1)
		return filepath.Join(outDir, "should-not-write.json"), nil
	}

	// 1. 未注入 VerifyGesture 时直接返回 CodePermissionDenied，绝不伪造放行。
	noVerifier := New(Config{DataDir: dataDir, SaveFileDialog: dialogStub})
	_, err := noVerifier.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "trace.json",
		GestureToken: "tok-1",
		SourcePath:   validSrc,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "missing VerifyGesture")

	// 构造带一次性手势消费器的服务。
	validTokens := map[string]bool{}
	issueTok := func(tok string) string {
		validTokens[tok] = true
		return tok
	}
	svc := New(Config{
		DataDir:        dataDir,
		SaveFileDialog: dialogStub,
		VerifyGesture: func(gotPID, tok string) bool {
			if gotPID != pid || !validTokens[tok] {
				return false
			}
			delete(validTokens, tok)
			return true
		},
	})

	// 2. 空手势与无效/重复手势令牌均返回 CodePermissionDenied。
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:   "trace.json",
		SourcePath: validSrc,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "empty gestureToken")

	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "trace.json",
		GestureToken: "unknown-token",
		SourcePath:   validSrc,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "invalid gestureToken")

	// 3. 非法后缀与穿越文件名拒载，绝不弹窗。
	for _, badName := range []string{
		"",
		"../trace.json",
		"sub/trace.json",
		"bad\n.json",
		".json",
		"payload.sh",
		"payload.exe",
		"payload.html",
		"payload.svg",
		"noext",
	} {
		_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
			Filename:     badName,
			GestureToken: issueTok("tok-bad-name-" + badName),
			SourcePath:   validSrc,
		})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "bad filename "+badName)
	}

	// 4. sourcePath 越界（其他目录或其他插件数据目录）拒载。
	outsideFile := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(outsideFile, []byte(`{"secret":1}`), 0o600); err != nil {
		t.Fatalf("write outsideFile: %v", err)
	}
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "secret.json",
		GestureToken: issueTok("tok-outside"),
		SourcePath:   outsideFile,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "outside sourcePath")

	otherPluginDir := filepath.Join(dataDir, "plugin-data", "com.other.plugin")
	if err := os.MkdirAll(otherPluginDir, 0o700); err != nil {
		t.Fatalf("mkdir otherPluginDir: %v", err)
	}
	otherPluginFile := filepath.Join(otherPluginDir, "other.json")
	if err := os.WriteFile(otherPluginFile, []byte(`{"other":1}`), 0o600); err != nil {
		t.Fatalf("write otherPluginFile: %v", err)
	}
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "other.json",
		GestureToken: issueTok("tok-other-plugin"),
		SourcePath:   otherPluginFile,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "cross-plugin sourcePath")

	// 5. sourcePath 符号链接（直接软链与父目录软链逃逸）拒载。
	symDirect := filepath.Join(ownedDir, "direct-link.json")
	if err := os.Symlink(validSrc, symDirect); err != nil {
		t.Fatalf("symlink direct: %v", err)
	}
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "trace.json",
		GestureToken: issueTok("tok-sym-direct"),
		SourcePath:   symDirect,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "direct symlink sourcePath")

	symDir := filepath.Join(ownedDir, "escape-dir")
	if err := os.Symlink(filepath.Dir(outsideFile), symDir); err != nil {
		t.Fatalf("symlink escape dir: %v", err)
	}
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "secret.json",
		GestureToken: issueTok("tok-sym-escape"),
		SourcePath:   filepath.Join(symDir, filepath.Base(outsideFile)),
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "symlink parent escape sourcePath")

	// 6. sourcePath 超 64 MiB 与空文件拒载。
	oversized := filepath.Join(ownedDir, "huge.json")
	if f, cerr := os.Create(oversized); cerr != nil {
		t.Fatalf("create oversized: %v", cerr)
	} else {
		if terr := f.Truncate(maxSaveAsFileBytes + 1); terr != nil {
			_ = f.Close()
			t.Fatalf("truncate oversized: %v", terr)
		}
		_ = f.Close()
	}
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "huge.json",
		GestureToken: issueTok("tok-huge"),
		SourcePath:   oversized,
	})
	assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "oversized sourcePath")

	emptyFile := filepath.Join(ownedDir, "empty.json")
	if err := os.WriteFile(emptyFile, nil, 0o600); err != nil {
		t.Fatalf("write emptyFile: %v", err)
	}
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "empty.json",
		GestureToken: issueTok("tok-empty"),
		SourcePath:   emptyFile,
	})
	assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument, "empty sourcePath")

	if got := dialogCalls.Load(); got != 0 {
		t.Fatalf("security rejections must never invoke SaveFileDialog, got %d calls", got)
	}

	// 7. 目标路径为符号链接时拒载且不覆盖原目标。
	realTarget := filepath.Join(outDir, "protected.json")
	if err := os.WriteFile(realTarget, []byte("keep-me"), 0o600); err != nil {
		t.Fatalf("write realTarget: %v", err)
	}
	dstLink := filepath.Join(outDir, "dst-link.json")
	if err := os.Symlink(realTarget, dstLink); err != nil {
		t.Fatalf("symlink dstLink: %v", err)
	}
	svcDstLink := New(Config{
		DataDir: dataDir,
		VerifyGesture: func(gotPID, tok string) bool {
			return gotPID == pid && tok == "tok-dst-link"
		},
		SaveFileDialog: func(mygo.SaveDialogOptions) (string, error) {
			return dstLink, nil
		},
	})
	_, err = svcDstLink.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "trace.json",
		GestureToken: "tok-dst-link",
		SourcePath:   validSrc,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "symlink destination")
	if raw, rerr := os.ReadFile(realTarget); rerr != nil || string(raw) != "keep-me" {
		t.Fatalf("symlink target was modified: got=%q err=%v", raw, rerr)
	}
}

func TestSaveAsFileLargeSourceCancelMainThreadAndSources(t *testing.T) {
	loop := newFakeMainLoop()
	defer loop.close()

	dataDir := t.TempDir()
	pluginTmpDir := t.TempDir()
	outDir := t.TempDir()
	pid := "com.plumeai.trace"

	// 构造 512 KiB (> 256 KiB RPC 帧上限) 的插件临时目录文件，验证经 SourcePath 另存为成功。
	const payloadSize = 512 * 1024
	largeData := bytes.Repeat([]byte("{\"turn\":1,\"summary\":\"trace-entry\"}\n"), payloadSize/35+1)[:payloadSize]
	srcPath := filepath.Join(pluginTmpDir, "export-large.json")
	if err := os.WriteFile(srcPath, largeData, 0o600); err != nil {
		t.Fatalf("write large source: %v", err)
	}

	var (
		capturedOpts mygo.SaveDialogOptions
		onMainThread atomic.Bool
		nextDst      string
	)
	usedTokens := map[string]bool{}
	svc := New(Config{
		DataDir: dataDir,
		PostUI:  loop.post,
		VerifyGesture: func(gotPID, tok string) bool {
			if gotPID != pid || tok == "" || usedTokens[tok] {
				return false
			}
			usedTokens[tok] = true
			return true
		},
		ResolvePluginOwnedRoots: func(gotPID string) []string {
			if gotPID != pid {
				return nil
			}
			return []string{filepath.Join(dataDir, "plugin-data", gotPID), pluginTmpDir}
		},
		ReadMedia: func(_ context.Context, ref string) (string, []byte, error) {
			if ref == "media://s/preview.png" {
				return "image/png", []byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4}, nil
			}
			return "", nil, os.ErrNotExist
		},
		SaveFileDialog: func(opts mygo.SaveDialogOptions) (string, error) {
			capturedOpts = opts
			onMainThread.Store(isOnFakeMainLoop())
			return nextDst, nil
		},
	})

	ctx := context.Background()

	// 1. 512 KiB SourcePath 经主线程另存为成功落盘。
	dstLarge := filepath.Join(outDir, "trace-large.json")
	nextDst = dstLarge
	res, err := svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Title:        "Export Trace",
		Filename:     "trace-2026.json",
		GestureToken: "tok-large",
		SourcePath:   srcPath,
	})
	if err != nil {
		t.Fatalf("SaveAsFile large SourcePath failed: %v", err)
	}
	if !onMainThread.Load() {
		t.Fatal("SaveFileDialog must run on UI main thread via PostUI")
	}
	if res.Cancelled || res.Path != dstLarge || res.Size != int64(len(largeData)) {
		t.Fatalf("unexpected large SaveAsFile result: %+v", res)
	}
	if capturedOpts.Title != "Export Trace" || capturedOpts.DefaultPath != "trace-2026.json" {
		t.Fatalf("unexpected SaveDialogOptions: %+v", capturedOpts)
	}
	if len(capturedOpts.Filters) != 1 || len(capturedOpts.Filters[0].Extensions) != 1 || capturedOpts.Filters[0].Extensions[0] != "json" {
		t.Fatalf("unexpected SaveDialogOptions filters: %+v", capturedOpts.Filters)
	}
	gotBytes, err := os.ReadFile(dstLarge)
	if err != nil || !bytes.Equal(gotBytes, largeData) {
		t.Fatalf("saved large file mismatch: len=%d err=%v", len(gotBytes), err)
	}

	// 重放已消费手势令牌必须被拒。
	_, err = svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "trace-2026.json",
		GestureToken: "tok-large",
		SourcePath:   srcPath,
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied, "replayed gestureToken")

	// 2. 用户取消保存对话框返回 Cancelled: true 且无错误。
	nextDst = ""
	cancelRes, err := svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "trace-2026.md",
		GestureToken: "tok-cancel",
		SourcePath:   srcPath,
	})
	if err != nil || !cancelRes.Cancelled || cancelRes.Path != "" || cancelRes.Size != 0 {
		t.Fatalf("expected cancelled result, got res=%+v err=%v", cancelRes, err)
	}

	// 3. ContentBase64 与 MediaRef 正常落盘。
	mdText := "# Trace Report\n\nok\n"
	dstMD := filepath.Join(outDir, "trace.md")
	nextDst = dstMD
	mdRes, err := svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:      "trace.md",
		GestureToken:  "tok-md",
		ContentBase64: base64.StdEncoding.EncodeToString([]byte(mdText)),
	})
	if err != nil || mdRes.Cancelled || mdRes.Size != int64(len(mdText)) {
		t.Fatalf("SaveAsFile ContentBase64 failed: res=%+v err=%v", mdRes, err)
	}
	if got, rerr := os.ReadFile(dstMD); rerr != nil || string(got) != mdText {
		t.Fatalf("saved md mismatch: got=%q err=%v", got, rerr)
	}

	dstPNG := filepath.Join(outDir, "shot.png")
	nextDst = dstPNG
	pngRes, err := svc.SaveAsFile(ctx, pid, capext.SaveAsFileRequest{
		Filename:     "shot.png",
		GestureToken: "tok-png",
		MediaRef:     "media://s/preview.png",
	})
	if err != nil || pngRes.Cancelled || pngRes.Size != 8 {
		t.Fatalf("SaveAsFile MediaRef failed: res=%+v err=%v", pngRes, err)
	}

	// 4. 调用方 ctx 取消时不得阻塞卡死。
	blockCh := make(chan struct{})
	cancelCtx, cancel := context.WithCancel(context.Background())
	svcBlock := New(Config{
		DataDir: dataDir,
		PostUI: func(fn func()) {
			go func() {
				<-blockCh
				fn()
			}()
		},
		VerifyGesture: func(string, string) bool { return true },
		SaveFileDialog: func(mygo.SaveDialogOptions) (string, error) {
			return filepath.Join(outDir, "late.md"), nil
		},
	})
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()
	_, err = svcBlock.SaveAsFile(cancelCtx, pid, capext.SaveAsFileRequest{
		Filename:      "late.md",
		GestureToken:  "tok-ctx",
		ContentBase64: base64.StdEncoding.EncodeToString([]byte("hi")),
	})
	close(blockCh)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled when dialog wait is cancelled, got %v", err)
	}
}

func assertPluginErrCode(t *testing.T, err error, want pluginapi.Code, label string) {
	t.Helper()
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != want {
		t.Fatalf("%s: want error code %q, got %v", label, want, err)
	}
}
