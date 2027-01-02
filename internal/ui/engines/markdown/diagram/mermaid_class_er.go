// mermaid_class_er.go 解析 classDiagram 类图与 erDiagram 实体关系图。
package diagram

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

type classNode struct {
	name    string
	members []string
}

// classRel 是一条关系；tail、head 是起点一端和终点一端的符号。
type classRel struct {
	from, to   string
	label      string
	dashed     bool
	tail, head relMark
}

type classDiagram struct {
	classes  []*classNode
	classMap map[string]*classNode
	rels     []classRel
}

type erDiagram struct {
	cd *classDiagram
}

func (c *classDiagram) ensureClass(name string) *classNode {
	name = sanitizeMermaidLabel(name)
	if n, ok := c.classMap[name]; ok {
		return n
	}
	n := &classNode{name: name}
	c.classMap[name] = n
	c.classes = append(c.classes, n)
	return n
}

// checkLimits 限制图的规模，过大的图显示源码，不让排版拖住界面。
func (c *classDiagram) checkLimits(kind MermaidKind) error {
	if len(c.classes) > maxMermaidFlowNodes || len(c.rels) > maxMermaidFlowEdges {
		return fmt.Errorf("%s exceeds limit of %d boxes or %d relations", kind, maxMermaidFlowNodes, maxMermaidFlowEdges)
	}
	return nil
}

// reClassRel 认出类与类之间的关系符号：中间是实线或虚线，两端是继承、组合、聚合或箭头。
var reClassRel = regexp.MustCompile(`(?:<\||[*<o]|\(\))?(?:--|\.\.)(?:\|>|[*>o]|\(\))?`)

// 关系符号两边各是一个类名，类名和符号之间可以夹着带引号的数量。
var (
	reClassRelFrom = regexp.MustCompile(`^([^\s"<>|*]+)\s*(?:"_*")?\s*$`)
	reClassRelTo   = regexp.MustCompile(`^\s*(?:"_*")?\s*([^\s"<>|*]+)\s*$`)
)

// parseClassRel 读入一行关系；这一行没有关系符号时 ok 为 false。认不出两端的类名时返回错误，由界面显示源码。
func (c *classDiagram) parseClassRel(line string) (ok bool, err error) {
	// 数量写在引号里，如 "0..*"，里面的点不是虚线；冒号后面是说明，里面的横线也不算。
	plain := maskQuoted(line)
	label := ""
	if colon := strings.IndexByte(plain, ':'); colon >= 0 {
		plain, label = plain[:colon], line[colon+1:]
	}
	at := reClassRel.FindStringIndex(plain)
	if at == nil {
		return false, nil
	}
	start, end := at[0], at[1]
	// 紧贴着类名的 o 是名字的一部分：Foo-->Bar 连的是 Foo 和 Bar。
	if plain[start] == 'o' && start > 0 && plain[start-1] != ' ' {
		start++
	}
	if plain[end-1] == 'o' && end < len(plain) && plain[end] != ' ' {
		end--
	}
	left, right := reClassRelFrom.FindStringSubmatchIndex(plain[:start]), reClassRelTo.FindStringSubmatchIndex(plain[end:])
	if left == nil || right == nil {
		return true, fmt.Errorf("unrecognized classDiagram relation %q", line)
	}
	from, to := c.ensureClass(line[left[2]:left[3]]).name, c.ensureClass(line[end+right[2]:end+right[3]]).name
	op := plain[start:end]
	mid := strings.IndexAny(op, "-.")
	c.rels = append(c.rels, classRel{
		from: from, to: to, label: sanitizeMermaidLabel(label), dashed: op[mid] == '.',
		tail: classMarks[op[:mid]], head: classMarks[op[mid+2:]],
	})
	return true, nil
}

// maskQuoted 把引号里的内容换成等长的下划线，查找符号时不会误中文字。
func maskQuoted(s string) string {
	out, quoted := []byte(s), false
	for i, ch := range out {
		if ch == '"' {
			quoted = !quoted
		} else if quoted {
			out[i] = '_'
		}
	}
	return string(out)
}

func parseClassDiagram(lines []string) (*classDiagram, error) {
	cd := &classDiagram{classMap: map[string]*classNode{}}
	var cur *classNode
	for _, t := range lines {
		if cur != nil {
			if t == "}" {
				cur = nil
				continue
			}
			cur.members = append(cur.members, sanitizeMermaidLabel(t))
			continue
		}
		if strings.HasPrefix(t, "class ") {
			rest := strings.TrimSpace(strings.TrimPrefix(t, "class "))
			open := strings.HasSuffix(rest, "{")
			name := strings.TrimSpace(strings.TrimSuffix(rest, "{"))
			if name != "" {
				n := cd.ensureClass(name)
				if open {
					cur = n
				}
			}
			continue
		}
		if isRel, err := cd.parseClassRel(t); err != nil {
			return nil, err
		} else if isRel {
			continue
		}
		if name, member, found := strings.Cut(t, ":"); found {
			name, member = strings.TrimSpace(name), sanitizeMermaidLabel(member)
			if name != "" && member != "" {
				n := cd.ensureClass(name)
				n.members = append(n.members, member)
			}
		}
	}
	if cur != nil {
		return nil, errors.New("unclosed class block in classDiagram")
	}
	if len(cd.classes) == 0 {
		return nil, errors.New("classDiagram has no classes")
	}
	return cd, cd.checkLimits(MermaidClass)
}

func parseERDiagram(lines []string) (*erDiagram, error) {
	cd := &classDiagram{classMap: map[string]*classNode{}}
	var cur *classNode
	for _, t := range lines {
		if cur != nil {
			if t == "}" {
				cur = nil
				continue
			}
			cur.members = append(cur.members, sanitizeMermaidLabel(t))
			continue
		}
		if strings.HasSuffix(t, "{") {
			if name := strings.TrimSpace(strings.TrimSuffix(t, "{")); name != "" {
				cur = cd.ensureClass(name)
			}
			continue
		}
		if err := cd.parseERRel(t); err != nil {
			return nil, err
		}
	}
	if cur != nil {
		return nil, errors.New("unclosed entity block in erDiagram")
	}
	if len(cd.classes) == 0 {
		return nil, errors.New("erDiagram has no entities")
	}
	return &erDiagram{cd: cd}, cd.checkLimits(MermaidER)
}

// reERRel 认出一行实体关系：两端是数量符号，中间是实线或虚线，冒号后面是说明。
var reERRel = regexp.MustCompile(`^("[^"]+"|\S+?)\s*(\|o|o\||\|\||\}o|\}\|)(--|\.\.)(o\||\|o|\|\||o\{|\|\{)\s*("[^"]+"|[^\s:]+)\s*(?::(.*))?$`)

// parseERRel 读入一行实体关系；说明里带冒号却认不出关系符号时返回错误，由界面显示源码。
func (c *classDiagram) parseERRel(line string) error {
	m := reERRel.FindStringSubmatch(line)
	if m == nil {
		if colon := strings.IndexByte(line, ':'); colon > 0 && len(strings.Fields(line[:colon])) >= 3 {
			return fmt.Errorf("unrecognized erDiagram relation %q", line)
		}
		return nil
	}
	from, to := c.ensureClass(m[1]).name, c.ensureClass(m[5]).name
	c.rels = append(c.rels, classRel{
		from: from, to: to, label: sanitizeMermaidLabel(m[6]), dashed: m[3] == "..",
		tail: erMarks[m[2]], head: erMarks[m[4]],
	})
	return nil
}
