// dynamic_render_test.go 验证纯图标动态切换与 forKeyedNodes(ui.ForStore) 列表项更新的零重建稳定性。
package pluginsurface

import (
	"image"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestDynamicIconSwitchesAvoidNodeRemake(t *testing.T) {
	st := NewState(nil)

	makeSurfaces := func(rev uint64, iconA, iconB string) []Surface {
		return []Surface{
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "above-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotComposerAbove,
					ID:            "above_doc",
					Title:         "Banner",
					Icon:          iconA,
					Nodes: []uischema.Node{
						{Kind: uischema.NodeCallout, Key: "c1", Title: "Note", Text: "Detail", Icon: iconB, Tone: uischema.ToneInfo},
					},
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "item-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotComposerItem,
					ID:            "item_btn",
					Tooltip:       "Composer Action",
					Icon:          iconA,
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "reply-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotReplyAction,
					ID:            "reply_btn",
					Tooltip:       "Reply Action",
					Icon:          iconB,
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "env-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotEnvSection,
					ID:            "env_rows",
					Icon:          iconA,
					Nodes: []uischema.Node{{
						Kind: uischema.NodeRow,
						Children: []uischema.Node{
							{Kind: uischema.NodeText, Text: "Task Row"},
							{Kind: uischema.NodeButton, ID: "open_row", Label: "Open", Icon: iconB},
						},
					}},
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "footer-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotSidebarFooter,
					ID:            "footer_doc",
					Title:         "Footer",
					Icon:          iconA,
					Footer:        &uischema.FooterSpec{Label: "Footer", Icon: iconB},
				},
			},
			{
				Owner: "com.acme.icons", OwnerName: "Icons", Generation: "g1", SurfaceID: "gen-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotGeneralSettings,
					ID:            "gen_doc",
					Icon:          iconA,
					Nodes: []uischema.Node{
						{Kind: uischema.NodeToggle, ID: "flag", Label: "Feature Flag", Value: true, Icon: iconB},
					},
				},
			},
		}
	}

	initSurfs := makeSurfaces(1, "clock", "check")
	st.SetSurfaces(initSurfs)
	envSurf := initSurfs[3]
	footerSurf := initSurfs[4]

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(theme.Space4)).Children(func() {
			st.BuildSlot(uischema.SlotComposerAbove)
			st.BuildSlot(uischema.SlotComposerItem)
			st.BuildSlot(uischema.SlotReplyAction)
			st.BuildEnvSectionBody(envSurf)
			st.BuildFooterPopoverBody(footerSurf, nil)
			st.BuildSlot(uischema.SlotGeneralSettings)
		})
	}, 800, 900)
	defer tt.Close()
	tt.Frame()

	remakesBefore := len(tt.Remakes())
	st.SetSurfaces(makeSurfaces(2, "shield-alert", "sparkles"))
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("switching non-empty icons must not remake nodes: %s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}

	assertCleanReactive(t, tt)
}

func TestForKeyedNodesStoreUpdatesInPlaceAndTracksFirstItem(t *testing.T) {
	st := NewState(nil)
	makeDash := func(rev uint64, kpis []uischema.Node) Surface {
		nodes := append([]uischema.Node{}, kpis...)
		nodes = append(nodes,
			uischema.Node{Kind: uischema.NodeDivider, Label: "TabA"},
			uischema.Node{Kind: uischema.NodeInput, ID: "note", Label: "Note", Value: "v1"},
			uischema.Node{Kind: uischema.NodeDivider, Label: "TabB"},
			uischema.Node{Kind: uischema.NodeKV, Key: "Ping", Value: "5ms"},
		)
		return Surface{
			Owner: "com.acme.kpi", OwnerName: "KPI", Generation: "g1", SurfaceID: "kpi-1", Revision: rev,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotNativeSettings,
				ID:            "kpi_doc",
				Title:         "KPI",
				Nodes:         nodes,
			},
		}
	}

	st.SetSurfaces([]Surface{makeDash(1, []uischema.Node{
		{Kind: uischema.NodeKV, Key: "CPU", Value: "12%"},
		{Kind: uischema.NodeKV, Key: "RAM", Value: "40%"},
	})})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			st.BuildNativeSettings("com.acme.kpi")
		})
	}, 800, 600)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("12%") || !tt.HasText("40%") {
		t.Fatalf("missing initial KPI values in %q", tt.Texts())
	}

	// 同键更新值：ForStore 仅原地更新变更行，零 Remake。
	remakesBefore := len(tt.Remakes())
	st.SetSurfaces([]Surface{makeDash(2, []uischema.Node{
		{Kind: uischema.NodeKV, Key: "CPU", Value: "25%"},
		{Kind: uischema.NodeKV, Key: "RAM", Value: "40%"},
	})})
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("updating KPI value in ForStore must not remake rows: %s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}
	if !tt.HasText("25%") || !tt.HasText("40%") {
		t.Fatalf("KPI values did not update in place: %q", tt.Texts())
	}

	// 在头部插入新 KPI：原首项 CPU 后移并响应 isFirst 变为 false，三项均正常展示。
	st.SetSurfaces([]Surface{makeDash(3, []uischema.Node{
		{Kind: uischema.NodeKV, Key: "GPU", Value: "80%"},
		{Kind: uischema.NodeKV, Key: "CPU", Value: "25%"},
		{Kind: uischema.NodeKV, Key: "RAM", Value: "40%"},
	})})
	tt.Frame()
	if !tt.HasText("80%") || !tt.HasText("25%") || !tt.HasText("40%") {
		t.Fatalf("prepending KPI item did not render all items: %q", tt.Texts())
	}

	assertCleanReactive(t, tt)
}

