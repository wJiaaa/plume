// rich_nodes_validate.go 实现 7 类通用原生节点的边界/ID 唯一性校验与复合控件结构化动作载荷验证。
package uischema

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func validateHeadingNode(n Node, path string) error {
	if !isValidLabel(n.Text) {
		return fmt.Errorf("%s: heading text must be valid label", path)
	}
	if n.Level != 0 && (n.Level < 1 || n.Level > 3) {
		return fmt.Errorf("%s: heading level %d out of range [1..3]", path, n.Level)
	}
	return nil
}

func validateStatNode(n Node, path string) error {
	if n.Stat == nil {
		return fmt.Errorf("%s: stat node requires stat spec", path)
	}
	s := n.Stat
	if !isValidLabel(s.Label) {
		return fmt.Errorf("%s: stat invalid label", path)
	}
	if !isValidLabel(s.Value) {
		return fmt.Errorf("%s: stat invalid value", path)
	}
	if s.Delta != "" && !isValidLabel(s.Delta) {
		return fmt.Errorf("%s: stat invalid delta", path)
	}
	if s.Tone != "" && !s.Tone.Valid() {
		return fmt.Errorf("%s: stat unsupported tone %q", path, s.Tone)
	}
	if s.Icon != "" && !isValidIcon(s.Icon) {
		return fmt.Errorf("%s: stat invalid icon %q", path, s.Icon)
	}
	return nil
}

func validateTabsNode(n Node, depth int, path string, st *docValidateState) error {
	if n.Tabs == nil {
		return fmt.Errorf("%s: tabs node requires tabs spec", path)
	}
	t := n.Tabs
	if t.BindState != "" && !isValidID(t.BindState) {
		return fmt.Errorf("%s: tabs invalid bindState %q", path, t.BindState)
	}
	if t.SubmitOnChange {
		if err := registerInteractiveID(t.ID, path+".tabs.id", st); err != nil {
			return err
		}
	} else if t.ID != "" && !isValidID(t.ID) {
		return fmt.Errorf("%s: tabs invalid id %q", path, t.ID)
	}
	if len(t.Items) < 1 || len(t.Items) > MaxTabs {
		return fmt.Errorf("%s: tabs items must contain 1..%d entries", path, MaxTabs)
	}
	seen := make(map[string]struct{}, len(t.Items))
	for i, it := range t.Items {
		itemPath := fmt.Sprintf("%s.tabs.items[%d]", path, i)
		if !isValidID(it.ID) {
			return fmt.Errorf("%s: invalid tab id %q", itemPath, it.ID)
		}
		if _, dup := seen[it.ID]; dup {
			return fmt.Errorf("%s: duplicate tab id %q", itemPath, it.ID)
		}
		seen[it.ID] = struct{}{}
		if !isValidLabel(it.Label) {
			return fmt.Errorf("%s: invalid tab label", itemPath)
		}
		if it.Icon != "" && !isValidIcon(it.Icon) {
			return fmt.Errorf("%s: invalid tab icon %q", itemPath, it.Icon)
		}
		if it.Badge != "" && !isValidLabel(it.Badge) {
			return fmt.Errorf("%s: invalid tab badge", itemPath)
		}
		if len(it.Children) == 0 {
			return fmt.Errorf("%s: tab requires at least one child", itemPath)
		}
		if err := validateNodeSlice(it.Children, depth+1, itemPath+".children", st); err != nil {
			return err
		}
	}
	if t.Active != "" {
		if _, ok := seen[t.Active]; !ok {
			return fmt.Errorf("%s: tabs active %q is not in declared items", path, t.Active)
		}
	}
	return nil
}

