// table.go 定义数据表格列对齐枚举 ColumnAlign、列描述模型 TableColumn 与包内共用的节点键辅助 applyKey。
package table

import "github.com/egoist/mygo/ui"

// ColumnAlign 定义表格列的水平对齐方式。
type ColumnAlign uint8

const (
	AlignLeft ColumnAlign = iota
	AlignCenter
	AlignRight
)

// TableColumn 定义通用数据表格的一列。
type TableColumn struct {
	Title   string
	Width   float32 // >0 固定宽；<=0 使用 Flex 权重自动分配
	Grow    float32 // Width<=0 时默认 1
	Align   ColumnAlign
	Numeric bool // true 时默认等宽数字（tnum）
}

func applyKey(el ui.Element, key string) ui.Element {
	if key != "" {
		el.Key(key)
	}
	return el
}