func TestPluginsurfaceForStoreCollisionFreeNodeAndSettingsKeys(t *testing.T) {
	cases := []struct {
		name     string
		thirdKey string
		thirdLbl string
	}{
		{name: "hash1_collision", thirdKey: "x#1", thirdLbl: "Action Hash1"},
		{name: "hash2_collision", thirdKey: "x#2", thirdLbl: "Action Hash2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. 直接验证 buildKeyedNodes 与 buildSettingsBodyItems 对 ["x", "x", "x#1"/"x#2"] 生成严格唯一键与编码。
			rawNodes := []uischema.Node{
				{Kind: uischema.NodeText, Key: "x", Text: "A"},
				{Kind: uischema.NodeText, Key: "x", Text: "B"},
				{Kind: uischema.NodeText, Key: tc.thirdKey, Text: "C"},
			}
			keyed := buildKeyedNodes(rawNodes)
			seenKeyedID := map[keyedOccurrence]bool{}
			seenKeyedEl := map[string]bool{}
			for _, kn := range keyed {
				if seenKeyedID[kn.id] || seenKeyedEl[kn.id.elementKey()] {
					t.Fatalf("buildKeyedNodes 存在键碰撞：id=%+v elKey=%q", kn.id, kn.id.elementKey())
				}
				seenKeyedID[kn.id] = true
				seenKeyedEl[kn.id.elementKey()] = true
			}
			bodyItems := buildSettingsBodyItems(rawNodes)
			seenBodyID := map[keyedOccurrence]bool{}
			seenBodyEl := map[string]bool{}
			for _, it := range bodyItems {
				if seenBodyID[it.id] || seenBodyEl[it.id.elementKey()] {
					t.Fatalf("buildSettingsBodyItems 存在键碰撞：id=%+v elKey=%q", it.id, it.id.elementKey())
				}
				seenBodyID[it.id] = true
				seenBodyEl[it.id.elementKey()] = true
			}

			// 2. 端到端渲染与重排验证：
			//   - 3 条合法 NodeKV 以 ["x", "x", "x#1"/"x#2"] 渲染与重排，覆盖真实 schema 允许 '#' 的键冲突场景；
			//   - 重复容器键 NodeRow(["x", "x", "y"]) 携带独立按钮，重排后验证每行点击精确命中对应 ActionID。
			var submitted []string
			st := NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
				submitted = append(submitted, ev.ActionID)
				return nil
			})
			attachTestGestureIssuer(st)

			makeNodes := func(prefix string, reordered bool) []uischema.Node {
				kvA := uischema.Node{Kind: uischema.NodeKV, Key: "x", Value: prefix + " KV First"}
				kvB := uischema.Node{Kind: uischema.NodeKV, Key: "x", Value: prefix + " KV Second"}
				kvC := uischema.Node{Kind: uischema.NodeKV, Key: tc.thirdKey, Value: prefix + " KV " + tc.thirdLbl}
				rowA := uischema.Node{
					Kind: uischema.NodeRow, Key: "x",
					Children: []uischema.Node{{Kind: uischema.NodeButton, ID: "act_first", Label: prefix + " First"}},
				}
				rowB := uischema.Node{
					Kind: uischema.NodeRow, Key: "x",
					Children: []uischema.Node{{Kind: uischema.NodeButton, ID: "act_second", Label: prefix + " Second"}},
				}
				rowC := uischema.Node{
					Kind: uischema.NodeRow, Key: "y",
					Children: []uischema.Node{{Kind: uischema.NodeButton, ID: "act_third", Label: prefix + " " + tc.thirdLbl}},
				}
				if reordered {
					return []uischema.Node{kvC, kvB, kvA, rowC, rowB, rowA}
				}
				return []uischema.Node{kvA, kvB, kvC, rowA, rowB, rowC}
			}

			makeSurfs := func(rev uint64, reordered bool) []Surface {
				surfs := []Surface{
					{
						Owner: "com.acme.keys", OwnerName: "Keys", Generation: "g1", SurfaceID: "above-1", Revision: rev,
						Document: uischema.Document{
							SchemaVersion: uischema.SchemaVersion,
							Slot:          uischema.SlotComposerAbove,
							ID:            "above_keys",
							Title:         "Above",
							Nodes:         makeNodes("Node", reordered),
						},
					},
					{
						Owner: "com.acme.keys", OwnerName: "Keys", Generation: "g1", SurfaceID: "settings-1", Revision: rev,
						Document: uischema.Document{
							SchemaVersion: uischema.SchemaVersion,
							Slot:          uischema.SlotNativeSettings,
							ID:            "settings_keys",
							Title:         "Settings",
							Nodes:         makeNodes("Set", reordered),
						},
					},
				}
				for _, sf := range surfs {
					if err := sf.Document.Validate(); err != nil {
						t.Fatalf("测试夹具文档校验失败(%s)：%v", sf.SurfaceID, err)
					}
				}
				return surfs
			}

			st.SetSurfaces(makeSurfs(1, false))
			tt := ui.NewTester(func() {
				p := testPalette(false)
				theme.Bind(theme.StaticReader(p))
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(theme.Space8)).Children(func() {
					st.BuildSlot(uischema.SlotComposerAbove)
					st.BuildNativeSettings("com.acme.keys")
				})
			}, 800, 960)
			defer tt.Close()
			tt.Frame()

			for _, want := range []string{
				"Node KV First", "Node KV Second", "Node KV " + tc.thirdLbl,
				"Set KV First", "Set KV Second", "Set KV " + tc.thirdLbl,
				"Node First", "Node Second", "Node " + tc.thirdLbl,
				"Set First", "Set Second", "Set " + tc.thirdLbl,
			} {
				if !tt.HasText(want) {
					t.Fatalf("初始节点均应完整可见，缺少 %q，texts=%q", want, tt.Texts())
				}
			}

			// 重排顺序后验证全部 KV 与重复键按钮行完整渲染，且点击回调精准指向对应 ActionID。
			st.SetSurfaces(makeSurfs(2, true))
			tt.Frame()
			for _, want := range []string{
				"Node KV First", "Node KV Second", "Node KV " + tc.thirdLbl,
				"Set KV First", "Set KV Second", "Set KV " + tc.thirdLbl,
			} {
				if !tt.HasText(want) {
					t.Fatalf("重排后缺少冲突键 KV %q，texts=%q", want, tt.Texts())
				}
			}
			for _, pair := range []struct {
				label  string
				wantID string
			}{
				{"Node " + tc.thirdLbl, "act_third"},
				{"Node Second", "act_second"},
				{"Node First", "act_first"},
				{"Set " + tc.thirdLbl, "act_third"},
				{"Set Second", "act_second"},
				{"Set First", "act_first"},
			} {
				if !tt.HasText(pair.label) {
					t.Fatalf("重排后缺少按钮 %q，texts=%q", pair.label, tt.Texts())
				}
				submitted = nil
				if err := tt.Click(pair.label); err != nil {
					t.Fatalf("重排后点击 %q 失败：%v", pair.label, err)
				}
				tt.Frame()
				if len(submitted) != 1 || submitted[0] != pair.wantID {
					t.Fatalf("重排后点击 %q 应提交 %q，got=%v", pair.label, pair.wantID, submitted)
				}
			}
			assertCleanReactive(t, tt)
		})
	}
}

