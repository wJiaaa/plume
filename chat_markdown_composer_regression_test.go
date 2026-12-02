// chat_markdown_composer_regression_test.go 覆盖 P1-08 正文字号 +1、动态宽档、文件签 5 项、切会话不抢焦点与附件芯片点击回归。
package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/gitutil"
	"plume/internal/llm"
	"plume/internal/session"
)

func TestBodyMarkdownFontSizeIsInterfacePlusOneAndWideChatScalesWithWindow(t *testing.T) {
	h := newHarness(t)
	p := plumePalette(false, accentPresets[0].color, 0.6)

	// 默认界面字号 14 -> 正文阅读字号 15（界面字号 + 1），气泡字号仍为 14。
	th := h.app.replyMarkdownTheme(p)
	if th.FontSize != 15 || th.LineHeight != 1.6 || th.LetterSpacing != 0.012 {
		t.Fatalf("默认正文主题参数不符：size=%v lh=%v ls=%v", th.FontSize, th.LineHeight, th.LetterSpacing)
	}
	bth := h.app.bubbleMarkdownTheme(p)
	if bth.FontSize != 14 {
		t.Fatalf("用户气泡字号应保持界面字号 14，got=%v", bth.FontSize)
	}

	h.app.prefs.FontSize = 16
	th16 := h.app.replyMarkdownTheme(p)
	if th16.FontSize != 17 {
		t.Fatalf("界面字号 16 时正文应为 17，got=%v", th16.FontSize)
	}

	// 宽档随窗口宽度动态伸缩 864–1200px，且侧栏开合不改目标列宽。
	h.app.prefs.WideChat = false
	h.app.lastWinW = 1600
	if got := h.app.chatMaxWidth(); got != contentMaxWidth {
		t.Fatalf("标准档应固定 864，got=%v", got)
	}
	h.app.prefs.WideChat = true
	if got := wideChatMaxWidthFor(900); got != 864 {
		t.Fatalf("900px 窗宽档下限应夹到 864，got=%v", got)
	}
	if got := wideChatMaxWidthFor(1220); got != 1000 {
		t.Fatalf("1220px 窗宽档应为 1000，got=%v", got)
	}
	if got := wideChatMaxWidthFor(1800); got != 1200 {
		t.Fatalf("超宽窗宽档上限应夹到 1200，got=%v", got)
	}
	h.app.lastWinW = 1320
	wOpen := h.app.chatMaxWidth()
	h.app.sidebarOpen = !h.app.sidebarOpen
	wToggled := h.app.chatMaxWidth()
	if wOpen != wToggled {
		t.Fatalf("切换侧栏开合不应改变对话目标宽档：%v vs %v", wOpen, wToggled)
	}
}

