// validate_nodes.go 实现 12 类原生轻槽位声明式节点的递归结构校验、全局控件 ID 去重与跨类字段防护。
package uischema

import (
	"fmt"
	"math"
)

type docValidateState struct {
	totalNodes       int
	controlCount     int
	interactiveCount int
	cardGridItems    int
	diffAnnotations  int
	maxNodes         int
	maxDepth         int
	maxControls      int
	controlIDs       map[string]struct{}
}

func (st *docValidateState) nodeLimit() int {
	if st.maxNodes > 0 {
		return st.maxNodes
	}
	return MaxNodes
}

func (st *docValidateState) depthLimit() int {
	if st.maxDepth > 0 {
		return st.maxDepth
	}
	return MaxNodeDepth
}

func (st *docValidateState) controlLimit() int {
	if st.maxControls > 0 {
		return st.maxControls
	}
	return MaxControls
}

func validateNodeSlice(nodes []Node, depth int, prefix string, st *docValidateState) error {
	if depth > st.depthLimit() {
		return fmt.Errorf("%s: node nesting depth exceeds %d", prefix, st.depthLimit())
	}
	for i, nd := range nodes {
		path := fmt.Sprintf("%s[%d]", prefix, i)
		if err := validateNode(nd, depth, path, st); err != nil {
			return err
		}
	}
	return nil
}

func validateNode(n Node, depth int, path string, st *docValidateState) error {
	if depth > st.depthLimit() {
		return fmt.Errorf("%s: node nesting depth exceeds %d", path, st.depthLimit())
	}
	st.totalNodes++
	if st.totalNodes > st.nodeLimit() {
		return fmt.Errorf("%s: total node count exceeds %d", path, st.nodeLimit())
	}
	if !n.Kind.Valid() {
		return fmt.Errorf("%s: unsupported node kind %q", path, n.Kind)
	}
	if err := checkDisallowedNodeFields(n, path); err != nil {
		return err
	}
	if n.Tone != "" && !n.Tone.Valid() {
		return fmt.Errorf("%s: unsupported tone %q", path, n.Tone)
	}
	if n.Style != "" && !n.Style.Valid() {
		return fmt.Errorf("%s: unsupported style %q", path, n.Style)
	}
	if n.Icon != "" && !isValidIcon(n.Icon) {
		return fmt.Errorf("%s: invalid icon %q", path, n.Icon)
	}
	if n.Tooltip != "" && !isValidTooltip(n.Tooltip) {
		return fmt.Errorf("%s: invalid tooltip", path)
	}
	if n.Href != "" && !isValidSafeURI(n.Href) {
		return fmt.Errorf("%s: unsafe href %q", path, n.Href)
	}
	if n.Kind.IsControl() {
		if err := registerControlID(n.ID, path, st); err != nil {
			return err
		}
	}

	switch n.Kind {
	case NodeText:
		if !isValidText(n.Text) {
			return fmt.Errorf("%s: invalid text content", path)
		}
		if n.Presentation != "" && n.Presentation != "caption" {
			return fmt.Errorf("%s: text has unsupported presentation %q", path, n.Presentation)
		}
	case NodeBadge:
		if !isValidLabel(n.Text) {
			return fmt.Errorf("%s: badge text must be valid label (1..%d runes)", path, MaxLabelRunes)
		}
	case NodeButton:
		if !isValidLabel(n.Label) {
			return fmt.Errorf("%s: button %q invalid label", path, n.ID)
		}
		switch n.Presentation {
		case "":
		case "icon":
			if n.Icon == "" {
				return fmt.Errorf("%s: icon button %q requires icon", path, n.ID)
			}
		default:
			return fmt.Errorf("%s: button %q has unsupported presentation %q", path, n.ID, n.Presentation)
		}
	case NodeToggle:
		if !isValidLabel(n.Label) {
			return fmt.Errorf("%s: toggle %q invalid label", path, n.ID)
		}
		if n.Presentation != "" && n.Presentation != "switch" {
			return fmt.Errorf("%s: toggle %q has unsupported presentation %q", path, n.ID, n.Presentation)
		}
		if _, ok := n.Value.(bool); !ok {
			return fmt.Errorf("%s: toggle %q value must be boolean", path, n.ID)
		}
	case NodeInput:
		return validateInputNode(n, path)
	case NodeNumber:
		return validateNumberNode(n, path)
	case NodeSelect:
		return validateSelectNode(n, path)
	case NodeShortcut:
		return validateShortcutNode(n, path)
	case NodeRow, NodeStack:
		return validateLayoutNode(n, depth, path, st)
	case NodeProgress:
		return validateProgressNode(n, path)
	case NodeCallout:
		return validateCalloutNode(n, depth, path, st)
	case NodeDivider:
		if n.Label != "" && !isValidLabel(n.Label) {
			return fmt.Errorf("%s: divider label invalid", path)
		}
	case NodeKV:
		if !isValidLabel(n.Key) {
			return fmt.Errorf("%s: kv key invalid", path)
		}
		val, ok := n.Value.(string)
		if !ok || !isValidText(val) {
			return fmt.Errorf("%s: kv value must be valid string", path)
		}
	case NodeCardGrid:
		return validateCardGridNode(n, path, st)
	case NodeImage:
		return validateImageNode(n, path)
	case NodeFileDrop:
		return validateFileDropNode(n, path, st)
	case NodeHeading:
		return validateHeadingNode(n, path)
	case NodeStat:
		return validateStatNode(n, path)
	case NodeTabs:
		return validateTabsNode(n, depth, path, st)
	case NodeTable:
		return validateTableNode(n, path, st)
	case NodeCodeView:
		return validateCodeViewNode(n, path)
	case NodeDiffView:
		return validateDiffViewNode(n, path, st)
	case NodeRichInput:
		return validateRichInputNode(n, path, st)
	}
	return nil
}

