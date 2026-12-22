// widgets_render_test.go 使用真实 MyGo 无头渲染（ui.NewTester）验证声明式大表面与 7 类原生控件的渲染、零 RPC 本地交互与结构化动作派发。
package pluginsurface

import (
	"encoding/json"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/tokens/theme"
)

func buildRichPageSurface(rev uint64) Surface {
	return Surface{
		Owner: "com.acme.workbench", OwnerName: "工作台插件", Generation: "g1",
		SurfaceID: "ext:com.acme.workbench:main", SlotID: "main", Revision: rev,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotPage,
			ID:            "main",
			Title:         "原生工作台",
			Subtitle:      "零 HTML 声明式大页面验证",
			Nodes: []uischema.Node{
				{Kind: uischema.NodeHeading, Text: "关键指标", Level: 2, Icon: "layers"},
				{
					Kind: uischema.NodeRow, Gap: 10,
					Children: []uischema.Node{
						{Kind: uischema.NodeStat, Stat: &uischema.StatSpec{Label: "文件数", Value: "2", Delta: "+2", Tone: uischema.ToneInfo, Mono: true}},
						{Kind: uischema.NodeStat, Stat: &uischema.StatSpec{Label: "状态", Value: "就绪", Tone: uischema.ToneSuccess}},
					},
				},
				{Kind: uischema.NodeInput, ID: "q_input", Label: "过滤条目", Placeholder: "按名称过滤...", BindState: "q"},
				{
					Kind: uischema.NodeTabs,
					Tabs: &uischema.TabsSpec{
						ID:     "wb_tabs",
						Active: "items",
						Items: []uischema.TabSpec{
							{
								ID:    "items",
								Label: "清单",
								Children: []uischema.Node{
									{
										Kind: uischema.NodeTable,
										Table: &uischema.TableSpec{
											FilterBy:  "q",
											EmptyText: "没有匹配条目",
											Columns: []uischema.TableColumn{
												{ID: "name", Title: "名称", Sortable: true},
												{ID: "state", Title: "状态", Align: "center", Width: 90, Mono: true},
											},
											Rows: []uischema.TableRow{
												{ID: "r1", Cells: []string{"alpha.go", "ok"}, Tone: uischema.ToneSuccess, ActionID: "open_alpha"},
												{ID: "r2", Cells: []string{"beta.ts", "warn"}, Tone: uischema.ToneWarning, ActionID: "open_beta"},
											},
										},
									},
								},
							},
							{
								ID:    "review",
								Label: "评审",
								Children: []uischema.Node{
									{
										Kind: uischema.NodeCodeView,
										CodeView: &uischema.CodeViewSpec{
											Title:    "hello.go",
											Language: "go",
											Code:     "package main\nfunc hello() string { return \"ok\" }\n",
										},
									},
									{
										Kind: uischema.NodeDiffView,
										DiffView: &uischema.DiffViewSpec{
											Mode:         "unified",
											LineActionID: "submit_note",
											Files: []uischema.DiffFileSpec{{
												Path:     "pkg/app.go",
												Status:   "modified",
												Language: "go",
												Patch:    "@@ -1,2 +1,2 @@\n-oldLine()\n+newLine()\n",
												Annotations: []uischema.DiffAnnotationSpec{
													{Side: "new", Line: 1, Text: "既有批注"},
												},
											}},
										},
									},
									{
										Kind: uischema.NodeRichInput,
										RichInput: &uischema.RichInputSpec{
											ID:             "prompt_box",
											Label:          "补充指令",
											Placeholder:    "输入要发送的内容...",
											SendLabel:      "发送指令",
											StopLabel:      "停止",
											SubmitActionID: "send_cmd",
											StopActionID:   "stop_cmd",
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestDeclarativeLargeSurfaceWidgetsZeroRPCLocalAndStructuredActions(t *testing.T) {
	var actions []uischema.ActionEvent
	st := NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		actions = append(actions, ev)
		return nil
	})
	surf := buildRichPageSurface(1)
	if err := surf.Document.Validate(); err != nil {
		t.Fatalf("buildRichPageSurface invalid doc: %v", err)
	}
	st.SetSurfaces([]Surface{surf})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				st.BuildDeclarativeSurface(surf.Owner, surf.SlotID, surf.SurfaceID, uischema.SlotPage, "", func() {
					ui.Text("loading-fallback")
				})
			})
		})
	}, 960, 780)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 1. 验证首屏渲染完整，无 fallback，且表格展示两行数据。
	if tt.HasText("loading-fallback") {
		t.Fatal("expected declarative surface rendered instead of fallback")
	}
	for _, want := range []string{"原生工作台", "关键指标", "文件数", "alpha.go", "beta.ts"} {
		if !tt.HasText(want) {
			t.Fatalf("expected text %q on initial page, got texts=%v", want, tt.Texts())
		}
	}

	// 2. 本地零 RPC 搜索过滤：往 bindState="q" 输入框写入 "beta"，表格应实时仅保留 beta.ts，且 RPC 数为 0。
	if err := tt.Click("过滤条目"); err != nil {
		t.Fatalf("focus filter input failed: %v", err)
	}
	tt.Type("beta")
	tt.Frame()
	if tt.HasText("alpha.go") || !tt.HasText("beta.ts") {
		t.Fatalf("expected local table filter to keep only beta.ts, texts=%v", tt.Texts())
	}
	if len(actions) != 0 {
		t.Fatalf("local table filtering must trigger 0 RPCs, got %d", len(actions))
	}

	// 3. 点击过滤后的表格行：应触发对应 ActionID 并携带表单快照。
	if err := tt.Click("beta.ts"); err != nil {
		t.Fatalf("click table row beta.ts failed: %v", err)
	}
	if len(actions) != 1 || actions[0].ActionID != "open_beta" {
		t.Fatalf("expected table row action open_beta, got %+v", actions)
	}

	// 4. 本地零 RPC 切换页签至「评审」：0 新增 RPC，显示 code_view、diff_view 与 rich_input。
	if err := tt.Click("评审"); err != nil {
		t.Fatalf("click review tab failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(actions) != 1 {
		t.Fatalf("local tab switch must trigger 0 additional RPCs, got %d", len(actions))
	}
	for _, want := range []string{"hello.go", "1 files", "app.go", "发送指令"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in review tab, got texts=%v", want, tt.Texts())
		}
	}

	// 5. 本地零 RPC 切换 Diff 分栏模式与文件折叠：0 新增 RPC。
	if err := tt.Click("Split"); err != nil {
		t.Fatalf("click split mode failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("pkg/app.go"); err != nil {
		t.Fatalf("click collapse file failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("pkg/app.go"); err != nil {
		t.Fatalf("click expand file failed: %v", err)
	}
	tt.Frame()
	if len(actions) != 1 {
		t.Fatalf("diff split/collapse toggles must trigger 0 RPCs, got %d", len(actions))
	}

	// 6. Diff 行级批注提交：打开本地批注框、键入并点击提交按钮，仅提交时触发 1 次结构化 RPC。
	if err := tt.Click("Annotate"); err != nil {
		t.Fatalf("click diff note button failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Enter line comment…"); err != nil {
		t.Fatalf("focus diff note input failed: %v", err)
	}
	tt.Type("请补充边界检查")
	tt.Frame()
	if len(actions) != 1 {
		t.Fatalf("typing diff comment draft must trigger 0 RPCs, got %d", len(actions))
	}
	if err := tt.Click("Submit comment"); err != nil {
		t.Fatalf("submit diff comment failed: %v", err)
	}
	tt.Frame()
	if len(actions) != 2 || actions[1].ActionID != "submit_note" {
		t.Fatalf("expected submit_note action, got %+v", actions)
	}
	var gotFile, gotSide, gotLine, gotComment string
	_ = json.Unmarshal(actions[1].Values[uischema.DiffFieldFile], &gotFile)
	_ = json.Unmarshal(actions[1].Values[uischema.DiffFieldSide], &gotSide)
	_ = json.Unmarshal(actions[1].Values[uischema.DiffFieldLine], &gotLine)
	_ = json.Unmarshal(actions[1].Values[uischema.DiffFieldComment], &gotComment)
	if gotFile != "pkg/app.go" || gotSide != "new" || gotLine != "1" || gotComment != "请补充边界检查" {
		t.Fatalf("unexpected diff comment payload: file=%q side=%q line=%q comment=%q", gotFile, gotSide, gotLine, gotComment)
	}

	// 7. RichInput 本地键入（0 RPC）并在点击发送按钮时派发 1 次结构化 RPC。
	if err := tt.Click("补充指令"); err != nil {
		t.Fatalf("focus rich input failed: %v", err)
	}
	tt.Type("复核全部变更")
	tt.Frame()
	if len(actions) != 2 {
		t.Fatalf("typing into rich_input must trigger 0 RPCs, got %d", len(actions))
	}
	if err := tt.Click("发送指令"); err != nil {
		t.Fatalf("click send button failed: %v", err)
	}
	tt.Frame()
	if len(actions) != 3 || actions[2].ActionID != "send_cmd" {
		t.Fatalf("expected send_cmd action, got %+v", actions)
	}
	var gotPrompt string
	_ = json.Unmarshal(actions[2].Values[uischema.RichInputFieldText], &gotPrompt)
	if !strings.Contains(gotPrompt, "复核全部变更") {
		t.Fatalf("unexpected rich_input text payload: %q", gotPrompt)
	}

	// 8. MyGo 响应式卫生强门禁：零 Untracked 读取与零 StaticEffects。
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads in widgets render: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects in widgets render: %v", se)
	}
}
