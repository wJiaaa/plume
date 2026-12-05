// mermaid_flow_parse.go 实现 flowchart/graph（含 subgraph 与多形状节点）与 stateDiagram 语法解析。
package diagram

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	maxMermaidFlowNodes = 256
	maxMermaidFlowEdges = 1024
)

func newFlowGraph(dir string) *flowGraph {
	return &flowGraph{dir: dir, nodeMap: map[string]*flowNode{}}
}

func (g *flowGraph) checkLimits() error {
	if len(g.nodes) > maxMermaidFlowNodes {
		return fmt.Errorf("flowchart node count exceeds limit %d", maxMermaidFlowNodes)
	}
	if len(g.edges) > maxMermaidFlowEdges {
		return fmt.Errorf("flowchart edge count exceeds limit %d", maxMermaidFlowEdges)
	}
	return nil
}

func (g *flowGraph) ensureNode(id, label string, shape flowShape, sub string) *flowNode {
	if existing, ok := g.nodeMap[id]; ok {
		if label != "" && (existing.label == existing.id || existing.label == "") {
			existing.label = label
		}
		if shape != shapeRect && existing.shape == shapeRect {
			existing.shape = shape
		}
		if sub != "" && existing.subgraph == "" {
			existing.subgraph = sub
		}
		return existing
	}
	if label == "" {
		label = id
	}
	n := &flowNode{id: id, label: label, shape: shape, subgraph: sub}
	g.nodeMap[id] = n
	g.nodes = append(g.nodes, n)
	return n
}

var (
	reFlowSubgraph = regexp.MustCompile(`^subgraph\s+(.+)$`)
	reEdgeOps      = []struct {
		op      string
		dashed  bool
		thick   bool
		noArrow bool
		bidir   bool
	}{
		{"<-->", false, false, false, true},
		{"-.->", true, false, false, false},
		{"-.-", true, false, true, false},
		{"==>", false, true, false, false},
		{"-->", false, false, false, false},
		{"---", false, false, true, false},
	}
)

func parseFlowchart(dir string, lines []string) (*flowGraph, error) {
	g := newFlowGraph(dir)
	var subStack []*flowSubgraph
	curSub := func() string {
		if len(subStack) == 0 {
			return ""
		}
		return subStack[len(subStack)-1].id
	}

	for _, rawLine := range lines {
		for _, stmt := range splitFlowStatements(rawLine) {
			t := strings.TrimSpace(stmt)
			if t == "" || strings.HasPrefix(t, "direction ") {
				continue
			}
			if m := reFlowSubgraph.FindStringSubmatch(t); m != nil {
				sgID, sgTitle := parseSubgraphHeader(strings.TrimSpace(m[1]))
				sg := &flowSubgraph{id: sgID, title: sgTitle}
				g.subgraphs = append(g.subgraphs, sg)
				subStack = append(subStack, sg)
				continue
			}
			if t == "end" {
				if len(subStack) == 0 {
					return nil, errors.New("unexpected 'end' in flowchart")
				}
				subStack = subStack[:len(subStack)-1]
				continue
			}
			if err := parseFlowStatement(g, t, curSub()); err != nil {
				return nil, err
			}
		}
	}
	if len(subStack) > 0 {
		return nil, errors.New("unclosed subgraph in flowchart")
	}
	if len(g.nodes) == 0 {
		return nil, errors.New("flowchart has no nodes")
	}
	for _, n := range g.nodes {
		if n.subgraph != "" {
			for _, sg := range g.subgraphs {
				if sg.id == n.subgraph {
					sg.nodes = append(sg.nodes, n.id)
				}
			}
		}
	}
	return g, nil
}

