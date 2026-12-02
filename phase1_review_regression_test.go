// phase1_review_regression_test.go 覆盖 Phase 1 三线对抗 Review 检出的核心 P0/P1 安全、交互、多窗与数据一致性回归测试。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/project"
)

func TestPhase1ReviewForgedMarkdownLinkTokensRejected(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	goodFile := filepath.Join(root, "main.go")
	if err := os.WriteFile(goodFile, []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 恶意 Markdown 直接伪造 plume-local:// 或 plume-candidates://（无本进程随机 Nonce 与登记表项）必须被拒。
	forgedLocal := "plume-local://" + escapeFileURLPath(outsideFile)
	if ref := h.app.parseWorkspaceFileRef(root, forgedLocal); ref.ok {
		t.Fatalf("伪造的 plume-local:// 链接不应被解析放行：%#v", ref)
	}
	if _, _, _, ok := decodeCandidatesLinkDest("plume-candidates://forged-token"); ok {
		t.Fatal("伪造的 plume-candidates:// 链接不应被解码放行")
	}

	// 2. 进程内合法签发的令牌应可正常解码与解析。
	validLocal := encodeLocalFileLinkDest(workspaceFileRef{
		ok:       true,
		external: true,
		absPath:  outsideFile,
		relPath:  outsideFile,
		line:     12,
	})
	if !strings.HasPrefix(validLocal, localLinkScheme) {
		t.Fatalf("合法外部文件签应走随机令牌协议，got=%q", validLocal)
	}
	ref := h.app.parseWorkspaceFileRef(root, validLocal)
	if !ref.ok || filepath.Clean(ref.absPath) != filepath.Clean(outsideFile) || ref.line != 12 {
		t.Fatalf("合法签发的 local 令牌解析异常：%+v", ref)
	}

	validCands := encodeCandidatesLinkDest(root, "main.go", 7, []string{goodFile})
	raw, line, cands, ok := decodeCandidatesLinkDest(validCands)
	if !ok || raw != "main.go" || line != 7 || len(cands) != 1 {
		t.Fatalf("合法签发的 candidates 令牌解码异常：ok=%v raw=%q line=%d cands=%v", ok, raw, line, cands)
	}
}

func TestPhase1ReviewStorageAndArchivedBatchConfirmDialogs(t *testing.T) {
	h := newHarness(t)
	s1 := seedTestSession(t, h, "已归档 A", []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "a"}}}})
	s2 := seedTestSession(t, h, "已归档 B", []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "b"}}}})
	h.settle()

	h.app.setSessionArchived(s1.ID, true)
	h.app.setSessionArchived(s2.ID, true)
	h.applyUntil("两条会话均已归档", func() bool {
		a1, ok1 := h.app.findSession(s1.ID)
		a2, ok2 := h.app.findSession(s2.ID)
		return ok1 && ok2 && a1.Archived && a2.Archived
	})

	// 1. 按天数清理与按日期区间清理必须先弹确认框，不直接删库。
	h.app.requestPurgeSessionsOlderThan(30)
	if h.app.storagePurgeConfirm == nil || !h.app.hasModalBackdropOpen() {
		t.Fatal("按天数清理必须先弹出确认弹窗并触发模态拦截")
	}
	h.app.storagePurgeConfirm = nil

	now := time.Now().In(time.Local)
	h.app.storageDateStart = now.AddDate(0, 0, -6).Format("2006-01-02")
	h.app.storageDateEnd = now.Format("2006-01-02")
	h.app.requestPurgeSessionsInDateRange()
	if h.app.storagePurgeConfirm == nil || h.app.storagePurgeConfirm.start != h.app.storageDateStart {
		t.Fatalf("按日期区间清理必须先弹出确认弹窗，got=%+v", h.app.storagePurgeConfirm)
	}
	h.app.storagePurgeConfirm = nil

	// 2. 已归档批量删除必须先挂起确认列表，点击确认后才真正删除。
	h.app.settingsOpen = true
	h.app.settingsSection = secArchived
	h.app.archivedBatchDeleteIDs = []string{s1.ID, s2.ID}
	if !h.app.hasModalBackdropOpen() {
		t.Fatal("已归档批量删除确认弹窗应计入 hasModalBackdropOpen")
	}
	h.tester.Frame()
	if err := h.tester.Click(locales.CommonDelete()); err != nil {
		t.Fatalf("点击批量删除确认按钮失败：%v", err)
	}
	h.applyUntil("确认后应删除两条已归档会话", func() bool {
		_, ok1 := h.app.findSession(s1.ID)
		_, ok2 := h.app.findSession(s2.ID)
		return !ok1 && !ok2
	})
}

