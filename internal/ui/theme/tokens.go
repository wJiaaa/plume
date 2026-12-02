// tokens.go 定义 Plume UI 设计系统的统一视觉令牌：字阶、间距刻度、控件高度与动效降级原语。
// 所有 internal/ui/* 组件与业务界面应优先引用本文件常量，杜绝散落魔法数字。
package theme

import "github.com/egoist/mygo/ui"

// 字阶刻度（对齐 Satin 桌面产品字阶，正文字重以 400/500/600 三档为主）。
const (
	FontDisplay float32 = 24
	FontH1      float32 = 20
	FontH2      float32 = 16
	FontH3      float32 = 14.5
	FontTitle   float32 = 14
	FontBody    float32 = 13.5
	FontControl float32 = 13
	FontSmall   float32 = 12.5
	FontCaption float32 = 12
	FontLabel   float32 = 11.5
	FontMicro   float32 = 10.5
)

// 标准字重三档（避免滥用 700/800 造成界面视觉沉重）。
const (
	WeightRegular  = 400
	WeightMedium   = 500
	WeightSemibold = 600
)

// 间距刻度（4px 主阶梯；16 以下保留 2px 档仅用于控件内部紧凑排版）。
const (
	Space2  float32 = 2
	Space4  float32 = 4
	Space6  float32 = 6
	Space8  float32 = 8
	Space10 float32 = 10
	Space12 float32 = 12
	Space16 float32 = 16
	Space20 float32 = 20
	Space24 float32 = 24
	Space32 float32 = 32
)

// 控件高度档位（按钮、输入框、分段器、列表行共享统一节奏）。
const (
	HeightXS      float32 = 22 // 紧凑标签/内联小药丸
	HeightSM      float32 = 24 // 行内微型动作按钮/紧凑分段器
	HeightCompact float32 = 26 // 芯片选项/紧凑表单项
	HeightMD      float32 = 28 // 常规工具栏/面板/表格内按钮与搜索框
	HeightDefault float32 = 30 // 常规表单输入框/分段器/审批按钮
	HeightForm    float32 = 32 // 弹窗标准输入框/主导航图标钮
	HeightLG      float32 = 34 // 弹窗底部主操作按钮/浮层搜索条
)

// 面板与卡片布局基准（供分栏、浮层与窗口边界计算复用）。
const (
	CardInset float32 = 4
)

// AnimOrInstant 在用户启用「减少动态效果」时将动画时长归零，
// 供所有 internal/ui/* 组件统一实现无障碍降级。
func AnimOrInstant(anim ui.Animation, reduced bool) ui.Animation {
	if reduced {
		anim.Duration = 0
	}
	return anim
}
