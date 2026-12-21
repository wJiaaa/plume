// rich_nodes_codec.go 实现 7 类通用原生节点的严格 JSON 解码器（校验规则见 rich_nodes_validate.go）。
package uischema

import (
	"fmt"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func decodeRichNode(n *strictjson.Node, nd Node, depth int, st *nodeDecodeState) (Node, error) {
	if err := decodeCommonStringProps(n, &nd); err != nil {
		return Node{}, err
	}
	if err := decodeCommonBoolProps(n, &nd); err != nil {
		return Node{}, err
	}
	switch nd.Kind {
	case NodeHeading:
		if n.Get("text") == nil {
			return Node{}, fmt.Errorf("heading node requires \"text\"")
		}
		if lv, ok, err := n.OptInt64("level"); err != nil {
			return Node{}, fmt.Errorf("heading level: %w", err)
		} else if ok {
			nd.Level = int(lv)
		}
	case NodeStat:
		sn := n.Get("stat")
		if sn == nil {
			return Node{}, fmt.Errorf("stat node requires \"stat\"")
		}
		spec, err := decodeStatSpec(sn)
		if err != nil {
			return Node{}, fmt.Errorf("stat: %w", err)
		}
		nd.Stat = spec
	case NodeTabs:
		tn := n.Get("tabs")
		if tn == nil {
			return Node{}, fmt.Errorf("tabs node requires \"tabs\"")
		}
		spec, err := decodeTabsSpec(tn, depth, st)
		if err != nil {
			return Node{}, fmt.Errorf("tabs: %w", err)
		}
		nd.Tabs = spec
	case NodeTable:
		tn := n.Get("table")
		if tn == nil {
			return Node{}, fmt.Errorf("table node requires \"table\"")
		}
		spec, err := decodeTableSpec(tn)
		if err != nil {
			return Node{}, fmt.Errorf("table: %w", err)
		}
		nd.Table = spec
	case NodeCodeView:
		cn := n.Get("codeView")
		if cn == nil {
			return Node{}, fmt.Errorf("code_view node requires \"codeView\"")
		}
		spec, err := decodeCodeViewSpec(cn)
		if err != nil {
			return Node{}, fmt.Errorf("codeView: %w", err)
		}
		nd.CodeView = spec
	case NodeDiffView:
		dn := n.Get("diffView")
		if dn == nil {
			return Node{}, fmt.Errorf("diff_view node requires \"diffView\"")
		}
		spec, err := decodeDiffViewSpec(dn)
		if err != nil {
			return Node{}, fmt.Errorf("diffView: %w", err)
		}
		nd.DiffView = spec
	case NodeRichInput:
		rn := n.Get("richInput")
		if rn == nil {
			return Node{}, fmt.Errorf("rich_input node requires \"richInput\"")
		}
		spec, err := decodeRichInputSpec(rn)
		if err != nil {
			return Node{}, fmt.Errorf("richInput: %w", err)
		}
		nd.RichInput = spec
	default:
		return Node{}, fmt.Errorf("unsupported rich node kind %q", nd.Kind)
	}
	return nd, nil
}

func decodeStatSpec(n *strictjson.Node) (*StatSpec, error) {
	if err := n.CheckObjectFields([]string{"label", "value"}, []string{"delta", "tone", "icon", "mono"}); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	spec := &StatSpec{
		Label: r.ReqStr("label"),
		Value: r.ReqStr("value"),
		Delta: r.OptStr("delta"),
		Tone:  Tone(r.OptStr("tone")),
		Icon:  r.OptStr("icon"),
		Mono:  r.OptBool("mono"),
	}
	return spec, r.Err
}

func decodeTabsSpec(n *strictjson.Node, depth int, st *nodeDecodeState) (*TabsSpec, error) {
	opt := []string{"id", "active", "bindState", "submitOnChange"}
	if err := n.CheckObjectFields([]string{"items"}, opt); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	spec := &TabsSpec{
		ID:             r.OptStr("id"),
		Active:         r.OptStr("active"),
		BindState:      r.OptStr("bindState"),
		SubmitOnChange: r.OptBool("submitOnChange"),
	}
	if r.Err != nil {
		return nil, r.Err
	}
	itemsNode := n.Get("items")
	if itemsNode == nil || itemsNode.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("tabs requires array items")
	}
	if len(itemsNode.Elems) < 1 || len(itemsNode.Elems) > MaxTabs {
		return nil, fmt.Errorf("tabs items must contain 1..%d entries", MaxTabs)
	}
	spec.Items = make([]TabSpec, len(itemsNode.Elems))
	for i, elem := range itemsNode.Elems {
		tab, err := decodeTabSpec(elem, depth, st)
		if err != nil {
			return nil, fmt.Errorf("items[%d]: %w", i, err)
		}
		spec.Items[i] = tab
	}
	return spec, nil
}

