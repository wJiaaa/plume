package shell

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/storage/prefs"
)

func TestRefreshProjectConfigForDedupesInFlightCWD(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()

	h.app.refreshProjectConfigFor(dir)
	if h.app.ProjectCfgCWD != dir {
		t.Fatalf("入口应立即登记 projectCfgCWD=%q，实际 %q", dir, h.app.ProjectCfgCWD)
	}
	if h.app.ProjectCfgLoaded {
		t.Fatal("后台读盘完成前 projectCfgLoaded 应为 false")
	}
	gen := h.app.ProjectCfgGen
	// 模拟连续多帧 UI 检查逻辑：因 projectCfgCWD 已等于 dir，不应再次触发刷新。
	for range 10 {
		if dir != "" && h.app.ProjectCfgCWD != dir {
			h.app.refreshProjectConfigFor(dir)
		}
	}
	if h.app.ProjectCfgGen != gen {
		t.Fatalf("同一目录进行中不应重复派发刷新：gen=%d, want %d", h.app.ProjectCfgGen, gen)
	}
	h.applyUntil("加载项目配置", func() bool { return h.app.ProjectCfgLoaded })
}

func TestCleanupSessionPanelsClosesAllPopoutWindows(t *testing.T) {
	h := newHarness(t)
	fw1, fw2, fw3, fwOther := &fakePopoutWindow{}, &fakePopoutWindow{}, &fakePopoutWindow{}, &fakePopoutWindow{}
	h.app.PanelWindows = []*panelPopoutWindow{
		{Id: 1, OwnerSessionID: "s1", Win: fw1},
		{Id: 2, OwnerSessionID: "s1", Win: fw2},
		{Id: 3, OwnerSessionID: "s1", Win: fw3},
		{Id: 4, OwnerSessionID: "s2", Win: fwOther},
	}

	h.app.cleanupSessionPanels("s1")

	for idx, fw := range []*fakePopoutWindow{fw1, fw2, fw3} {
		if !fw.closed {
			t.Errorf("同会话第 %d 个弹出面板窗口未被关闭", idx+1)
		}
	}
	if fwOther.closed || len(h.app.PanelWindows) != 1 || h.app.PanelWindows[0].OwnerSessionID != "s2" {
		t.Fatalf("其它会话面板窗口不应受影响：closed=%v remaining=%d", fwOther.closed, len(h.app.PanelWindows))
	}
}

func TestDeleteAllArchivedCleansPopoutPanelsAndCancelsRunning(t *testing.T) {
	h := newHarness(t)
	s := seedTestSession(t, h, "待清空已归档", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}},
	})
	if _, err := h.app.Store.SetArchived(context.Background(), s.ID, true); err != nil {
		t.Fatal(err)
	}
	h.app.reloadSessions()
	h.applyUntil("加载归档状态", func() bool {
		return len(h.app.Sessions) == 1 && h.app.Sessions[0].Archived
	})

	var canceled atomic.Bool
	h.app.CurrentID = s.ID
	h.app.Views[s.ID] = &sessionView{
		Id:     s.ID,
		Cancel: func() { canceled.Store(true) },
	}
	sw := &fakePopoutWindow{}
	pw1, pw2 := &fakePopoutWindow{}, &fakePopoutWindow{}
	h.app.SessionWindows[s.ID] = &sessionPopoutWindow{SessionID: s.ID, Win: sw}
	h.app.PanelWindows = []*panelPopoutWindow{
		{Id: 10, OwnerSessionID: s.ID, Win: pw1},
		{Id: 11, OwnerSessionID: s.ID, Win: pw2},
	}

	h.app.deleteAllArchivedSessions()
	h.applyUntil("完成清空已归档会话", func() bool { return len(h.app.Sessions) == 0 })

	if !canceled.Load() {
		t.Error("批量删除已归档会话时应取消运行中的任务")
	}
	if !sw.closed || !pw1.closed || !pw2.closed {
		t.Errorf("应关闭全部关联独立窗口：sw=%v pw1=%v pw2=%v", sw.closed, pw1.closed, pw2.closed)
	}
	if h.app.CurrentID != "" || h.app.Views[s.ID] != nil {
		t.Fatalf("应重置当前会话并清除视图缓存：currentID=%q view=%v", h.app.CurrentID, h.app.Views[s.ID])
	}
}

