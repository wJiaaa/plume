// render_nodes_test.go 验证 keyedNode.Equal 的全字段覆盖及 MyGo ui.ForStore 零反射快路径。
package pluginsurface

import (
	"math"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestKeyedNodeEqualCoversAllFieldsAndForStoreFastPath(t *testing.T) {
	var _ interface{ Equal(keyedNode) bool } = keyedNode{}

	if got := reflect.TypeOf(uischema.Node{}).NumField(); got != 31 {
		t.Fatalf("uischema.Node 字段数已变为 %d（预期 31），请同步更新 uiSchemaNodeEqual", got)
	}

	makeNode := func() keyedNode {
		return keyedNode{
			id:      keyedOccurrence{base: "row:id:root", occ: 0},
			isFirst: true,
			node: uischema.Node{
				Kind:            uischema.NodeRow,
				ID:              "root",
				Label:           "Root Label",
				Key:             "root-key",
				Title:           "Root Title",
				Text:            "Root Text",
				Placeholder:     "Type here",
				Tooltip:         "Hint",
				Icon:            "sparkles",
				Href:            "https://example.com",
				Tone:            uischema.ToneInfo,
				Style:           uischema.StylePrimary,
				Value:           "v1",
				Max:             100,
				Indeterminate:   true,
				Required:        true,
				Disabled:        true,
				Muted:           true,
				Mono:            true,
				Multiline:       true,
				Secret:          true,
				RequiresGesture: true,
				SubmitOnChange:  true,
				Gap:             8,
				Align:           "center",
				Wrap:            true,
				Presentation:    "inline",
				BindState:       "draft",
				Options:         []uischema.Option{{ID: "o1", Label: "Option 1"}},
				Children: []uischema.Node{
					{Kind: uischema.NodeText, Key: "c1", Text: "Child", Value: float64(42)},
				},
				CardGrid: &uischema.CardGridSpec{
					Layout:  "compact",
					Columns: 3,
					Gap:     6,
					Items: []uischema.CardGridItem{
						{
							ID:              "card-1",
							Title:           "Ocean",
							Subtitle:        "Cool",
							Selected:        true,
							BadgeIcon:       "check",
							BadgeTooltip:    "Active",
							ActionID:        "pick_ocean",
							RequiresGesture: true,
							Preview: &uischema.SwatchPreview{
								Bg:           "#112233",
								Sidebar:      "#223344",
								Accent:       "#3399ff",
								InkMuted:     "#8899aa",
								InkFaint:     "#556677",
								BackdropFrom: "#001122",
								BackdropTo:   "#223355",
							},
						},
					},
				},
			},
		}
	}

	base := makeNode()
	cloned := makeNode()
	if !base.Equal(cloned) {
		t.Fatal("深拷贝后的相同 keyedNode 应判定等值")
	}

	// NaN 等值与非标量 Value 回退路径均不得 panic。
	nanA, nanB := makeNode(), makeNode()
	nanA.node.Max, nanB.node.Max = math.NaN(), math.NaN()
	nanA.node.Value, nanB.node.Value = math.NaN(), math.NaN()
	if !nanA.Equal(nanB) {
		t.Fatal("双侧 NaN 应视为等值避免无意义刷新")
	}
	sliceA, sliceB := makeNode(), makeNode()
	sliceA.node.Value = []string{"a", "b"}
	sliceB.node.Value = []string{"a", "b"}
	if !sliceA.Equal(sliceB) {
		t.Fatal("非标量切片 Value 应安全等值且不 panic")
	}
	sliceB.node.Value = []string{"a", "c"}
	if sliceA.Equal(sliceB) {
		t.Fatal("内容不同的非标量切片 Value 应返回 false")
	}

	diffCases := []struct {
		name   string
		mutate func(*keyedNode)
	}{
		{"id", func(k *keyedNode) { k.id.occ = 1 }},
		{"isFirst", func(k *keyedNode) { k.isFirst = false }},
		{"Kind", func(k *keyedNode) { k.node.Kind = uischema.NodeStack }},
		{"ID", func(k *keyedNode) { k.node.ID = "other" }},
		{"Label", func(k *keyedNode) { k.node.Label = "Other" }},
		{"Key", func(k *keyedNode) { k.node.Key = "other" }},
		{"Title", func(k *keyedNode) { k.node.Title = "Other" }},
		{"Text", func(k *keyedNode) { k.node.Text = "Other" }},
		{"Placeholder", func(k *keyedNode) { k.node.Placeholder = "Other" }},
		{"Tooltip", func(k *keyedNode) { k.node.Tooltip = "Other" }},
		{"Icon", func(k *keyedNode) { k.node.Icon = "clock" }},
		{"Href", func(k *keyedNode) { k.node.Href = "https://example.org" }},
		{"Tone", func(k *keyedNode) { k.node.Tone = uischema.ToneDanger }},
		{"Style", func(k *keyedNode) { k.node.Style = uischema.StyleDanger }},
		{"Value-str", func(k *keyedNode) { k.node.Value = "v2" }},
		{"Value-type", func(k *keyedNode) { k.node.Value = true }},
		{"Value-nil", func(k *keyedNode) { k.node.Value = nil }},
		{"Max", func(k *keyedNode) { k.node.Max = 200 }},
		{"Indeterminate", func(k *keyedNode) { k.node.Indeterminate = false }},
		{"Required", func(k *keyedNode) { k.node.Required = false }},
		{"Disabled", func(k *keyedNode) { k.node.Disabled = false }},
		{"Muted", func(k *keyedNode) { k.node.Muted = false }},
		{"Mono", func(k *keyedNode) { k.node.Mono = false }},
		{"Multiline", func(k *keyedNode) { k.node.Multiline = false }},
		{"Secret", func(k *keyedNode) { k.node.Secret = false }},
		{"RequiresGesture", func(k *keyedNode) { k.node.RequiresGesture = false }},
		{"SubmitOnChange", func(k *keyedNode) { k.node.SubmitOnChange = false }},
		{"Gap", func(k *keyedNode) { k.node.Gap = 12 }},
		{"Align", func(k *keyedNode) { k.node.Align = "start" }},
		{"Wrap", func(k *keyedNode) { k.node.Wrap = false }},
		{"Presentation", func(k *keyedNode) { k.node.Presentation = "dropdown" }},
		{"BindState", func(k *keyedNode) { k.node.BindState = "live" }},
		{"Options", func(k *keyedNode) { k.node.Options[0].Label = "Option 2" }},
		{"Children", func(k *keyedNode) { k.node.Children[0].Text = "Updated" }},
		{"CardGrid-nil", func(k *keyedNode) { k.node.CardGrid = nil }},
		{"CardGrid-cols", func(k *keyedNode) { k.node.CardGrid.Columns = 4 }},
		{"CardGrid-item", func(k *keyedNode) { k.node.CardGrid.Items[0].Selected = false }},
		{"CardGrid-preview", func(k *keyedNode) { k.node.CardGrid.Items[0].Preview.Accent = "#ff0000" }},
	}
	for _, tc := range diffCases {
		mut := makeNode()
		tc.mutate(&mut)
		if base.Equal(mut) {
			t.Fatalf("变更 %s 后 keyedNode.Equal 必须返回 false", tc.name)
		}
	}

	// 验证 ui.ForStore 借助 keyedNode.Equal 仅通知内容变化的单行。
	nodesSig := ui.NewSignalFunc([]uischema.Node{
		{Kind: uischema.NodeText, Key: "t1", Text: "Row 1"},
		{Kind: uischema.NodeText, Key: "t2", Text: "Row 2"},
		{Kind: uischema.NodeText, Key: "t3", Text: "Row 3"},
	}, nil)
	reads := map[string]int{}
	tt := ui.NewTester(func() {
		forKeyedNodes(nodesSig.Get, func(nk string, _ uischema.Node, nodeFn func() uischema.Node, _ func() bool) {
			ui.Text(func() string {
				reads[nk]++
				return nodeFn().Text
			})
		})
	}, 240, 120)
	defer tt.Close()
	tt.Frame()

	for k := range reads {
		reads[k] = 0
	}
	nodesSig.Set([]uischema.Node{
		{Kind: uischema.NodeText, Key: "t1", Text: "Row 1"},
		{Kind: uischema.NodeText, Key: "t2", Text: "Row 2 Updated"},
		{Kind: uischema.NodeText, Key: "t3", Text: "Row 3"},
	})
	tt.Frame()

	totalRecomputed := 0
	for _, n := range reads {
		totalRecomputed += n
	}
	if totalRecomputed != 1 || !tt.HasText("Row 2 Updated") {
		t.Fatalf("仅更新第 2 行时应只重算 1 行，got total=%d reads=%v", totalRecomputed, reads)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在 Untracked=%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在 StaticEffects=%v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("存在 OwnedWrites=%v", ow)
	}
}
