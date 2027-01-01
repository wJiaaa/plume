// controller_test.go 覆盖 Controller 全部 10 个核心生命周期方法与单一写 Owner 拖拽落盘不变量（零 time.Sleep）。
package frame

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mygoterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelfiles "plume/internal/app/panel/files"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	storageprefs "plume/internal/infra/storage/prefs"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// attachPrefsSaveCounter 通过不可建目录的常规文件路径触发真实 PrefsWriter.onError 回调，
// 在不改生产代码的前提下精确统计 a.SavePreferences() 的落盘提交次数（调用返回函数时同步排空队列）。
func attachPrefsSaveCounter(t *testing.T, a *state.App) func() int {
	t.Helper()
	blocker := filepath.Join(t.TempDir(), "prefs-save-probe")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int64
	if a.RT == nil {
		a.RT = &state.Runtime{}
	}
	if a.RT.Data == nil {
		a.RT.Data = &state.DataHub{}
	}
	newWriter := func() *storageprefs.Writer {
		return storageprefs.NewWriter(blocker, func(error) { count.Add(1) })
	}
	a.RT.Data.PrefsWriter = newWriter()
	t.Cleanup(func() {
		if a.RT != nil && a.RT.Data != nil && a.RT.Data.PrefsWriter != nil {
			a.RT.Data.PrefsWriter.Close()
		}
	})
	return func() int {
		a.RT.Data.PrefsWriter.Close()
		a.RT.Data.PrefsWriter = newWriter()
		return int(count.Load())
	}
}

type spyLeaf struct {
	restored    []statewf.PanelTabRef
	restoredMap map[int]json.RawMessage
	visibleLog  []visibleCall
	disposed    []int
	failWhen    func(ref statewf.PanelTabRef, blob json.RawMessage) error
	snapTitle   map[int]string
}

type visibleCall struct {
	tabID   int
	visible bool
}

func newSpyLeaf() *spyLeaf {
	return &spyLeaf{
		restoredMap: map[int]json.RawMessage{},
		snapTitle:   map[int]string{},
	}
}

func (l *spyLeaf) Restore(ref statewf.PanelTabRef, _ int, blob json.RawMessage) error {
	if l.failWhen != nil {
		if err := l.failWhen(ref, blob); err != nil {
			return err
		}
	}
	l.restored = append(l.restored, ref)
	l.restoredMap[ref.ID] = append(json.RawMessage(nil), blob...)
	return nil
}

func (l *spyLeaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	blob, ok := l.restoredMap[tabID]
	if !ok {
		return statewf.PanelLeafSnapshot{}, false
	}
	return statewf.PanelLeafSnapshot{
		Title:          l.snapTitle[tabID],
		RestoreVersion: statewf.PanelRestoreVersionV1,
		RestoreBlob:    blob,
	}, true
}

func (l *spyLeaf) SetVisible(tabID int, visible bool) {
	l.visibleLog = append(l.visibleLog, visibleCall{tabID: tabID, visible: visible})
}

func (l *spyLeaf) Dispose(tabID int) {
	l.disposed = append(l.disposed, tabID)
	delete(l.restoredMap, tabID)
}

func (l *spyLeaf) lastVisibleFor(tabID int) (bool, bool) {
	for i := len(l.visibleLog) - 1; i >= 0; i-- {
		if l.visibleLog[i].tabID == tabID {
			return l.visibleLog[i].visible, true
		}
	}
	return false, false
}

func (l *spyLeaf) disposeCount(tabID int) int {
	n := 0
	for _, id := range l.disposed {
		if id == tabID {
			n++
		}
	}
	return n
}

func TestControllerActivateScopeRestoreVisibilityAndDeferredQueue(t *testing.T) {
	dir := t.TempDir()
	existingFile := filepath.Join(dir, "exists.md")
	if err := os.WriteFile(existingFile, []byte("# ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	missingFile := filepath.Join(dir, "missing.md")

	validBlob, _ := json.Marshal(struct {
		FilePath string `json:"filePath"`
	}{FilePath: existingFile})
	missingBlob, _ := json.Marshal(struct {
		FilePath string `json:"filePath"`
	}{FilePath: missingFile})

	syncGeomCalls := 0
	a := &state.App{
		DataDir: dir,
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelSessions: map[string]prefs.SavedPanelState{
				"sess-1": {
					Open:      true,
					Width:     440,
					ActiveKey: "preview:" + existingFile,
					Tabs: []prefs.SavedPanelTab{
						{Kind: "unknown-panel", Key: "unknown-panel"},                                                                    // 未注册的非插件标签：跳过
						{Kind: string(statewf.PanelPreview), Key: "preview:" + missingFile, RestoreVersion: 1, RestoreBlob: missingBlob}, // 缺文件：Restore 失败跳过不留坏标签
						{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles), RestoreVersion: 1},
						{Kind: string(statewf.PanelPreview), Key: "preview:" + existingFile, RestoreVersion: 1, RestoreBlob: validBlob},
						{Kind: "ext:com.demo.ext:panel", Key: "ext:com.demo.ext:panel"}, // 未加载插件：进入延迟队列
					},
				},
				"sess-2": {
					Open:      false,
					ActiveKey: string(statewf.PanelFiles),
					Tabs: []prefs.SavedPanelTab{
						{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles), RestoreVersion: 1},
					},
				},
			},
		}),
	}
	h := &Host{
		SyncStageGeometry: func() { syncGeomCalls++ },
	}
	ctrl := NewController(a, h)

	filesSpy := newSpyLeaf()
	prevSpy := newSpyLeaf()
	prevSpy.failWhen = func(_ statewf.PanelTabRef, blob json.RawMessage) error {
		if extractPreviewBlobPath(blob) == missingFile {
			return errors.New("file missing")
		}
		return nil
	}
	ctrl.RegisterLeaf(statewf.PanelFiles, filesSpy)
	ctrl.RegisterLeaf(statewf.PanelPreview, prevSpy)

	// 1. 激活 sess-1：跳过未知标签与缺文件预览，精确命中 ActiveKey，非激活标签置隐藏、激活标签置可见，未加载插件进延迟队列。
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-1"})
	if syncGeomCalls != 1 {
		t.Fatalf("ActivateScope 应调用 SyncStageGeometry，got=%d", syncGeomCalls)
	}
	snap1 := ctrl.LayoutSnapshot("sess-1")
	if !snap1.Open || snap1.Width != 440 || len(snap1.Tabs) != 2 {
		t.Fatalf("sess-1 恢复快照异常：%+v", snap1)
	}
	if snap1.ActiveKey != "preview:"+existingFile {
		t.Fatalf("ActiveKey 应精确匹配有效预览标签，got=%q", snap1.ActiveKey)
	}
	if snap1.DeferredCount != 1 {
		t.Fatalf("未加载插件 side-chat 应进入延迟队列，got=%d", snap1.DeferredCount)
	}
	filesID, prevID := snap1.Tabs[0].ID, snap1.Tabs[1].ID
	if v, ok := filesSpy.lastVisibleFor(filesID); !ok || v {
		t.Fatalf("非激活 files 标签应收到 SetVisible(false)：v=%v ok=%v", v, ok)
	}
	if v, ok := prevSpy.lastVisibleFor(prevID); !ok || !v {
		t.Fatalf("激活 preview 标签应收到 SetVisible(true)：v=%v ok=%v", v, ok)
	}

	// 2. 切换到关闭态 sess-2：旧激活标签收到 SetVisible(false)，新作用域虽恢复标签但保持隐藏。
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-2"})
	if v, ok := prevSpy.lastVisibleFor(prevID); !ok || v {
		t.Fatalf("切离 sess-1 后原激活预览标签应收到 SetVisible(false)：v=%v ok=%v", v, ok)
	}
	snap2 := ctrl.LayoutSnapshot("sess-2")
	if snap2.Open || len(snap2.Tabs) != 1 {
		t.Fatalf("sess-2 应恢复 1 个关闭态标签：%+v", snap2)
	}
	if v, ok := filesSpy.lastVisibleFor(snap2.Tabs[0].ID); !ok || v {
		t.Fatalf("关闭态 sess-2 标签应保持 SetVisible(false)：v=%v ok=%v", v, ok)
	}

	// 3. 切回已水合的 sess-1：直接复用原活标签（不重复 Restore/Dispose），并恢复激活标签可见。
	restoredBefore := len(prevSpy.restored)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-1"})
	if len(prevSpy.restored) != restoredBefore || len(prevSpy.disposed) != 0 {
		t.Fatalf("切回已水合作用域不应重复 Restore 或 Dispose：restored=%d->%d disposed=%v", restoredBefore, len(prevSpy.restored), prevSpy.disposed)
	}
	if v, ok := prevSpy.lastVisibleFor(prevID); !ok || !v {
		t.Fatalf("切回 sess-1 后激活预览标签应恢复 SetVisible(true)")
	}
}

