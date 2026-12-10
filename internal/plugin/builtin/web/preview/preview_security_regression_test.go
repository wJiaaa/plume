// preview_security_regression_test.go 覆盖回复内交互网页纯领域层的对抗安全与 OOM 回归测试：
// L2-05(跨会话快照劫持与非法 ID/CSP 注入)、L2-08(CWD+ExtraRoots 边界、macOS 符号链接 dataDir 规范化与读盘软链 TOCTOU)、
// L2-12(整页 PNG 宽/面积/切片数防 OOM) 与 L2-22(未闭合 <script/<style 流式草稿剥离)。
package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

func TestPreviewCrossSessionHijackAndInvalidIDRejected(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)
	samplePNG := encodeSolidPNG(t, 20, 20, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	tl := NewTool(st, ToolOptions{
		DataDir: dir,
		Checker: &fakeChecker{res: CheckResult{ScreenshotPNG: samplePNG, Height: 360}},
	})

	tcA := &agent.ToolContext{SessionID: "sess-A", Scope: workspace.Scope{CWD: dir}}
	tcB := &agent.ToolContext{SessionID: "sess-B", Scope: workspace.Scope{CWD: dir}}

	// 1. 会话 A 创建并通过离屏预检。
	outA := tl.Execute(context.Background(), tcA, json.RawMessage(`{"title":"A Card","html":"<h1>A</h1>","check":true}`))
	if outA.IsError {
		t.Fatalf("sess-A check failed: %+v", outA)
	}
	var resA map[string]any
	_ = json.Unmarshal([]byte(outA.Content), &resA)
	snapID := resA["id"].(string)

	// 2. 会话 B 尝试仅凭 snapID 发布会话 A 的快照 -> 拒绝。
	hijackPub := tl.Execute(context.Background(), tcB, json.RawMessage(fmt.Sprintf(`{"id":%q}`, snapID)))
	if !hijackPub.IsError {
		t.Fatalf("cross-session publish by id must fail, got %+v", hijackPub)
	}
	// 3. 会话 B 尝试覆盖篡改会话 A 的快照源码 -> 拒绝，且 A 快照保持原样。
	hijackMod := tl.Execute(context.Background(), tcB, json.RawMessage(fmt.Sprintf(`{"id":%q,"html":"<h1>pwned</h1>"}`, snapID)))
	if !hijackMod.IsError {
		t.Fatalf("cross-session overwrite must fail, got %+v", hijackMod)
	}
	gotA, ok := st.Get(snapID)
	if !ok || gotA.SessionID != "sess-A" || gotA.HTML != "<h1>A</h1>" || gotA.Published {
		t.Fatalf("sess-A snapshot must remain untouched, got %+v", gotA)
	}

	// 4. 非法 ID（含分号/空格/大写/超 64 字符）必须拒绝，杜绝 CSP 头注入。
	badIDs := []string{
		"abc; script-src https://evil.com",
		"BadUpper",
		"with space",
		"a/b",
		strings.Repeat("a", MaxSnapshotIDLen+1),
	}
	for _, badID := range badIDs {
		out := tl.Execute(context.Background(), tcA, json.RawMessage(fmt.Sprintf(`{"id":%q,"html":"<p>x</p>"}`, badID)))
		if !out.IsError {
			t.Fatalf("expected invalid snapshot id %q rejected, got %+v", badID, out)
		}
		if err := ValidateSnapshotID(badID); !errors.Is(err, ErrInvalidSnapshotID) {
			t.Fatalf("expected ErrInvalidSnapshotID for %q, got %v", badID, err)
		}
	}

	// 5. BuildStrictCSP 防御纵深：遇到含注入字符的 origin 强制退回 'self'。
	csp := BuildStrictCSP("plume-preview://x; script-src 'unsafe-eval' https://evil.com")
	if strings.Contains(csp, "evil.com") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("BuildStrictCSP must sanitize injected origin, got %q", csp)
	}
}

func TestPreviewPathBoundarySymlinkDataDirAndReadTOCTOU(t *testing.T) {
	tmp := t.TempDir()
	realBase := filepath.Join(tmp, "real")
	linkBase := filepath.Join(tmp, "link")
	cwd := filepath.Join(realBase, "work")
	extra := filepath.Join(realBase, "extra")
	outside := filepath.Join(realBase, "outside")
	dataReal := filepath.Join(realBase, "data")
	for _, d := range []string{cwd, extra, outside, dataReal} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Skip("symlink unavailable")
	}

	cwdHTML := filepath.Join(cwd, "in.html")
	extraHTML := filepath.Join(extra, "ex.html")
	outsideHTML := filepath.Join(outside, "out.html")
	dataHTML := filepath.Join(dataReal, "secret.html")
	for _, f := range []string{cwdHTML, extraHTML, outsideHTML, dataHTML} {
		if err := os.WriteFile(f, []byte("<h1>ok</h1>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 默认限制在 CWD 内；CWD 外拒绝，加入 ExtraRoots 后放行。
	if _, err := ValidateLocalHTMLPath(outsideHTML, cwd, filepath.Join(linkBase, "data")); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Fatalf("expected outside CWD rejected, got %v", err)
	}
	if _, err := ValidateLocalHTMLPathWithRoots(extraHTML, cwd, filepath.Join(linkBase, "data"), []string{extra}); err != nil {
		t.Fatalf("expected ExtraRoots html allowed, got %v", err)
	}

	// 2. 通过符号链接路径传入的 dataDir（模拟 macOS /var -> /private/var）必须精准拦截 dataHTML。
	if _, err := ValidateLocalHTMLPathWithRoots(dataHTML, realBase, filepath.Join(linkBase, "data"), nil); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Fatalf("expected symlinked dataDir blocked, got %v", err)
	}

	// 3. ResolveEntryHTML 读盘前软链 TOCTOU：注册合法文件后替换为指向外部文件的软链，读取时必须拒绝。
	st := NewStore(filepath.Join(linkBase, "data"))
	realCwdHTML, err := ValidateLocalHTMLPath(cwdHTML, cwd, filepath.Join(linkBase, "data"))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := st.Upsert(Snapshot{
		SessionID:    "s-local",
		SourceKind:   SourceLocalPath,
		LocalPath:    realCwdHTML,
		AllowedRoots: []string{cwd},
	})
	if err != nil {
		t.Fatal(err)
	}
	if body, err := st.ResolveEntryHTML(snap); err != nil || !strings.Contains(body, "ok") {
		t.Fatalf("expected initial local html readable, body=%q err=%v", body, err)
	}
	if err := os.Remove(realCwdHTML); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideHTML, realCwdHTML); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveEntryHTML(snap); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Fatalf("expected symlink TOCTOU replacement rejected by ResolveEntryHTML, got %v", err)
	}
}

