// 本文件定义图上可点区域的外观与回调；真正的控件由引擎传入，图形包不依赖控件原语。
package figure

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PressArea 描述图上一块可点的区域：Style 决定位置与底色，Children 为空时只承接点击与悬停。
type PressArea struct {
	Key      string
	Label    func() string
	Radius   float32
	Disabled func() bool
	Style    []s.Attr
	OnClick  func()
	OnHover  func(in bool)
	Children func()
}

// PressFunc 按 PressArea 建出一个可点控件。
type PressFunc func(PressArea) ui.Element
