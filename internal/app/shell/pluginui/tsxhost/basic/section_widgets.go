// section_widgets.go 1:1 封装基座设置与配置页分子组件 internal/ui/molecules/table：
// <PlumeSectionHeader>、<PlumeSectionBlock>（含 <PlumeSectionSlot>）与 <PlumeSettingRow>，确保视觉与全站设置页完全一致。
package basic

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
)

const (
	sectionSlotAction = "action"
	sectionSlotBody   = "body"
)

// sectionSlotRouter 在单个 TSX 表面内同步路由 <PlumeSectionSlot name="action"|"body">，
// 实例归属单表面且仅在 UI 主线程访问，零包级全局可变状态。
type sectionSlotRouter struct {
	active string
}

func (sr *sectionSlotRouter) withTarget(target string, fn func()) {
	if sr == nil {
		fn()
		return
	}
	prev := sr.active
	sr.active = target
	defer func() { sr.active = prev }()
	fn()
}

type plumeSectionHeaderProps struct {
	Title string `json:"title,omitempty"`
}

type plumeSectionBlockProps struct {
	Title     string `json:"title,omitempty"`
	HasAction bool   `json:"hasAction,omitempty"`
}

type plumeSectionSlotProps struct {
	Name string `json:"name"`
}

type plumeSettingRowProps struct {
	Icon   string `json:"icon,omitempty"`
	Title  string `json:"title,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func mountPlumeSectionSlot(p tsx.Props, h Hooks) {
	want := strings.ToLower(strings.TrimSpace(p.String("name")))
	if h.sectionSlots == nil || h.sectionSlots.active == "" || want != h.sectionSlots.active {
		return
	}
	p.MountChildren()
}

func mountPlumeSectionHeader(p tsx.Props) {
	var titleFn func() string
	if p.Has("title") {
		titleFn = p.StringFunc("title")
	}
	table.SectionHeader(titleFn, func() {
		p.MountChildren()
	})
}

func mountPlumeSectionBlock(p tsx.Props, h Hooks) {
	var titleFn func() string
	if p.Has("title") {
		titleFn = p.StringFunc("title")
	}
	if p.Bool("hasAction", false) {
		table.SectionBlock(
			titleFn,
			func() { h.sectionSlots.withTarget(sectionSlotAction, p.MountChildren) },
			func() { h.sectionSlots.withTarget(sectionSlotBody, p.MountChildren) },
		)
		return
	}
	table.SectionBlock(titleFn, nil, func() {
		p.MountChildren()
	})
}

func mountPlumeSettingRow(p tsx.Props) {
	iconFn := p.StringFunc("icon")
	var titleFn, detailFn func() string
	if p.Has("title") {
		titleFn = p.StringFunc("title")
	}
	if p.Has("detail") {
		detailFn = p.StringFunc("detail")
	}
	ui.DynamicOn(iconFn, func(iconName string) {
		var icon *ui.SVG
		if trimmed := strings.TrimSpace(iconName); trimmed != "" {
			icon = icons.ByName(trimmed)
		}
		table.SettingRow(icon, titleFn, detailFn, func() {
			p.MountChildren()
		})
	})
}