func TestPreviewSymlinkEscapeAndSymlinkedRootMatch(t *testing.T) {
	tmp := t.TempDir()
	realBase := filepath.Join(tmp, "real")
	linkBase := filepath.Join(tmp, "link")
	cwd := filepath.Join(realBase, "work")
	outside := filepath.Join(realBase, "outside")
	for _, d := range []string{cwd, outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Skip("symlink unavailable")
	}

	okHTML := filepath.Join(cwd, "card.html")
	outHTML := filepath.Join(outside, "escape.html")
	for _, f := range []string{okHTML, outHTML} {
		if err := os.WriteFile(f, []byte("<h1>card</h1>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 工作区内软链指向工作区外 .html 必须被拒绝。
	escapeLink := filepath.Join(cwd, "escape.html")
	if err := os.Symlink(outHTML, escapeLink); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateLocalHTMLPath(escapeLink, cwd, ""); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Fatalf("expected symlink escape rejected with ErrLocalHTMLRejected, got %v", err)
	}

	// 2. 通过软链路径传入 CWD 与 ExtraRoots（模拟 macOS /var -> /private/var）时，合法文件与重校验均放行。
	linkCWD := filepath.Join(linkBase, "work")
	realPath, err := ValidateLocalHTMLPathWithRoots(okHTML, linkCWD, "", []string{"", "."})
	if err != nil {
		t.Fatalf("expected valid html under symlinked CWD allowed, got %v", err)
	}
	if body, err := RevalidateLocalHTMLFile(realPath, "", []string{linkCWD}); err != nil || !strings.Contains(string(body), "card") {
		t.Fatalf("RevalidateLocalHTMLFile under symlinked root failed: body=%q err=%v", string(body), err)
	}
}

func TestStitchFullPagePNGBoundsPreventOOM(t *testing.T) {
	tiny := encodeSolidPNG(t, 10, 10, color.NRGBA{R: 1, G: 2, B: 3, A: 255})

	// 1. 宽度超过 16384 拒绝。
	if _, err := StitchFullPagePNG(MaxSnapshotWidthPx+1, 100, []ScrollSlice{{OffsetY: 0, PNG: tiny}}); !errors.Is(err, ErrSnapshotTooLarge) {
		t.Fatalf("expected ErrSnapshotTooLarge for width > 16384, got %v", err)
	}
	// 2. 总像素面积超过 64M（如 4000 x 20000 = 80M）拒绝。
	if _, err := StitchFullPagePNG(4000, 20000, []ScrollSlice{{OffsetY: 0, PNG: tiny}}); !errors.Is(err, ErrSnapshotTooLarge) {
		t.Fatalf("expected ErrSnapshotTooLarge for pixel area > 64M, got %v", err)
	}
	// 3. 切片数超过 64 拒绝。
	tooMany := make([]ScrollSlice, MaxSnapshotSlices+1)
	for i := range tooMany {
		tooMany[i] = ScrollSlice{OffsetY: i * 10, PNG: tiny}
	}
	if _, err := StitchFullPagePNG(100, 800, tooMany); !errors.Is(err, ErrSnapshotTooLarge) {
		t.Fatalf("expected ErrSnapshotTooLarge for >64 slices, got %v", err)
	}
}

func TestStripScriptsForDraftHandlesUnclosedScriptAndStyle(t *testing.T) {
	raw := `<h1>Visible Title</h1><style>.hidden{color:red`
	out := StripScriptsForDraft(raw, 200)
	if strings.Contains(out, "hidden") || strings.Contains(out, "color") || !strings.Contains(out, "Visible Title") {
		t.Fatalf("unclosed <style tail must be stripped, got %q", out)
	}

	raw2 := `<p>Safe Text</p><script type="module">const secret = "leak"; fetch("http://evil")`
	out2 := StripScriptsForDraft(raw2, 200)
	if strings.Contains(out2, "secret") || strings.Contains(out2, "fetch") || !strings.Contains(out2, "Safe Text") {
		t.Fatalf("unclosed <script tail must be stripped, got %q", out2)
	}
}
