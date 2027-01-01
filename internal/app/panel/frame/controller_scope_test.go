// controller_scope_test.go 覆盖弹出副窗标签随会话落盘防蒸发、同键/单实例去重与不可快照标签跳过不变量。
package frame

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
)

func TestControllerPersistScopeRetainsDetachedTabsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	previewA := filepath.Join(dir, "doc_a.md")
	previewB := filepath.Join(dir, "doc_b.md")
	for _, p := range []string{previewA, previewB} {
		if err := os.WriteFile(p, []byte("# preview\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	blobA, _ := json.Marshal(struct {
		FilePath string `json:"filePath"`
	}{FilePath: previewA})
	blobB, _ := json.Marshal(struct {
		FilePath string `json:"filePath"`
	}{FilePath: previewB})

	a1 := &state.App{DataDir: dir, CurrentID: "sess-mix", Prefs: prefs.NewStore(prefs.Preferences{})}
	ctrl1 := NewController(a1, &Host{})
	filesSpy1 := newSpyLeaf()
	prevSpy1 := newSpyLeaf()
	ctrl1.RegisterLeaf(statewf.PanelFiles, filesSpy1)
	ctrl1.RegisterLeaf(statewf.PanelPreview, prevSpy1)

	// 场景 1：sess-mix 同时存在停靠标签与弹出副窗标签，落盘时二者一并收编。
	filesRef, ok := ctrl1.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if !ok {
		t.Fatal("打开停靠 files 标签失败")
	}
	prevRefA, ok := ctrl1.Open(OpenRequest{
		Kind:           statewf.PanelPreview,
		Key:            "preview:" + previewA,
		Multiple:       true,
		OpenPanel:      true,
		RestoreVersion: statewf.PanelRestoreVersionV1,
		InitialBlob:    blobA,
	})
	if !ok {
		t.Fatal("打开 previewA 标签失败")
	}
	prevSpy1.snapTitle[prevRefA.ID] = "doc_a.md"
	if _, ok := ctrl1.Detach(prevRefA.ID, "pop-mix-1"); !ok {
		t.Fatal("弹出 previewA 失败")
	}
	ctrl1.PersistScope("sess-mix")

	savedMix, ok := a1.Prefs.PanelSessions()["sess-mix"]
	if !ok || !savedMix.Open || len(savedMix.Tabs) != 2 {
		t.Fatalf("sess-mix 落盘应保留停靠与弹出全部 2 个标签：ok=%v saved=%+v", ok, savedMix)
	}
	if savedMix.Tabs[0].Key != filesRef.Key || savedMix.Tabs[1].Key != "preview:"+previewA {
		t.Fatalf("sess-mix 落盘标签顺序或键异常：%v", savedMix.Tabs)
	}

	// 场景 2：sess-pop-only 唯一标签弹出后停靠布局为空且关闭，落盘仍保留该弹出标签并置 Open=true。
	a1.CurrentID = "sess-pop-only"
	ctrl1.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-pop-only"})
	prevRefB, ok := ctrl1.Open(OpenRequest{
		Kind:           statewf.PanelPreview,
		Key:            "preview:" + previewB,
		Multiple:       true,
		OpenPanel:      true,
		RestoreVersion: statewf.PanelRestoreVersionV1,
		InitialBlob:    blobB,
	})
	if !ok {
		t.Fatal("打开 previewB 标签失败")
	}
	prevSpy1.snapTitle[prevRefB.ID] = "doc_b.md"
	if _, ok := ctrl1.Detach(prevRefB.ID, "pop-only-1"); !ok {
		t.Fatal("弹出 previewB 失败")
	}
	ctrl1.PersistScope("sess-pop-only")

	savedOnly, ok := a1.Prefs.PanelSessions()["sess-pop-only"]
	if !ok || !savedOnly.Open || len(savedOnly.Tabs) != 1 || savedOnly.ActiveKey != "preview:"+previewB {
		t.Fatalf("仅剩弹出标签的会话落盘不应蒸发：ok=%v saved=%+v", ok, savedOnly)
	}

	// 模拟应用重启：用落盘后的 Preferences 构造全新 Controller，确认两会话原弹出标签均完整恢复为停靠标签。
	restartedStore := prefs.NewStore(a1.Prefs.Snapshot())
	a2 := &state.App{DataDir: dir, CurrentID: "sess-mix", Prefs: restartedStore}
	ctrl2 := NewController(a2, &Host{})
	filesSpy2 := newSpyLeaf()
	prevSpy2 := newSpyLeaf()
	ctrl2.RegisterLeaf(statewf.PanelFiles, filesSpy2)
	ctrl2.RegisterLeaf(statewf.PanelPreview, prevSpy2)

	ctrl2.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-mix"})
	snapMix := ctrl2.LayoutSnapshot("sess-mix")
	if !snapMix.Open || len(snapMix.Tabs) != 2 || snapMix.Tabs[1].Key != "preview:"+previewA {
		t.Fatalf("重启后 sess-mix 应恢复原弹出 previewA 标签：%+v", snapMix)
	}

	ctrl2.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-pop-only"})
	snapOnly := ctrl2.LayoutSnapshot("sess-pop-only")
	if !snapOnly.Open || len(snapOnly.Tabs) != 1 || snapOnly.Tabs[0].Key != "preview:"+previewB {
		t.Fatalf("重启后 sess-pop-only 应恢复原弹出 previewB 标签：%+v", snapOnly)
	}
}