func TestAppCloseDrainsWritersAndCancelsViews(t *testing.T) {
	dataDir := t.TempDir()
	projDir := t.TempDir()
	a := newApp(dataDir, nil, defaultPreferences(), func(fn func()) { fn() })

	var viewCanceled, updCanceled atomic.Bool
	a.Views["running"] = &sessionView{Id: "running", Cancel: func() { viewCanceled.Store(true) }}
	a.Upd.Cancel = func() { updCanceled.Store(true) }

	a.Prefs.WideChat = true
	a.SavePreferences()
	if p, err := project.New(projDir, "demo"); err == nil {
		a.Projects = []project.Project{p}
		a.saveProjects()
	}

	// close 必须幂等且等待后台写盘全部落盘返回。
	a.close()
	a.close()

	if !viewCanceled.Load() || !updCanceled.Load() {
		t.Fatalf("close 应取消所有运行中视图与更新任务：view=%v upd=%v", viewCanceled.Load(), updCanceled.Load())
	}
	if _, err := os.Stat(prefs.Path(dataDir)); err != nil {
		t.Fatalf("close 返回前偏好文件应已落盘：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "projects.json")); err != nil {
		t.Fatalf("close 返回前项目文件应已落盘：%v", err)
	}
}

func TestAttachmentSizeGuardWorkspaceLinkAndMultiStepQueueReorder(t *testing.T) {
	h := newHarness(t)

	// 1. 超过 10 MiB 的普通文件不得整文件读入内存（零 OOM），仅嗅探头部并按 Bodiless 附件挂接。
	hugePath := filepath.Join(t.TempDir(), "huge.bin")
	f, err := os.Create(hugePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxImageAttachmentBytes + 1024); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	hugeAtt, err := h.app.loadFileAttachment(hugePath)
	if err != nil {
		t.Fatalf("超过 10 MiB 的普通文件应降级为 Bodiless 附件而非报错：%v", err)
	}
	if !hugeAtt.Bodiless || hugeAtt.IsImage || hugeAtt.TextBody != "" || hugeAtt.SourcePath != filepath.Clean(hugePath) {
		t.Fatalf("超过 10 MiB 的普通文件应零正文挂接为 Bodiless：%+v", hugeAtt)
	}

	// 2. Markdown 链接解析拒绝工作区外 file:// 穿越，且识别 macOS .app 应用包。
	ws := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	if ref := h.app.parseWorkspaceFileRef(ws, "file://"+outside); ref.Ok {
		t.Fatalf("工作区外 file:// 链接不应被识别为可打开工作区文件：%+v", ref)
	}
	if !isAppBundlePath("/Applications/Calculator.app") || isAppBundlePath("/tmp/docs") {
		t.Fatal("isAppBundlePath 判定异常")
	}

	// 3. selectWorkspaceProject 丢弃运行中草稿前必须先调用 cancel()。
	var draftCanceled atomic.Bool
	h.app.Draft = &sessionView{Cancel: func() { draftCanceled.Store(true) }}
	h.app.selectWorkspaceProject("")
	if !draftCanceled.Load() {
		t.Fatal("selectWorkspaceProject 丢弃运行中草稿前应调用 cancel()")
	}

	// 4. 多步队列拖拽（[A, B, C] 移动 A delta=+2）在内存与 SQLite 中均应变为 [B, C, A]。
	s := seedTestSession(t, h, "队列拖拽", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
	})
	view := &sessionView{Id: s.ID}
	h.app.Views[s.ID] = view
	h.app.enqueueToView(view, "A", nil)
	h.app.enqueueToView(view, "B", nil)
	h.app.enqueueToView(view, "C", nil)
	firstID := view.Queue[0].ID
	h.app.moveQueueItem(view, firstID, 2)
	if len(view.Queue) != 3 || view.Queue[0].Text != "B" || view.Queue[1].Text != "C" || view.Queue[2].Text != "A" {
		t.Fatalf("内存多步拖拽顺序错误：%+v", view.Queue)
	}
	// 关闭队列写盘器确保串行队列全部落盘后核对 SQLite 顺序。
	h.app.closeQueueDBWriter()
	dbItems, err := h.app.Store.ListQueue(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(dbItems) != 3 || dbItems[0].Text != "B" || dbItems[1].Text != "C" || dbItems[2].Text != "A" {
		t.Fatalf("SQLite 多步拖拽顺序与内存不一致：%+v", dbItems)
	}
}
