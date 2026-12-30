// leaf_test.go 验证原生子智能体叶子面板的 statewf.LeafPanel 四方法生命周期、
// 顶栏元信息、跨窗交接与 SetVisible 联动 AutoOpenTracker 手动关闭保护。
package subagents

import (
	"encoding/json"
	"testing"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestSubagentsLeafLifecycleAndAutoOpen(t *testing.T) {
	a := &state.App{CurrentID: "sess-1"}
	var persisted []int
	h := &Host{
		Deps: Deps{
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
	if err := leaf.Restore(statewf.PanelTabRef{ID: 1, Kind: "web-preview"}, 1, nil); err == nil {
		t.Fatal("错误 kind 应被拒绝")
	}
	if err := leaf.Restore(statewf.PanelTabRef{ID: 1, Kind: PanelKind}, 2, nil); err == nil {
		t.Fatal("不支持的版本号 2 应报错")
	}
	if h.tab(1) != nil {
		t.Fatal("失败恢复不得残留 TabState")
	}

	// 2. 正常 Restore + Snapshot 往返。
	ref := statewf.PanelTabRef{
		ID:    9,
		Kind:  PanelKind,
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-1"},
	}
	raw, _ := json.Marshal(restoreBlobV1{TaskID: "sa-101", Title: "代码定位"})
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, raw); err != nil {
		t.Fatalf("Restore 失败：%v", err)
	}
	st := h.tab(9)
	if st == nil || st.BoundTaskID != "sa-101" || st.Title != "代码定位" {
		t.Fatalf("恢复态异常：%+v", st)
	}
	snap, ok := leaf.Snapshot(9)
	if !ok || snap.Title != "代码定位" || snap.RestoreVersion != statewf.PanelRestoreVersionV1 {
		t.Fatalf("Snapshot 异常：ok=%v snap=%+v", ok, snap)
	}
	var decoded restoreBlobV1
	if err := json.Unmarshal(snap.RestoreBlob, &decoded); err != nil || decoded.TaskID != "sa-101" {
		t.Fatalf("Snapshot 往返数据不符：decoded=%+v err=%v", decoded, err)
	}

	// 3. 顶栏元信息、跨窗交接与 OpenTask 辅助。
	mZH := locales.In("zh-Hans")
	if got := TabLabel(h, ref, mZH); got != "代码定位" {
		t.Fatalf("TabLabel=%q, want 代码定位", got)
	}
	if TabIcon() != icons.Bot {
		t.Fatal("TabIcon 应为 icons.Bot")
	}
	prevSeq := st.MountSeq
	ResetPopoutState(h, 9, "popout:panel:9")
	if st.Owner.WindowID != "popout:panel:9" || st.MountSeq <= prevSeq {
		t.Fatalf("ResetPopoutState 异常：%+v", st)
	}
	UpdateTabOwner(h, 9, statewf.PanelOwnerKey{WindowID: "popout:panel:9", SessionID: "sess-2"})
	if st.Owner.SessionID != "sess-2" {
		t.Fatalf("UpdateTabOwner 未生效：%+v", st.Owner)
	}
	ref.Owner = statewf.PanelOwnerKey{WindowID: "popout:panel:9", SessionID: "sess-2"}
	OpenTask(h, ref, "sa-202", "安全审计")
	if st.BoundTaskID != "sa-202" || st.Title != "安全审计" || len(persisted) != 1 {
		t.Fatalf("OpenTask 状态异常：st=%+v persisted=%v", st, persisted)
	}

	// 4. SetVisible(false) 登记手动关闭保护，阻止同波次自动抢开，直至活跃归零后新一波才恢复自动展板。
	activeSnap := []collabdata.TaskSnapshot{{TaskRecord: delivery.TaskRecord{ID: "sa-202", State: delivery.TaskRunning}}}
	doneSnap := []collabdata.TaskSnapshot{{TaskRecord: delivery.TaskRecord{ID: "sa-202", State: delivery.TaskDone}}}
	EvaluateAutoOpen(h, "sess-2", nil)
	leaf.SetVisible(9, false)
	if open, _ := EvaluateAutoOpen(h, "sess-2", activeSnap); open {
		t.Fatal("用户手动隐藏面板后同波次不得自动抢开")
	}
	EvaluateAutoOpen(h, "sess-2", doneSnap)
	if open, tid := EvaluateAutoOpen(h, "sess-2", activeSnap); !open || tid != "sa-202" {
		t.Fatalf("活跃归零后新一波应恢复自动展板：open=%v tid=%q", open, tid)
	}

	// 5. Dispose 幂等释放。
	leaf.Dispose(9)
	if h.tab(9) != nil {
		t.Fatal("Dispose 应移除运行态")
	}
	leaf.Dispose(9)
	if _, ok := leaf.Snapshot(9); ok {
		t.Fatal("已 Dispose 的标签 Snapshot 应返回 false")
	}
}