func registerControlID(id, path string, st *docValidateState) error {
	if !isValidID(id) {
		return fmt.Errorf("%s: invalid control id %q", path, id)
	}
	st.controlCount++
	if st.controlCount > st.controlLimit() {
		return fmt.Errorf("%s: total control count exceeds %d", path, st.controlLimit())
	}
	return registerInteractiveID(id, path, st)
}

func registerInteractiveID(id, path string, st *docValidateState) error {
	if !isValidID(id) {
		return fmt.Errorf("%s: invalid interactive target id %q", path, id)
	}
	st.interactiveCount++
	if st.interactiveCount > MaxInteractiveTargets {
		return fmt.Errorf("%s: total interactive targets exceeds %d", path, MaxInteractiveTargets)
	}
	if _, dup := st.controlIDs[id]; dup {
		return fmt.Errorf("%s: duplicate control id %q", path, id)
	}
	st.controlIDs[id] = struct{}{}
	return nil
}

func validateInputNode(n Node, path string) error {
	if !isValidLabel(n.Label) {
		return fmt.Errorf("%s: input %q invalid label", path, n.ID)
	}
	switch n.Presentation {
	case "":
	case "inline":
		if n.Multiline || n.Secret {
			return fmt.Errorf("%s: inline input %q cannot be multiline or secret", path, n.ID)
		}
	default:
		return fmt.Errorf("%s: input %q has unsupported presentation %q", path, n.ID, n.Presentation)
	}
	if n.Placeholder != "" && !isValidTooltip(n.Placeholder) {
		return fmt.Errorf("%s: input %q invalid placeholder", path, n.ID)
	}
	if n.BindState != "" && !isValidID(n.BindState) {
		return fmt.Errorf("%s: input %q invalid bindState %q", path, n.ID, n.BindState)
	}
	if n.Value != nil {
		s, ok := n.Value.(string)
		if !ok || !isValidText(s) {
			return fmt.Errorf("%s: input %q value must be valid string", path, n.ID)
		}
	}
	return nil
}