func TestControllerAdoptDraftPreservesIDsAndMigratesPopout(t *testing.T) {
	var adoptedOld, adoptedNew string
	a := &state.App{
		DataDir: t.TempDir(),
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelSessions: map[string]prefs.SavedPanelState{
				"": {Open: true, Width: 390},
			},
		}),
	}
	h := &Host{
		OnPopoutSessionAdopted: func(oldSID, newSID string) {
			adoptedOld, adoptedNew = oldSID, newSID
		},
	}
	ctrl := NewController(a, h)
	saveCalls := attachPrefsSaveCounter(t, a)

	customKind := statewf.PanelTabKind("custom-leaf")
	customSpy := newSpyLeaf()
	ctrl.RegisterLeaf(customKind, customSpy)

	dockedRef, ok := ctrl.Open(OpenRequest{Kind: customKind, OpenPanel: true})
	if !ok {
		t.Fatal("打开草稿停靠标签失败")
	}
	popSourceRef, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelTerminal, Multiple: true, OpenPanel: true})
	if !ok {
		t.Fatal("打开草稿待弹出标签失败")
	}
	popRef, ok := ctrl.Detach(popSourceRef.ID, "pop-draft-1")
	if !ok {
		t.Fatal("弹出草稿标签失败")
	}

	saveBefore := saveCalls()
	ctrl.AdoptDraft("sess-formal")

	if ctrl.CurrentScope().SessionID != "sess-formal" {
		t.Fatalf("AdoptDraft 后 activeScope 应切为 sess-formal，got=%+v", ctrl.CurrentScope())
	}
	if adoptedOld != "" || adoptedNew != "sess-formal" {
		t.Fatalf("应触发 OnPopoutSessionAdopted(\"\", \"sess-formal\")，got=(%q,%q)", adoptedOld, adoptedNew)
	}
	if customSpy.disposeCount(dockedRef.ID) != 0 {
		t.Fatalf("草稿转正不得 Dispose 活标签，disposed=%v", customSpy.disposed)
	}
	snap := ctrl.LayoutSnapshot("sess-formal")
	if len(snap.Tabs) != 1 || snap.Tabs[0].ID != dockedRef.ID || snap.Tabs[0].Key != dockedRef.Key || snap.Tabs[0].Owner.SessionID != "sess-formal" {
		t.Fatalf("停靠标签应原地保留 ID/Key 并过户 Owner：got=%+v wantID=%d", snap.Tabs, dockedRef.ID)
	}
	if len(snap.Detached) != 1 || snap.Detached[0].ID != popRef.ID || snap.Detached[0].Owner.SessionID != "sess-formal" {
		t.Fatalf("弹出草稿标签应同步过户到 sess-formal：got=%+v", snap.Detached)
	}
	if _, stillDraft := a.Prefs.PanelSessions()[""]; stillDraft {
		t.Fatal("AdoptDraft 后应删除 prefs.PanelSessions[\"\"] 槽位")
	}
	if _, savedFormal := a.Prefs.PanelSessions()["sess-formal"]; !savedFormal {
		t.Fatal("AdoptDraft 后应落盘 prefs.PanelSessions[\"sess-formal\"]")
	}
	if got := saveCalls() - saveBefore; got != 1 {
		t.Fatalf("AdoptDraft 应仅落盘 1 次，got=%d", got)
	}
}

func TestControllerOpenSelectCloseGuardsAndMultiInstance(t *testing.T) {
	guardActive := false
	guardTabID := 0
	var closedPopoutID int

	dataDir := t.TempDir()
	termDir := t.TempDir()
	uiQueue := make(chan func(), 64)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  dataDir,
		Dispatch: func(fn func()) { uiQueue <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{DataDir: dataDir, RT: rt, CurrentID: "sess-ops"}
	termHost := &panelterminal.Host{
		Deps: panelterminal.Deps{
			NewTerminal: func(opts mygoterm.Options) (*mygoterm.Terminal, error) {
				opts.Command = []string{"/bin/sh", "-c", "printf '\\033]0;node — ~/repo\\007'; exec sleep 30"}
				opts.Dir = termDir
				opts.ShellIntegration = false
				return mygoterm.New(opts)
			},
		},
	}
	h := &Host{
		Terminal: termHost,
		PluginSlotsHost: PluginSlotsHost{
			HasPluginPanelKind: func(kind string) bool { return kind == "ext:demo:notes" },
			PluginPanelSpecs: func(locales.Messages) []stateplugins.PluginPanelSpec {
				return []stateplugins.PluginPanelSpec{{Kind: "ext:demo:notes", Title: "Notes", Multiple: false}}
			},
			InterceptClosePanelTab: func(tabID int, _ string, _ func()) bool {
				if !guardActive {
					return false
				}
				guardTabID = tabID
				return true
			},
		},
		ClosePopoutWindowByTabID: func(tabID int, _ bool) { closedPopoutID = tabID },
	}
	ctrl := NewController(a, h)
	filesSpy := newSpyLeaf()
	termSpy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelFiles, filesSpy)
	ctrl.RegisterLeaf(statewf.PanelTerminal, termSpy)

	// 1. 打开开始页后再打开单实例文件面板：原地替换开始页；重复打开单实例复用同 ID。
	startRef, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelStart, OpenPanel: true})
	filesRef, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if !ok || filesRef.ID == startRef.ID {
		t.Fatalf("打开单实例 files 应分配新 ID 替换开始页：start=%+v files=%+v", startRef, filesRef)
	}
	if snap := ctrl.LayoutSnapshot("sess-ops"); len(snap.Tabs) != 1 || snap.Tabs[0].ID != filesRef.ID {
		t.Fatalf("打开具体面板应原地替换唯一开始页，got=%+v", snap.Tabs)
	}
	// 再开一个开始页并切回已存在的单实例 files，应自动丢弃激活开始页并复用 filesRef。
	_, _ = ctrl.Open(OpenRequest{Kind: statewf.PanelStart, OpenPanel: true})
	filesAgain, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if !ok || filesAgain.ID != filesRef.ID {
		t.Fatalf("单实例 files 应复用原 ID=%d，got=%+v", filesRef.ID, filesAgain)
	}
	if snap := ctrl.LayoutSnapshot("sess-ops"); len(snap.Tabs) != 1 {
		t.Fatalf("复用单实例时应丢弃当前激活开始页，tabs=%+v", snap.Tabs)
	}

	// 2. 多实例终端分配唯一递增 Key（terminal:1, terminal:2），Select 严格切换显隐。
	t1, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelTerminal, OpenPanel: true})
	t2, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelTerminal, OpenPanel: true})
	if t1.Key != "terminal:1" || t2.Key != "terminal:2" || t1.ID == t2.ID {
		t.Fatalf("多实例终端应分配唯一 Key 与 ID：t1=%+v t2=%+v", t1, t2)
	}
	if !ctrl.Select(filesRef.ID) {
		t.Fatal("Select(filesRef.ID) 应返回 true")
	}
	if v, _ := termSpy.lastVisibleFor(t2.ID); v {
		t.Fatal("Select 切走后旧终端标签应收到 SetVisible(false)")
	}
	if v, _ := filesSpy.lastVisibleFor(filesRef.ID); !v {
		t.Fatal("Select 切入后 files 标签应收到 SetVisible(true)")
	}

	// 3. Close(force=false) 拦截运行中终端与插件关闭守卫；Close(force=true) 强制释放。
	panelterminal.StartTab(a, termHost, t1, termDir)
	termLeaf := panelterminal.NewLeaf(a, termHost)
	t.Cleanup(func() { termLeaf.Dispose(t1.ID) })
	deadline := time.After(5 * time.Second)
	for !panelterminal.NeedsCloseConfirm(a, termHost, t1.ID) {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatalf("等待终端 t1 PTY 上报前台进程标题超时，title=%q", panelterminal.TabTooltip(termHost, t1.ID))
		}
	}
	if ctrl.Close(t1.ID, false) {
		t.Fatal("运行中终端 force=false 时应被拦截返回 false")
	}
	if a.MainWindow().Confirms.PeekTerminalClose() == nil || a.MainWindow().Confirms.PeekTerminalClose().TabID != t1.ID {
		t.Fatalf("应写入 MainWindow.Confirms.PeekTerminalClose()(TabID=%d)，got=%+v", t1.ID, a.MainWindow().Confirms.PeekTerminalClose())
	}
	if !ctrl.Close(t1.ID, true) || termSpy.disposeCount(t1.ID) != 1 {
		t.Fatalf("force=true 应关闭并 Dispose 终端 t1：disposed=%v", termSpy.disposed)
	}
	termLeaf.Dispose(t1.ID)

	plugRef, ok := ctrl.Open(OpenRequest{Kind: "ext:demo:notes", OpenPanel: true})
	if !ok {
		t.Fatal("打开插件标签失败")
	}
	guardActive = true
	if ctrl.Close(plugRef.ID, false) || guardTabID != plugRef.ID {
		t.Fatalf("插件关闭守卫生效时 Close(force=false) 应拦截：guardTabID=%d", guardTabID)
	}
	if !ctrl.Close(plugRef.ID, true) {
		t.Fatal("Close(force=true) 应绕过守卫强制关闭插件标签")
	}

	// 4. 关闭已弹出标签应清理资源并调用 ClosePopoutWindowByTabID(id, false)。
	popRef, ok := ctrl.Detach(t2.ID, "pop-term")
	if !ok {
		t.Fatal("弹出 t2 失败")
	}
	if !ctrl.Close(popRef.ID, true) || closedPopoutID != popRef.ID || ctrl.HasPopoutTab(popRef.ID) {
		t.Fatalf("关闭弹出标签应回调 ClosePopoutWindowByTabID 并注销登记：closed=%d still=%v", closedPopoutID, ctrl.HasPopoutTab(popRef.ID))
	}
}