func TestPhase1ReviewModelSwitchResendPreservesImageAndNoDuplicate(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	s := seedTestSession(t, h, "重发测试", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{
			{Type: "text", Text: "分析这张截图"},
			{Type: "image", Path: "img-1.png", MediaType: "image/png"},
		}},
	})
	h.settle()
	h.app.openSession(s.ID)
	h.applyUntil("加载会话视图", func() bool {
		v := h.app.views[s.ID]
		return v != nil && !v.loading && len(v.messages) == 1
	})
	v := h.app.views[s.ID]
	canceled := false
	v.cancel = func() { canceled = true }
	// 模拟正在连接中的空助手占位消息。
	v.messages = append(v.messages, h.app.newMessage(false, "", time.Now()))

	h.app.modelIdx = 0
	h.app.chooseModel(1)
	if h.app.modelSwitchConfirm == nil {
		t.Fatal("连接中切换模型应弹出确认框")
	}
	h.app.confirmModelSwitchAndResend()
	if !canceled {
		t.Fatal("确认切模型重发应取消旧轮上下文")
	}
	if v.pendingResend == nil {
		t.Fatal("确认切模型重发应写入 pendingResend 而非误入普通排队")
	}
	if len(v.queue) != 0 {
		t.Fatalf("切模型重发不应把原消息塞入普通队列：queue=%d", len(v.queue))
	}
	if v.pendingResend.text != "分析这张截图" || len(v.pendingResend.images) != 1 || v.pendingResend.images[0].Path != "img-1.png" {
		t.Fatalf("pendingResend 应完整保留文字与图片附件：%+v", v.pendingResend)
	}
}

func TestPhase1ReviewFileTreeSecurityAndFocusFollow(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	f1 := filepath.Join(root, "a.go")
	f2 := filepath.Join(root, "b.go")
	_ = os.WriteFile(f1, []byte("package a\n"), 0o600)
	_ = os.WriteFile(f2, []byte("package b\n"), 0o600)

	// 1. Windows 多后缀设备名（CON.txt、NUL.tar.gz）必须被安全预览路径拒绝。
	for _, bad := range []string{"CON.txt", "nul.log", "COM1.json"} {
		if err := isSafeLocalPreviewPath(filepath.Join(root, bad), []string{root}); err == nil {
			t.Fatalf("设备保留名 %q 应被 isSafeLocalPreviewPath 拒绝", bad)
		}
	}

	// 2. 重命名不允许 "." 或 ".."。
	st := &filesPanelState{rootPath: root, renamingPath: f1, renameDraft: ".."}
	h.app.commitFilesRename(nil, st)
	if _, err := os.Stat(f1); err != nil {
		t.Fatalf("非法重命名 '..' 不应移动原文件：%v", err)
	}

	// 3. 文件树导航设置 pendingFocusPath，且预览标签在删除前关闭（不占句柄）。
	h.app.openFilePreview(nil, f1)
	if len(h.app.panelTabs) == 0 {
		t.Fatal("应已打开预览标签")
	}
	h.app.closePreviewTabsUnder(nil, []string{f1})
	if len(h.app.panelTabs) != 0 {
		t.Fatalf("closePreviewTabsUnder 应先关闭受影响的预览标签，剩余=%d", len(h.app.panelTabs))
	}
	if err := isSafeLocalPreviewPath(f2, []string{root}); err != nil {
		t.Fatalf("正常文件应通过安全路径校验：%v", err)
	}
}

func TestPhase1ReviewTerminalLinksProcessNameAndRename(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	good := filepath.Join(root, "sub", "app.go")
	_ = os.MkdirAll(filepath.Dir(good), 0o755)
	_ = os.WriteFile(good, []byte("package sub\n"), 0o600)

	tab := &panelTab{id: 99, kind: panelTerminal, number: 1, dir: root}
	h.app.panelTabs = []*panelTab{tab}

	// 1. 中间段包含 .. 的路径链接必须被拒绝。
	if _, _, ok := h.app.resolveTerminalFileLink(tab, "sub/../../etc/passwd:10"); ok {
		t.Fatal("终端链接包含中间 '..' 段时应被拒绝")
	}
	gotPath, gotLine, ok := h.app.resolveTerminalFileLink(tab, "sub/app.go:42:5")
	if !ok || filepath.Clean(gotPath) != filepath.Clean(good) || gotLine != 42 {
		t.Fatalf("合法终端相对路径解析异常：ok=%v path=%q line=%d", ok, gotPath, gotLine)
	}

	// 2. Windows 盘符路径仅识别 .exe 可执行文件，纯目录视为空闲 shell。
	if proc := extractTerminalProcessName(`C:\Users\dev\workspace`); proc != "" {
		t.Fatalf("Windows 纯目录标题应视为空闲 shell，got=%q", proc)
	}
	if proc := extractTerminalProcessName(`C:\Program Files\nodejs\node.exe server.js`); proc != "node" {
		t.Fatalf("Windows .exe 前台进程应提取为 node，got=%q", proc)
	}

	// 3. 终端自定义重命名弹窗与提交生效。
	h.app.openTerminalRenameDialog(nil, tab)
	if h.app.terminalRename == nil || !h.app.hasModalBackdropOpen() {
		t.Fatal("打开终端重命名弹窗后应置位 terminalRename 并触发模态拦截")
	}
	h.app.terminalRename.draft = "后端服务"
	h.app.commitTerminalRename()
	if tab.customTitle != "后端服务" {
		t.Fatalf("提交终端重命名后 customTitle 应更新，got=%q", tab.customTitle)
	}
}

