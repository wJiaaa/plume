package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/lsp/transport"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

type customAllowAllAuthorizer struct{}

func (customAllowAllAuthorizer) AuthorizeRead(_ context.Context, rawPath string) (string, error) {
	return rawPath, nil
}
func (customAllowAllAuthorizer) AuthorizeWrite(_ context.Context, rawPath string, _ string) (string, error) {
	return rawPath, nil
}
func (customAllowAllAuthorizer) CanReadQuiet(string) bool { return true }

func TestApplyWorkspaceEditFallbackDataDirAndSecretGuard(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)

	customHome := filepath.Join(fakeHome, "custom-plume-home")
	t.Setenv("PLUME_MYGO_HOME", customHome)

	defaultMyGoDir := filepath.Join(fakeHome, ".plume-mygo")
	defaultPlumeDir := filepath.Join(fakeHome, ".plume")
	for _, d := range []string{customHome, defaultMyGoDir, defaultPlumeDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	okFile := filepath.Join(fakeHome, "ok.ts")
	customDataFile := filepath.Join(customHome, "notes.ts")
	myGoDataFile := filepath.Join(defaultMyGoDir, "state.ts")
	plumeDataFile := filepath.Join(defaultPlumeDir, "prefs.ts")
	envFile := filepath.Join(fakeHome, ".env")
	keyFile := filepath.Join(fakeHome, "tls.key")

	initial := map[string]string{
		okFile:         "export const oldName = 1;\n",
		customDataFile: "export const oldName = 2;\n",
		myGoDataFile:   "export const oldName = 3;\n",
		plumeDataFile:  "export const oldName = 4;\n",
		envFile:        "API_KEY=oldName\n",
		keyFile:        "PRIVATE=oldName\n",
	}
	for p, body := range initial {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	fullAuth := &ScopeAuthorizer{
		Scope:      workspace.Scope{CWD: fakeHome, DataDir: filepath.Join(fakeHome, "other-data")},
		Permission: approval.PermissionFull,
		Ask:        func(context.Context, ApprovalPrompt) (bool, error) { return true, nil },
	}

	// 1. authorizerDataDir(auth) == ""（auth==nil 或自定义 Authorizer）时，
	// 兜底拦截 PLUME_MYGO_HOME、~/.plume-mygo 与 ~/.plume 内任意文件，且整批零落盘。
	for _, target := range []string{customDataFile, myGoDataFile, plumeDataFile} {
		edit := &WorkspaceEdit{
			Changes: map[string][]TextEdit{
				FileURI(okFile): {{Range: Range{Start: Position{0, 13}, End: Position{0, 20}}, NewText: "newName"}},
				FileURI(target): {{Range: Range{Start: Position{0, 13}, End: Position{0, 20}}, NewText: "hacked"}},
			},
		}
		for _, auth := range []Authorizer{nil, customAllowAllAuthorizer{}} {
			if _, _, err := ApplyWorkspaceEdit(context.Background(), fakeHome, edit, auth); !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("expected ErrUnauthorized for data dir file %s (auth=%T), got %v", target, auth, err)
			}
		}
	}

	// 2. validateWorkspaceEditTarget 无条件拦截密钥文件（.env / *.key），无论 auth 为 nil 还是 fullAuth。
	for _, secretFile := range []string{envFile, keyFile} {
		edit := &WorkspaceEdit{
			Changes: map[string][]TextEdit{
				FileURI(okFile):     {{Range: Range{Start: Position{0, 13}, End: Position{0, 20}}, NewText: "newName"}},
				FileURI(secretFile): {{Range: Range{Start: Position{0, 8}, End: Position{0, 15}}, NewText: "hacked"}},
			},
		}
		for _, auth := range []Authorizer{nil, customAllowAllAuthorizer{}, fullAuth} {
			if _, _, err := ApplyWorkspaceEdit(context.Background(), fakeHome, edit, auth); !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("expected ErrUnauthorized for secret file %s (auth=%T), got %v", secretFile, auth, err)
			}
		}
	}

	// 所有文件必须分毫未动。
	for p, want := range initial {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("file %s modified unexpectedly: got=%q want=%q", p, string(got), want)
		}
	}
}

