package pluginsurface

import (
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestP2CrossPluginSetSurfacesPreservesUnrelatedInputFocus(t *testing.T) {
	st := NewState(nil)

	surfA := func(title string, rev uint64) Surface {
		return Surface{
			Owner: "plugin-a", Generation: "g1", Revision: rev,
			Document: uischema.Document{
				ID: "chip-a", Slot: uischema.SlotComposerChip, Title: title,
			},
		}
	}
	surfB := Surface{
		Owner: "plugin-b", Generation: "g1", Revision: 1,
		Document: uischema.Document{
			ID: "set-b", Slot: uischema.SlotNativeSettings, Title: "Plugin B",
			Nodes: []uischema.Node{
				{Kind: uischema.NodeInput, ID: "token", Label: "API Token", Value: "init"},
			},
		},
	}
	st.SetSurfaces([]Surface{surfA("Idle", 1), surfB})

	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			st.BuildSlot(uischema.SlotComposerChip)
			st.BuildNativeSettings("plugin-b")
		})
	}, 520, 320)
	defer tt.Close()
	tt.Frame()

	// 聚焦 plugin-b 的输入框并键入草稿。
	if err := tt.Click("API Token"); err != nil {
		t.Fatalf("click plugin-b input failed: %v", err)
	}
	tt.Type("-abc")
	tt.Frame()

	// plugin-a 刷新 SlotComposerChip，不得重建或踢掉 plugin-b 设置表单的焦点。
	st.SetSurfaces([]Surface{surfA("Busy", 2), surfB})
	tt.Frame()
	if !tt.HasText("Busy") {
		t.Fatalf("plugin-a chip did not update to Busy; texts=%q", tt.Texts())
	}
	tt.Type("-xyz")
	tt.Frame()

	draft := findSingleDraftForDoc(t, st, "plugin-b", "set-b")
	if draft == nil {
		t.Fatalf("expected plugin-b draft state")
	}
	got := draft.fields[draftFieldKey{id: "token", kind: uischema.NodeInput}].textSig.Peek()
	if got != "init-abc-xyz" {
		t.Fatalf("plugin-b input lost focus during plugin-a update: got %q, want %q", got, "init-abc-xyz")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}

func TestSectionCardFullBleedDivider(t *testing.T) {
	// 1. 纯逻辑验证：仅无标签 NodeDivider 切分卡片分区，带标签分割线保留在分区内部。
	secs := splitCardBodySections([]uischema.Node{
		{Kind: uischema.NodeText, Text: "A"},
		{Kind: uischema.NodeDivider, Label: "分组"},
		{Kind: uischema.NodeText, Text: "B"},
		{Kind: uischema.NodeDivider},
		{Kind: uischema.NodeText, Text: "C"},
	})
	if len(secs) != 2 || len(secs[0]) != 3 || len(secs[1]) != 1 {
		t.Fatalf("unexpected split sections: len=%d secs=%+v", len(secs), secs)
	}

	// 2. 真渲染像素验证：卡片正文保持左右 16px 内边距，而无标签分割线通栏延伸至左右 1px 边框内缘。
	st := NewState(nil)
	surf := Surface{
		Owner: "com.plumeai.scheduled", Generation: "g1", SurfaceID: "card-div", SlotID: "scheduled", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotModal,
			ID:            "card_div_doc",
			Modal:         &uischema.ModalSpec{},
			Nodes: []uischema.Node{
				{
					Kind: uischema.NodeCallout,
					Key:  "task_card",
					Tone: uischema.ToneNeutral,
					Children: []uischema.Node{
						{Kind: uischema.NodeText, Text: "顶部标题"},
						{Kind: uischema.NodeDivider},
						{Kind: uischema.NodeText, Text: "正文内容"},
					},
				},
			},
		},
	}
	st.SetSurfaces([]Surface{surf})

	const canvasW = 400
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell)).Children(func() {
				st.BuildPopoverBody(surf)
			})
		})
	}, canvasW, 200)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	topRect, okTop := tt.Find("顶部标题")
	bodyRect, okBody := tt.Find("正文内容")
	if !okTop || !okBody {
		t.Fatalf("missing card texts: top=%v body=%v texts=%q", okTop, okBody, tt.Texts())
	}
	// PopoverBody 左右 padding=12 + 卡片边框=1 + 卡片分区 padding=16 => 文本起点 X 约 29px。
	if topRect.X < 25 || bodyRect.X < 25 {
		t.Fatalf("card section content should preserve horizontal padding: top=%+v body=%+v", topRect, bodyRect)
	}

	img := tt.Image()
	bounds := img.Bounds()
	scale := bounds.Dx() / canvasW
	if scale < 1 {
		scale = 1
	}
	// 卡片左右内缘在 logical X ∈ [13, canvasW-14]（PopoverBody 左右 padding=12 + 1px 边框）；
	// 取文本区背景作基准色，检查左侧缩进带（X=18）、中点（X=200）与右侧缩进带（X=canvasW-19）在同一扫描行均绘制了分割线。
	bgY := int(topRect.Y+topRect.H/2) * scale
	bgPx := color.NRGBAModel.Convert(img.At(18*scale, bgY)).(color.NRGBA)
	pxDiff := func(a, b color.NRGBA) int {
		abs := func(v int) int {
			if v < 0 {
				return -v
			}
			return v
		}
		return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
	}

	yStart := int(topRect.Y+topRect.H) * scale
	yEnd := int(bodyRect.Y) * scale
	foundFullBleed := false
	for y := yStart; y <= yEnd && y < bounds.Max.Y; y++ {
		leftPx := color.NRGBAModel.Convert(img.At(18*scale, y)).(color.NRGBA)
		midPx := color.NRGBAModel.Convert(img.At((canvasW/2)*scale, y)).(color.NRGBA)
		rightPx := color.NRGBAModel.Convert(img.At((canvasW-19)*scale, y)).(color.NRGBA)
		if pxDiff(leftPx, bgPx) >= 8 && pxDiff(midPx, bgPx) >= 8 && pxDiff(rightPx, bgPx) >= 8 {
			foundFullBleed = true
			break
		}
	}
	if !foundFullBleed {
		t.Fatalf("expected full-bleed 1px divider spanning into left/right card inset bands (y=%d..%d, bg=%+v)", yStart, yEnd, bgPx)
	}
	assertCleanReactive(t, tt)
}