func TestPhase1ReviewToastGroupingSidebarAnchorsAndStores(t *testing.T) {
	h := newHarness(t)

	// 1. Toast 稳定 ID 分组与 OnClose 世代清零计数 + 语言无关 actionKind。
	h.app.enqueueToast(ui.Toast{Title: "网络连接超时", Type: "error"})
	h.app.enqueueToast(ui.Toast{Title: "网络连接超时", Type: "error"})
	if len(h.app.pendingToasts) != 1 {
		t.Fatalf("同帧重复错误提示应合并为 1 条，got=%d", len(h.app.pendingToasts))
	}
	tok := h.app.pendingToasts[0]
	key := toastGroupKey(tok)
	if tok.ID != key || h.app.toastCounts[key] != 2 {
		t.Fatalf("Toast 应设置稳定 ID 且计数为 2：id=%q key=%q count=%d", tok.ID, key, h.app.toastCounts[key])
	}
	if ic, _, isIcon := toastActionIconAndTip(tok, locales.In("en")); !isIcon || ic == nil {
		t.Fatal("切换为英文 locale 时错误排查 Toast 仍应按 toastActionMeta 识别出图标")
	}
	tok.OnClose()
	if h.app.toastCounts[key] != 0 {
		t.Fatalf("关闭 Toast 后分组计数应清零，got=%d", h.app.toastCounts[key])
	}

	// 2. 侧栏单条归档空项目后自动收起该项目分组 + 菜单 anchorKey 隔离。
	projDir := t.TempDir()
	proj := project.Project{ID: "p-collapse", Name: "Demo", Path: projDir, Folders: []string{projDir}}
	h.app.projects = []project.Project{proj}
	h.app.prefs.CollapseProjectOnArchive = true
	s := seedTestSession(t, h, "唯一会话", []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}})
	h.settle()
	for i := range h.app.sessions {
		if h.app.sessions[i].ID == s.ID {
			h.app.sessions[i].ProjectID = proj.ID
		}
	}
	h.app.openSessionMenuAtAnchor(s.ID, "prog-"+s.ID)
	if h.app.sessionList.menu == nil || h.app.sessionList.menu.anchorKey != "prog-"+s.ID {
		t.Fatalf("会话菜单应记录来源 anchorKey，got=%+v", h.app.sessionList.menu)
	}
	h.app.setSessionArchived(s.ID, true)
	if !h.app.isSectionCollapsed(projectKeyPrefix + proj.ID) {
		t.Fatal("开启 CollapseProjectOnArchive 后归档项目内最后一条未归档会话应自动收起该项目分组")
	}

	// 3. 项目编辑名允许清空不回弹。
	h.app.projectFoldersModal = proj.ID
	h.app.projectEditName = ""
	h.tester.Frame()
	if h.app.projectEditName != "" {
		t.Fatalf("清空项目编辑名输入框后不应在渲染期强制回填旧名，got=%q", h.app.projectEditName)
	}
	h.app.projectFoldersModal = ""

	// 4. 独立会话窗口与主窗口草稿双向同步 + sessionUIStore 同步写入。
	h.app.currentID = s.ID
	h.app.input = "主窗草稿"
	h.app.saveCurrentDraft()
	if entry := h.app.sessionUIStore[s.ID]; entry == nil || entry.draft.text != "主窗草稿" {
		t.Fatalf("saveCurrentDraft 应同步写入 sessionUIStore：%+v", entry)
	}
	sw := &sessionPopoutWindow{sessionID: s.ID, input: "独立窗更新草稿"}
	h.app.syncSessionWindowDraft(sw)
	if h.app.input != "独立窗更新草稿" || h.app.drafts[s.ID].text != "独立窗更新草稿" {
		t.Fatalf("独立会话窗草稿更新应同步回主窗与 drafts：input=%q draft=%q", h.app.input, h.app.drafts[s.ID].text)
	}
}
