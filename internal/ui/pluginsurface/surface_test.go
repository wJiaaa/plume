package pluginsurface

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
)

func testPalette(dark bool) Palette {
	if dark {
		return Palette{
			Sidebar:   ui.Hex("#202020"),
			Shell:     ui.Hex("#191919"),
			Card:      ui.Hex("#212121"),
			CardHover: ui.Hex("#eeeeee").Alpha(0.075),
			Elevated:  ui.Hex("#eeeeee").Alpha(0.15),
			Input:     ui.Hex("#242424"),
			Line:      ui.Hex("#333333"),
			Ink:       ui.Hex("#eeeeee"),
			InkMuted:  ui.Hex("#a0a0a0"),
			InkFaint:  ui.Hex("#7c7c7c"),
			Accent:    ui.Hex("#339cff"),
			AccentDim: ui.Hex("#339cff").Alpha(0.14),
			Ok:        ui.Hex("#3ecf8e"),
			Warning:   ui.Hex("#fbbf24"),
			Danger:    ui.Hex("#f2555a"),
			RSM:       6,
			RBtn:      8,
			RCard:     12,
		}
	}
	return Palette{
		Sidebar:   ui.Hex("#f7f7f7"),
		Shell:     ui.Hex("#ffffff"),
		Card:      ui.Hex("#fafafa"),
		CardHover: ui.Hex("#262626").Alpha(0.05),
		Elevated:  ui.Hex("#262626").Alpha(0.10),
		Input:     ui.Hex("#ffffff"),
		Line:      ui.Hex("#e5e5e5"),
		Ink:       ui.Hex("#262626"),
		InkMuted:  ui.Hex("#666666"),
		InkFaint:  ui.Hex("#888888"),
		Accent:    ui.Hex("#339cff"),
		AccentDim: ui.Hex("#339cff").Alpha(0.10),
		Ok:        ui.Hex("#3ecf8e"),
		Warning:   ui.Hex("#d97706"),
		Danger:    ui.Hex("#c92a30"),
		RSM:       6,
		RBtn:      8,
		RCard:     12,
	}
}

func testSurfaceView(st *State) func(*ui.Context) {
	return func(c *ui.Context) {
		p := testPalette(c.Theme().Dark)
		c.Root().Background(p.Shell)
		ui.Row(c.Key("test-root")).Fill().Children(func() {
			ui.Box(c.Key("test-main")).Grow(1).FillHeight()
			st.BuildDock(c, p)
		})
	}
}

