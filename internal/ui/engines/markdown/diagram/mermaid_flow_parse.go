// mermaid_flow_parse.go 实现 flowchart/graph（含嵌套分组与多形状节点）与 stateDiagram 语法解析。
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
	maxMermaidGroups    = 128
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
	if len(g.subgraphs) > maxMermaidGroups {
		return fmt.Errorf("flowchart subgraph count exceeds limit %d", maxMermaidGroups)
	}
	return nil
}

func (g *flowGraph) ensureNode(id, label string, shape flowShape, group *flowSubgraph) *flowNode {
	if existing, ok := g.nodeMap[id]; ok {
		if label != "" && (existing.label == existing.id || existing.label == "") {
			existing.label = label
		}
		if shape != shapeRect && existing.shape == shapeRect {
			existing.shape = shape
		}
		if existing.group == nil {
			existing.group = group
		}
		return existing
	}
	if label == "" {
		label = id
	}
	n := &flowNode{id: id, label: label, shape: shape, group: group, tone: len(g.nodes)}
	g.nodeMap[id] = n
	g.nodes = append(g.nodes, n)
	return n
}

// reFlowIgnored 是不影响结构的语句：方向、无障碍说明，以及 class A,B 样式名（class 后面跟连线的是节点）。
var reFlowIgnored = regexp.MustCompile(`^(?:direction\s|accTitle\s*:|accDescr\s*:|class\s+[^\s-=~<][^=~<>|]*\s[\w-]+$)`)

// parseFlowchart 解析流程图正文；draft 表示还没写完，此时允许 subgraph 尚未闭合。
func parseFlowchart(dir string, lines []string, draft bool) (*flowGraph, error) {
	g := newFlowGraph(dir)
	var current *flowSubgraph
	for _, rawLine := range lines {
		for _, stmt := range splitFlowStatements(rawLine) {
			t := strings.TrimSpace(stmt)
			switch header, isGroup := subgraphHeader(t); {
			case t == "" || reFlowIgnored.MatchString(t):
			case isGroup:
				id, title := parseSubgraphHeader(header)
				if id == "" {
					id = fmt.Sprintf("subgraph %d", len(g.subgraphs)+1)
				}
				current = &flowSubgraph{id: id, title: title, parent: current}
				if g.subgraphs = append(g.subgraphs, current); len(g.subgraphs) > maxMermaidGroups {
					return nil, g.checkLimits()
				}
			case t == "end":
				if current == nil {
					return nil, errors.New("unexpected 'end' in flowchart")
				}
				current = current.parent
			default:
				if err := parseFlowStatement(g, t, current); err != nil {
					return nil, err
				}
			}
		}
	}
	if current != nil && !draft {
		return nil, errors.New("unclosed subgraph in flowchart")
	}
	return g, g.resolveGroups()
}

