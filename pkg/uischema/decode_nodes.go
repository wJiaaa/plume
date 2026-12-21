// decode_nodes.go 实现 12 类原生轻槽位声明式节点的严格递归 JSON 解码器与深度/数量上限保护。
package uischema

import (
	"fmt"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

type nodeDecodeState struct {
	count    int
	maxNodes int
	maxDepth int
}

func (st *nodeDecodeState) nodeLimit() int {
	if st.maxNodes > 0 {
		return st.maxNodes
	}
	return MaxNodes
}

func (st *nodeDecodeState) depthLimit() int {
	if st.maxDepth > 0 {
		return st.maxDepth
	}
	return MaxNodeDepth
}

var nodeAllowedFields = map[NodeKind]map[string]bool{
	NodeText:  {"kind": true, "text": true, "tone": true, "muted": true, "mono": true, "presentation": true, "href": true, "tooltip": true},
	NodeBadge: {"kind": true, "text": true, "tone": true, "icon": true, "tooltip": true},
	NodeButton: {
		"kind": true, "id": true, "label": true, "style": true, "icon": true,
		"presentation": true, "tooltip": true, "disabled": true, "href": true, "requiresGesture": true,
	},
	NodeToggle: {
		"kind": true, "id": true, "label": true, "value": true, "presentation": true,
		"required": true, "disabled": true, "tooltip": true, "submitOnChange": true, "requiresGesture": true,
	},
	NodeInput: {
		"kind": true, "id": true, "label": true, "value": true, "icon": true, "presentation": true,
		"placeholder": true, "required": true, "disabled": true,
		"multiline": true, "secret": true, "tooltip": true, "bindState": true, "submitOnChange": true, "requiresGesture": true,
	},
	NodeNumber: {
		"kind": true, "id": true, "label": true, "value": true, "number": true,
		"required": true, "disabled": true, "tooltip": true, "submitOnChange": true, "requiresGesture": true,
	},
	NodeSelect: {
		"kind": true, "id": true, "label": true, "value": true, "options": true, "mono": true,
		"presentation": true, "required": true, "disabled": true, "tooltip": true, "submitOnChange": true, "requiresGesture": true,
	},
	NodeShortcut:  {"kind": true, "id": true, "label": true, "value": true, "placeholder": true, "tone": true, "disabled": true, "tooltip": true, "submitOnChange": true},
	NodeRow:       {"kind": true, "key": true, "gap": true, "align": true, "wrap": true, "children": true},
	NodeStack:     {"kind": true, "key": true, "gap": true, "align": true, "children": true},
	NodeProgress:  {"kind": true, "label": true, "value": true, "max": true, "tone": true, "indeterminate": true, "tooltip": true},
	NodeCallout:   {"kind": true, "key": true, "title": true, "text": true, "tone": true, "icon": true, "children": true},
	NodeDivider:   {"kind": true, "label": true},
	NodeKV:        {"kind": true, "key": true, "value": true, "tone": true, "mono": true, "icon": true, "href": true, "tooltip": true},
	NodeCardGrid:  {"kind": true, "cardGrid": true},
	NodeImage:     {"kind": true, "image": true, "tooltip": true},
	NodeFileDrop:  {"kind": true, "fileDrop": true, "disabled": true, "tooltip": true},
	NodeHeading:   {"kind": true, "text": true, "level": true, "tone": true, "icon": true, "tooltip": true},
	NodeStat:      {"kind": true, "stat": true, "tooltip": true},
	NodeTabs:      {"kind": true, "tabs": true},
	NodeTable:     {"kind": true, "table": true},
	NodeCodeView:  {"kind": true, "codeView": true, "tooltip": true},
	NodeDiffView:  {"kind": true, "diffView": true},
	NodeRichInput: {"kind": true, "richInput": true},
}

func decodeNodeList(arr *strictjson.Node, depth int, st *nodeDecodeState) ([]Node, error) {
	if arr.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("nodes must be an array")
	}
	if depth > st.depthLimit() {
		return nil, fmt.Errorf("node nesting depth exceeds %d", st.depthLimit())
	}
	if st.count+len(arr.Elems) > st.nodeLimit() {
		return nil, fmt.Errorf("total node count exceeds %d", st.nodeLimit())
	}
	out := make([]Node, len(arr.Elems))
	for i, elem := range arr.Elems {
		nd, err := decodeNode(elem, depth, st)
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out[i] = nd
	}
	return out, nil
}