func TestControllerDetachDockMountSeqAndCrossScopeDraftPause(t *testing.T) {
	type mountEvent struct {
		tabID    int
		windowID string
		popout   bool
		seq      uint64
	}
	var mountEvents []mountEvent
	var ctrl *Controller

	a := &state.App{DataDir: t.TempDir(), CurrentID: ""}
	h := &Host{
		PluginSlotsHost: PluginSlotsHost{
			HasPluginPanelKind: func(kind string) bool { return kind == "ext:demo.plug:canvas" },
			PluginPanelSpecs: func(locales.Messages) []stateplugins.PluginPanelSpec {
				return []stateplugins.PluginPanelSpec{{Kind: "ext:demo.plug:canvas", Title: "Canvas", Multiple: false}}
			},
		},
		OnPanelTabMountSeq: func(tabID int, _, windowID string, popout bool, mountSeq uint64) {
			// Blocker 4 不变量：回调触发时内部表必须已提交完成，外部查询 TabMountSeq/TabByID/HasPopoutTab/ResolveWebViewTarget 完全一致。
			if gotSeq := ctrl.TabMountSeq(tabID); gotSeq != mountSeq {
				t.Errorf("OnPanelTabMountSeq 回调内 TabMountSeq(%d)=%d，期望 %d", tabID, gotSeq, mountSeq)
			}
			if _, ok := ctrl.TabByID(tabID); !ok {
				t.Errorf("OnPanelTabMountSeq 回调内 TabByID(%d) 应为 true", tabID)
			}
			if gotPop := ctrl.HasPopoutTab(tabID); gotPop != popout {
				t.Errorf("OnPanelTabMountSeq 回调内 HasPopoutTab(%d)=%v，期望 %v", tabID, gotPop, popout)
			}
			if gotPop, gotWin, _, _ := ctrl.ResolveWebViewTarget(tabID, nil); gotPop != popout || gotWin != windowID {
				t.Errorf("OnPanelTabMountSeq 回调内 ResolveWebViewTarget=(%v,%q)，期望 (%v,%q)", gotPop, gotWin, popout, windowID)
			}
			mountEvents = append(mountEvents, mountEvent{tabID: tabID, windowID: windowID, popout: popout, seq: mountSeq})
		},
	}
	ctrl = NewController(a, h)
	filesSpy := newSpyLeaf()
	prevSpy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelFiles, filesSpy)
	ctrl.RegisterLeaf(statewf.PanelPreview, prevSpy)

	// 1. PanelStart 严禁弹出。
	startRef, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelStart, OpenPanel: true})
	if _, ok := ctrl.Detach(startRef.ID, "pop-start"); ok {
		t.Fatal("PanelStart 不允许 Detach")
	}

	// 2. 内建叶子（PanelPreview）跨窗 Detach/Dock：保留 ID/Key、零 Dispose、且不向契约插件事件总线推送内建 MountSeq。
	draftPrev, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, Key: "preview:/demo.mp4", OpenPanel: true})
	if !ok {
		t.Fatal("打开草稿预览失败")
	}
	popRef, ok := ctrl.Detach(draftPrev.ID, "pop-win-1")
	if !ok || popRef.ID != draftPrev.ID || popRef.Key != draftPrev.Key {
		t.Fatalf("Detach 应保留原 ID/Key：want=%+v got=%+v", draftPrev, popRef)
	}
	if prevSpy.disposeCount(draftPrev.ID) != 0 {
		t.Fatal("Detach 不得 Dispose 活标签")
	}
	if ctrl.TabMountSeq(draftPrev.ID) != 0 || len(mountEvents) != 0 {
		t.Fatalf("内建面板不应递增契约 MountSeq 或推送 OnPanelTabMountSeq：seq=%d events=%+v", ctrl.TabMountSeq(draftPrev.ID), mountEvents)
	}

	// 3. 主窗切至正式会话 sess-formal，再把草稿弹出页 Dock 回草稿槽位：
	// 必须停靠进隐藏草稿槽位并调用 SetVisible(false) 暂停媒体，不打扰正式会话。
	a.CurrentID = "sess-formal"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-formal"})
	dockedDraft, ok := ctrl.Dock(popRef.ID, statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: ""})
	if !ok || dockedDraft.ID != draftPrev.ID || prevSpy.disposeCount(draftPrev.ID) != 0 {
		t.Fatalf("Dock 应原地收回且不 Dispose：got=%+v disposed=%v", dockedDraft, prevSpy.disposed)
	}
	if v, ok := prevSpy.lastVisibleFor(draftPrev.ID); !ok || v {
		t.Fatalf("草稿弹出页收回非激活草稿槽位时必须 SetVisible(false) 暂停媒体：v=%v ok=%v", v, ok)
	}
	if snapFormal := ctrl.LayoutSnapshot("sess-formal"); len(snapFormal.Tabs) != 0 {
		t.Fatalf("草稿弹出页收回不应污染当前正式会话：%+v", snapFormal.Tabs)
	}

	// 4. 契约插件面板 Open -> Detach -> Dock：MountSeq 严格单调递增且每次回调状态已提交。
	plugRef, ok := ctrl.Open(OpenRequest{Kind: "ext:demo.plug:canvas", OpenPanel: true})
	if !ok {
		t.Fatal("打开契约插件面板失败")
	}
	seq0 := ctrl.TabMountSeq(plugRef.ID)
	popPlug, ok := ctrl.Detach(plugRef.ID, "pop-canvas-1")
	if !ok || popPlug.ID != plugRef.ID || popPlug.Key != plugRef.Key {
		t.Fatalf("契约插件 Detach 应保留 ID/Key：want=%+v got=%+v", plugRef, popPlug)
	}
	seq1 := ctrl.TabMountSeq(plugRef.ID)
	dockPlug, ok := ctrl.Dock(popPlug.ID, statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-formal"})
	if !ok || dockPlug.ID != plugRef.ID || dockPlug.Key != plugRef.Key {
		t.Fatalf("契约插件 Dock 应保留 ID/Key：want=%+v got=%+v", plugRef, dockPlug)
	}
	seq2 := ctrl.TabMountSeq(plugRef.ID)
	if !(0 < seq0 && seq0 < seq1 && seq1 < seq2) || len(mountEvents) != 3 {
		t.Fatalf("契约插件 Open/Detach/Dock 应严格递增 MountSeq 并触发 3 次一致回调：seqs=(%d,%d,%d) events=%+v", seq0, seq1, seq2, mountEvents)
	}
	_ = ctrl.Close(plugRef.ID, true)

	// 5. 正式会话同类型单实例 Dock 去重：目标布局已有同种 files 标签时释放冲突旧实例并原地替换。
	f1, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	popF1, ok := ctrl.Detach(f1.ID, "pop-files")
	if !ok {
		t.Fatal("弹出 f1 失败")
	}
	f2, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if f2.ID == f1.ID {
		t.Fatal("弹出 f1 后再打开 files 应创建新实例 f2")
	}
	dockedF1, ok := ctrl.Dock(popF1.ID, statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-formal"})
	if !ok || dockedF1.ID != f1.ID {
		t.Fatalf("Dock 应保留弹出实例 f1：got=%+v", dockedF1)
	}
	if filesSpy.disposeCount(f2.ID) != 1 || filesSpy.disposeCount(f1.ID) != 0 {
		t.Fatalf("Dock 单实例冲突应释放旧停靠实例 f2 并保留 f1：disposed=%v", filesSpy.disposed)
	}
	if snap := ctrl.LayoutSnapshot("sess-formal"); len(snap.Tabs) != 1 || snap.Tabs[0].ID != f1.ID {
		t.Fatalf("Dock 去重后目标会话应仅保留 f1：%+v", snap.Tabs)
	}
}

func TestControllerDeleteSessionAndReconcileCatalogAndSnapshotIsolation(t *testing.T) {
	pluginEnabled := false
	var closedPopouts []int
	var cleanedPlugins []int
	syncGeomCalls := 0
	var mountSeqs []uint64

	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-cat",
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelSessions: map[string]prefs.SavedPanelState{
				"sess-cat": {
					Open:      true,
					Width:     480,
					ActiveKey: "ext:demo.plug:board",
					Tabs: []prefs.SavedPanelTab{
						{Kind: "ext:demo.plug:board", Key: "ext:demo.plug:board", Title: "Board"},
					},
				},
			},
		}),
	}
	h := &Host{
		PluginSlotsHost: PluginSlotsHost{
			HasPluginPanelKind: func(kind string) bool { return pluginEnabled && kind == "ext:demo.plug:board" },
			PluginPanelSpecs: func(locales.Messages) []stateplugins.PluginPanelSpec {
				if !pluginEnabled {
					return nil
				}
				return []stateplugins.PluginPanelSpec{{
					Kind:  "ext:demo.plug:board",
					Title: "Board",
					Icon:  icons.Layers,
				}}
			},
			CleanupPanelTab: func(tabID int, _ string) {
				cleanedPlugins = append(cleanedPlugins, tabID)
			},
		},
		ClosePopoutWindowByTabID: func(tabID int, _ bool) { closedPopouts = append(closedPopouts, tabID) },
		SyncStageGeometry:        func() { syncGeomCalls++ },
		OnPanelTabMountSeq: func(_ int, _, _ string, _ bool, seq uint64) {
			mountSeqs = append(mountSeqs, seq)
		},
	}
	ctrl := NewController(a, h)
	saveCalls := attachPrefsSaveCounter(t, a)
	filesSpy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelFiles, filesSpy)

	// 1. 插件未就绪时 ActivateScope：进入 DeferredTabs。
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-cat"})
	snapDeferred := ctrl.LayoutSnapshot("sess-cat")
	if snapDeferred.Open || len(snapDeferred.Tabs) != 0 || snapDeferred.DeferredCount != 1 {
		t.Fatalf("插件未就绪时应进入延迟队列：%+v", snapDeferred)
	}

	// 2. 插件上线后 ReconcileCatalog：延迟水合恢复原 Key、分配新 ID、递增 MountSeq、恢复 Open 与 ActiveKey 并触发 SyncStageGeometry。
	pluginEnabled = true
	syncBefore := syncGeomCalls
	if !ctrl.ReconcileCatalog() {
		t.Fatal("插件就绪后 ReconcileCatalog 应返回 changed=true")
	}
	snapLive := ctrl.LayoutSnapshot("sess-cat")
	if !snapLive.Open || snapLive.DeferredCount != 0 || len(snapLive.Tabs) != 1 ||
		snapLive.Tabs[0].Key != "ext:demo.plug:board" || snapLive.ActiveKey != "ext:demo.plug:board" {
		t.Fatalf("延迟水合后状态异常：%+v", snapLive)
	}
	if len(mountSeqs) == 0 || mountSeqs[len(mountSeqs)-1] == 0 || syncGeomCalls <= syncBefore {
		t.Fatalf("延迟水合应递增 MountSeq 并触发 SyncStageGeometry：seqs=%v sync=%d->%d", mountSeqs, syncBefore, syncGeomCalls)
	}

	// 3. LayoutSnapshot 不可变性：篡改返回切片绝不影响 Controller 内部布局。
	snapLive.Tabs[0].Key = "mutated-key"
	snapCheck := ctrl.LayoutSnapshot("sess-cat")
	if snapCheck.Tabs[0].Key != "ext:demo.plug:board" {
		t.Fatalf("LayoutSnapshot 应返回独立副本，内部已被篡改：%q", snapCheck.Tabs[0].Key)
	}

	// 4. 热停用插件：ReconcileCatalog 清理插件标签并触发 CleanupPanelTab。
	pluginTabID := snapCheck.Tabs[0].ID
	pluginEnabled = false
	if !ctrl.ReconcileCatalog() {
		t.Fatal("插件热停用后 ReconcileCatalog 应返回 changed=true")
	}
	if len(cleanedPlugins) != 1 || cleanedPlugins[0] != pluginTabID || ctrl.IsPanelOpen() {
		t.Fatalf("热停用应清理插件标签并收起空面板：cleaned=%v open=%v", cleanedPlugins, ctrl.IsPanelOpen())
	}

	// 5. DeleteSession：清理目标会话全部停靠 + 弹出标签、回调 ClosePopoutWindowByTabID、删除偏好并单次落盘。
	dockedFile, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	tPopSrc, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelTerminal, OpenPanel: true})
	tPop, ok := ctrl.Detach(tPopSrc.ID, "pop-del")
	if !ok {
		t.Fatal("弹出待删除会话终端失败")
	}
	SetPanelMaximized(h, true)
	saveBefore := saveCalls()

	ctrl.DeleteSession("sess-cat")
	if filesSpy.disposeCount(dockedFile.ID) != 1 {
		t.Fatalf("DeleteSession 应释放停靠文件标签，disposed=%v", filesSpy.disposed)
	}
	if len(closedPopouts) != 1 || closedPopouts[0] != tPop.ID || ctrl.HasPopoutTab(tPop.ID) {
		t.Fatalf("DeleteSession 应关闭并清理弹出窗：closed=%v still=%v", closedPopouts, ctrl.HasPopoutTab(tPop.ID))
	}
	if ctrl.IsPanelOpen() || ctrl.IsMaximized() {
		t.Fatalf("删除激活会话后应重置打开与最大化态：open=%v max=%v", ctrl.IsPanelOpen(), ctrl.IsMaximized())
	}
	if _, exists := a.Prefs.PanelSessions()["sess-cat"]; exists {
		t.Fatal("DeleteSession 后应移除 prefs.PanelSessions[sid]")
	}
	if got := saveCalls() - saveBefore; got != 1 {
		t.Fatalf("DeleteSession 应仅落盘 1 次，got=%d", got)
	}
}