func splitFlowStatements(line string) []string {
	var out []string
	var cur strings.Builder
	depth, inQuote := 0, byte(0)
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuote != 0 {
			cur.WriteByte(ch)
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
			cur.WriteByte(ch)
		case '[', '(', '{':
			depth++
			cur.WriteByte(ch)
		case ']', ')', '}':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(ch)
		case ';':
			if depth == 0 {
				out = append(out, cur.String())
				cur.Reset()
				continue
			}
			cur.WriteByte(ch)
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func parseSubgraphHeader(rest string) (id, title string) {
	if idx := strings.IndexByte(rest, '['); idx >= 0 && strings.HasSuffix(rest, "]") {
		id = strings.TrimSpace(rest[:idx])
		title = sanitizeMermaidLabel(rest[idx+1 : len(rest)-1])
		if id == "" {
			id = title
		}
		return id, title
	}
	title = sanitizeMermaidLabel(rest)
	return title, title
}

func parseFlowStatement(g *flowGraph, stmt, sub string) error {
	parts, edges := splitFlowChain(stmt)
	if len(parts) == 0 {
		return nil
	}
	ids := make([]string, 0, len(parts))
	for _, part := range parts {
		id, label, shape, ok := parseFlowNodeSpec(part)
		if !ok {
			return fmt.Errorf("invalid flowchart node %q", part)
		}
		g.ensureNode(id, label, shape, sub)
		ids = append(ids, id)
	}
	for i, e := range edges {
		if i+1 >= len(ids) {
			break
		}
		e.from, e.to = ids[i], ids[i+1]
		g.edges = append(g.edges, e)
	}
	return g.checkLimits()
}

func splitFlowChain(stmt string) ([]string, []flowEdge) {
	var parts []string
	var edges []flowEdge
	rest := stmt
	for {
		idx, edge, labelEnd := findNextEdgeOp(rest)
		if idx < 0 {
			if t := strings.TrimSpace(rest); t != "" {
				parts = append(parts, t)
			}
			break
		}
		if left := strings.TrimSpace(rest[:idx]); left != "" {
			parts = append(parts, left)
		}
		after := strings.TrimSpace(rest[labelEnd:])
		if after == "" {
			break
		}
		edges = append(edges, edge)
		rest = after
	}
	return parts, edges
}

func findNextEdgeOp(s string) (idx int, edge flowEdge, afterEnd int) {
	depth, inQuote := 0, byte(0)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			if depth > 0 {
				depth--
			}
		}
		if depth > 0 {
			continue
		}
		if strings.HasPrefix(s[i:], "-- ") {
			if endArrow := strings.Index(s[i+3:], "-->"); endArrow > 0 {
				lbl := sanitizeMermaidLabel(s[i+3 : i+3+endArrow])
				return i, flowEdge{label: lbl}, i + 3 + endArrow + 3
			}
		}
		for _, spec := range reEdgeOps {
			if strings.HasPrefix(s[i:], spec.op) {
				e := flowEdge{dashed: spec.dashed, thick: spec.thick, noArrow: spec.noArrow, bidir: spec.bidir}
				end := i + len(spec.op)
				rem := strings.TrimLeft(s[end:], " ")
				ws := len(s[end:]) - len(rem)
				if strings.HasPrefix(rem, "|") {
					if closeBar := strings.IndexByte(rem[1:], '|'); closeBar >= 0 {
						e.label = sanitizeMermaidLabel(rem[1 : 1+closeBar])
						end = end + ws + closeBar + 2
					}
				}
				return i, e, end
			}
		}
	}
	return -1, flowEdge{}, 0
}