func TestPluginSurfacesFourKindsLightDarkDraftAndValidation(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			var submitted []struct {
				owner string
				gen   string
				ev    uischema.ActionEvent
			}
			dataDir := t.TempDir()
			st := NewState(func(owner, generation string, ev uischema.ActionEvent) error {
				submitted = append(submitted, struct {
					owner string
					gen   string
					ev    uischema.ActionEvent
				}{owner: owner, gen: generation, ev: ev})
				return nil
			})

			tester := ui.NewTester(testSurfaceView(st), 1240, 760)
			tester.SetDark(dark)
			tester.Frame()

			// 空快照时不应出现插件停靠区。
			if tester.HasText("插件 ·") {
				t.Fatalf("empty plugin snapshots must not render plugin dock: %q", tester.Texts())
			}

			rawScript := "<script>alert('xss')</script>"
			surfaces := []Surface{
				{
					Owner: "fixture.ui", OwnerName: "示例插件", Generation: "g1", Revision: 1,
					Document: uischema.Document{
						SchemaVersion: 1, Kind: uischema.KindCard, ID: "card_1", Title: "卡片摘要",
						Body: []uischema.Block{
							{Kind: uischema.BlockText, Text: rawScript},
							{Kind: uischema.BlockBadge, Text: "状态正常", Tone: uischema.ToneSuccess},
						},
						Actions: []uischema.Action{{ID: "ack", Label: "确认卡片", Style: uischema.StylePrimary}},
					},
				},
				{
					Owner: "fixture.ui", OwnerName: "示例插件", Generation: "g1", Revision: 2,
					Document: uischema.Document{
						SchemaVersion: 1, Kind: uischema.KindPanel, ID: "panel_1", Title: "诊断面板",
						Body: []uischema.Block{
							{Kind: uischema.BlockBadge, Text: "告警提示", Tone: uischema.ToneWarning},
							{Kind: uischema.BlockText, Text: "只读诊断文本"},
						},
					},
				},
				{
					Owner: "fixture.ui", OwnerName: "示例插件", Generation: "g1", Revision: 3,
					Document: uischema.Document{
						SchemaVersion: 1, Kind: uischema.KindForm, ID: "form_1", Title: "过滤表单",
						Fields: []uischema.Field{
							{Kind: uischema.FieldText, ID: "keyword", Label: "关键词", Required: true, Value: "plume"},
							{Kind: uischema.FieldToggle, ID: "strict", Label: "严格匹配", Value: true},
							{Kind: uischema.FieldSelect, ID: "scope", Label: "范围", Value: "all", Options: []uischema.Option{
								{ID: "all", Label: "全部"},
								{ID: "open", Label: "仅打开"},
							}},
						},
						Actions: []uischema.Action{{ID: "apply", Label: "应用过滤", Style: uischema.StylePrimary}},
					},
				},
				{
					Owner: "fixture.ui", OwnerName: "示例插件", Generation: "g1", Revision: 4,
					Document: uischema.Document{
						SchemaVersion: 1, Kind: uischema.KindSettings, ID: "settings_1", Title: "插件设置",
						Fields: []uischema.Field{
							{Kind: uischema.FieldToggle, ID: "compact", Label: "紧凑模式", Value: false},
						},
						Actions: []uischema.Action{{ID: "save", Label: "保存插件设置", Style: uischema.StylePrimary}},
					},
				},
			}

			st.SetSurfaces(surfaces)
			tester.Frame()

			// 1. 宿主来源标注、四种表面标题、原样纯文本均正常呈现。
			for _, want := range []string{"插件 · 示例插件", "卡片摘要", rawScript, "状态正常", "诊断面板", "过滤表单", "插件设置"} {
				if !tester.HasText(want) {
					t.Fatalf("missing expected surface text %q in %q", want, tester.Texts())
				}
			}

			// 2. 推进多帧、hover 与滚动，不得自动触发任何动作提交（防视图重建重复提交）。
			for range 5 {
				tester.Advance(16 * time.Millisecond)
				tester.Move(1100, 260)
				tester.Scroll(1100, 260, 0, 40)
				tester.Frame()
			}
			if len(submitted) != 0 {
				t.Fatalf("view rebuilds/scroll/hover must never trigger plugin actions, got %d", len(submitted))
			}

			// 3. 点击卡片动作：values 必须为空对象 {}，并携带绘制时的实例代际 "g1"。
			if err := tester.Click("确认卡片"); err != nil {
				t.Fatalf("click card action failed: %v", err)
			}
			if len(submitted) != 1 || submitted[0].gen != "g1" || submitted[0].ev.ActionID != "ack" || len(submitted[0].ev.Values) != 0 {
				t.Fatalf("unexpected card action submission: %+v", submitted)
			}
			// 若携带旧代际调用 SubmitActionForGeneration，必须被拒且绝不触发回调。
			if err := st.SubmitActionForGeneration("fixture.ui", "g0-stale", "card_1", "ack"); err == nil {
				t.Fatal("stale generation submission must be rejected")
			}
			if len(submitted) != 1 {
				t.Fatalf("stale generation must not invoke callback, got %d", len(submitted))
			}

			// 4. 在表单中把 toggle 切为 false（有效开关值），切换 select 到 "仅打开"，显式提交。
			if err := tester.Click("严格匹配"); err != nil {
				t.Fatalf("click toggle failed: %v", err)
			}
			if err := tester.Click("仅打开"); err != nil {
				t.Fatalf("click select option failed: %v", err)
			}
			if err := tester.Click("应用过滤"); err != nil {
				t.Fatalf("click form submit failed: %v", err)
			}
			if len(submitted) != 2 {
				t.Fatalf("expected 2 submissions, got %d", len(submitted))
			}
			ev := submitted[1].ev
			if ev.DocumentID != "form_1" || ev.Revision != 3 || ev.ActionID != "apply" {
				t.Fatalf("unexpected form action metadata: %+v", ev)
			}
			if string(ev.Values["strict"]) != "false" || string(ev.Values["scope"]) != `"open"` || string(ev.Values["keyword"]) != `"plume"` {
				t.Fatalf("unexpected form action values: %+v", ev.Values)
			}

			// 5. 必填文本置全空白后提交：必须本地拦截并显示提示，绝不触发回调。
			draft := st.drafts[draftKey("fixture.ui", "form_1")]
			*draft.textValues["keyword"] = "   \t  "
			tester.Frame()
			if err := tester.Click("应用过滤"); err != nil {
				t.Fatalf("click invalid form submit failed: %v", err)
			}
			tester.Frame()
			if len(submitted) != 2 {
				t.Fatalf("blank required text must NOT dispatch action, got %d submissions", len(submitted))
			}
			if !tester.HasText("请检查必填字段与有效选项") {
				t.Fatalf("expected validation error message on blank required text, texts=%q", tester.Texts())
			}

			// 6. 插件设置（settings）带 false 开关值显式提交：有效且绝不写入 preferences.json。
			if err := st.SubmitAction("fixture.ui", "settings_1", "save"); err != nil {
				t.Fatalf("settings submit with false toggle failed: %v", err)
			}
			if len(submitted) != 3 || string(submitted[2].ev.Values["compact"]) != "false" {
				t.Fatalf("unexpected settings submission: %+v", submitted)
			}
			if _, err := os.Stat(filepath.Join(dataDir, "preferences.json")); !os.IsNotExist(err) {
				t.Fatalf("plugin settings draft/submit must not touch global preferences.json: err=%v", err)
			}

			// 7. 清空快照（进程退出/窗口关闭）：停靠区立即消失且旧草稿被清除。
			st.SetSurfaces(nil)
			tester.Frame()
			if tester.HasText("插件 · 示例插件") || len(st.drafts) != 0 {
				t.Fatalf("clearing surfaces must remove dock and drafts: texts=%q drafts=%d", tester.Texts(), len(st.drafts))
			}
			if err := st.SubmitAction("fixture.ui", "form_1", "apply"); err == nil {
				t.Fatal("submitting action for cleared surface must fail")
			}

			// 8. 验证 JSON 编码值与 uischema 契约一致。
			rawEv, err := json.Marshal(submitted[1].ev)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := uischema.DecodeActionEvent(rawEv); err != nil {
				t.Fatalf("emitted action event failed strict decode: %v", err)
			}
		})
	}
}