func TestControllerResizerDragZeroDiskWritesSingleCommitAndReset(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-drag",
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelWidth: 420,
			PanelSessions: map[string]prefs.SavedPanelState{
				"sess-drag": {
					Open:  true,
					Width: 420,
					Tabs:  []prefs.SavedPanelTab{{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles)}},
				},
			},
		}),
	}
	h := &Host{}
	ctrl := NewController(a, h)
	ctrl.RegisterLeaf(statewf.PanelFiles, newSpyLeaf())

	saveCalls := attachPrefsSaveCounter(t, a)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-drag"})

	pal := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	pal.Reduced = true
	widthSig := ui.NewSignal(float32(420))
	activeSig := ui.NewSignal(false)
	var resizerEl ui.Element

	tt := ui.NewTesterWith(func() {
		theme.Bind(ui.NewSignal(pal))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(s.Fill))
			BuildPanelLive(h, PanelLiveLayout{
				InnerPanelW: func() float32 { return 420 }, PanelProgress: func() float32 { return 1 },
				MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 0 },
			})
		})
		resizerEl = BuildPanelResizer(h, 1100, 0, 420, kit.PanelMinWidth, 720, 1, 0, 0, 0, widthSig, activeSig)
	}, 1100, 640, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	rb := resizerEl.Bounds()
	if rb.W <= 0 || rb.H <= 0 {
		t.Fatalf("resizer 应完成布局，got=%+v", rb)
	}
	start := ui.Point{X: rb.X + rb.W/2, Y: rb.Y + rb.H/2}
	tt.MoveTo(start)
	tt.Press(start, 0)
	tt.Frame()
	if !ctrl.IsDraggingResizer() {
		t.Fatal("按下分隔条应进入拖拽态")
	}

	// 1. 连续 20 步拖拽：内存宽度实时变化，但落盘计数必须严格为 0。
	for i := 1; i <= 20; i++ {
		pt := ui.Point{X: start.X - float32(i*6), Y: start.Y}
		tt.MoveTo(pt)
		tt.Frame()
		if got := saveCalls(); got != 0 {
			t.Fatalf("第 %d 步拖拽期间严禁写盘，实际 saveCalls=%d", i, got)
		}
	}
	dragW := ctrl.LayoutSnapshot("sess-drag").Width
	if dragW <= 420 {
		t.Fatalf("拖拽拉宽后内存宽度应增大，got=%v", dragW)
	}

	// 2. 松手提交：恰好落盘 1 次，且偏好中记录最终宽度。
	tt.Release(ui.Point{X: start.X - 120, Y: start.Y})
	tt.Frame()
	if got := saveCalls(); got != 1 {
		t.Fatalf("松手提交应恰好落盘 1 次，实际 saveCalls=%d", got)
	}
	if savedW := a.Prefs.PanelSessions()["sess-drag"].Width; savedW != dragW {
		t.Fatalf("松手落盘宽度应匹配内存态：want=%v got=%v", dragW, savedW)
	}

	// 3. 双击重置：再恰好落盘 1 次，宽度归零回默认档位。
	rb2 := resizerEl.Bounds()
	mid := ui.Point{X: rb2.X + rb2.W/2, Y: rb2.Y + rb2.H/2}
	tt.MoveTo(mid)
	tt.ClickCount(mid, 2)
	tt.Frame()
	if got := saveCalls(); got != 2 {
		t.Fatalf("双击重置应再恰好落盘 1 次（总计 2 次），实际 saveCalls=%d", got)
	}
	if resetW := ctrl.LayoutSnapshot("sess-drag").Width; resetW != 0 {
		t.Fatalf("双击重置后会话自定义宽度应清零，got=%v", resetW)
	}
	if _, ok := a.Prefs.PanelSessions()["sess-drag"]; !ok || a.Prefs.PanelSessions()["sess-drag"].Width != 0 {
		t.Fatalf("双击重置后偏好宽度应同步归零：%+v", a.Prefs.PanelSessions()["sess-drag"])
	}
	assertNoReactiveIssues(t, tt)
}

