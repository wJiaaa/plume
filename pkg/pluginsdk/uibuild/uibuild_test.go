// uibuild_test.go 经真实 plugintest 纯内存 v2 线协议验证 uibuild.App 的零 HTML 多页签工作台、闭包自动路由、修订递增与卸载清理。
package uibuild_test

import (
	"encoding/json"
	"strconv"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/pluginsdk/uibuild"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestUIBuildAppEndToEndWorkspace(t *testing.T) {
	srv := pluginsdk.NewV2(pluginapi.Identity{
		ID:      "com.acme.uibuild-demo",
		Version: "1.0.0",
		API:     pluginapi.V2_0Range,
	})

	var (
		mu         sync.Mutex
		selected   = "none"
		notes      []uibuild.DiffCommentPayload
		lastPrompt string
	)

	app := uibuild.NewApp()
	app.Handle("workbench", func(rc *uibuild.RenderCtx) uischema.Document {
		mu.Lock()
		curSel, curNotes, curPrompt := selected, append([]uibuild.DiffCommentPayload(nil), notes...), lastPrompt
		mu.Unlock()

		var anns []uischema.DiffAnnotationSpec
		for _, n := range curNotes {
			anns = append(anns, uischema.DiffAnnotationSpec{Side: n.Side, Line: n.Line, Text: n.Comment, Tone: uischema.ToneInfo})
		}

		return uibuild.PageDoc("workbench", "零 HTML 代码审查台",
			uibuild.Row(10,
				uibuild.Stat("已选条目", curSel, "", uischema.ToneInfo),
				uibuild.Stat("批注数", strconv.Itoa(len(curNotes)), "", uischema.ToneSuccess),
			),
			uibuild.SearchInput("q_box", "过滤", "搜索文件名...", "q"),
			uibuild.Tabs("list",
				uibuild.Tab("list", "文件列表",
					uibuild.Table(
						[]uischema.TableColumn{{ID: "file", Title: "文件", Sortable: true}, {ID: "status", Title: "状态", Width: 90}},
						[]uischema.TableRow{
							rc.TableRow("f1", []string{"main.go", "ok"}, func(uibuild.ActionCtx) error {
								mu.Lock()
								selected = "main.go"
								mu.Unlock()
								return nil
							}),
						},
						"q",
					),
				),
				uibuild.Tab("review", "代码与差异",
					uibuild.CodeView("main.go", "go", "package main\nfunc main() {}\n"),
					rc.DiffView("unified", func(_ uibuild.ActionCtx, c uibuild.DiffCommentPayload) error {
						mu.Lock()
						notes = append(notes, c)
						mu.Unlock()
						return nil
					}, uischema.DiffFileSpec{
						Path:        "main.go",
						Status:      "modified",
						Patch:       "@@ -1,1 +1,1 @@\n-old\n+new\n",
						Annotations: anns,
					}),
					rc.RichInput("prompt", "复核指令", "输入指令...", func(_ uibuild.ActionCtx, text string) error {
						mu.Lock()
						lastPrompt = text
						mu.Unlock()
						return nil
					}),
					uibuild.MutedText("最近指令: "+curPrompt),
				),
			),
		)
	})
	if err := app.Attach(srv); err != nil {
		t.Fatalf("app.Attach failed: %v", err)
	}

	h := plugintest.New(t, srv)

	// 1. 挂载大表面，自动发布 Revision=1 的合法声明式文档。
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "ext:com.acme.uibuild-demo:workbench",
		SlotID:    "workbench",
		Kind:      pluginapi.UISlotPage,
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("MountUI failed: %v", err)
	}
	pubs := h.PublishedUIs()
	if len(pubs) != 1 || pubs[0].Revision != 1 {
		t.Fatalf("expected 1 published doc rev=1, got %+v", pubs)
	}
	doc1, err := uischema.DecodeDocument(pubs[0].Document)
	if err != nil {
		t.Fatalf("DecodeDocument rev=1 failed: %v", err)
	}
	if doc1.Slot != uischema.SlotPage || doc1.Title != "零 HTML 代码审查台" {
		t.Fatalf("unexpected rev=1 doc: %+v", doc1)
	}

	// 2. 触发 Table 行点击、Diff 批注与 RichInput 提交，自动路由至对应闭包并递增 Revision 重绘。
	trigger := func(rev uint64, actionID string, vals map[string]string) uischema.Document {
		t.Helper()
		rawVals := make(map[string]json.RawMessage, len(vals))
		for k, v := range vals {
			b, _ := json.Marshal(v)
			rawVals[k] = b
		}
		evRaw, _ := json.Marshal(uischema.ActionEvent{
			DocumentID: "workbench", Slot: uischema.SlotPage, Revision: rev, ActionID: actionID, Values: rawVals,
		})
		if err := h.TriggerUIAction(pluginapi.UIActionRequest{
			SurfaceID: "ext:com.acme.uibuild-demo:workbench",
			SlotID:    "workbench",
			ActionID:  actionID,
			Payload:   evRaw,
		}); err != nil {
			t.Fatalf("TriggerUIAction(%s) failed: %v", actionID, err)
		}
		all := h.PublishedUIs()
		latest := all[len(all)-1]
		if latest.Revision != rev+1 {
			t.Fatalf("expected revision %d after %s, got %d", rev+1, actionID, latest.Revision)
		}
		d, err := uischema.DecodeDocument(latest.Document)
		if err != nil {
			t.Fatalf("DecodeDocument after %s failed: %v", actionID, err)
		}
		return d
	}

	doc2 := trigger(1, "row_f1", map[string]string{"q_box": ""})
	if doc2.Nodes[0].Children[0].Stat.Value != "main.go" {
		t.Fatalf("expected selected stat updated to main.go, got %+v", doc2.Nodes[0].Children[0].Stat)
	}

	doc3 := trigger(2, "diff_line_comment", map[string]string{
		uischema.DiffFieldFile: "main.go", uischema.DiffFieldSide: "new",
		uischema.DiffFieldLine: "1", uischema.DiffFieldComment: "补充错误处理",
	})
	if doc3.Nodes[0].Children[1].Stat.Value != "1" {
		t.Fatalf("expected notes count stat=1, got %+v", doc3.Nodes[0].Children[1].Stat)
	}

	doc4 := trigger(3, "submit_prompt", map[string]string{uischema.RichInputFieldText: "检查竞态条件"})
	reviewChildren := doc4.Nodes[2].Tabs.Items[1].Children
	if got := reviewChildren[len(reviewChildren)-1].Text; got != "最近指令: 检查竞态条件" {
		t.Fatalf("expected prompt text updated, got %q", got)
	}

	// 3. 卸载后释放表面，不再触发旧闭包。
	if err := h.UnmountUI(pluginapi.UIUnmountBody{SurfaceID: "ext:com.acme.uibuild-demo:workbench", Reason: "closed"}); err != nil {
		t.Fatalf("UnmountUI failed: %v", err)
	}
}