func validateNumberNode(n Node, path string) error {
	if !isValidLabel(n.Label) {
		return fmt.Errorf("%s: number %q invalid label", path, n.ID)
	}
	if n.Number == nil {
		return fmt.Errorf("%s: number %q requires number spec", path, n.ID)
	}
	sp := n.Number
	if math.IsNaN(sp.Min) || math.IsInf(sp.Min, 0) || math.IsNaN(sp.Max) || math.IsInf(sp.Max, 0) || sp.Min > sp.Max {
		return fmt.Errorf("%s: number %q min/max bounds are invalid", path, n.ID)
	}
	if math.IsNaN(sp.Step) || math.IsInf(sp.Step, 0) || sp.Step < 0 {
		return fmt.Errorf("%s: number %q step must be finite non-negative", path, n.ID)
	}
	if sp.Unit != "" && !isValidLabel(sp.Unit) {
		return fmt.Errorf("%s: number %q invalid unit", path, n.ID)
	}
	if sp.Width < 0 || sp.Width > 400 {
		return fmt.Errorf("%s: number %q width %d out of range [0..400]", path, n.ID, sp.Width)
	}
	v, ok := n.NumberValue()
	if !ok {
		return fmt.Errorf("%s: number %q value must be a finite number", path, n.ID)
	}
	if v < sp.Min || v > sp.Max {
		return fmt.Errorf("%s: number %q value %v out of range [%v..%v]", path, n.ID, v, sp.Min, sp.Max)
	}
	return nil
}

func validateShortcutNode(n Node, path string) error {
	if !isValidLabel(n.Label) {
		return fmt.Errorf("%s: shortcut %q invalid label", path, n.ID)
	}
	if n.Placeholder != "" && !isValidTooltip(n.Placeholder) {
		return fmt.Errorf("%s: shortcut %q invalid placeholder", path, n.ID)
	}
	if n.Value != nil {
		s, ok := n.Value.(string)
		if !ok || (s != "" && !isValidLabel(s)) {
			return fmt.Errorf("%s: shortcut %q value must be valid accelerator string", path, n.ID)
		}
	}
	return nil
}

func validateSelectNode(n Node, path string) error {
	if n.Presentation == "" {
		if !isValidLabel(n.Label) {
			return fmt.Errorf("%s: select %q invalid label", path, n.ID)
		}
	} else if n.Label != "" && !isValidLabel(n.Label) {
		return fmt.Errorf("%s: select %q invalid label", path, n.ID)
	}
	minOpts, maxOpts := 1, MaxOptions
	switch n.Presentation {
	case "":
	case "segmented":
		minOpts, maxOpts = 2, 5
	case "chips":
		minOpts, maxOpts = 2, 16
	case "dropdown":
		minOpts, maxOpts = 1, MaxDropdownOptions
	default:
		return fmt.Errorf("%s: select %q has unsupported presentation %q", path, n.ID, n.Presentation)
	}
	if len(n.Options) < minOpts || len(n.Options) > maxOpts {
		return fmt.Errorf("%s: select %q requires %d..%d options", path, n.ID, minOpts, maxOpts)
	}
	seenOpts := make(map[string]struct{}, len(n.Options))
	for j, opt := range n.Options {
		if !isValidID(opt.ID) {
			return fmt.Errorf("%s.options[%d]: invalid option id %q", path, j, opt.ID)
		}
		if _, dup := seenOpts[opt.ID]; dup {
			return fmt.Errorf("%s: duplicate option id %q", path, opt.ID)
		}
		seenOpts[opt.ID] = struct{}{}
		if !isValidLabel(opt.Label) {
			return fmt.Errorf("%s: option %q invalid label", path, opt.ID)
		}
	}
	if n.Presentation != "" && !n.Required && (n.Value == nil || n.Value == "") {
		return nil
	}
	val, ok := n.Value.(string)
	if !ok || !isValidID(val) {
		return fmt.Errorf("%s: select %q value must be a valid option id", path, n.ID)
	}
	if _, exists := seenOpts[val]; !exists {
		return fmt.Errorf("%s: select %q value %q is not in declared options", path, n.ID, val)
	}
	return nil
}

func validateLayoutNode(n Node, depth int, path string, st *docValidateState) error {
	if n.Key != "" && !isValidID(n.Key) {
		return fmt.Errorf("%s: invalid container key %q", path, n.Key)
	}
	if n.Gap < 0 || n.Gap > MaxGapPx {
		return fmt.Errorf("%s: gap %d out of range [0..%d]", path, n.Gap, MaxGapPx)
	}
	if !isValidAlign(n.Align) {
		return fmt.Errorf("%s: unsupported align %q", path, n.Align)
	}
	if len(n.Children) == 0 {
		return fmt.Errorf("%s: %s node requires at least one child", path, n.Kind)
	}
	return validateNodeSlice(n.Children, depth+1, path+".children", st)
}