func TestControllerBackgroundOpenHydratesBeforeMutatingAndPreservesSavedTabs(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-A",
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelSessions: map[string]prefs.SavedPanelState{
				"sess-A": {
					Open: true,
					Tabs: []prefs.SavedPanelTab{{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles)}},
				},
				"sess-B": {
					Open:      true,
					Width:     460,
					ActiveKey: string(statewf.PanelFiles),
					Tabs: []prefs.SavedPanelTab{
						{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles)},
						{Kind: "ext:demo.plug:board", Key: "ext:demo.plug:board", Title: "Board"},
					},
				},
			},
		}),
	}
	h := &Host{}
	ctrl := NewController(a, h)
	filesSpy := newSpyLeaf()
	planSpy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelFiles, filesSpy)
	ctrl.RegisterLeaf(statewf.PanelPlan, planSpy)

	// 1. 冷启动仅激活 sess-A，此时 sess-B 尚未水合。
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-A"})

	// 2. 后台向尚未水合的 sess-B 打开计划标签：必须先水合保留原 files 与延迟插件，且 sess-B 全部标签均保持 SetVisible(false)。
	planRef, ok := ctrl.Open(OpenRequest{
		Kind:       statewf.PanelPlan,
		Scope:      statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-B"},
		Background: true,
	})
	if !ok || !planRef.Valid() {
		t.Fatal("向后台未水合会话 Open 应成功")
	}

	snapB := ctrl.LayoutSnapshot("sess-B")
	if len(snapB.Tabs) != 2 || snapB.Tabs[0].Kind != string(statewf.PanelFiles) || snapB.Tabs[1].Kind != string(statewf.PanelPlan) {
		t.Fatalf("后台 Open 不得抹除未水合会话的历史标签：got=%+v", snapB.Tabs)
	}
	if snapB.DeferredCount != 1 {
		t.Fatalf("后台 Open 不得丢失未水合会话的延迟插件标签：deferred=%d", snapB.DeferredCount)
	}
	if v, ok := filesSpy.lastVisibleFor(snapB.Tabs[0].ID); !ok || v {
		t.Fatalf("非激活后台会话恢复的 files 标签必须保持 SetVisible(false)：v=%v ok=%v", v, ok)
	}
	if v, ok := planSpy.lastVisibleFor(planRef.ID); !ok || v {
		t.Fatalf("后台新开 plan 标签必须保持 SetVisible(false)：v=%v ok=%v", v, ok)
	}
	savedB := a.Prefs.PanelSessions()["sess-B"]
	if len(savedB.Tabs) != 3 {
		t.Fatalf("落盘结果应完整保留 files + plan + deferred ext: 共 3 项，实际=%+v", savedB.Tabs)
	}
	// Minor 3：空 RestoreBlob 落盘必须写 RestoreVersion == 0。
	for _, st := range savedB.Tabs {
		if len(st.RestoreBlob) == 0 && st.RestoreVersion != 0 {
			t.Fatalf("空 RestoreBlob 不得写入非零 RestoreVersion：%+v", st)
		}
	}
}

func TestControllerShortcutReopenExistingActiveTabPersistsAndNotifiesLayout(t *testing.T) {
	a := &state.App{DataDir: t.TempDir(), CurrentID: "sess-reopen"}
	h := &Host{}
	ctrl := NewController(a, h)
	saveCalls := attachPrefsSaveCounter(t, a)

	termSpy := newSpyLeaf()
	prevSpy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelTerminal, termSpy)
	ctrl.RegisterLeaf(statewf.PanelPreview, prevSpy)

	tRef, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelTerminal, OpenPanel: true})
	if !ok {
		t.Fatal("打开终端标签失败")
	}
	// 先模拟未就绪插件留有 DeferredOpen=true，确认 closePanel 同步清零 DeferredOpen。
	ctrl.layouts["sess-reopen"].DeferredOpen = true
	ctrl.closePanel()
	if ctrl.IsPanelOpen() || ctrl.layouts["sess-reopen"].DeferredOpen || a.Prefs.PanelSessions()["sess-reopen"].Open {
		t.Fatalf("closePanel 应收起面板并清零 DeferredOpen：open=%v defOpen=%v savedOpen=%v",
			ctrl.IsPanelOpen(), ctrl.layouts["sess-reopen"].DeferredOpen, a.Prefs.PanelSessions()["sess-reopen"].Open)
	}

	stageNavSig := a.LayoutSignals().StageNav
	panelGeomSig := a.LayoutSignals().PanelGeomRev
	geomBefore := ui.Untrack(panelGeomSig.Get)
	savesBefore := saveCalls()

	// 1. 快捷键复开当前已激活的终端标签：必须同步 StageNav 面板摘要、推进 PanelGeomRev 并落盘 Open=true。
	ctrl.togglePanelKindShortcut(statewf.PanelTerminal)
	if !ctrl.IsPanelOpen() {
		t.Fatal("快捷键复开已激活终端后 IsPanelOpen 应为 true")
	}
	if !ui.Untrack(stageNavSig.Get).PanelOpen || ui.Untrack(panelGeomSig.Get) == geomBefore {
		t.Fatal("快捷键复开已激活终端必须同步 StageNav.PanelOpen 并推进 PanelGeomRev")
	}
	if got := saveCalls(); got != savesBefore+1 || !a.Prefs.PanelSessions()["sess-reopen"].Open {
		t.Fatalf("快捷键复开已激活终端必须落盘 1 次且 Open=true：saves=%d->%d savedOpen=%v",
			savesBefore, got, a.Prefs.PanelSessions()["sess-reopen"].Open)
	}
	if v, ok := termSpy.lastVisibleFor(tRef.ID); !ok || !v {
		t.Fatal("复开后终端应收到 SetVisible(true)")
	}

	// 2. 同样验证 focusLatestPreviewTab 与 revealTab 命中原激活标签时均同步 StageNav、推进 PanelGeomRev 与落盘。
	pRef, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, Key: "preview:/a.go", OpenPanel: true})
	ctrl.closePanel()
	geomBefore = ui.Untrack(panelGeomSig.Get)
	savesBefore = saveCalls()
	if !ctrl.focusLatestPreviewTab() {
		t.Fatal("focusLatestPreviewTab 应命中已有预览标签")
	}
	if got := saveCalls(); !ctrl.IsPanelOpen() || !ui.Untrack(stageNavSig.Get).PanelOpen || ui.Untrack(panelGeomSig.Get) == geomBefore || got != savesBefore+1 {
		t.Fatalf("focusLatestPreviewTab 复开原激活预览应同步 StageNav 并落盘：open=%v saves=%d->%d",
			ctrl.IsPanelOpen(), savesBefore, got)
	}

	ctrl.closePanel()
	geomBefore = ui.Untrack(panelGeomSig.Get)
	savesBefore = saveCalls()
	ctrl.revealTab("sess-reopen", pRef.ID)
	if got := saveCalls(); !ctrl.IsPanelOpen() || !ui.Untrack(stageNavSig.Get).PanelOpen || ui.Untrack(panelGeomSig.Get) == geomBefore || got != savesBefore+1 {
		t.Fatalf("revealTab 复开原激活标签应同步 StageNav 并落盘：open=%v saves=%d->%d",
			ctrl.IsPanelOpen(), savesBefore, got)
	}

	// Minor 1：验证 RepathPreviewTabs 同步改写停靠与弹出预览标签的 PanelTabRef.Key。
	pPopSrc, _ := ctrl.Open(OpenRequest{Kind: statewf.PanelPreview, Key: "preview:/dir/sub.go", OpenPanel: true})
	pPop, _ := ctrl.Detach(pPopSrc.ID, "pop-repath")
	ctrl.repathPreviewTabKeys("/a.go", "/b.go")
	ctrl.repathPreviewTabKeys("/dir", "/renamed-dir")
	if gotRef, ok := ctrl.TabByID(pRef.ID); !ok || gotRef.Key != "preview:/b.go" {
		t.Fatalf("停靠预览标签 Key 应同步更新为 preview:/b.go，实际=%+v", gotRef)
	}
	if gotPop, ok := ctrl.TabByID(pPop.ID); !ok || gotPop.Key != "preview:/renamed-dir/sub.go" {
		t.Fatalf("弹出预览标签 Key 应同步更新为 preview:/renamed-dir/sub.go，实际=%+v", gotPop)
	}
}

