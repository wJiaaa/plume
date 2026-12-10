// t3_fields_boundary_test.go 覆盖 table.EnvironmentSplitRowSpec.Open 与 table.TableSpec.RowCount 单入口字段的静态、热更新、nil、0 行与 false 边界。
package table

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestT3TableSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	openSig := ui.NewSignal(false)
	rowCountSig := ui.NewSignal(2)

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(420), s.Gap(8)).Children(func() {
				// 1. EnvironmentSplitRowSpec: Open 动态 + nil
				EnvironmentSplitRow(EnvironmentSplitRowSpec{
					Key:         "t3-env-dyn",
					Icon:        icons.Folder,
					Title:       "编辑器",
					Open:        openSig.Get,
					OnClick:     func() {},
					OnMenuClick: func() {},
				})
				EnvironmentSplitRow(EnvironmentSplitRowSpec{
					Key:         "t3-env-nil",
					Icon:        icons.Folder,
					Title:       "默认行",
					OnMenuClick: func() {},
				})
				// 2. TableSpec: RowCount 动态（含 0 行边界）+ nil
				Table(TableSpec{
					Key:      "t3-tbl-dyn",
					RowCount: rowCountSig.Get,
					Columns:  []TableColumn{{Title: "名称", Grow: 1}},
					RenderCell: func(rowIdx, _ int) {
						ui.Text(fmt.Sprintf("行-%d", rowIdx))
					},
				})
				Table(TableSpec{
					Key:        "t3-tbl-nil",
					Columns:    []TableColumn{{Title: "空表", Grow: 1}},
					RenderCell: func(int, int) {},
				})
			})
		})
	}, 460, 320)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("行-0") || !tt.HasText("行-1") {
		t.Fatalf("TableSpec 初始 2 行未渲染: %v", tt.Texts())
	}

	openSig.Set(true)
	rowCountSig.Set(0)
	tt.Frame()
	if tt.HasText("行-0") || tt.HasText("行-1") {
		t.Fatalf("RowCount 热更新为 0 后不应残留行内容: %v", tt.Texts())
	}

	openSig.Set(false)
	rowCountSig.Set(1)
	tt.Frame()
	if !tt.HasText("行-0") {
		t.Fatalf("RowCount 恢复为 1 后应渲染首行 0: %v", tt.Texts())
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