func TestControllerPersistScopeSkipsDuplicateAndNonSnapshottableDetachedTabs(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "dup.md")
	if err := os.WriteFile(docPath, []byte("# dup\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	blob, _ := json.Marshal(struct {
		FilePath string `json:"filePath"`
	}{FilePath: docPath})

	a := &state.App{DataDir: dir, CurrentID: "sess-a", Prefs: prefs.NewStore(prefs.Preferences{})}
	ctrl := NewController(a, &Host{})
	prevSpy := newSpyLeaf()
	filesSpy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelPreview, prevSpy)
	ctrl.RegisterLeaf(statewf.PanelFiles, filesSpy)

	// 1. 停靠区已有 preview:dup，弹出区同时存在同键 preview:dup、不可快照标签、以及另一会话的弹出标签。
	dockedPrev, ok := ctrl.Open(OpenRequest{
		Kind:           statewf.PanelPreview,
		Key:            "preview:" + docPath,
		Multiple:       true,
		OpenPanel:      true,
		RestoreVersion: statewf.PanelRestoreVersionV1,
		InitialBlob:    blob,
	})
	if !ok {
		t.Fatal("打开停靠 preview 失败")
	}
	filesRef, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if !ok {
		t.Fatal("打开 files 失败")
	}
	// 打开另一个不可快照的弹出标签（空操作 Init 跳过 spyLeaf.Restore，使其 Snapshot 返回 false）。
	unsnapRef, ok := ctrl.Open(OpenRequest{
		Kind:      statewf.PanelPreview,
		Key:       "preview:ephemeral-unsnap",
		Multiple:  true,
		OpenPanel: true,
		Init:      func(statewf.PanelTabRef, bool, bool) error { return nil },
	})
	if !ok {
		t.Fatal("打开不可快照标签失败")
	}
	if _, ok := ctrl.Detach(unsnapRef.ID, "pop-unsnap"); !ok {
		t.Fatal("弹出不可快照标签失败")
	}
	// 人为注入同键弹出条目与异会话弹出条目，验证 PersistScope 严格按会话隔离且同键/单实例去重。
	dupDetachedID := 9001
	prevSpy.restoredMap[dupDetachedID] = blob
	ctrl.detached[dupDetachedID] = &detachedTab{
		Ref:         statewf.PanelTabRef{ID: dupDetachedID, Kind: string(statewf.PanelPreview), Key: dockedPrev.Key, Owner: statewf.PanelOwnerKey{WindowID: "pop-dup", SessionID: "sess-a"}},
		OriginOwner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-a"},
		Title:       "dup.md",
	}
	dupFilesID := 9002
	filesSpy.restoredMap[dupFilesID] = nil
	ctrl.detached[dupFilesID] = &detachedTab{
		Ref:         statewf.PanelTabRef{ID: dupFilesID, Kind: string(statewf.PanelFiles), Key: "files:extra", Owner: statewf.PanelOwnerKey{WindowID: "pop-files", SessionID: "sess-a"}},
		OriginOwner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-a"},
	}
	otherSessID := 9003
	prevSpy.restoredMap[otherSessID] = blob
	ctrl.detached[otherSessID] = &detachedTab{
		Ref:         statewf.PanelTabRef{ID: otherSessID, Kind: string(statewf.PanelPreview), Key: "preview:other-session", Owner: statewf.PanelOwnerKey{WindowID: "pop-other", SessionID: "sess-b"}},
		OriginOwner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-b"},
	}

	ctrl.PersistScope("sess-a")
	savedA := a.Prefs.PanelSessions()["sess-a"]
	if len(savedA.Tabs) != 2 {
		t.Fatalf("同键、重复单实例、不可快照与异会话弹出标签均应过滤，want=2 got=%+v", savedA.Tabs)
	}
	if savedA.Tabs[0].Key != dockedPrev.Key || savedA.Tabs[1].Key != filesRef.Key {
		t.Fatalf("sess-a 仅应保留停靠的 preview 与 files，got=%+v", savedA.Tabs)
	}

	// 2. 仅存在不可快照弹出标签的会话不应强置 Open=true 或写入脏记录。
	a.CurrentID = "sess-unsnap-only"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-unsnap-only"})
	onlyUnsnap, ok := ctrl.Open(OpenRequest{
		Kind:      statewf.PanelPreview,
		Key:       "preview:only-unsnap",
		Multiple:  true,
		OpenPanel: true,
		Init:      func(statewf.PanelTabRef, bool, bool) error { return nil },
	})
	if !ok {
		t.Fatal("打开 sess-unsnap-only 不可快照标签失败")
	}
	if _, ok := ctrl.Detach(onlyUnsnap.ID, "pop-only-unsnap"); !ok {
		t.Fatal("弹出 onlyUnsnap 失败")
	}
	ctrl.PersistScope("sess-unsnap-only")
	if saved, exists := a.Prefs.PanelSessions()["sess-unsnap-only"]; exists && (saved.Open || len(saved.Tabs) > 0) {
		t.Fatalf("仅剩不可快照弹出标签的会话不应落盘打开态或空标签：%+v", saved)
	}
}

func TestCloseAllDisposesPendingClosingGhostTab(t *testing.T) {
	a := &state.App{CurrentID: "sess-ghost", Prefs: prefs.NewStore(prefs.Preferences{})}
	ctrl := NewController(a, &Host{})
	spy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelFiles, spy)

	ref, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true})
	if !ok {
		t.Fatal("打开停靠 files 标签失败")
	}
	cancelled := false
	ctrl.closingGhost = &panelClosingGhost{
		sessionID:   "sess-ghost",
		tab:         ref,
		cancelFlush: func() { cancelled = true },
	}
	// 从 layout 移除模拟已进入 480ms 退场幽灵期的末项标签。
	ctrl.layouts["sess-ghost"].Tabs = nil
	ctrl.layouts["sess-ghost"].Open = false

	ctrl.CloseAll()
	if !cancelled {
		t.Fatal("CloseAll 应取消退场幽灵定时器")
	}
	if ctrl.closingGhost != nil {
		t.Fatal("CloseAll 应清空 closingGhost 引用")
	}
	if len(spy.disposed) != 1 || spy.disposed[0] != ref.ID {
		t.Fatalf("CloseAll 应立即释放退场幽灵页签资源：disposed=%v want=%d", spy.disposed, ref.ID)
	}
}