func TestControllerRenderPathReconcileHasZeroOwnedWrites(t *testing.T) {
	enabled := true
	popClosed := 0
	a := &state.App{DataDir: t.TempDir(), CurrentID: "sess-render-rec"}
	h := &Host{
		PluginSlotsHost: PluginSlotsHost{
			HasPluginPanelKind: func(kind string) bool { return enabled && kind == "ext:demo.plug:live" },
			PluginPanelSpecs: func(locales.Messages) []stateplugins.PluginPanelSpec {
				if !enabled {
					return nil
				}
				return []stateplugins.PluginPanelSpec{{Kind: "ext:demo.plug:live", Title: "Live", Multiple: true}}
			},
			BuildPluginPanelBody: func(req stateplugins.PanelBodyReq) {
				ui.Box().Key("live-plug-body").Style(s.Grow(1), s.Width(s.Fill))
			},
		},
		ClosePopoutWindowByTabID: func(_ int, _ bool) {
			popClosed++
			// 模拟 Step 3B windows_panel.go 在关窗时写 PanelSignals，若在 DynamicOn 内同步触发将立刻暴露 OwnedWrites。
			a.PanelSignals().BumpFrame()
			a.PanelSignals().BumpPanelModal()
		},
	}
	ctrl := NewController(a, h)
	_, _ = ctrl.Open(OpenRequest{Kind: "ext:demo.plug:live", OpenPanel: true})
	popSrc, _ := ctrl.Open(OpenRequest{Kind: "ext:demo.plug:live", OpenPanel: true})
	_, _ = ctrl.Detach(popSrc.ID, "pop-live")

	pal := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	pal.Reduced = true
	tt := ui.NewTesterWith(func() {
		theme.Bind(ui.NewSignal(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Height(kit.MainToolbarHeight), s.Width(s.Fill), s.NoShrink(true)).Children(func() {
				BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
					PanelW: func() float32 { return 420 }, PanelProgress: func() float32 { return 1 },
					MaxProgress: func() float32 { return 0 }, LeftPad: func() float32 { return 10 },
					RightPad: func() float32 { return 10 },
				})
			})
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				BuildPanelLive(h, PanelLiveLayout{
					InnerPanelW: func() float32 { return 420 }, PanelProgress: func() float32 { return 1 },
					MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 10 },
				})
			})
		})
	}, 420, 620, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 热停用插件并递增 CatalogRev：渲染期仅延后至帧外队列执行 ReconcileCatalog，绝不触发 OwnedWrites。
	enabled = false
	a.PluginsSignals().BumpCatalog()
	tt.Frame()
	tt.Frame()
	if popClosed != 1 || ctrl.IsPanelOpen() {
		t.Fatalf("帧外延后对账应清理停用插件的停靠与弹出标签：popClosed=%d open=%v", popClosed, ctrl.IsPanelOpen())
	}
	assertNoReactiveIssues(t, tt)
}

func TestControllerCloseAddMenuClosesAllThreePopovers(t *testing.T) {
	root := t.TempDir()
	samplePath := filepath.Join(root, "notes.md")
	if err := os.WriteFile(samplePath, []byte("# Notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-close-popovers",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Sessions:  []session.Summary{{ID: "sess-close-popovers", ProjectID: "p-close", CWD: root, Title: "close-popovers"}},
	}
	a.ReplaceProjects([]project.Project{{ID: "p-close", Name: "demo", Path: root}})
	filesHost := &panelfiles.Host{}
	previewHost := &panelpreview.Host{}
	h := &Host{
		Files:          filesHost,
		Preview:        previewHost,
		PopoutPanelTab: func(int) {},
	}
	ctrl := NewController(a, h)
	a.Host.ClosePanelAddMenu = ctrl.CloseAddMenu
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-close-popovers"})

	panelpreview.OpenFilePreview(a, previewHost, samplePath)
	prevRef, ok := ctrl.ActiveTab()
	if !ok || prevRef.Kind != string(statewf.PanelPreview) {
		t.Fatalf("打开预览后应激活预览标签：ref=%+v ok=%v", prevRef, ok)
	}

	pal := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	pal.Reduced = true
	tt := ui.NewTesterWith(func() {
		theme.Bind(ui.NewSignal(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Height(kit.MainToolbarHeight), s.Width(s.Fill), s.NoShrink(true)).Children(func() {
				BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
					PanelW: func() float32 { return 520 }, PanelProgress: func() float32 { return 1 },
					MaxProgress: func() float32 { return 0 }, LeftPad: func() float32 { return 10 },
					RightPad: func() float32 { return 10 },
				})
			})
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				BuildPanelLive(h, PanelLiveLayout{
					InnerPanelW: func() float32 { return 520 }, PanelProgress: func() float32 { return 1 },
					MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 10 },
				})
			})
		})
	}, 520, 620, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	treeBtnLabel := locales.In("zh-Hans").MenuProjectFiles()
	if err := tt.Click(treeBtnLabel); err != nil {
		t.Fatalf("点击预览顶栏快捷文件树按钮 %q 失败：%v", treeBtnLabel, err)
	}
	tt.Frame()

	ctrl.startPane.CustomizeMenuOpen = true
	ctrl.startPane.PluginsMenuOpen = true
	if !ctrl.HasStartPaneMenuOpen() || !panelpreview.HasOpenTreePopover(previewHost, prevRef.ID) {
		t.Fatalf("两类浮层前置均应开启：startMenu=%v treePopover=%v",
			ctrl.HasStartPaneMenuOpen(), panelpreview.HasOpenTreePopover(previewHost, prevRef.ID))
	}

	// 叶子面板通过 app.Host.ClosePanelAddMenu 触发 CloseAddMenu，必须同步关闭两类浮层。
	panelfiles.OpenFilesPanel(a, filesHost)
	if ctrl.HasStartPaneMenuOpen() || panelpreview.HasOpenTreePopover(previewHost, prevRef.ID) {
		t.Fatalf("CloseAddMenu 应同时关闭开始页浮层与预览文件树浮层：startMenu=%v treePopover=%v",
			ctrl.HasStartPaneMenuOpen(), panelpreview.HasOpenTreePopover(previewHost, prevRef.ID))
	}
	assertNoReactiveIssues(t, tt)
}