func snapshotRectPixels(img *image.RGBA, b ui.Rect) []byte {
	if img == nil || b.W <= 0 || b.H <= 0 {
		return nil
	}
	ib := img.Bounds()
	x0 := max(ib.Min.X, int(b.X))
	y0 := max(ib.Min.Y, int(b.Y))
	x1 := min(ib.Max.X, int(b.X+b.W))
	y1 := min(ib.Max.Y, int(b.Y+b.H))
	if x0 >= x1 || y0 >= y1 {
		return nil
	}
	out := make([]byte, 0, (x1-x0)*(y1-y0)*4)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			out = append(out, img.Pix[off:off+4]...)
		}
	}
	return out
}

func countChangedPixels(a, b []byte) int {
	n := min(len(a), len(b))
	diff := 0
	for i := 0; i+3 < n; i += 4 {
		if a[i] != b[i] || a[i+1] != b[i+1] || a[i+2] != b[i+2] || a[i+3] != b[i+3] {
			diff++
		}
	}
	return diff
}

func TestDynamicControlIconSwitchPreservesNodeAndPasswordDraft(t *testing.T) {
	var submissions []recordedSubmission
	st := NewState(func(owner, gen, sid, sessionID string, ev uischema.ActionEvent) error {
		submissions = append(submissions, recordedSubmission{
			owner: owner, gen: gen, surfaceID: sid, sessionID: sessionID, ev: ev,
		})
		return nil
	})
	attachTestGestureIssuer(st)

	makeSurfs := func(rev uint64, btnIcon, iconBtnIcon, inlineIcon, secretIcon, settingsSecretIcon string) []Surface {
		return []Surface{
			{
				Owner: "com.acme.ctrl", OwnerName: "Ctrl", Generation: "g1", SurfaceID: "above-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotComposerAbove,
					ID:            "ctrl_above",
					Title:         "Controls",
					Nodes: []uischema.Node{
						{Kind: uischema.NodeButton, ID: "play_btn", Label: "Toggle Play", Icon: btnIcon},
						{Kind: uischema.NodeButton, ID: "icon_btn", Presentation: "icon", Label: "Icon Action", Icon: iconBtnIcon},
						{Kind: uischema.NodeInput, ID: "inline_in", Presentation: "inline", Label: "Inline Query", Icon: inlineIcon, Value: ""},
						{Kind: uischema.NodeInput, ID: "secret_in", Label: "API Token", Icon: secretIcon, Secret: true},
					},
				},
			},
			{
				Owner: "com.acme.ctrl", OwnerName: "Ctrl", Generation: "g1", SurfaceID: "settings-1", Revision: rev,
				Document: uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotNativeSettings,
					ID:            "ctrl_settings",
					Title:         "Control Settings",
					Nodes: []uischema.Node{
						{Kind: uischema.NodeInput, ID: "settings_secret", Label: "Settings Secret", Icon: settingsSecretIcon, Secret: true},
					},
				},
			},
		}
	}

	st.SetSurfaces(makeSurfs(1, "play", "play", "play", "play", "play"))
	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(theme.Space8)).Children(func() {
			st.BuildSlot(uischema.SlotComposerAbove)
			st.BuildNativeSettings("com.acme.ctrl")
		})
	}, 720, 680)
	defer tt.Close()
	tt.Frame()

	requireBounds := func(role ui.AccessRole, name string) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(role, name)
		if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Fatalf("未找到有效无障碍控件 (%v, %q)：ok=%v bounds=%+v", role, name, ok, info.Bounds)
		}
		return info.Bounds
	}
	requireFocusableBounds := func(name string) ui.Rect {
		t.Helper()
		for _, info := range tt.AccessAll() {
			if info.Name == name && info.Focusable && info.Bounds.W > 0 && info.Bounds.H > 0 {
				return info.Bounds
			}
		}
		t.Fatalf("未找到可聚焦输入控件 %q，all=%+v", name, tt.AccessAll())
		return ui.Rect{}
	}

	btnBounds := requireBounds(ui.RoleButton, "Toggle Play")
	iconBtnBounds := requireBounds(ui.RoleButton, "Icon Action")
	inlineBounds := requireFocusableBounds("Inline Query")
	secretBounds := requireFocusableBounds("API Token")
	settingsSecretBounds := requireFocusableBounds("Settings Secret")
	// 输入框前置图标紧邻文本输入区域左侧约 28px 范围。
	leadingIconRect := func(in ui.Rect) ui.Rect {
		return ui.Rect{X: max(float32(0), in.X-28), Y: in.Y, W: 28, H: in.H}
	}

	// 聚焦密码输入框并输入草稿，验证后续切图标不丢焦点与草稿。
	if err := tt.Click("API Token"); err != nil {
		t.Fatalf("聚焦密码输入框失败：%v", err)
	}
	tt.Type("secret-draft-")
	tt.Frame()
	if !tt.Focused("API Token") {
		t.Fatal("输入草稿后 API Token 密码框应保持聚焦")
	}

	imgBefore := tt.Image()
	snapBtnBefore := snapshotRectPixels(imgBefore, btnBounds)
	snapIconBtnBefore := snapshotRectPixels(imgBefore, iconBtnBounds)
	snapInlineBefore := snapshotRectPixels(imgBefore, leadingIconRect(inlineBounds))
	snapSecretBefore := snapshotRectPixels(imgBefore, leadingIconRect(secretBounds))
	snapSettingsSecretBefore := snapshotRectPixels(imgBefore, leadingIconRect(settingsSecretBounds))

	// 1. 全控件从 play 切换至 pause：必须零 Remake、全部图标像素实际变化、密码框保焦点与草稿。
	remakesBefore := len(tt.Remakes())
	st.SetSurfaces(makeSurfs(2, "pause", "pause", "pause", "pause", "pause"))
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("控件图标 play->pause 切换不应重建节点：%s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}

	imgAfter := tt.Image()
	if diff := countChangedPixels(snapBtnBefore, snapshotRectPixels(imgAfter, btnBounds)); diff == 0 {
		t.Fatal("常规按钮图标从 play 切换为 pause 后像素未发生变化")
	}
	if diff := countChangedPixels(snapIconBtnBefore, snapshotRectPixels(imgAfter, iconBtnBounds)); diff == 0 {
		t.Fatal("纯图标按钮图标从 play 切换为 pause 后像素未发生变化")
	}
	if diff := countChangedPixels(snapInlineBefore, snapshotRectPixels(imgAfter, leadingIconRect(inlineBounds))); diff == 0 {
		t.Fatal("行内输入框图标从 play 切换为 pause 后像素未发生变化")
	}
	if diff := countChangedPixels(snapSecretBefore, snapshotRectPixels(imgAfter, leadingIconRect(secretBounds))); diff == 0 {
		t.Fatal("单行密码输入框图标从 play 切换为 pause 后像素未发生变化")
	}
	if diff := countChangedPixels(snapSettingsSecretBefore, snapshotRectPixels(imgAfter, leadingIconRect(settingsSecretBounds))); diff == 0 {
		t.Fatal("设置页密码输入框图标从 play 切换为 pause 后像素未发生变化")
	}

	if !tt.Focused("API Token") {
		t.Fatal("切换图标后密码输入框丢失焦点")
	}
	tt.Type("ok")
	tt.Frame()
	draft := findSingleDraftForDoc(t, st, "com.acme.ctrl", "ctrl_above")
	secretField := draft.fields[draftFieldKey{id: "secret_in", kind: uischema.NodeInput}]
	if secretField == nil || secretField.textSig.Peek() != "secret-draft-ok" {
		t.Fatalf("切图标后继续输入应完整保留密码草稿，got=%v", secretField)
	}

	// 2. 图标从有到无再到有（pause -> "" -> lock）同样不得销毁密码框或丢失焦点与草稿。
	st.SetSurfaces(makeSurfs(3, "pause", "pause", "pause", "", ""))
	tt.Frame()
	st.SetSurfaces(makeSurfs(4, "pause", "pause", "pause", "lock", "lock"))
	tt.Frame()
	if !tt.Focused("API Token") {
		t.Fatal("图标显隐切换后密码输入框不应丢失焦点")
	}
	tt.Type("!")
	tt.Frame()
	if secretField.textSig.Peek() != "secret-draft-ok!" {
		t.Fatalf("图标显隐切换后密码草稿应完整保留，got=%q", secretField.textSig.Peek())
	}

	// 3. 图标切换后点击常规按钮与纯图标按钮，按压修订守卫仍精确以当前 Revision 4 提交。
	submissions = nil
	if err := tt.Click("Toggle Play"); err != nil {
		t.Fatalf("点击常规按钮失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("Icon Action"); err != nil {
		t.Fatalf("点击纯图标按钮失败：%v", err)
	}
	tt.Frame()
	if len(submissions) != 2 ||
		submissions[0].ev.ActionID != "play_btn" || submissions[0].ev.Revision != 4 ||
		submissions[1].ev.ActionID != "icon_btn" || submissions[1].ev.Revision != 4 {
		t.Fatalf("图标切换后按钮按压修订守卫提交异常：%#v", submissions)
	}
	assertCleanReactive(t, tt)
}
