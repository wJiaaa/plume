// leaf_test.go 验证交互网页预览叶子面板的 LeafPanel 四方法生命周期及跨窗与顶栏只读辅助函数。
package webpreview

import (
	"encoding/json"
	"testing"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestWebPreviewLeafLifecycleAndHelpers(t *testing.T) {
	a := &state.App{CurrentID: "sess-1"}
	var returned []string
	var persisted []int
	h := &Host{
		Deps: Deps{
			ReturnToChat: func(snapshotID string) { returned = append(returned, snapshotID) },
			OnPersistNeeded: func(tabID int) {
				persisted = append(persisted, tabID)
			},
		},
	}
	leaf := NewLeaf(a, h)

	// 1. 非法引用、错误面板类型与不支持版本号必须报错且不写入运行态表。
	if err := leaf.Restore(statewf.PanelTabRef{ID: 0, Kind: PanelKind}, 1, nil); err == nil {
		t.Fatal("tabID=0 应报错")
	}
	if err := leaf.Restore(statewf.PanelTabRef{ID: 1, Kind: "preview"}, 1, nil); err == nil {
		t.Fatal("文件预览 kind 应被拒绝")
	}
	if err := leaf.Restore(statewf.PanelTabRef{ID: 1, Kind: PanelKind}, 2, nil); err == nil {
		t.Fatal("不支持的版本号 2 应报错")
	}
	if h.tab(1) != nil {
		t.Fatal("失败恢复不得残留 TabState")
	}

	// 2. 正常 Restore + Snapshot 往返。
	ref := statewf.PanelTabRef{
		ID:    7,
		Kind:  PanelKind,
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-1"},
	}
	raw, _ := json.Marshal(restoreBlobV1{
		SnapshotID: "prv-abc123",
		Title:      "交互图表",
	})
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, raw); err != nil {
		t.Fatalf("Restore 失败：%v", err)
	}
	st := h.tab(7)
	if st == nil || st.ActiveSnapshotID != "prv-abc123" || st.Title != "交互图表" {
		t.Fatalf("恢复态异常：%+v", st)
	}

	snap, ok := leaf.Snapshot(7)
	if !ok || snap.Title != "交互图表" || snap.RestoreVersion != statewf.PanelRestoreVersionV1 {
		t.Fatalf("Snapshot 异常：ok=%v snap=%+v", ok, snap)
	}
	var decoded restoreBlobV1
	if err := json.Unmarshal(snap.RestoreBlob, &decoded); err != nil {
		t.Fatalf("解码 Snapshot 失败：%v", err)
	}
	if decoded.SnapshotID != "prv-abc123" || decoded.Title != "交互图表" {
		t.Fatalf("Snapshot 往返数据不符：%+v", decoded)
	}

	// 3. 顶栏元信息、跨窗交接与 OpenSnapshot 辅助。
	mZH := locales.In("zh-Hans")
	if got := TabLabel(h, ref, mZH); got != "交互图表" {
		t.Fatalf("TabLabel=%q, want 交互图表", got)
	}
	if TabIcon() != icons.LayoutGrid {
		t.Fatal("TabIcon 应为 icons.LayoutGrid")
	}
	prevSeq := st.MountSeq
	ResetPopoutState(h, 7, "popout:panel:7")
	if st.Owner.WindowID != "popout:panel:7" || st.MountSeq <= prevSeq {
		t.Fatalf("ResetPopoutState 未更新窗口与 MountSeq：%+v", st)
	}
	UpdateTabOwner(h, 7, statewf.PanelOwnerKey{WindowID: "popout:panel:7", SessionID: "sess-2"})
	if st.Owner.SessionID != "sess-2" {
		t.Fatalf("UpdateTabOwner 未生效：%+v", st.Owner)
	}
	actBefore := st.ActivateSeq
	if prev := OpenSnapshot(h, ref, "prv-next99", "新仪表盘"); prev != "prv-abc123" {
		t.Fatalf("换成另一个网页时应交回原来的那个，实际 %q", prev)
	}
	if st.ActivateSeq != actBefore+1 {
		t.Fatalf("OpenSnapshot 切换网页必须递增 ActivateSeq：before=%d after=%d", actBefore, st.ActivateSeq)
	}
	if prev := OpenSnapshot(h, ref, "prv-next99", ""); prev != "" || h.TabShowing("prv-next99") != 7 || h.TabShowing("prv-abc123") != 0 {
		t.Fatalf("重复打开同一个网页不算替换：prev=%q", prev)
	}
	if st.ActivateSeq != actBefore+2 {
		t.Fatalf("OpenSnapshot 重复打开同一网页也必须递增 ActivateSeq：before=%d after=%d", actBefore, st.ActivateSeq)
	}
	if st.ActiveSnapshotID != "prv-next99" || st.Title != "新仪表盘" || len(persisted) != 2 {
		t.Fatalf("OpenSnapshot 状态或持久化通知异常：st=%+v persisted=%v", st, persisted)
	}

	// 4. SetVisible 切换与 Dispose：关掉标签要把网页放回对话，重复释放不重复通知。
	leaf.SetVisible(7, false)
	if st.Visible {
		t.Fatal("SetVisible(false) 应记下隐藏")
	}
	leaf.SetVisible(7, true)
	leaf.Dispose(7)
	leaf.Dispose(7)
	if h.tab(7) != nil || len(returned) != 1 || returned[0] != "prv-next99" {
		t.Fatalf("Dispose 应移除运行态并把网页放回对话一次：tab=%v returned=%v", h.tab(7), returned)
	}
	if _, ok := leaf.Snapshot(7); ok {
		t.Fatal("已 Dispose 的标签 Snapshot 应返回 false")
	}
}