func parseFlowNodeSpec(raw string) (id, label string, shape flowShape, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", shapeRect, false
	}
	if idx := strings.Index(s, ":::"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	brIdx := strings.IndexAny(s, "[({")
	if brIdx < 0 {
		clean := sanitizeMermaidLabel(s)
		return clean, clean, shapeRect, clean != ""
	}
	id = strings.TrimSpace(s[:brIdx])
	if id == "" {
		return "", "", shapeRect, false
	}
	tail := strings.TrimSpace(s[brIdx:])
	switch {
	case strings.HasPrefix(tail, "([") && strings.HasSuffix(tail, "])"):
		return id, sanitizeMermaidLabel(tail[2 : len(tail)-2]), shapeStadium, true
	case strings.HasPrefix(tail, "[(") && strings.HasSuffix(tail, ")]"):
		return id, sanitizeMermaidLabel(tail[2 : len(tail)-2]), shapeCylinder, true
	case strings.HasPrefix(tail, "((") && strings.HasSuffix(tail, "))"):
		return id, sanitizeMermaidLabel(tail[2 : len(tail)-2]), shapeCircle, true
	case strings.HasPrefix(tail, "[[") && strings.HasSuffix(tail, "]]"):
		return id, sanitizeMermaidLabel(tail[2 : len(tail)-2]), shapeSubroutine, true
	case strings.HasPrefix(tail, "{{") && strings.HasSuffix(tail, "}}"):
		return id, sanitizeMermaidLabel(tail[2 : len(tail)-2]), shapeHexagon, true
	case strings.HasPrefix(tail, "[") && strings.HasSuffix(tail, "]"):
		return id, sanitizeMermaidLabel(strings.Trim(tail[1:len(tail)-1], "/\\")), shapeRect, true
	case strings.HasPrefix(tail, "(") && strings.HasSuffix(tail, ")"):
		return id, sanitizeMermaidLabel(tail[1 : len(tail)-1]), shapeRound, true
	case strings.HasPrefix(tail, "{") && strings.HasSuffix(tail, "}"):
		return id, sanitizeMermaidLabel(tail[1 : len(tail)-1]), shapeDiamond, true
	default:
		return "", "", shapeRect, false
	}
}

func parseStateDiagram(lines []string) (*flowGraph, error) {
	g := newFlowGraph("TD")
	starCount := 0
	for _, t := range lines {
		if strings.HasPrefix(t, "direction ") {
			d := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(t, "direction ")))
			if d == "LR" || d == "RL" || d == "TD" || d == "TB" || d == "BT" {
				g.dir = d
			}
			continue
		}
		if strings.HasPrefix(t, "note ") || strings.HasPrefix(t, "Note ") || t == "{" || t == "}" {
			continue
		}
		if strings.HasPrefix(t, "state ") {
			rest := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(t, "state "), "{"))
			if parts := strings.Split(rest, " as "); len(parts) == 2 {
				g.ensureNode(strings.TrimSpace(parts[1]), sanitizeMermaidLabel(parts[0]), shapeRound, "")
			}
			continue
		}
		if arrowIdx := strings.Index(t, "-->"); arrowIdx >= 0 {
			left := strings.TrimSpace(t[:arrowIdx])
			rightPart := strings.TrimSpace(t[arrowIdx+3:])
			right, lbl := rightPart, ""
			if colIdx := strings.IndexByte(rightPart, ':'); colIdx >= 0 {
				right = strings.TrimSpace(rightPart[:colIdx])
				lbl = sanitizeMermaidLabel(rightPart[colIdx+1:])
			}
			if left == "" || right == "" {
				continue
			}
			fromID, toID := left, right
			if left == "[*]" {
				starCount++
				fromID = fmt.Sprintf("__start_%d", starCount)
				g.ensureNode(fromID, "", shapeStateStart, "")
			} else {
				g.ensureNode(fromID, sanitizeMermaidLabel(fromID), shapeRound, "")
			}
			if right == "[*]" {
				starCount++
				toID = fmt.Sprintf("__end_%d", starCount)
				g.ensureNode(toID, "", shapeStateEnd, "")
			} else {
				g.ensureNode(toID, sanitizeMermaidLabel(toID), shapeRound, "")
			}
			g.edges = append(g.edges, flowEdge{from: fromID, to: toID, label: lbl})
			if err := g.checkLimits(); err != nil {
				return nil, err
			}
			continue
		}
		if colIdx := strings.IndexByte(t, ':'); colIdx > 0 {
			if id := strings.TrimSpace(t[:colIdx]); id != "" {
				g.ensureNode(id, id+": "+sanitizeMermaidLabel(t[colIdx+1:]), shapeRound, "")
				if err := g.checkLimits(); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(g.nodes) == 0 {
		return nil, errors.New("stateDiagram has no states")
	}
	if err := g.checkLimits(); err != nil {
		return nil, err
	}
	return g, nil
}
