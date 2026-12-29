// leaf_test.go 验证内置浏览器原生 LeafPanel 的四方法生命周期、跨窗交接与只读元信息。
package browser

import (
	"encoding/json"
	"testing"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

func TestLeafLifecycleRestoreSnapshotVisibilityAndDispose(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{})
	host := h.host(false)
	leaf := NewLeaf(nil, host)

	ref := makePanelRef(11, "sess-1")
	if err := leaf.Restore(statewf.PanelTabRef{}, 0, nil); err == nil {
		t.Fatal("Restore 应拒绝无效 PanelTabRef")
	}
	if err := leaf.Restore(statewf.PanelTabRef{ID: 11, Kind: "terminal", Owner: ref.Owner}, 0, nil); err == nil {
		t.Fatal("Restore 应拒绝非 browser PanelKind")
	}
	if err := leaf.Restore(ref, 99, nil); err == nil {
		t.Fatal("Restore 应拒绝未知恢复版本")
	}

	blob := json.RawMessage(`{"activeWebId":"web-42","title":"Plume Docs"}`)
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, blob); err != nil {
		t.Fatalf("Restore v1 失败: %v", err)
	}

	snap, ok := leaf.Snapshot(11)
	if !ok {
		t.Fatal("Snapshot 应返回已恢复的标签快照")
	}
	if snap.Title != "Plume Docs" || snap.RestoreVersion != statewf.PanelRestoreVersionV1 {
		t.Fatalf("Snapshot 元信息不符: %+v", snap)
	}
	if got := TabLabel(host, ref, locales.In("zh-Hans")); got != "Plume Docs" {
		t.Fatalf("TabLabel 应返回恢复标题，got=%q", got)
	}
	if TabIcon() == nil {
		t.Fatal("TabIcon 不得为空")
	}

	// SetVisible 仅在显隐状态真正翻转时通知宿主。
	leaf.SetVisible(11, true)
	if len(h.visibilities) != 0 {
		t.Fatalf("重复设置相同显隐态不应重复回调，got=%v", h.visibilities)
	}
	leaf.SetVisible(11, false)
	leaf.SetVisible(11, true)
	if len(h.visibilities) != 2 || h.visibilities[0] || !h.visibilities[1] {
		t.Fatalf("SetVisible 显隐回调序列错误: %v", h.visibilities)
	}

	// 跨窗弹出应更新窗口归属并递增 MountSeq。
	seqBefore := host.tab(11).MountSeq
	ResetPopoutState(host, 11, "popout-1")
	if host.tab(11).Owner.WindowID != "popout-1" || host.tab(11).MountSeq <= seqBefore {
		t.Fatalf("ResetPopoutState 未更新窗口或递增 MountSeq: %+v", host.tab(11))
	}

	UpdateTabOwner(host, 11, statewf.PanelOwnerKey{WindowID: "main", SessionID: "sess-2"})
	if host.tab(11).Owner.SessionID != "sess-2" {
		t.Fatalf("UpdateTabOwner 未更新会话归属: %+v", host.tab(11))
	}

	// 未挂载视图前调用 OpenNewBlankTab 应置位待聚焦标记。
	OpenNewBlankTab(host, 11)
	if !host.tab(11).AutoFocusAddr || !host.tab(11).PendingNewTab {
		t.Fatalf("OpenNewBlankTab 应置位延迟聚焦与新建标记: %+v", host.tab(11))
	}

	// Dispose 幂等且彻底清理运行态。
	leaf.Dispose(11)
	leaf.Dispose(11)
	if _, ok := leaf.Snapshot(11); ok {
		t.Fatal("Dispose 后 Snapshot 应返回 false")
	}
	if got := TabLabel(host, ref, locales.In("zh-Hans")); got != locales.In("zh-Hans").BrowserPanelTitle() {
		t.Fatalf("已释放标签应回落默认面板标题，got=%q", got)
	}
}
