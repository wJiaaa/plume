package diffstream

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestP2ToolbarSplitFuncSyncsSegmentedSelection(t *testing.T) {
	splitSig := ui.NewSignal(false)
	var gotSplit []bool

	tt := ui.NewTester(func() {
		Toolbar(ToolbarSpec{
			Key:           "p2-tb",
			FileCountText: "2 files",
			CanSplit:      true,
			SplitFunc:     splitSig.Get,
			Reduced:       true,
			UnifiedLabel:  "Unified",
			SplitLabel:    "Split",
			WrapTip:       "Wrap",
			ExpandAllTip:  "Expand",
			OnSplitChange: func(sp bool) {
				gotSplit = append(gotSplit, sp)
				splitSig.Set(sp)
			},
		})
	}, 640, 120)
	defer tt.Close()
	tt.Frame()

	// 外部切换 splitSig 后，分段器同步更新且零响应式告警。
	splitSig.Set(true)
	tt.Frame()
	if err := tt.Click("Unified"); err != nil {
		t.Fatalf("click Unified failed: %v", err)
	}
	tt.Frame()
	if len(gotSplit) != 1 || gotSplit[0] != false {
		t.Fatalf("clicking Unified after external splitSig=true should trigger OnSplitChange(false), got %v", gotSplit)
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
