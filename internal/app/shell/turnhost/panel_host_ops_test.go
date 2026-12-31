// panel_host_ops_test.go 验证 turnhost 迁入的 OpenPlanPanel 与 SyncDeliveryReviewSummary 面板协调行为。
package turnhost

import (
	"encoding/json"
	"path/filepath"
	"testing"

	panelframe "plume/internal/app/panel/frame"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
)

func TestOpenPlanPanelActivatesCurrentSessionScopeBeforeOpening(t *testing.T) {
	// nil App 安全空操作。
	OpenPlanPanel(nil, nil, nil, "sess-a", "", "标题", "", "# Plan")

	a := &state.App{CurrentID: "sess-b"}
	frameHost := &panelframe.Host{}
	ctrl := panelframe.NewController(a, frameHost)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-a"})

	var openedSID string
	var scopeAtOpen string
	planHost := &panelplan.Host{
		Deps: panelplan.Deps{
			OpenPlanTab: func(sessionID string, init func(ref statewf.PanelTabRef, created, poppedOut bool) error) (statewf.PanelTabRef, bool) {
				openedSID = sessionID
				scopeAtOpen = ctrl.CurrentScope().SessionID
				ref := statewf.PanelTabRef{
					ID:    11,
					Kind:  string(statewf.PanelPlan),
					Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sessionID},
				}
				if init != nil {
					if err := init(ref, true, false); err != nil {
						return statewf.PanelTabRef{}, false
					}
				}
				return ref, false
			},
		},
	}

	// 1. 打开非当前活跃会话的计划面板时，不抢切主面板作用域。
	OpenPlanPanel(a, ctrl, planHost, "sess-other", "req-1", "其他计划", "", "# Other")
	if ctrl.CurrentScope().SessionID != "sess-a" {
		t.Fatalf("非当前会话打开计划面板不应切换主面板作用域，got=%q", ctrl.CurrentScope().SessionID)
	}
	if openedSID != "sess-other" {
		t.Fatalf("OpenPlanTab sessionID = %q, want sess-other", openedSID)
	}

	// 2. 打开当前活跃会话（含空格修剪或空 sid 回落到 CurrentID）时，须先同步主面板作用域再打开标签。
	OpenPlanPanel(a, ctrl, planHost, "  sess-b ", "req-2", "当前计划", "", "# Active")
	if scopeAtOpen != "sess-b" || ctrl.CurrentScope().SessionID != "sess-b" {
		t.Fatalf("打开当前会话计划面板前应先激活 sess-b 作用域：atOpen=%q cur=%q", scopeAtOpen, ctrl.CurrentScope().SessionID)
	}

	// 3. 空 sid 默认指向 CurrentID；若当前作用域不匹配同样先同步。
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-old"})
	OpenPlanPanel(a, ctrl, planHost, "", "req-3", "默认当前计划", "", "# Default")
	if scopeAtOpen != "sess-b" || ctrl.CurrentScope().SessionID != "sess-b" {
		t.Fatalf("空 sid 应回落到 CurrentID 并同步主面板作用域：atOpen=%q cur=%q", scopeAtOpen, ctrl.CurrentScope().SessionID)
	}

	// 4. panelCtrl 为 nil 时仍正常委托 panelplan.OpenPlanPanel。
	OpenPlanPanel(a, nil, planHost, "sess-b", "req-4", "无控打开", "", "# NilCtrl")
	if openedSID != "sess-b" {
		t.Fatalf("panelCtrl=nil 时应仍委托 OpenPlanTab，got=%q", openedSID)
	}
}

func TestSyncDeliveryReviewSummaryUpdatesReviewAndNotifiesPanel(t *testing.T) {
	ws := t.TempDir()
	a := &state.App{}
	previewHost := &panelpreview.Host{}
	leaf := panelpreview.NewLeaf(a, previewHost)

	ref := statewf.PanelTabRef{
		ID:    30,
		Kind:  string(statewf.PanelReview),
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s-rev"},
	}
	blob, err := json.Marshal(struct {
		Dir        string `json:"dir"`
		TurnKey    string `json:"turnKey"`
		SingleFile string `json:"singleFile"`
	}{
		Dir:        ws,
		TurnKey:    "s-rev:delivery-t1-999",
		SingleFile: "pkg/a.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.Restore(ref, statewf.PanelRestoreVersionV1, blob); err != nil {
		t.Fatalf("恢复 review 标签失败：%v", err)
	}

	previewBefore := a.PanelSignals().PreviewRev.Peek()
	tabMetaBefore := a.PanelSignals().TabMetaRev.Peek()
	sum := filechanges.Summary{
		Files: []filechanges.ChangedFile{
			{Path: filepath.Join(ws, "pkg/a.go"), DisplayPath: "pkg/a.go", CanUndo: true},
		},
	}
	SyncDeliveryReviewSummary(a, previewHost, "s-rev", "s-rev:delivery-t1-12", sum, false)

	if a.PanelSignals().PreviewRev.Peek() == previewBefore || a.PanelSignals().TabMetaRev.Peek() == tabMetaBefore {
		t.Fatal("SyncDeliveryReviewSummary 应触发 PreviewRev 与 TabMetaRev 信号通知")
	}
	snap, ok := leaf.Snapshot(30)
	if !ok {
		t.Fatal("未找到已水合的 review 标签快照")
	}
	var decoded struct {
		TurnKey string `json:"turnKey"`
	}
	if err := json.Unmarshal(snap.RestoreBlob, &decoded); err != nil {
		t.Fatalf("解析 review 快照失败：%v", err)
	}
	if decoded.TurnKey != "s-rev:delivery-t1-12" {
		t.Fatalf("SyncDeliveryReviewSummary 未将 TurnKey 更新为真实轮次键：got=%q", decoded.TurnKey)
	}
}