func validateProgressNode(n Node, path string) error {
	if n.Label != "" && !isValidLabel(n.Label) {
		return fmt.Errorf("%s: progress label invalid", path)
	}
	if math.IsNaN(n.Max) || math.IsInf(n.Max, 0) || n.Max < 0 || n.Max > MaxProgressMax {
		return fmt.Errorf("%s: progress max out of range", path)
	}
	maxVal := n.EffectiveMax()
	if n.Indeterminate {
		if n.Value != nil {
			v, ok := n.NumberValue()
			if !ok || v < 0 || v > maxVal {
				return fmt.Errorf("%s: progress value out of range [0..%v]", path, maxVal)
			}
		}
		return nil
	}
	v, ok := n.NumberValue()
	if !ok {
		return fmt.Errorf("%s: progress value must be a finite number", path)
	}
	if v < 0 || v > maxVal {
		return fmt.Errorf("%s: progress value %v out of range [0..%v]", path, v, maxVal)
	}
	return nil
}

func validateCalloutNode(n Node, depth int, path string, st *docValidateState) error {
	if n.Key != "" && !isValidID(n.Key) {
		return fmt.Errorf("%s: invalid callout key %q", path, n.Key)
	}
	if n.Title != "" && !isValidLabel(n.Title) {
		return fmt.Errorf("%s: callout title invalid", path)
	}
	if n.Text != "" && !isValidText(n.Text) {
		return fmt.Errorf("%s: callout text invalid", path)
	}
	if n.Text == "" && len(n.Children) == 0 {
		return fmt.Errorf("%s: callout requires text or children", path)
	}
	if len(n.Children) > 0 {
		return validateNodeSlice(n.Children, depth+1, path+".children", st)
	}
	return nil
}

// checkDisallowedNodeFields 防止 Go 结构体直接构造时向节点写入不属于其白名单的跨类属性。
func checkDisallowedNodeFields(n Node, path string) error {
	allowed := nodeAllowedFields[n.Kind]
	checks := []struct {
		name string
		set  bool
	}{
		{"id", n.ID != ""},
		{"label", n.Label != ""},
		{"key", n.Key != ""},
		{"title", n.Title != ""},
		{"text", n.Text != ""},
		{"placeholder", n.Placeholder != ""},
		{"tooltip", n.Tooltip != ""},
		{"icon", n.Icon != ""},
		{"href", n.Href != ""},
		{"tone", n.Tone != ""},
		{"style", n.Style != ""},
		{"value", n.Value != nil},
		{"max", n.Max != 0},
		{"indeterminate", n.Indeterminate},
		{"required", n.Required},
		{"disabled", n.Disabled},
		{"muted", n.Muted},
		{"mono", n.Mono},
		{"multiline", n.Multiline},
		{"secret", n.Secret},
		{"requiresGesture", n.RequiresGesture},
		{"submitOnChange", n.SubmitOnChange},
		{"gap", n.Gap != 0},
		{"align", n.Align != ""},
		{"wrap", n.Wrap},
		{"presentation", n.Presentation != ""},
		{"bindState", n.BindState != ""},
		{"level", n.Level != 0},
		{"options", len(n.Options) > 0},
		{"children", len(n.Children) > 0},
		{"number", n.Number != nil},
		{"cardGrid", n.CardGrid != nil},
		{"image", n.Image != nil},
		{"fileDrop", n.FileDrop != nil},
		{"stat", n.Stat != nil},
		{"tabs", n.Tabs != nil},
		{"table", n.Table != nil},
		{"codeView", n.CodeView != nil},
		{"diffView", n.DiffView != nil},
		{"richInput", n.RichInput != nil},
	}
	for _, c := range checks {
		if c.set && !allowed[c.name] {
			return fmt.Errorf("%s: %s node must not set %q", path, n.Kind, c.name)
		}
	}
	return nil
}