func decodeTabSpec(n *strictjson.Node, depth int, st *nodeDecodeState) (TabSpec, error) {
	if err := n.CheckObjectFields([]string{"id", "label", "children"}, []string{"icon", "badge"}); err != nil {
		return TabSpec{}, err
	}
	r := strictjson.FieldReader{Node: n}
	tab := TabSpec{
		ID:    r.ReqStr("id"),
		Label: r.ReqStr("label"),
		Icon:  r.OptStr("icon"),
		Badge: r.OptStr("badge"),
	}
	if r.Err != nil {
		return TabSpec{}, r.Err
	}
	children, err := decodeNodeList(n.Get("children"), depth+1, st)
	if err != nil {
		return TabSpec{}, fmt.Errorf("children: %w", err)
	}
	tab.Children = children
	return tab, nil
}

func decodeTableSpec(n *strictjson.Node) (*TableSpec, error) {
	if err := n.CheckObjectFields([]string{"columns", "rows"}, []string{"filterBy", "emptyText", "compact"}); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	spec := &TableSpec{
		FilterBy:  r.OptStr("filterBy"),
		EmptyText: r.OptStr("emptyText"),
		Compact:   r.OptBool("compact"),
	}
	if r.Err != nil {
		return nil, r.Err
	}
	colsNode := n.Get("columns")
	if colsNode == nil || colsNode.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("table requires array columns")
	}
	if len(colsNode.Elems) < 1 || len(colsNode.Elems) > MaxTableColumns {
		return nil, fmt.Errorf("table columns must contain 1..%d entries", MaxTableColumns)
	}
	spec.Columns = make([]TableColumn, len(colsNode.Elems))
	for i, elem := range colsNode.Elems {
		col, err := decodeTableColumn(elem)
		if err != nil {
			return nil, fmt.Errorf("columns[%d]: %w", i, err)
		}
		spec.Columns[i] = col
	}
	rowsNode := n.Get("rows")
	if rowsNode == nil || rowsNode.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("table requires array rows")
	}
	if len(rowsNode.Elems) > MaxTableRows {
		return nil, fmt.Errorf("table rows exceeds %d", MaxTableRows)
	}
	spec.Rows = make([]TableRow, len(rowsNode.Elems))
	for i, elem := range rowsNode.Elems {
		row, err := decodeTableRow(elem)
		if err != nil {
			return nil, fmt.Errorf("rows[%d]: %w", i, err)
		}
		spec.Rows[i] = row
	}
	return spec, nil
}

func decodeTableColumn(n *strictjson.Node) (TableColumn, error) {
	if err := n.CheckObjectFields([]string{"id", "title"}, []string{"align", "width", "sortable", "mono"}); err != nil {
		return TableColumn{}, err
	}
	r := strictjson.FieldReader{Node: n}
	col := TableColumn{
		ID:       r.ReqStr("id"),
		Title:    r.ReqStr("title"),
		Align:    r.OptStr("align"),
		Sortable: r.OptBool("sortable"),
		Mono:     r.OptBool("mono"),
	}
	if r.Err != nil {
		return TableColumn{}, r.Err
	}
	if v, ok, err := n.OptInt64("width"); err != nil {
		return TableColumn{}, fmt.Errorf("width: %w", err)
	} else if ok {
		col.Width = int(v)
	}
	return col, nil
}

func decodeTableRow(n *strictjson.Node) (TableRow, error) {
	if err := n.CheckObjectFields([]string{"id", "cells"}, []string{"tone", "actionId", "requiresGesture"}); err != nil {
		return TableRow{}, err
	}
	r := strictjson.FieldReader{Node: n}
	row := TableRow{
		ID:              r.ReqStr("id"),
		Tone:            Tone(r.OptStr("tone")),
		ActionID:        r.OptStr("actionId"),
		RequiresGesture: r.OptBool("requiresGesture"),
	}
	if r.Err != nil {
		return TableRow{}, r.Err
	}
	cellsNode := n.Get("cells")
	if cellsNode == nil || cellsNode.Kind != strictjson.KindArray {
		return TableRow{}, fmt.Errorf("row requires array cells")
	}
	if len(cellsNode.Elems) > MaxTableColumns {
		return TableRow{}, fmt.Errorf("row cells exceeds %d", MaxTableColumns)
	}
	row.Cells = make([]string, len(cellsNode.Elems))
	for i, ce := range cellsNode.Elems {
		s, err := ce.AsString()
		if err != nil {
			return TableRow{}, fmt.Errorf("cells[%d] must be string", i)
		}
		row.Cells[i] = s
	}
	return row, nil
}

func decodeCodeViewSpec(n *strictjson.Node) (*CodeViewSpec, error) {
	if err := n.CheckObjectFields([]string{"code"}, []string{"title", "language", "maxHeight", "wrap"}); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	spec := &CodeViewSpec{
		Title:    r.OptStr("title"),
		Language: r.OptStr("language"),
		Code:     r.ReqStr("code"),
		Wrap:     r.OptBool("wrap"),
	}
	if r.Err != nil {
		return nil, r.Err
	}
	if v, ok, err := n.OptInt64("maxHeight"); err != nil {
		return nil, fmt.Errorf("maxHeight: %w", err)
	} else if ok {
		spec.MaxHeight = int(v)
	}
	return spec, nil
}