func validateTableNode(n Node, path string, st *docValidateState) error {
	if n.Table == nil {
		return fmt.Errorf("%s: table node requires table spec", path)
	}
	tb := n.Table
	if tb.FilterBy != "" && !isValidID(tb.FilterBy) {
		return fmt.Errorf("%s: table invalid filterBy %q", path, tb.FilterBy)
	}
	if tb.EmptyText != "" && !isValidTooltip(tb.EmptyText) {
		return fmt.Errorf("%s: table invalid emptyText", path)
	}
	if len(tb.Columns) < 1 || len(tb.Columns) > MaxTableColumns {
		return fmt.Errorf("%s: table columns must contain 1..%d entries", path, MaxTableColumns)
	}
	if len(tb.Rows) > MaxTableRows {
		return fmt.Errorf("%s: table rows exceeds %d", path, MaxTableRows)
	}
	seenCols := make(map[string]struct{}, len(tb.Columns))
	for i, col := range tb.Columns {
		colPath := fmt.Sprintf("%s.table.columns[%d]", path, i)
		if !isValidID(col.ID) {
			return fmt.Errorf("%s: invalid column id %q", colPath, col.ID)
		}
		if _, dup := seenCols[col.ID]; dup {
			return fmt.Errorf("%s: duplicate column id %q", colPath, col.ID)
		}
		seenCols[col.ID] = struct{}{}
		if !isValidLabel(col.Title) {
			return fmt.Errorf("%s: invalid column title", colPath)
		}
		switch col.Align {
		case "", "left", "center", "right":
		default:
			return fmt.Errorf("%s: unsupported column align %q", colPath, col.Align)
		}
		if col.Width != 0 && (col.Width < 40 || col.Width > 600) {
			return fmt.Errorf("%s: column width %d out of range [40..600]", colPath, col.Width)
		}
	}
	seenRows := make(map[string]struct{}, len(tb.Rows))
	for i, row := range tb.Rows {
		rowPath := fmt.Sprintf("%s.table.rows[%d]", path, i)
		if !isValidID(row.ID) {
			return fmt.Errorf("%s: invalid row id %q", rowPath, row.ID)
		}
		if _, dup := seenRows[row.ID]; dup {
			return fmt.Errorf("%s: duplicate row id %q", rowPath, row.ID)
		}
		seenRows[row.ID] = struct{}{}
		if len(row.Cells) != len(tb.Columns) {
			return fmt.Errorf("%s: cells count %d does not match %d columns", rowPath, len(row.Cells), len(tb.Columns))
		}
		for j, cell := range row.Cells {
			if !isValidText(cell) {
				return fmt.Errorf("%s.cells[%d]: invalid cell text", rowPath, j)
			}
		}
		if row.Tone != "" && !row.Tone.Valid() {
			return fmt.Errorf("%s: unsupported row tone %q", rowPath, row.Tone)
		}
		if row.ActionID != "" {
			if err := registerInteractiveID(row.ActionID, rowPath+".actionId", st); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateCodeViewNode(n Node, path string) error {
	if n.CodeView == nil {
		return fmt.Errorf("%s: code_view node requires codeView spec", path)
	}
	cv := n.CodeView
	if cv.Title != "" && !isValidLabel(cv.Title) {
		return fmt.Errorf("%s: codeView invalid title", path)
	}
	if cv.Language != "" && !isValidCodeLang(cv.Language) {
		return fmt.Errorf("%s: codeView invalid language %q", path, cv.Language)
	}
	if !isValidCodeText(cv.Code, MaxCodeRunes) {
		return fmt.Errorf("%s: codeView code invalid or exceeds %d runes", path, MaxCodeRunes)
	}
	if cv.MaxHeight != 0 && (cv.MaxHeight < 80 || cv.MaxHeight > 960) {
		return fmt.Errorf("%s: codeView maxHeight %d out of range [80..960]", path, cv.MaxHeight)
	}
	return nil
}

func validateDiffViewNode(n Node, path string, st *docValidateState) error {
	if n.DiffView == nil {
		return fmt.Errorf("%s: diff_view node requires diffView spec", path)
	}
	dv := n.DiffView
	if dv.Mode != "" && dv.Mode != "unified" && dv.Mode != "split" {
		return fmt.Errorf("%s: diffView unsupported mode %q", path, dv.Mode)
	}
	if dv.EmptyText != "" && !isValidTooltip(dv.EmptyText) {
		return fmt.Errorf("%s: diffView invalid emptyText", path)
	}
	if dv.LineActionID != "" {
		if err := registerInteractiveID(dv.LineActionID, path+".diffView.lineActionId", st); err != nil {
			return err
		}
	}
	if len(dv.Files) > MaxDiffFiles {
		return fmt.Errorf("%s: diffView files exceeds %d", path, MaxDiffFiles)
	}
	for i, f := range dv.Files {
		fPath := fmt.Sprintf("%s.diffView.files[%d]", path, i)
		if !isValidTooltip(f.Path) {
			return fmt.Errorf("%s: invalid file path", fPath)
		}
		switch f.Status {
		case "", "modified", "added", "deleted", "renamed":
		default:
			return fmt.Errorf("%s: unsupported file status %q", fPath, f.Status)
		}
		if f.Language != "" && !isValidCodeLang(f.Language) {
			return fmt.Errorf("%s: invalid language %q", fPath, f.Language)
		}
		if f.Patch != "" && !isValidCodeText(f.Patch, MaxDiffTextRunes) {
			return fmt.Errorf("%s: patch invalid or exceeds %d runes", fPath, MaxDiffTextRunes)
		}
		if f.OldText != "" && !isValidCodeText(f.OldText, MaxDiffTextRunes) {
			return fmt.Errorf("%s: oldText invalid or exceeds %d runes", fPath, MaxDiffTextRunes)
		}
		if f.NewText != "" && !isValidCodeText(f.NewText, MaxDiffTextRunes) {
			return fmt.Errorf("%s: newText invalid or exceeds %d runes", fPath, MaxDiffTextRunes)
		}
		if f.Added < 0 || f.Removed < 0 {
			return fmt.Errorf("%s: added/removed counts must be non-negative", fPath)
		}
		st.diffAnnotations += len(f.Annotations)
		if st.diffAnnotations > MaxDiffAnnotations {
			return fmt.Errorf("%s: total diff annotations exceeds %d", fPath, MaxDiffAnnotations)
		}
		for j, ann := range f.Annotations {
			annPath := fmt.Sprintf("%s.annotations[%d]", fPath, j)
			if ann.Side != "old" && ann.Side != "new" {
				return fmt.Errorf("%s: annotation side must be old or new", annPath)
			}
			if ann.Line < 1 {
				return fmt.Errorf("%s: annotation line must be >= 1", annPath)
			}
			if ann.Text == "" || !isValidText(ann.Text) {
				return fmt.Errorf("%s: annotation text invalid", annPath)
			}
			if ann.Tone != "" && !ann.Tone.Valid() {
				return fmt.Errorf("%s: annotation tone %q invalid", annPath, ann.Tone)
			}
		}
	}
	return nil
}

func validateRichInputNode(n Node, path string, st *docValidateState) error {
	if n.RichInput == nil {
		return fmt.Errorf("%s: rich_input node requires richInput spec", path)
	}
	ri := n.RichInput
	if !isValidID(ri.ID) {
		return fmt.Errorf("%s: richInput invalid id %q", path, ri.ID)
	}
	if ri.Label != "" && !isValidLabel(ri.Label) {
		return fmt.Errorf("%s: richInput invalid label", path)
	}
	if ri.Value != "" && !isValidText(ri.Value) {
		return fmt.Errorf("%s: richInput invalid value", path)
	}
	if ri.Placeholder != "" && !isValidTooltip(ri.Placeholder) {
		return fmt.Errorf("%s: richInput invalid placeholder", path)
	}
	if ri.MaxLines != 0 && (ri.MaxLines < 1 || ri.MaxLines > 16) {
		return fmt.Errorf("%s: richInput maxLines %d out of range [1..16]", path, ri.MaxLines)
	}
	if ri.SendLabel != "" && !isValidLabel(ri.SendLabel) {
		return fmt.Errorf("%s: richInput invalid sendLabel", path)
	}
	if ri.StopLabel != "" && !isValidLabel(ri.StopLabel) {
		return fmt.Errorf("%s: richInput invalid stopLabel", path)
	}
	if err := registerInteractiveID(ri.SubmitActionID, path+".richInput.submitActionId", st); err != nil {
		return err
	}
	if ri.StopActionID != "" {
		if err := registerInteractiveID(ri.StopActionID, path+".richInput.stopActionId", st); err != nil {
			return err
		}
	}
	if ri.ID != ri.SubmitActionID && ri.ID != ri.StopActionID {
		if err := registerInteractiveID(ri.ID, path+".richInput.id", st); err != nil {
			return err
		}
	}
	return nil
}

func isValidCodeText(s string, maxRunes int) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := 0
	for _, r := range s {
		if r == 0x7f || (r < 0x20 && r != '\n' && r != '\t' && r != '\r') {
			return false
		}
		n++
	}
	return n <= maxRunes
}

func validateTabsActionValues(actionID string, spec *TabsSpec, values map[string]json.RawMessage) error {
	if len(values) != 1 {
		return fmt.Errorf("tabs action %q requires exactly %q value", actionID, TabsFieldActive)
	}
	raw, ok := values[TabsFieldActive]
	if !ok {
		return fmt.Errorf("tabs action %q missing %q value", actionID, TabsFieldActive)
	}
	n, err := strictjson.Parse(raw, MaxJSONDepth)
	if err != nil {
		return fmt.Errorf("tabs action %q active invalid JSON: %w", actionID, err)
	}
	active, err := n.AsString()
	if err != nil {
		return fmt.Errorf("tabs action %q active must be string", actionID)
	}
	for _, it := range spec.Items {
		if it.ID == active {
			return nil
		}
	}
	return fmt.Errorf("tabs action %q active %q is not a declared tab", actionID, active)
}

func validateDiffActionValues(actionID string, values map[string]json.RawMessage) error {
	if len(values) != 4 {
		return fmt.Errorf("diff action %q requires file, side, line, and comment values", actionID)
	}
	readStr := func(key string) (string, error) {
		raw, ok := values[key]
		if !ok {
			return "", fmt.Errorf("diff action %q missing %q value", actionID, key)
		}
		n, err := strictjson.Parse(raw, MaxJSONDepth)
		if err != nil {
			return "", fmt.Errorf("diff action %q %s invalid JSON: %w", actionID, key, err)
		}
		s, err := n.AsString()
		if err != nil {
			return "", fmt.Errorf("diff action %q %s must be string", actionID, key)
		}
		return s, nil
	}
	file, err := readStr(DiffFieldFile)
	if err != nil {
		return err
	}
	if !isValidTooltip(file) {
		return fmt.Errorf("diff action %q has invalid file path", actionID)
	}
	side, err := readStr(DiffFieldSide)
	if err != nil {
		return err
	}
	if side != "old" && side != "new" {
		return fmt.Errorf("diff action %q side must be old or new", actionID)
	}
	lineStr, err := readStr(DiffFieldLine)
	if err != nil {
		return err
	}
	ln, err := strconv.Atoi(lineStr)
	if err != nil || ln < 1 {
		return fmt.Errorf("diff action %q line must be positive integer string", actionID)
	}
	comment, err := readStr(DiffFieldComment)
	if err != nil {
		return err
	}
	if strings.TrimSpace(comment) == "" || !isValidText(comment) {
		return fmt.Errorf("diff action %q comment must be non-blank valid text", actionID)
	}
	return nil
}

func validateRichInputActionValues(actionID string, values map[string]json.RawMessage) error {
	if len(values) != 1 {
		return fmt.Errorf("richInput action %q requires exactly %q value", actionID, RichInputFieldText)
	}
	raw, ok := values[RichInputFieldText]
	if !ok {
		return fmt.Errorf("richInput action %q missing %q value", actionID, RichInputFieldText)
	}
	n, err := strictjson.Parse(raw, MaxJSONDepth)
	if err != nil {
		return fmt.Errorf("richInput action %q text invalid JSON: %w", actionID, err)
	}
	text, err := n.AsString()
	if err != nil {
		return fmt.Errorf("richInput action %q text must be string", actionID)
	}
	if strings.TrimSpace(text) == "" || !isValidText(text) {
		return fmt.Errorf("richInput action %q text must be non-blank valid text", actionID)
	}
	return nil
}