func TestControllerOpenInitAtomicRollbackLeavesNoGhostTab(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-init-err",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
	}
	h := &Host{}
	ctrl := NewController(a, h)
	saveCalls := attachPrefsSaveCounter(t, a)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-init-err"})

	spy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelFiles, spy)

	// 1. 新建阶段 Init 返回错误：不得挂入 layout.Tabs/tabShell，不得打开面板或落盘。
	initErr := errors.New("init boom")
	ref, ok := ctrl.Open(OpenRequest{
		Kind:      statewf.PanelFiles,
		OpenPanel: true,
		Init: func(statewf.PanelTabRef, bool, bool) error {
			return initErr
		},
	})
	if ok || ref.Valid() {
		t.Fatalf("Init 失败时 Open 必须返回 false 与空 ref：ref=%+v ok=%v", ref, ok)
	}
	snap := ctrl.LayoutSnapshot("sess-init-err")
	if snap.Open || len(snap.Tabs) != 0 || len(ctrl.tabShell) != 0 {
		t.Fatalf("Init 失败不得遗留幽灵标签或打开面板：snap=%+v tabShell=%d", snap, len(ctrl.tabShell))
	}
	if got := saveCalls(); got != 0 {
		t.Fatalf("Init 失败不得触发落盘，got=%d", got)
	}

	// 2. 先成功建立一个文件标签，再尝试以失败 Init 复用该标签：应保持原布局不变且不额外落盘。
	okRef, ok := ctrl.Open(OpenRequest{
		Kind:      statewf.PanelFiles,
		OpenPanel: true,
		Init:      func(statewf.PanelTabRef, bool, bool) error { return nil },
	})
	if !ok || !okRef.Valid() {
		t.Fatal("正常 Init 打开标签失败")
	}
	savesAfterOpen := saveCalls()
	if reuseRef, reuseOK := ctrl.Open(OpenRequest{
		Kind:      statewf.PanelFiles,
		OpenPanel: true,
		Init:      func(statewf.PanelTabRef, bool, bool) error { return initErr },
	}); reuseOK || reuseRef.Valid() {
		t.Fatalf("复用阶段 Init 失败应返回 false：ref=%+v ok=%v", reuseRef, reuseOK)
	}
	if got := saveCalls(); got != savesAfterOpen {
		t.Fatalf("复用阶段 Init 失败不应触发落盘：before=%d after=%d", savesAfterOpen, got)
	}
}