func decodeDiffViewSpec(n *strictjson.Node) (*DiffViewSpec, error) {
	if err := n.CheckObjectFields([]string{"files"}, []string{"mode", "lineActionId", "emptyText"}); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	spec := &DiffViewSpec{
		Mode:         r.OptStr("mode"),
		LineActionID: r.OptStr("lineActionId"),
		EmptyText:    r.OptStr("emptyText"),
	}
	if r.Err != nil {
		return nil, r.Err
	}
	filesNode := n.Get("files")
	if filesNode == nil || filesNode.Kind != strictjson.KindArray {
		return nil, fmt.Errorf("diffView requires array files")
	}
	if len(filesNode.Elems) > MaxDiffFiles {
		return nil, fmt.Errorf("diffView files exceeds %d", MaxDiffFiles)
	}
	spec.Files = make([]DiffFileSpec, len(filesNode.Elems))
	for i, elem := range filesNode.Elems {
		f, err := decodeDiffFileSpec(elem)
		if err != nil {
			return nil, fmt.Errorf("files[%d]: %w", i, err)
		}
		spec.Files[i] = f
	}
	return spec, nil
}

func decodeDiffFileSpec(n *strictjson.Node) (DiffFileSpec, error) {
	opt := []string{"status", "patch", "oldText", "newText", "language", "added", "removed", "annotations"}
	if err := n.CheckObjectFields([]string{"path"}, opt); err != nil {
		return DiffFileSpec{}, err
	}
	r := strictjson.FieldReader{Node: n}
	f := DiffFileSpec{
		Path:     r.ReqStr("path"),
		Status:   r.OptStr("status"),
		Patch:    r.OptStr("patch"),
		OldText:  r.OptStr("oldText"),
		NewText:  r.OptStr("newText"),
		Language: r.OptStr("language"),
	}
	if r.Err != nil {
		return DiffFileSpec{}, r.Err
	}
	if v, ok, err := n.OptInt64("added"); err != nil {
		return DiffFileSpec{}, fmt.Errorf("added: %w", err)
	} else if ok {
		f.Added = int(v)
	}
	if v, ok, err := n.OptInt64("removed"); err != nil {
		return DiffFileSpec{}, fmt.Errorf("removed: %w", err)
	} else if ok {
		f.Removed = int(v)
	}
	if an := n.Get("annotations"); an != nil {
		if an.Kind != strictjson.KindArray {
			return DiffFileSpec{}, fmt.Errorf("annotations must be an array")
		}
		if len(an.Elems) > MaxDiffAnnotations {
			return DiffFileSpec{}, fmt.Errorf("annotations exceeds %d", MaxDiffAnnotations)
		}
		f.Annotations = make([]DiffAnnotationSpec, len(an.Elems))
		for i, elem := range an.Elems {
			ann, err := decodeDiffAnnotationSpec(elem)
			if err != nil {
				return DiffFileSpec{}, fmt.Errorf("annotations[%d]: %w", i, err)
			}
			f.Annotations[i] = ann
		}
	}
	return f, nil
}

func decodeDiffAnnotationSpec(n *strictjson.Node) (DiffAnnotationSpec, error) {
	if err := n.CheckObjectFields([]string{"side", "line", "text"}, []string{"tone"}); err != nil {
		return DiffAnnotationSpec{}, err
	}
	r := strictjson.FieldReader{Node: n}
	ann := DiffAnnotationSpec{
		Side: r.ReqStr("side"),
		Text: r.ReqStr("text"),
		Tone: Tone(r.OptStr("tone")),
	}
	if r.Err != nil {
		return DiffAnnotationSpec{}, r.Err
	}
	ln, err := n.Get("line").AsInt64()
	if err != nil {
		return DiffAnnotationSpec{}, fmt.Errorf("line must be integer")
	}
	ann.Line = int(ln)
	return ann, nil
}

func decodeRichInputSpec(n *strictjson.Node) (*RichInputSpec, error) {
	req := []string{"id", "submitActionId"}
	opt := []string{"label", "value", "placeholder", "maxLines", "sendLabel", "stopLabel", "running", "disabled", "stopActionId"}
	if err := n.CheckObjectFields(req, opt); err != nil {
		return nil, err
	}
	r := strictjson.FieldReader{Node: n}
	spec := &RichInputSpec{
		ID:             r.ReqStr("id"),
		Label:          r.OptStr("label"),
		Value:          r.OptStr("value"),
		Placeholder:    r.OptStr("placeholder"),
		SendLabel:      r.OptStr("sendLabel"),
		StopLabel:      r.OptStr("stopLabel"),
		Running:        r.OptBool("running"),
		Disabled:       r.OptBool("disabled"),
		SubmitActionID: r.ReqStr("submitActionId"),
		StopActionID:   r.OptStr("stopActionId"),
	}
	if r.Err != nil {
		return nil, r.Err
	}
	if v, ok, err := n.OptInt64("maxLines"); err != nil {
		return nil, fmt.Errorf("maxLines: %w", err)
	} else if ok {
		spec.MaxLines = int(v)
	}
	return spec, nil
}
