// splitview_draft_delete_test.go 验证侧栏删除非焦点分屏不会重新保存已删草稿，归档仍保留两侧内容。
package splitview

import (
	"testing"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

func TestSidebarDeleteAndArchiveKeepOnlyExpectedSplitDrafts(t *testing.T) {
	for _, removedSide := range []string{pane.PrimaryID, pane.SecondaryID} {
		for _, action := range []string{"delete", "archive"} {
			t.Run(removedSide+"/"+action, func(t *testing.T) {
				h := newSplitTestHarness(t)
				h.app.Overlays.LastWinW = 1200
				if !h.plugin.OpenSplit("s2") {
					t.Fatal("未能打开分屏")
				}
				if removedSide == pane.SecondaryID {
					h.plugin.FocusPane(pane.PrimaryID)
				}
				removed := h.app.Pane(removedSide)
				removedID := removed.SessionID
				survivorID := h.app.CurrentID
				survivor := h.app.ActivePane()
				removed.Composer.Input = "被移除分屏的未保存输入"
				removed.Composer.Attachments = []state.PendingAttachment{{Id: "att-removed", MediaPath: "removed.png"}}
				removed.Composer.Quotes = []state.DraftQuote{{Id: "q-removed", Text: "被移除分屏引用"}}
				survivor.Composer.Input = "存活分屏的未保存输入"
				survivor.Composer.Attachments = []state.PendingAttachment{{Id: "att-survivor", MediaPath: "survivor.png"}}
				survivor.Composer.Quotes = []state.DraftQuote{{Id: "q-survivor", Text: "存活分屏引用"}}
				h.app.SaveSessionDraft(removedID, state.SessionDraft{Text: "被移除分屏的旧快照"})

				if action == "delete" {
					sidebarsess.DeleteSession(h.app, nil, removedID)
				} else {
					sidebarsess.SetSessionArchived(h.app, nil, removedID, true)
				}
				if h.plugin.IsStageActive() || h.app.Composer.Panes.IsSplit() || h.app.CurrentID != survivorID {
					t.Fatalf("移除非焦点分屏应收拢到存活会话，active=%v split=%v current=%q", h.plugin.IsStageActive(), h.app.Composer.Panes.IsSplit(), h.app.CurrentID)
				}
				draft := h.app.SavedSessionDraft(removedID)
				if action == "delete" {
					if draft.HasContent() {
						t.Errorf("侧栏删除后分屏快照重新保存了已删会话草稿，实际=%+v", draft)
					}
				} else if draft.Text != "被移除分屏的未保存输入" || len(draft.Attachments) != 1 || len(draft.Quotes) != 1 {
					t.Errorf("归档应保存被移除分屏的未发送内容，实际=%+v", draft)
				}
				live := h.app.ActivePane().EnsureComposer()
				if live.Input != "存活分屏的未保存输入" || len(live.Attachments) != 1 || live.Attachments[0].Id != "att-survivor" || len(live.Quotes) != 1 || live.Quotes[0].Id != "q-survivor" {
					t.Errorf("收拢分屏丢失或混入其它会话内容，正文=%q 附件=%+v 引用=%+v", live.Input, live.Attachments, live.Quotes)
				}
			})
		}
	}
}
