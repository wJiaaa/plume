package main

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"plume/internal/llm"
	"plume/internal/prefs"
	"plume/internal/project"
)

func TestRefreshProjectConfigForDedupesInFlightCWD(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()

	h.app.refreshProjectConfigFor(dir)
	if h.app.projectCfgCWD != dir {
		t.Fatalf("入口应立即登记 projectCfgCWD=%q，实际 %q", dir, h.app.projectCfgCWD)
	}
	if h.app.projectCfgLoaded {
		t.Fatal("后台读盘完成前 projectCfgLoaded 应为 false")
	}
	gen := h.app.projectCfgGen
	// 模拟连续多帧 UI 检查逻辑：因 projectCfgCWD 已等于 dir，不应再次触发刷新。
	for range 10 {
		if dir != "" && h.app.projectCfgCWD != dir {
			h.app.refreshProjectConfigFor(dir)
		}
	}
	if h.app.projectCfgGen != gen {
		t.Fatalf("同一目录进行中不应重复派发刷新：gen=%d, want %d", h.app.projectCfgGen, gen)
	}
	h.applyUntil("加载项目配置", func() bool { return h.app.projectCfgLoaded })
}

func TestCleanupSessionPanelsClosesAllPopoutWindows(t *testing.T) {
	h := newHarness(t)
	fw1, fw2, fw3, fwOther := &fakePopoutWindow{}, &fakePopoutWindow{}, &fakePopoutWindow{}, &fakePopoutWindow{}
	h.app.panelWindows = []*panelPopoutWindow{
		{id: 1, ownerSessionID: "s1", win: fw1},
		{id: 2, ownerSessionID: "s1", win: fw2},
		{id: 3, ownerSessionID: "s1", win: fw3},
		{id: 4, ownerSessionID: "s2", win: fwOther},
	}

	h.app.cleanupSessionPanels("s1")

	for idx, fw := range []*fakePopoutWindow{fw1, fw2, fw3} {
		if !fw.closed {
			t.Errorf("同会话第 %d 个弹出面板窗口未被关闭", idx+1)
		}
	}
	if fwOther.closed || len(h.app.panelWindows) != 1 || h.app.panelWindows[0].ownerSessionID != "s2" {
		t.Fatalf("其它会话面板窗口不应受影响：closed=%v remaining=%d", fwOther.closed, len(h.app.panelWindows))
	}
}

func TestDeleteAllArchivedCleansPopoutPanelsAndCancelsRunning(t *testing.T) {
	h := newHarness(t)
	s := seedTestSession(t, h, "待清空已归档", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}},
	})
	if _, err := h.app.store.SetArchived(context.Background(), s.ID, true); err != nil {
		t.Fatal(err)
	}
	h.app.reloadSessions()
	h.applyUntil("加载归档状态", func() bool {
		return len(h.app.sessions) == 1 && h.app.sessions[0].Archived
	})

	var canceled atomic.Bool
	h.app.currentID = s.ID
	h.app.views[s.ID] = &sessionView{
		id:     s.ID,
		cancel: func() { canceled.Store(true) },
	}
	sw := &fakePopoutWindow{}
	pw1, pw2 := &fakePopoutWindow{}, &fakePopoutWindow{}
	h.app.sessionWindows[s.ID] = &sessionPopoutWindow{sessionID: s.ID, win: sw}
	h.app.panelWindows = []*panelPopoutWindow{
		{id: 10, ownerSessionID: s.ID, win: pw1},
		{id: 11, ownerSessionID: s.ID, win: pw2},
	}

	h.app.deleteAllArchivedSessions()
	h.applyUntil("完成清空已归档会话", func() bool { return len(h.app.sessions) == 0 })

	if !canceled.Load() {
		t.Error("批量删除已归档会话时应取消运行中的任务")
	}
	if !sw.closed || !pw1.closed || !pw2.closed {
		t.Errorf("应关闭全部关联独立窗口：sw=%v pw1=%v pw2=%v", sw.closed, pw1.closed, pw2.closed)
	}
	if h.app.currentID != "" || h.app.views[s.ID] != nil {
		t.Fatalf("应重置当前会话并清除视图缓存：currentID=%q view=%v", h.app.currentID, h.app.views[s.ID])
	}
}

func TestAppCloseDrainsWritersAndCancelsViews(t *testing.T) {
	dataDir := t.TempDir()
	projDir := t.TempDir()
	a := newApp(dataDir, nil, defaultPreferences(), func(fn func()) { fn() })

	var viewCanceled, updCanceled atomic.Bool
	a.views["running"] = &sessionView{id: "running", cancel: func() { viewCanceled.Store(true) }}
	a.upd.cancel = func() { updCanceled.Store(true) }

	a.prefs.WideChat = true
	a.savePreferences()
	if p, err := project.New(projDir, "demo"); err == nil {
		a.projects = []project.Project{p}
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

	// 1. 超过 10 MiB 的普通文件必须在读取前即被 loadFileAttachment 拦截（零 OOM）。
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
	if _, err := h.app.loadFileAttachment(hugePath); err == nil {
		t.Fatal("超过 10 MiB 的文件必须在读取前被拦截")
	}

	// 2. Markdown 链接解析拒绝工作区外 file:// 穿越，且识别 macOS .app 应用包。
	ws := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	if ref := h.app.parseWorkspaceFileRef(ws, "file://"+outside); ref.ok {
		t.Fatalf("工作区外 file:// 链接不应被识别为可打开工作区文件：%+v", ref)
	}
	if !isAppBundlePath("/Applications/Calculator.app") || isAppBundlePath("/tmp/docs") {
		t.Fatal("isAppBundlePath 判定异常")
	}

	// 3. selectWorkspaceProject 丢弃运行中草稿前必须先调用 cancel()。
	var draftCanceled atomic.Bool
	h.app.draft = &sessionView{cancel: func() { draftCanceled.Store(true) }}
	h.app.selectWorkspaceProject("")
	if !draftCanceled.Load() {
		t.Fatal("selectWorkspaceProject 丢弃运行中草稿前应调用 cancel()")
	}

	// 4. 多步队列拖拽（[A, B, C] 移动 A delta=+2）在内存与 SQLite 中均应变为 [B, C, A]。
	s := seedTestSession(t, h, "队列拖拽", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
	})
	view := &sessionView{id: s.ID}
	h.app.views[s.ID] = view
	h.app.enqueueToView(view, "A", nil)
	h.app.enqueueToView(view, "B", nil)
	h.app.enqueueToView(view, "C", nil)
	firstID := view.queue[0].ID
	h.app.moveQueueItem(view, firstID, 2)
	if len(view.queue) != 3 || view.queue[0].Text != "B" || view.queue[1].Text != "C" || view.queue[2].Text != "A" {
		t.Fatalf("内存多步拖拽顺序错误：%+v", view.queue)
	}
	// 关闭队列写盘器确保串行队列全部落盘后核对 SQLite 顺序。
	h.app.closeQueueDBWriter()
	dbItems, err := h.app.store.ListQueue(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(dbItems) != 3 || dbItems[0].Text != "B" || dbItems[1].Text != "C" || dbItems[2].Text != "A" {
		t.Fatalf("SQLite 多步拖拽顺序与内存不一致：%+v", dbItems)
	}
}
