// surface_containers.go 定义侧栏底槽（FooterSpec）的声明式契约、严格解码与校验。
package uischema

import (
	"fmt"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// FooterSpec 描述 sidebar_footer_item 槽位的底栏图标按钮与悬停浮层头部元信息。
type FooterSpec struct {
	Icon                        string `json:"icon,omitempty"`
	Label                       string `json:"label,omitempty"`
	Tooltip                     string `json:"tooltip,omitempty"`
	ClickActionID               string `json:"clickActionId,omitempty"`
	PopoverTitle                string `json:"popoverTitle,omitempty"`
	PopoverWidth                int    `json:"popoverWidth,omitempty"`
	PopoverMaxHeight            int    `json:"popoverMaxHeight,omitempty"`
	HeaderActionLabel           string `json:"headerActionLabel,omitempty"`
	HeaderActionID              string `json:"headerActionId,omitempty"`
	HeaderActionRequiresGesture bool   `json:"headerActionRequiresGesture,omitempty"`
}

// Clone 返回 FooterSpec 的值拷贝副本。
func (f *FooterSpec) Clone() *FooterSpec {
	if f == nil {
		return nil
	}
	cp := *f
	return &cp
}

func decodeFooterSpec(n *strictjson.Node) (*FooterSpec, error) {
	opt := []string{
		"icon", "label", "tooltip", "clickActionId",
		"popoverTitle", "popoverWidth", "popoverMaxHeight",
		"headerActionLabel", "headerActionId", "headerActionRequiresGesture",
	}
	if err := n.CheckObjectFields(nil, opt); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	out := &FooterSpec{
		Icon:                        r.OptStr("icon"),
		Label:                       r.OptStr("label"),
		Tooltip:                     r.OptStr("tooltip"),
		ClickActionID:               r.OptStr("clickActionId"),
		PopoverTitle:                r.OptStr("popoverTitle"),
		HeaderActionLabel:           r.OptStr("headerActionLabel"),
		HeaderActionID:              r.OptStr("headerActionId"),
		HeaderActionRequiresGesture: r.OptBool("headerActionRequiresGesture"),
	}
	if r.Err != nil {
		return nil, r.Err
	}
	if v, ok, err := n.OptInt64("popoverWidth"); err != nil {
		return nil, fmt.Errorf("popoverWidth: %w", err)
	} else if ok {
		out.PopoverWidth = int(v)
	}
	if v, ok, err := n.OptInt64("popoverMaxHeight"); err != nil {
		return nil, fmt.Errorf("popoverMaxHeight: %w", err)
	} else if ok {
		out.PopoverMaxHeight = int(v)
	}
	return out, nil
}

func validateFooterSpec(f *FooterSpec, st *docValidateState) error {
	if f.Icon != "" && !isValidIcon(f.Icon) {
		return fmt.Errorf("footer: invalid icon %q", f.Icon)
	}
	if f.Label != "" && !isValidLabel(f.Label) {
		return fmt.Errorf("footer: invalid label")
	}
	if f.Tooltip != "" && !isValidTooltip(f.Tooltip) {
		return fmt.Errorf("footer: invalid tooltip")
	}
	if f.PopoverTitle != "" && !isValidLabel(f.PopoverTitle) {
		return fmt.Errorf("footer: invalid popoverTitle")
	}
	if f.PopoverWidth != 0 && (f.PopoverWidth < 200 || f.PopoverWidth > 560) {
		return fmt.Errorf("footer: popoverWidth %d out of range [200..560]", f.PopoverWidth)
	}
	if f.PopoverMaxHeight != 0 && (f.PopoverMaxHeight < 160 || f.PopoverMaxHeight > 640) {
		return fmt.Errorf("footer: popoverMaxHeight %d out of range [160..640]", f.PopoverMaxHeight)
	}
	if f.ClickActionID != "" {
		if err := registerInteractiveID(f.ClickActionID, "footer.clickActionId", st); err != nil {
			return err
		}
	}
	if (f.HeaderActionLabel != "") != (f.HeaderActionID != "") {
		return fmt.Errorf("footer: headerActionLabel and headerActionId must be set together")
	}
	if f.HeaderActionLabel != "" {
		if !isValidLabel(f.HeaderActionLabel) {
			return fmt.Errorf("footer: invalid headerActionLabel")
		}
		if err := registerInteractiveID(f.HeaderActionID, "footer.headerActionId", st); err != nil {
			return err
		}
	}
	return nil
}