func TestControllerOpenDetachedReuseForPreviewAndPlan(t *testing.T) {
	ws := t.TempDir()
	samplePath := filepath.Join(ws, "readme.md")
	if err := os.WriteFile(samplePath, []byte("# Hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var focusedPopoutIDs []int
	popoutNotified := 0
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-pop-reuse",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Sessions:  []session.Summary{{ID: "sess-pop-reuse", CWD: ws}},
	}
	a.Host.NotifyPopoutWindows = func() { popoutNotified++ }

	previewHost := &panelpreview.Host{}
	planHost := &panelplan.Host{}
	h := &Host{
		Preview: previewHost,
		Plan:    planHost,
		FocusPopoutWindowByTabID: func(tabID int) bool {
			focusedPopoutIDs = append(focusedPopoutIDs, tabID)
			return true
		},
	}
	ctrl := NewController(a, h)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-pop-reuse"})

	// 1. 打开并弹出文件预览标签，再通过 OpenFilePreview 复开应复用已弹出标签而非克隆主窗副本。
	panelpreview.OpenFilePreview(a, previewHost, samplePath)
	prevRef, ok := ctrl.ActiveTab()
	if !ok || prevRef.Kind != string(statewf.PanelPreview) {
		t.Fatalf("首次打开预览标签失败：ref=%+v ok=%v", prevRef, ok)
	}
	if _, ok := ctrl.Detach(prevRef.ID, "pop-prev-1"); !ok {
		t.Fatal("弹出预览标签失败")
	}
	popBefore := popoutNotified
	panelpreview.OpenFilePreview(a, previewHost, samplePath)
	if snap := ctrl.LayoutSnapshot("sess-pop-reuse"); len(snap.Tabs) != 0 || len(snap.Detached) != 1 || snap.Detached[0].ID != prevRef.ID {
		t.Fatalf("复开已弹出预览不应在主窗克隆重复标签：tabs=%+v detached=%+v", snap.Tabs, snap.Detached)
	}
	if len(focusedPopoutIDs) != 1 || focusedPopoutIDs[0] != prevRef.ID || popoutNotified <= popBefore {
		t.Fatalf("复开已弹出预览应聚焦并刷新弹出窗：focused=%v notified=%d->%d", focusedPopoutIDs, popBefore, popoutNotified)
	}

	// 2. 打开并弹出计划标签，再通过 OpenPlanPanel 复开应原位更新并聚焦已弹出计划窗。
	panelplan.OpenPlanPanel(a, planHost, "sess-pop-reuse", "", "初版计划", "", "# v1")
	planRef, ok := ctrl.ActiveTab()
	if !ok || planRef.Kind != string(statewf.PanelPlan) {
		t.Fatalf("首次打开计划标签失败：ref=%+v ok=%v", planRef, ok)
	}
	if _, ok := ctrl.Detach(planRef.ID, "pop-plan-1"); !ok {
		t.Fatal("弹出计划标签失败")
	}
	panelplan.OpenPlanPanel(a, planHost, "sess-pop-reuse", "", "新版计划", "", "# v2")
	if snap := ctrl.LayoutSnapshot("sess-pop-reuse"); len(snap.Tabs) != 0 || len(snap.Detached) != 2 {
		t.Fatalf("复开已弹出计划不应在主窗克隆重复标签：tabs=%+v detached=%+v", snap.Tabs, snap.Detached)
	}
	if len(focusedPopoutIDs) != 2 || focusedPopoutIDs[1] != planRef.ID {
		t.Fatalf("复开已弹出计划应聚焦弹出窗 tabID=%d，got=%v", planRef.ID, focusedPopoutIDs)
	}
	if got := panelplan.TabLabel(planHost, planRef.ID, locales.In("zh-Hans")); got != "新版计划" {
		t.Fatalf("复开已弹出计划应经 Init 原位更新标题，got=%q", got)
	}
}

type blockingFrameTermConn struct {
	once   sync.Once
	closed chan struct{}
}

func (c *blockingFrameTermConn) Read(_ []byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *blockingFrameTermConn) Write(p []byte) (int, error) {
	return len(p), nil
}

func (c *blockingFrameTermConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func TestControllerOpenTerminalRunsInitBeforeFocusAndStartsLiveTab(t *testing.T) {
	ws := t.TempDir()
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-term-init",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Sessions:  []session.Summary{{ID: "sess-term-init", CWD: ws}},
	}
	termHost := &panelterminal.Host{
		Deps: panelterminal.Deps{
			NewTerminal: func(opts mygoterm.Options) (*mygoterm.Terminal, error) {
				opts.Conn = &blockingFrameTermConn{closed: make(chan struct{})}
				opts.ShellIntegration = false
				return mygoterm.New(opts)
			},
		},
	}
	h := &Host{Terminal: termHost}
	ctrl := NewController(a, h)
	saveCalls := attachPrefsSaveCounter(t, a)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-term-init"})

	ref, ok := termHost.OpenTerminalTab("sess-term-init", true, func(ref statewf.PanelTabRef) error {
		panelterminal.StartTab(a, termHost, ref, ws)
		return nil
	})
	if !ok || !ref.Valid() {
		t.Fatalf("OpenTerminalTab 打开终端失败：ref=%+v ok=%v", ref, ok)
	}
	t.Cleanup(func() {
		ctrl.Close(ref.ID, true)
	})
	if !panelterminal.HasLiveTerminal(termHost, ref.ID) {
		t.Fatal("Init 应在 Controller.Open 聚焦前完成 PTY 启动")
	}
	if ctrl.pendingTermFocusID != ref.ID {
		t.Fatalf("终端在 Init 启动成功后应同步登记 pendingTermFocusID=%d，got=%d", ref.ID, ctrl.pendingTermFocusID)
	}
	if got := saveCalls(); got != 1 {
		t.Fatalf("单轨 OpenTerminalTab 应仅落盘 1 次，got=%d", got)
	}
}

type visibilitySpyLeaf struct {
	inner       statewf.LeafPanel
	lastVisible map[int]bool
}

func (l *visibilitySpyLeaf) Restore(ref statewf.PanelTabRef, version int, blob json.RawMessage) error {
	return l.inner.Restore(ref, version, blob)
}

func (l *visibilitySpyLeaf) Snapshot(tabID int) (statewf.PanelLeafSnapshot, bool) {
	return l.inner.Snapshot(tabID)
}

func (l *visibilitySpyLeaf) SetVisible(tabID int, visible bool) {
	if l.lastVisible == nil {
		l.lastVisible = map[int]bool{}
	}
	l.lastVisible[tabID] = visible
	l.inner.SetVisible(tabID, visible)
}

func (l *visibilitySpyLeaf) Dispose(tabID int) {
	delete(l.lastVisible, tabID)
	l.inner.Dispose(tabID)
}

func TestControllerOpenCrossSessionDetachedPlanBlockAndBackgroundDockedVisibility(t *testing.T) {
	var focusedPopouts []int
	popoutNotified := 0
	closeMenuCalls := 0

	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-plan",
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "sess-plan", Title: "plan-sess", Owner: "demo-plug"},
			{ID: "sess-other", Title: "other-sess"},
			{ID: "sess-bg", Title: "bg-sess"},
		},
	}
	a.Host.NotifyPopoutWindows = func() { popoutNotified++ }
	a.Host.ClosePanelAddMenu = func() { closeMenuCalls++ }

	planHost := &panelplan.Host{}
	previewHost := &panelpreview.Host{}
	h := &Host{
		Plan:    planHost,
		Preview: previewHost,
		FocusPopoutWindowByTabID: func(tabID int) bool {
			focusedPopouts = append(focusedPopouts, tabID)
			return true
		},
	}
	ctrl := NewController(a, h)
	planSpy := &visibilitySpyLeaf{inner: panelplan.NewLeaf(a, planHost)}
	ctrl.RegisterLeaf(statewf.PanelPlan, planSpy)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-plan"})

	// 1. 打开并弹出 sess-plan 计划标签；切至异会话与插件借用面板后复开，均须聚焦副窗、推进 TabMetaRev 且不展开主面板。
	panelplan.OpenPlanPanel(a, planHost, "sess-plan", "", "初版计划", "", "# v1")
	planRef, ok := ctrl.ActiveTab()
	if !ok || planRef.Kind != string(statewf.PanelPlan) {
		t.Fatalf("打开 sess-plan 计划标签失败：ref=%+v ok=%v", planRef, ok)
	}
	if _, ok := ctrl.Detach(planRef.ID, "pop-plan-cross"); !ok {
		t.Fatal("弹出 sess-plan 计划标签失败")
	}

	a.CurrentID = "sess-other"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-other"})
	metaBefore := a.PanelSignals().TabMetaRev.Peek()
	panelplan.OpenPlanPanel(a, planHost, "sess-plan", "", "跨会话更新计划", "", "# v2")
	if len(focusedPopouts) != 1 || focusedPopouts[0] != planRef.ID {
		t.Fatalf("异会话复开已弹出计划应聚焦副窗 %d，got=%v", planRef.ID, focusedPopouts)
	}
	if a.PanelSignals().TabMetaRev.Peek() <= metaBefore {
		t.Fatal("异会话复开已弹出计划应推进 TabMetaRev 以刷新副窗标题栏")
	}
	if ctrl.IsPanelOpen() {
		t.Fatal("异会话复开已弹出计划不得展开当前主面板")
	}

	pluginScope := state.PanelScopeKey("demo-plug", "room-1")
	a.SetPanelScope(&state.PanelScope{
		Key:      pluginScope,
		Owner:    "demo-plug",
		Sessions: []state.PanelScopeSession{{ID: "sess-plan", Label: "plan-sess"}},
	})
	if !ctrl.panelScopeHasSession("sess-plan") {
		t.Fatal("测试前置：插件借用面板作用域应归属 sess-plan")
	}
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: pluginScope})
	metaBefore = a.PanelSignals().TabMetaRev.Peek()
	panelplan.OpenPlanPanel(a, planHost, "sess-plan", "", "插件页复开计划", "", "# v3")
	if len(focusedPopouts) != 2 || focusedPopouts[1] != planRef.ID {
		t.Fatalf("插件页借用面板复开已弹出计划应聚焦副窗 %d，got=%v", planRef.ID, focusedPopouts)
	}
	if a.PanelSignals().TabMetaRev.Peek() <= metaBefore {
		t.Fatal("插件页借用面板复开已弹出计划应推进 TabMetaRev")
	}
	if ctrl.IsPanelOpen() || len(ctrl.LayoutSnapshot(pluginScope).Tabs) != 0 {
		t.Fatalf("插件页借用面板复开已弹出计划不得在借用面板内克隆标签：open=%v tabs=%+v",
			ctrl.IsPanelOpen(), ctrl.LayoutSnapshot(pluginScope).Tabs)
	}

	// 2. 异会话激活时复开已弹出 BlockPreview：推进 PreviewRev 与 TabMetaRev、不打扰主窗菜单且不克隆主窗副本。
	a.SetPanelScope(nil)
	a.CurrentID = "sess-plan"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-plan"})
	panelpreview.OpenBlockPreview(a, previewHost, "sess-plan", "blk-1", "旧图表", func() {})
	blkRef, ok := ctrl.ActiveTab()
	if !ok || blkRef.Kind != string(statewf.PanelPreview) {
		t.Fatalf("打开 BlockPreview 失败：ref=%+v ok=%v", blkRef, ok)
	}
	if _, ok := ctrl.Detach(blkRef.ID, "pop-blk-cross"); !ok {
		t.Fatal("弹出 BlockPreview 失败")
	}

	a.CurrentID = "sess-other"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-other"})
	closeBefore := closeMenuCalls
	previewBefore := a.PanelSignals().PreviewRev.Peek()
	metaBefore = a.PanelSignals().TabMetaRev.Peek()
	popBefore := popoutNotified
	panelpreview.OpenBlockPreview(a, previewHost, "sess-plan", "blk-1", "新图表", func() {})
	if a.PanelSignals().PreviewRev.Peek() <= previewBefore {
		t.Fatal("异会话复开已弹出 BlockPreview 应推进 PreviewRev 以触发副窗重绘")
	}
	if a.PanelSignals().TabMetaRev.Peek() <= metaBefore {
		t.Fatal("异会话复开已弹出 BlockPreview 应推进 TabMetaRev 以刷新副窗标题栏")
	}
	if popoutNotified <= popBefore || closeMenuCalls != closeBefore {
		t.Fatalf("异会话复开已弹出 BlockPreview 应通知副窗且不误关主窗菜单：popout=%d->%d closeMenu=%d->%d",
			popBefore, popoutNotified, closeBefore, closeMenuCalls)
	}
	if len(ctrl.LayoutSnapshot("sess-other").Tabs) != 0 || len(ctrl.LayoutSnapshot("sess-plan").Tabs) != 0 {
		t.Fatal("异会话复开已弹出 BlockPreview 不得在主窗克隆标签")
	}

	// 3. 后台会话复用已存在的停靠 PanelPlan 标签：SetVisible 必须同步为 false，不残留 Visible=true。
	a.CurrentID = "sess-bg"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-bg"})
	panelplan.OpenPlanPanel(a, planHost, "sess-bg", "", "后台初版计划", "", "# bg1")
	bgPlanRef, ok := ctrl.ActiveTab()
	if !ok || !planSpy.lastVisible[bgPlanRef.ID] {
		t.Fatalf("前台打开 sess-bg 计划标签后应可见：ref=%+v vis=%v", bgPlanRef, planSpy.lastVisible[bgPlanRef.ID])
	}

	a.CurrentID = "sess-other"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-other"})
	panelplan.OpenPlanPanel(a, planHost, "sess-bg", "", "后台刷新计划", "", "# bg2")
	if planSpy.lastVisible[bgPlanRef.ID] {
		t.Fatal("后台会话复用已存在停靠计划标签后 Visible 必须保持 false")
	}
	if got := panelplan.TabLabel(planHost, bgPlanRef.ID, locales.In("zh-Hans")); got != "后台刷新计划" {
		t.Fatalf("后台复用停靠计划标签应原位更新标题，got=%q", got)
	}
}