func TestPluginSurfaceActionUsesDisplayedRevision(t *testing.T) {
	var submitted []struct {
		owner string
		gen   string
		ev    uischema.ActionEvent
	}
	st := NewState(func(owner, generation string, ev uischema.ActionEvent) error {
		submitted = append(submitted, struct {
			owner string
			gen   string
			ev    uischema.ActionEvent
		}{owner: owner, gen: generation, ev: ev})
		return nil
	})

	tester := ui.NewTester(testSurfaceView(st), 1240, 760)
	makeCard := func(rev uint64, text string) []Surface {
		return []Surface{{
			Owner: "fixture.ui", OwnerName: "示例插件", Generation: "g1", Revision: rev,
			Document: uischema.Document{
				SchemaVersion: 1,
				Kind:          uischema.KindCard,
				ID:            "card_1",
				Title:         "卡片摘要",
				Body:          []uischema.Block{{Kind: uischema.BlockText, Text: text}},
				Actions:       []uischema.Action{{ID: "ack", Label: "确认操作", Style: uischema.StylePrimary}},
			},
		}}
	}

	// 1. 屏幕绘制第 1 版并按下按钮，但不松手。
	st.SetSurfaces(makeCard(1, "第 1 版内容"))
	tester.Frame()
	btnRect, ok := tester.Find("确认操作")
	if !ok {
		t.Fatalf("cannot find rev=1 action button, texts=%q", tester.Texts())
	}
	cx, cy := btnRect.X+btnRect.W/2, btnRect.Y+btnRect.H/2
	tester.Press(cx, cy)

	// 2. 后台合批将同一实例同一文档更新到第 2 版，但界面尚未重绘，此时松开旧按钮。
	st.SetSurfaces(makeCard(2, "第 2 版内容"))
	tester.Release(cx, cy)

	if len(submitted) != 0 {
		t.Fatalf("old rendered rev=1 button must not dispatch background rev=2, got %+v", submitted)
	}

	// 直接携带过时 revision=1 提交也必须被拒绝且不触发回调。
	if err := st.SubmitActionForRevision("fixture.ui", "g1", "card_1", 1, "ack"); err == nil {
		t.Fatal("stale revision=1 submission must be rejected")
	}
	if len(submitted) != 0 {
		t.Fatalf("stale revision submission must not invoke callback, got %+v", submitted)
	}

	// 3. 真正重绘第 2 版后再点击新按钮，必须恰提交一次 revision=2。
	tester.Frame()
	if !tester.HasText("第 2 版内容") {
		t.Fatalf("expected rev=2 content rendered after Frame, texts=%q", tester.Texts())
	}
	if err := tester.Click("确认操作"); err != nil {
		t.Fatalf("click fresh rev=2 button failed: %v", err)
	}
	if len(submitted) != 1 {
		t.Fatalf("expected exactly 1 submission from fresh rev=2 button, got %+v", submitted)
	}
	got := submitted[0]
	if got.owner != "fixture.ui" || got.gen != "g1" || got.ev.DocumentID != "card_1" || got.ev.Revision != 2 || got.ev.ActionID != "ack" {
		t.Fatalf("unexpected fresh rev=2 submission: %+v", got)
	}
}