func TestFileChipAbsolutePathGitFuzzyCandidatesAndStreamingQuietWindow(t *testing.T) {
	h := newHarness(t)

	// 1. 工作区外本机普通绝对路径可识别为文件签；敏感路径与设备路径拒绝。
	outsideDir := t.TempDir()
	outsideNote := filepath.Join(outsideDir, "notes.md")
	outsideEnv := filepath.Join(outsideDir, ".env")
	if err := os.WriteFile(outsideNote, []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideEnv, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := h.app.parseWorkspaceFileRef("", outsideNote+":3")
	if !ref.ok || !ref.external || ref.line != 3 {
		t.Fatalf("应识别本机普通绝对路径文件签，got=%+v", ref)
	}
	if bad := h.app.parseWorkspaceFileRef("", outsideEnv); bad.ok {
		t.Fatal("本机绝对路径 .env 敏感文件必须被拒绝")
	}
	if bad := h.app.parseWorkspaceFileRef("", "/dev/null"); bad.ok {
		t.Fatal("系统设备路径 /dev/null 必须被拒绝")
	}

	// 2. 初始化真实 git 仓库，验证 git ls-files 模糊查找与多同名候选编码/选单。
	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, out)
		}
	}
	runGit("init", "-q")
	for _, rel := range []string{"a/dup.go", "b/dup.go", "pkg/sub/unique_target.go"} {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")

	tracked, err := gitutil.ListTrackedFiles(context.Background(), repo)
	if err != nil || len(tracked) != 3 {
		t.Fatalf("ListTrackedFiles 应返回 3 个受追踪文件，got=%v err=%v", tracked, err)
	}
	entry := h.app.workspaceCacheEntryFor(repo)
	entry.gitFiles = tracked
	entry.gitFilesLoaded = true

	// 唯一模糊命中
	uRef := h.app.parseWorkspaceFileRefFor(repo, "unique_target.go:7", true)
	if !uRef.ok || filepath.Base(uRef.absPath) != "unique_target.go" || uRef.line != 7 || len(uRef.candidates) > 1 {
		t.Fatalf("唯一模糊匹配应直接解析目标文件与行号，got=%+v", uRef)
	}
	// 流式未停稳禁用模糊查找时返回未命中
	if blocked := h.app.parseWorkspaceFileRefFor(repo, "unique_target.go:7", false); blocked.ok {
		t.Fatal("allowFuzzy=false 时不应触发模糊匹配")
	}
	// 多同名候选 -> 编解码与点击弹出候选选单
	dRef := h.app.parseWorkspaceFileRefFor(repo, "dup.go:12", true)
	if !dRef.ok || len(dRef.candidates) != 2 {
		t.Fatalf("同名文件应返回 2 个候选，got=%+v", dRef)
	}
	dest := encodeCandidatesLinkDest(repo, dRef.relPath, dRef.line, dRef.candidates)
	raw, line, cands, ok := decodeCandidatesLinkDest(dest)
	if !ok || raw != "dup.go" || line != 12 || len(cands) != 2 {
		t.Fatalf("候选链接编解码不符：ok=%v raw=%q line=%d cands=%v", ok, raw, line, cands)
	}
	h.app.handleMarkdownLinkClick(nil, dest, repo)
	if h.app.fileCandidatesMenu == nil || len(h.app.fileCandidatesMenu.candidates) != 2 {
		t.Fatalf("点击同名候选签应打开候选选单，got=%+v", h.app.fileCandidatesMenu)
	}

	// 3. 流式 300ms 停等判断
	now := time.Now()
	h.app.draft = &sessionView{
		messages: []*chatMessage{
			{id: 10, done: false, progressAt: now.Add(-100 * time.Millisecond)},
			{id: 11, done: false, progressAt: now.Add(-450 * time.Millisecond)},
			{id: 12, done: true, progressAt: now},
		},
	}
	h.app.currentID = ""
	if h.app.isMessageQuietForFuzzyFileRef(10, now) {
		t.Fatal("流式更新后不足 300ms 时不应放行模糊查找")
	}
	if !h.app.isMessageQuietForFuzzyFileRef(11, now) {
		t.Fatal("流式停顿超过 300ms 后应放行模糊查找")
	}
	if !h.app.isMessageQuietForFuzzyFileRef(12, now) {
		t.Fatal("已完成消息应立即可做模糊查找")
	}
}

func TestSwitchToExistingSessionDoesNotStealFocusAndAttachmentOpensPreview(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	s1, err := h.app.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = h.app.store.Append(ctx, s1.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "历史会话一"}},
	})
	s2, err := h.app.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = h.app.store.Append(ctx, s2.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "历史会话二"}},
	})
	h.app.sessions = []session.Summary{s1, s2}

	// 焦点不在输入框时切到已有会话，不应设置 pendingFocus（不抢焦点）。
	h.app.composerFocusedLast = false
	h.app.pendingFocus = false
	h.app.openSession(s1.ID)
	if h.app.pendingFocus {
		t.Fatal("焦点不在输入框时切换到已有会话不得抢占输入框焦点")
	}

	// 焦点本来在输入框内时切会话，保留焦点在输入框。
	h.app.composerFocusedLast = true
	h.app.openSession(s2.ID)
	if !h.app.pendingFocus {
		t.Fatal("原焦点已在输入框内时切会话应保留聚焦")
	}

	// 切回空白新对话总是聚焦输入框。
	h.app.composerFocusedLast = false
	h.app.pendingFocus = false
	h.app.openSession("")
	if !h.app.pendingFocus {
		t.Fatal("切到空白新对话应聚焦输入框")
	}

	// 加载文本附件保存 sourcePath，点击附件芯片打开文件预览。
	txtPath := filepath.Join(t.TempDir(), "guide.txt")
	if err := os.WriteFile(txtPath, []byte("hello guide"), 0o644); err != nil {
		t.Fatal(err)
	}
	att, err := h.app.loadFileAttachment(txtPath)
	if err != nil || att.sourcePath != filepath.Clean(txtPath) {
		t.Fatalf("文本附件应记录磁盘原路径：att=%+v err=%v", att, err)
	}
	h.app.attachments = []pendingAttachment{att}
	h.settle()
	if err := h.tester.Click("guide.txt"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("点击文件附件打开预览", func() bool {
		tab := h.app.activePanelTab()
		return h.app.panelOpen && tab != nil && tab.kind == panelPreview && tab.preview != nil && filepath.Clean(tab.preview.path) == filepath.Clean(txtPath)
	})
}