func TestApplyWorkspaceEditMergesSamePhysicalFileURIAliases(t *testing.T) {
	ws := t.TempDir()
	srcDir := filepath.Join(ws, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	multiPath := filepath.Join(srcDir, "multi.ts")
	orig := "export const firstOld = 1;\nexport const secondOld = 2;\nexport const thirdOld = 3;\n"
	if err := os.WriteFile(multiPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	uriA := FileURI(multiPath)
	// 构造百分号编码别名（将 multi.ts 的 'i' 编码为 %69）与 localhost/canonical 别名。
	uriEncoded := strings.Replace(uriA, "multi.ts", "mult%69.ts", 1)
	uriCanonical := FileURI(workspace.Canonical(multiPath))
	uriLocalhost := strings.Replace(uriCanonical, "file:///", "file://localhost/", 1)

	docChange, err := json.Marshal(TextDocumentEdit{
		TextDocument: struct {
			URI     string `json:"uri"`
			Version *int   `json:"version,omitempty"`
		}{URI: uriLocalhost},
		Edits: []TextEdit{
			{Range: Range{Start: Position{2, 13}, End: Position{2, 21}}, NewText: "thirdNew"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	edit := &WorkspaceEdit{
		Changes: map[string][]TextEdit{
			uriA:       {{Range: Range{Start: Position{0, 13}, End: Position{0, 21}}, NewText: "firstNew"}},
			uriEncoded: {{Range: Range{Start: Position{1, 13}, End: Position{1, 22}}, NewText: "secondNew"}},
		},
		DocumentChanges: []json.RawMessage{docChange},
	}

	// 1. 预览应归并为 1 个文件、3 处修改。
	_, fileCnt, editCnt, err := FormatWorkspaceEditPreview(ws, edit, nil)
	if err != nil {
		t.Fatalf("FormatWorkspaceEditPreview: %v", err)
	}
	if fileCnt != 1 || editCnt != 3 {
		t.Fatalf("expected preview merged to 1 file & 3 edits, got files=%d edits=%d", fileCnt, editCnt)
	}

	// 2. 应用后 3 处修改全部生效且不互相覆写，modified 仅 1 个文件。
	_, modified, err := ApplyWorkspaceEdit(context.Background(), ws, edit, nil)
	if err != nil {
		t.Fatalf("ApplyWorkspaceEdit alias merge failed: %v", err)
	}
	if len(modified) != 1 {
		t.Fatalf("expected 1 modified file after alias merge, got %v", modified)
	}
	got, err := os.ReadFile(multiPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "export const firstNew = 1;\nexport const secondNew = 2;\nexport const thirdNew = 3;\n"
	if string(got) != want {
		t.Fatalf("alias edits clobbered each other:\n got=%q\nwant=%q", string(got), want)
	}

	// 3. 在大小写不敏感文件系统上（如 macOS 默认 APFS / Windows），大小写不同的双 URI 别名也必须合并！
	upperPath := filepath.Join(srcDir, "MULTI.ts")
	if i1, e1 := os.Lstat(multiPath); e1 == nil {
		if i2, e2 := os.Lstat(upperPath); e2 == nil && os.SameFile(i1, i2) {
			caseEdit := &WorkspaceEdit{
				Changes: map[string][]TextEdit{
					FileURI(multiPath): {{Range: Range{Start: Position{0, 13}, End: Position{0, 21}}, NewText: "firstCase"}},
					FileURI(upperPath): {{Range: Range{Start: Position{1, 13}, End: Position{1, 22}}, NewText: "secondCase"}},
				},
			}
			_, modCase, err := ApplyWorkspaceEdit(context.Background(), ws, caseEdit, nil)
			if err != nil || len(modCase) != 1 {
				t.Fatalf("case-alias merge failed: mod=%v err=%v", modCase, err)
			}
			gotCase, _ := os.ReadFile(multiPath)
			if !strings.Contains(string(gotCase), "firstCase") || !strings.Contains(string(gotCase), "secondCase") {
				t.Fatalf("case-alias edits clobbered each other: %q", string(gotCase))
			}
		}
	}

	// 4. 双 URI 别名给出重叠编辑时，合并后必须报 overlapping 错误且原文件不改动。
	beforeOverlap, _ := os.ReadFile(multiPath)
	overlapAliasEdit := &WorkspaceEdit{
		Changes: map[string][]TextEdit{
			uriA:         {{Range: Range{Start: Position{0, 10}, End: Position{0, 18}}, NewText: "X"}},
			uriLocalhost: {{Range: Range{Start: Position{0, 14}, End: Position{0, 20}}, NewText: "Y"}},
		},
	}
	if _, _, err := ApplyWorkspaceEdit(context.Background(), ws, overlapAliasEdit, nil); err == nil || !strings.Contains(err.Error(), "overlapping") {
		t.Fatalf("expected overlapping edit error across URI aliases, got %v", err)
	}
	afterOverlap, _ := os.ReadFile(multiPath)
	if !bytes.Equal(beforeOverlap, afterOverlap) {
		t.Fatal("file must remain untouched on overlapping alias edits")
	}

	// 5. 指向同一普通文件的软链 URI 别名严禁借合并绕过软链写入拦截（Unix）。
	if runtime.GOOS != "windows" {
		symAlias := filepath.Join(srcDir, "link_multi.ts")
		if err := os.Symlink(multiPath, symAlias); err != nil {
			t.Fatal(err)
		}
		symAliasEdit := &WorkspaceEdit{
			Changes: map[string][]TextEdit{
				uriA:              {{Range: Range{Start: Position{0, 0}, End: Position{0, 6}}, NewText: "EXPORT"}},
				FileURI(symAlias): {{Range: Range{Start: Position{1, 0}, End: Position{1, 6}}, NewText: "EXPORT"}},
			},
		}
		if _, _, err := ApplyWorkspaceEdit(context.Background(), ws, symAliasEdit, nil); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("symlink URI alias must still be rejected with ErrUnauthorized, got %v", err)
		}
	}
}

type blockingSecondWriteCloser struct {
	mu          sync.Mutex
	writes      int
	unblockCh   chan struct{}
	closed      bool
	onFirstDone func()
}

func (w *blockingSecondWriteCloser) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	w.writes++
	n := w.writes
	fn := w.onFirstDone
	ch := w.unblockCh
	w.mu.Unlock()

	if n <= 2 {
		// transport.WriteMessage 每帧写 2 次（header + payload），放行完整 initialize 帧后回复响应。
		if n == 2 && fn != nil {
			fn()
		}
		return len(p), nil
	}
	// 第二帧（initialized 通知）写入阻塞直到通道关闭，用于验证 initializeLoop 必须使用 NotifyContext(c.initCtx, ...)。
	<-ch
	return 0, io.ErrClosedPipe
}

func (w *blockingSecondWriteCloser) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		close(w.unblockCh)
	}
	return nil
}

func TestInitializeLoopInitializedNotifyHonorsInitCtx(t *testing.T) {
	srvOutR, srvOutW := io.Pipe()
	defer func() {
		_ = srvOutR.Close()
		_ = srvOutW.Close()
	}()

	var replyOnce sync.Once
	bw := &blockingSecondWriteCloser{
		unblockCh: make(chan struct{}),
		onFirstDone: func() {
			replyOnce.Do(func() {
				go func() {
					_ = transport.WriteMessage(srvOutW, []byte(`{"jsonrpc":"2.0","id":1,"result":{"capabilities":{}}}`))
				}()
			})
		},
	}
	defer func() { _ = bw.Close() }()

	initCtx, initCancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer initCancel()

	c := &Client{
		spec:          ServerSpec{Name: "blocked-initialized-mock"},
		workspaceRoot: t.TempDir(),
		rootURI:       FileURI(t.TempDir()),
		nowFn:         time.Now,
		initCtx:       initCtx,
		initCancel:    initCancel,
		readyCh:       make(chan struct{}),
		doneCh:        make(chan struct{}),
		docs:          make(map[string]*openDoc),
		diags:         make(map[string]*fileDiagState),
	}
	c.conn = transport.NewConn(srvOutR, bw, c.handleNotify, c.handleServerRequest)

	go c.initializeLoop()

	select {
	case <-c.readyCh:
	case <-time.After(1500 * time.Millisecond):
		_ = bw.Close()
		t.Fatal("initializeLoop deadlocked on blocked initialized notify instead of honoring initCtx via NotifyContext")
	}
	if !c.InitFailed() {
		t.Fatal("expected InitFailed() == true when initialized notify timed out on initCtx")
	}
	if err := c.readyResult(); err == nil || !strings.Contains(err.Error(), "initialized") {
		t.Fatalf("expected initialized error in readyResult, got %v", err)
	}
	_ = bw.Close()
	_ = srvOutW.Close()
	<-c.conn.Done()
}