func subgraphHeader(stmt string) (header string, ok bool) {
	rest, ok := strings.CutPrefix(stmt, "subgraph")
	if !ok || rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	return strings.TrimSpace(rest), true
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
		case '"':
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

// parseFlowStatement 读入一条节点或连线语句。认不出的写法返回错误，由界面显示源码，不当成节点名硬画。
func parseFlowStatement(g *flowGraph, stmt string, group *flowSubgraph) error {
	parts, edges, err := splitFlowChain(stmt)
	if err != nil {
		return err
	}
	var previous []string
	for i, part := range parts {
		var ids []string
		for _, spec := range splitFlowGroup(part) {
			id, label, shape, ok := parseFlowNodeSpec(spec)
			if !ok || len(edges) == 0 && strings.ContainsAny(id, " \t") {
				return fmt.Errorf("unrecognized flowchart syntax %q", spec)
			}
			g.ensureNode(id, label, shape, group)
			ids = append(ids, id)
		}
		if i > 0 && len(previous)*len(ids) > maxMermaidFlowEdges {
			return fmt.Errorf("flowchart edge count exceeds limit %d", maxMermaidFlowEdges)
		}
		for _, from := range previous {
			for _, to := range ids {
				edge := edges[i-1]
				edge.from, edge.to = from, to
				g.edges = append(g.edges, edge)
			}
		}
		if err := g.checkLimits(); err != nil {
			return err
		}
		previous = ids
	}
	return nil
}

// flowBrackets 是各种节点外形的括号，长的写在前面。
var flowBrackets = []struct {
	open, close string
	shape       flowShape
}{
	{"(((", ")))", shapeCircle},
	{"([", "])", shapeStadium},
	{"[(", ")]", shapeCylinder},
	{"((", "))", shapeCircle},
	{"[[", "]]", shapeSubroutine},
	{"{{", "}}", shapeHexagon},
	{"[", "]", shapeRect},
	{"(", ")", shapeRound},
	{"{", "}", shapeDiamond},
	{">", "]", shapeRect},
}

func parseFlowNodeSpec(raw string) (id, label string, shape flowShape, ok bool) {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndex(s, ":::"); idx > 0 && !strings.ContainsAny(s[idx:], "])}\"") {
		s = strings.TrimSpace(s[:idx])
	}
	at := strings.IndexAny(s, "[({>")
	if at < 0 {
		id = sanitizeMermaidLabel(s)
		return id, "", shapeRect, validFlowID(id)
	}
	id, tail := strings.TrimSpace(s[:at]), s[at:]
	if !validFlowID(id) {
		return "", "", shapeRect, false
	}
	for _, br := range flowBrackets {
		if len(tail) < len(br.open)+len(br.close) || !strings.HasPrefix(tail, br.open) || !strings.HasSuffix(tail, br.close) {
			continue
		}
		label = strings.TrimSpace(tail[len(br.open) : len(tail)-len(br.close)])
		if br.open == "[" {
			label = strings.Trim(label, "/\\")
		}
		return id, sanitizeMermaidLabel(label), br.shape, closedFlowLabel(label)
	}
	return "", "", shapeRect, false
}

// validFlowID 检查节点名里有没有残留的连线或括号；有就说明这句话没有读懂。
func validFlowID(id string) bool {
	if id == "" || strings.ContainsAny(id, "[](){}<>|@\"") {
		return false
	}
	for _, mark := range []string{"--", "==", "-.", ".-", "~~", " &", "& ", ": "} {
		if strings.Contains(id, mark) {
			return false
		}
	}
	return true
}

// closedFlowLabel 检查节点文字里的括号是否成对。不成对时，去掉的那对括号其实属于两个不同的节点。
func closedFlowLabel(label string) bool {
	if len(label) >= 2 && label[0] == '"' && label[len(label)-1] == '"' {
		return true
	}
	var open []byte
	for i := 0; i < len(label); i++ {
		if k := strings.IndexByte("[({", label[i]); k >= 0 {
			open = append(open, "])}"[k])
		} else if strings.IndexByte("])}", label[i]) >= 0 {
			if len(open) == 0 || open[len(open)-1] != label[i] {
				return false
			}
			open = open[:len(open)-1]
		}
	}
	return len(open) == 0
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
				g.ensureNode(strings.TrimSpace(parts[1]), sanitizeMermaidLabel(parts[0]), shapeRound, nil)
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
				g.ensureNode(fromID, "", shapeStateStart, nil)
			} else {
				g.ensureNode(fromID, sanitizeMermaidLabel(fromID), shapeRound, nil)
			}
			if right == "[*]" {
				starCount++
				toID = fmt.Sprintf("__end_%d", starCount)
				g.ensureNode(toID, "", shapeStateEnd, nil)
			} else {
				g.ensureNode(toID, sanitizeMermaidLabel(toID), shapeRound, nil)
			}
			g.edges = append(g.edges, flowEdge{from: fromID, to: toID, label: lbl, head: tipArrow})
			if err := g.checkLimits(); err != nil {
				return nil, err
			}
			continue
		}
		if colIdx := strings.IndexByte(t, ':'); colIdx > 0 {
			if id := strings.TrimSpace(t[:colIdx]); id != "" {
				g.ensureNode(id, id+": "+sanitizeMermaidLabel(t[colIdx+1:]), shapeRound, nil)
				if err := g.checkLimits(); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := g.checkLimits(); err != nil {
		return nil, err
	}
	return g, nil
}