func decodeNode(n *strictjson.Node, depth int, st *nodeDecodeState) (Node, error) {
	if depth > st.depthLimit() {
		return Node{}, fmt.Errorf("node nesting depth exceeds %d", st.depthLimit())
	}
	if st.count >= st.nodeLimit() {
		return Node{}, fmt.Errorf("total node count exceeds %d", st.nodeLimit())
	}
	st.count++

	if n.Kind != strictjson.KindObject {
		return Node{}, fmt.Errorf("node must be an object")
	}
	kindNode := n.Get("kind")
	if kindNode == nil {
		return Node{}, fmt.Errorf("node missing required property \"kind\"")
	}
	kindStr, err := kindNode.AsString()
	if err != nil {
		return Node{}, fmt.Errorf("node kind must be string")
	}
	kind := NodeKind(kindStr)
	allowed, ok := nodeAllowedFields[kind]
	if !ok {
		return Node{}, fmt.Errorf("unsupported node kind %q", kind)
	}
	for _, f := range n.Fields {
		if !allowed[f.Key] {
			return Node{}, fmt.Errorf("%s node does not allow property %q", kind, f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return Node{}, fmt.Errorf("%s node property %q must not be null", kind, f.Key)
		}
	}

	nd := Node{Kind: kind}
	switch kind {
	case NodeText, NodeBadge, NodeDivider, NodeKV, NodeProgress:
		return decodeDisplayNode(n, nd)
	case NodeButton, NodeToggle, NodeInput, NodeNumber, NodeSelect, NodeShortcut:
		return decodeControlNode(n, nd)
	case NodeRow, NodeStack, NodeCallout:
		return decodeContainerNode(n, nd, depth, st)
	case NodeCardGrid, NodeImage, NodeFileDrop:
		return decodeAtomicNode(n, nd)
	case NodeHeading, NodeStat, NodeTabs, NodeTable, NodeCodeView, NodeDiffView, NodeRichInput:
		return decodeRichNode(n, nd, depth, st)
	default:
		return Node{}, fmt.Errorf("unsupported node kind %q", kind)
	}
}

func decodeAtomicNode(n *strictjson.Node, nd Node) (Node, error) {
	if err := decodeCommonStringProps(n, &nd); err != nil {
		return Node{}, err
	}
	if err := decodeCommonBoolProps(n, &nd); err != nil {
		return Node{}, err
	}
	switch nd.Kind {
	case NodeCardGrid:
		cgNode := n.Get("cardGrid")
		if cgNode == nil {
			return Node{}, fmt.Errorf("card_grid node requires \"cardGrid\"")
		}
		spec, err := decodeCardGridSpec(cgNode)
		if err != nil {
			return Node{}, fmt.Errorf("cardGrid: %w", err)
		}
		nd.CardGrid = spec
	case NodeImage:
		imNode := n.Get("image")
		if imNode == nil {
			return Node{}, fmt.Errorf("image node requires \"image\"")
		}
		spec, err := decodeImageSpec(imNode)
		if err != nil {
			return Node{}, fmt.Errorf("image: %w", err)
		}
		nd.Image = spec
	case NodeFileDrop:
		fdNode := n.Get("fileDrop")
		if fdNode == nil {
			return Node{}, fmt.Errorf("file_drop node requires \"fileDrop\"")
		}
		spec, err := decodeFileDropSpec(fdNode)
		if err != nil {
			return Node{}, fmt.Errorf("fileDrop: %w", err)
		}
		nd.FileDrop = spec
	}
	return nd, nil
}

func decodeDisplayNode(n *strictjson.Node, nd Node) (Node, error) {
	if err := decodeCommonStringProps(n, &nd); err != nil {
		return Node{}, err
	}
	if err := decodeCommonBoolProps(n, &nd); err != nil {
		return Node{}, err
	}
	switch nd.Kind {
	case NodeText, NodeBadge:
		if n.Get("text") == nil {
			return Node{}, fmt.Errorf("%s node requires \"text\"", nd.Kind)
		}
	case NodeKV:
		if n.Get("key") == nil || n.Get("value") == nil {
			return Node{}, fmt.Errorf("kv node requires \"key\" and \"value\"")
		}
		valStr, err := n.Get("value").AsString()
		if err != nil {
			return Node{}, fmt.Errorf("kv node value must be string")
		}
		nd.Value = valStr
	case NodeProgress:
		if mn := n.Get("max"); mn != nil {
			mv, err := mn.AsFloat64()
			if err != nil || mv <= 0 || mv > MaxProgressMax {
				return Node{}, fmt.Errorf("progress max must be in (0..%d]", MaxProgressMax)
			}
			nd.Max = mv
		}
		if vn := n.Get("value"); vn != nil {
			vv, err := vn.AsFloat64()
			if err != nil {
				return Node{}, fmt.Errorf("progress value must be number")
			}
			nd.Value = vv
		} else if !nd.Indeterminate {
			return Node{}, fmt.Errorf("progress node requires \"value\" unless indeterminate is true")
		}
	}
	return nd, nil
}

func decodeControlNode(n *strictjson.Node, nd Node) (Node, error) {
	if err := decodeCommonStringProps(n, &nd); err != nil {
		return Node{}, err
	}
	if err := decodeCommonBoolProps(n, &nd); err != nil {
		return Node{}, err
	}
	allowEmptySelectLabel := nd.Kind == NodeSelect && nd.Presentation != ""
	if n.Get("id") == nil || (n.Get("label") == nil && !allowEmptySelectLabel) {
		return Node{}, fmt.Errorf("%s node requires \"id\" and \"label\"", nd.Kind)
	}
	switch nd.Kind {
	case NodeToggle:
		vn := n.Get("value")
		if vn == nil {
			return Node{}, fmt.Errorf("toggle node requires boolean \"value\"")
		}
		bv, err := vn.AsBool()
		if err != nil {
			return Node{}, fmt.Errorf("toggle value must be boolean")
		}
		nd.Value = bv
	case NodeInput, NodeShortcut:
		if vn := n.Get("value"); vn != nil {
			sv, err := vn.AsString()
			if err != nil {
				return Node{}, fmt.Errorf("%s value must be string", nd.Kind)
			}
			nd.Value = sv
		} else {
			nd.Value = ""
		}
	case NodeNumber:
		vn := n.Get("value")
		if vn == nil {
			return Node{}, fmt.Errorf("number node requires numeric \"value\"")
		}
		fv, err := vn.AsFloat64()
		if err != nil {
			return Node{}, fmt.Errorf("number value must be number")
		}
		nd.Value = fv
		nn := n.Get("number")
		if nn == nil {
			return Node{}, fmt.Errorf("number node requires \"number\" spec")
		}
		spec, err := decodeNumberSpec(nn)
		if err != nil {
			return Node{}, fmt.Errorf("number: %w", err)
		}
		nd.Number = spec
	case NodeSelect:
		vn := n.Get("value")
		if vn == nil {
			if nd.Presentation != "" && !nd.Required {
				nd.Value = ""
			} else {
				return Node{}, fmt.Errorf("select node requires \"value\"")
			}
		} else {
			sv, err := vn.AsString()
			if err != nil {
				return Node{}, fmt.Errorf("select value must be string")
			}
			nd.Value = sv
		}
		optNode := n.Get("options")
		if optNode == nil {
			return Node{}, fmt.Errorf("select node requires \"options\"")
		}
		opts, err := decodeOptionList(optNode)
		if err != nil {
			return Node{}, err
		}
		nd.Options = opts
	}
	return nd, nil
}

func decodeContainerNode(n *strictjson.Node, nd Node, depth int, st *nodeDecodeState) (Node, error) {
	if err := decodeCommonStringProps(n, &nd); err != nil {
		return Node{}, err
	}
	if err := decodeCommonBoolProps(n, &nd); err != nil {
		return Node{}, err
	}
	if gn := n.Get("gap"); gn != nil {
		gv, err := gn.AsInt64()
		if err != nil || gv < 0 || gv > MaxGapPx {
			return Node{}, fmt.Errorf("%s gap must be integer in [0..%d]", nd.Kind, MaxGapPx)
		}
		nd.Gap = int(gv)
	}
	if cn := n.Get("children"); cn != nil {
		children, err := decodeNodeList(cn, depth+1, st)
		if err != nil {
			return Node{}, fmt.Errorf("%s children: %w", nd.Kind, err)
		}
		nd.Children = children
	} else if nd.Kind == NodeRow || nd.Kind == NodeStack {
		return Node{}, fmt.Errorf("%s node requires \"children\"", nd.Kind)
	}
	return nd, nil
}

func decodeOptionList(optNode *strictjson.Node) ([]Option, error) {
	if optNode.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("select options must be an array")
	}
	if len(optNode.Elems) < 1 || len(optNode.Elems) > MaxDropdownOptions {
		return nil, fmt.Errorf("select options must contain 1..%d items", MaxDropdownOptions)
	}
	opts := make([]Option, len(optNode.Elems))
	for i, elem := range optNode.Elems {
		opt, err := decodeOptionNode(elem)
		if err != nil {
			return nil, fmt.Errorf("options[%d]: %w", i, err)
		}
		opts[i] = opt
	}
	return opts, nil
}

func decodeOptionNode(n *strictjson.Node) (Option, error) {
	if n.Kind != strictjson.KindObject {
		return Option{}, fmt.Errorf("option must be an object")
	}
	req := map[string]bool{"id": false, "label": false}
	for _, f := range n.Fields {
		if _, ok := req[f.Key]; !ok {
			return Option{}, fmt.Errorf("unknown option field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return Option{}, fmt.Errorf("option field %q must not be null", f.Key)
		}
		req[f.Key] = true
	}
	if !req["id"] || !req["label"] {
		return Option{}, fmt.Errorf("option requires id and label")
	}
	idStr, err := n.Get("id").AsString()
	if err != nil {
		return Option{}, fmt.Errorf("option id must be string")
	}
	labelStr, err := n.Get("label").AsString()
	if err != nil {
		return Option{}, fmt.Errorf("option label must be string")
	}
	return Option{ID: idStr, Label: labelStr}, nil
}

func decodeNumberSpec(n *strictjson.Node) (*NumberSpec, error) {
	if n.Kind != strictjson.KindObject {
		return nil, fmt.Errorf("must be an object")
	}
	allowed := map[string]bool{
		"min":          false,
		"max":          false,
		"step":         false,
		"unit":         false,
		"width":        false,
		"hideSteppers": false,
	}
	for _, f := range n.Fields {
		if _, ok := allowed[f.Key]; !ok {
			return nil, fmt.Errorf("unknown field %q", f.Key)
		}
		if f.Value.Kind == strictjson.KindNull {
			return nil, fmt.Errorf("field %q must not be null", f.Key)
		}
		allowed[f.Key] = true
	}
	if !allowed["min"] || !allowed["max"] {
		return nil, fmt.Errorf("requires \"min\" and \"max\"")
	}
	minV, err := n.Get("min").AsFloat64()
	if err != nil {
		return nil, fmt.Errorf("min must be number")
	}
	maxV, err := n.Get("max").AsFloat64()
	if err != nil {
		return nil, fmt.Errorf("max must be number")
	}
	spec := &NumberSpec{Min: minV, Max: maxV}
	if sn := n.Get("step"); sn != nil {
		sv, err := sn.AsFloat64()
		if err != nil {
			return nil, fmt.Errorf("step must be number")
		}
		spec.Step = sv
	}
	if un := n.Get("unit"); un != nil {
		uv, err := un.AsString()
		if err != nil {
			return nil, fmt.Errorf("unit must be string")
		}
		spec.Unit = uv
	}
	if wn := n.Get("width"); wn != nil {
		wv, err := wn.AsInt64()
		if err != nil {
			return nil, fmt.Errorf("width must be integer")
		}
		spec.Width = int(wv)
	}
	if hn := n.Get("hideSteppers"); hn != nil {
		hv, err := hn.AsBool()
		if err != nil {
			return nil, fmt.Errorf("hideSteppers must be boolean")
		}
		spec.HideSteppers = hv
	}
	return spec, nil
}

func decodeCommonStringProps(n *strictjson.Node, nd *Node) error {
	pairs := []struct {
		key string
		dst *string
	}{
		{"id", &nd.ID},
		{"label", &nd.Label},
		{"key", &nd.Key},
		{"title", &nd.Title},
		{"text", &nd.Text},
		{"placeholder", &nd.Placeholder},
		{"tooltip", &nd.Tooltip},
		{"icon", &nd.Icon},
		{"href", &nd.Href},
		{"align", &nd.Align},
		{"presentation", &nd.Presentation},
		{"bindState", &nd.BindState},
	}
	for _, p := range pairs {
		if f := n.Get(p.key); f != nil {
			s, err := f.AsString()
			if err != nil {
				return fmt.Errorf("%s property %q must be string", nd.Kind, p.key)
			}
			*p.dst = s
		}
	}
	if tn := n.Get("tone"); tn != nil {
		s, err := tn.AsString()
		if err != nil {
			return fmt.Errorf("%s property \"tone\" must be string", nd.Kind)
		}
		nd.Tone = Tone(s)
	}
	if sn := n.Get("style"); sn != nil {
		s, err := sn.AsString()
		if err != nil {
			return fmt.Errorf("%s property \"style\" must be string", nd.Kind)
		}
		nd.Style = ActionStyle(s)
	}
	return nil
}

func decodeCommonBoolProps(n *strictjson.Node, nd *Node) error {
	pairs := []struct {
		key string
		dst *bool
	}{
		{"required", &nd.Required},
		{"disabled", &nd.Disabled},
		{"muted", &nd.Muted},
		{"mono", &nd.Mono},
		{"multiline", &nd.Multiline},
		{"secret", &nd.Secret},
		{"indeterminate", &nd.Indeterminate},
		{"requiresGesture", &nd.RequiresGesture},
		{"submitOnChange", &nd.SubmitOnChange},
		{"wrap", &nd.Wrap},
	}
	for _, p := range pairs {
		if f := n.Get(p.key); f != nil {
			b, err := f.AsBool()
			if err != nil {
				return fmt.Errorf("%s property %q must be boolean", nd.Kind, p.key)
			}
			*p.dst = b
		}
	}
	return nil
}
