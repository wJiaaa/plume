// mermaid_render.go 实现 Mermaid 严格安全清洗（securityLevel: strict）、7 类图表统一 Parse 入口、
// 由 theme.Palette + p.DarkMix 派生的 11 色调色板与 400 条 LRU 缓存渲染入口。
package diagram

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// MermaidKind 标识已支持的 Mermaid 图表类型。
type MermaidKind string

const (
	MermaidFlowchart MermaidKind = "flowchart"
	MermaidSequence  MermaidKind = "sequenceDiagram"
	MermaidState     MermaidKind = "stateDiagram"
	MermaidClass     MermaidKind = "classDiagram"
	MermaidPie       MermaidKind = "pie"
	MermaidGantt     MermaidKind = "gantt"
	MermaidER        MermaidKind = "erDiagram"
)

// MermaidDoc 是先 Parse 后 Render 契约下的已校验中间表示，防止流式残缺语法抖动。
type MermaidDoc struct {
	Kind  MermaidKind
	Flow  *flowGraph
	Seq   *seqDiagram
	Class *classDiagram
	Pie   *pieChart
	Gantt *ganttChart
	ER    *erDiagram
}

// MermaidPalette 封装 11 个语义调色板 token（6 基础层级色 + 5 系列分类色），严格随 p.DarkMix 平滑插值。
type MermaidPalette struct {
	Surface string
	Card    string
	Subtle  string
	Text    string
	Muted   string
	Border  string
	Edge    string
	Series  [5]string // 5 组和谐分类强调色（与 6 基础色合称 11 色 token）
	DarkKey int       // 量化后的 DarkMix 缓存桶（0..20）
}

// mermaidInk 是图表用到的全部颜色，流程图直接拿来绘制，其余图表写进 SVG。
type mermaidInk struct {
	surface, card, subtle, text, muted, border, edge style.Color
	series                                           [5]style.Color
}

// inkFromTheme 从语义色板与连续 DarkMix 派生图表颜色，零硬编码 #hex、零 p.Dark 硬切。
func inkFromTheme(p theme.Palette) mermaidInk {
	mix := max(0, min(1, p.DarkMix))
	card := p.Float
	if !card.IsSet() || card.A == 0 {
		card = p.Card
	}
	ink := mermaidInk{
		surface: p.Card.Alpha(theme.Lerp(0.55, 0.42, mix)),
		card:    card,
		subtle:  p.Ink.Alpha(theme.Lerp(0.035, 0.055, mix)),
		text:    p.Ink,
		muted:   p.InkMuted,
		border:  p.Line,
		edge:    p.InkMuted.Alpha(theme.Lerp(0.75, 0.80, mix)),
	}
	soften := theme.Lerp(0.12, 0.16, mix)
	for i, c := range [5]style.Color{p.Accent, p.Ok, p.Violet, p.Warning, p.Danger} {
		ink.series[i] = c.MixOklab(p.Ink, soften)
	}
	return ink
}

// PaletteFromTheme 把图表颜色写成 SVG 可用的字符串。
func PaletteFromTheme(p theme.Palette) MermaidPalette {
	ink := inkFromTheme(p)
	out := MermaidPalette{
		Surface: cssRGBA(ink.surface),
		Card:    cssRGBA(ink.card),
		Subtle:  cssRGBA(ink.subtle),
		Text:    cssRGBA(ink.text),
		Muted:   cssRGBA(ink.muted),
		Border:  cssRGBA(ink.border),
		Edge:    cssRGBA(ink.edge),
		DarkKey: int(math.Round(float64(max(0, min(1, p.DarkMix))) * 20)),
	}
	for i, c := range ink.series {
		out.Series[i] = cssRGBA(c)
	}
	return out
}

var (
	reHTMLTag         = regexp.MustCompile(`(?i)<\/?[a-z][^>]*>`)
	reUnsafeScheme    = regexp.MustCompile(`(?i)(javascript|vbscript|data)\s*:`)
	reUnsafeDirective = regexp.MustCompile(`(?i)^\s*(click\s+|%%\{)`)
)

// sanitizeMermaidLabel 强制执行 securityLevel:"strict"：剥离 HTML 标签与脚本协议，仅保留纯文本。
func sanitizeMermaidLabel(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = s[1 : len(s)-1]
	}
	s = strings.ReplaceAll(s, "<br/>", " ")
	s = strings.ReplaceAll(s, "<br />", " ")
	s = strings.ReplaceAll(s, "<br>", " ")
	s = strings.ReplaceAll(s, "\\n", " ")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = reUnsafeScheme.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// errEmptyMermaid 表示源码里还没有任何有效内容。
var errEmptyMermaid = errors.New("empty mermaid diagram")

// isIgnoredMermaidLine 判断清洗后的 Mermaid 源码行是否为空行、注释或被安全/样式规则忽略的指令行。
func isIgnoredMermaidLine(t string) bool {
	return t == "" ||
		strings.HasPrefix(t, "%%") ||
		reUnsafeDirective.MatchString(t) ||
		strings.HasPrefix(t, "classDef ") ||
		strings.HasPrefix(t, "style ") ||
		strings.HasPrefix(t, "linkStyle ")
}

func preprocessMermaidLines(src string) ([]string, error) {
	if len(src) > 65536 {
		return nil, errors.New("mermaid source exceeds size limit")
	}
	lower := strings.ToLower(src)
	if strings.Contains(lower, "<script") || strings.Contains(lower, "javascript:") {
		return nil, errors.New("unsafe mermaid payload rejected under securityLevel:strict")
	}
	rawLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		t := strings.TrimSpace(line)
		if isIgnoredMermaidLine(t) {
			continue
		}
		lines = append(lines, t)
	}
	if len(lines) == 0 {
		return nil, errEmptyMermaid
	}
	return lines, nil
}

// splitMermaidHead 分开首行和正文；首行可以用分号结尾，后面还能接着写，如 graph TD; A-->B。
func splitMermaidHead(lines []string) (header string, body []string) {
	header, rest, found := strings.Cut(lines[0], ";")
	if body = lines[1:]; found && strings.TrimSpace(rest) != "" {
		body = append([]string{strings.TrimSpace(rest)}, body...)
	}
	return header, body
}

// mermaidHead 从首行认出图表类型；流程图另返回方向。
func mermaidHead(header string) (kind MermaidKind, dir string, err error) {
	fields := strings.Fields(header)
	if len(fields) == 0 {
		return "", "", errors.New("missing mermaid diagram header")
	}
	switch head := fields[0]; head {
	case "flowchart", "graph":
		if len(fields) < 2 {
			return MermaidFlowchart, "TD", nil
		}
		switch dir = strings.ToUpper(fields[1]); dir {
		case "TD", "TB", "LR", "RL", "BT":
			return MermaidFlowchart, dir, nil
		}
		return "", "", fmt.Errorf("unsupported flowchart direction %q", fields[1])
	case "stateDiagram", "stateDiagram-v2":
		return MermaidState, "", nil
	case "sequenceDiagram", "classDiagram", "pie", "gantt", "erDiagram":
		return MermaidKind(head), "", nil
	default:
		return "", "", fmt.Errorf("unsupported mermaid diagram type %q", head)
	}
}

// parseFlow 解析流程图或状态图正文。
func parseFlow(kind MermaidKind, dir string, body []string, draft bool) (*flowGraph, error) {
	if kind == MermaidState {
		return parseStateDiagram(body)
	}
	return parseFlowchart(dir, body, draft)
}

// ParseMermaid 先对源码做严格安全清洗与结构校验，再构建完整图表 AST；残缺或未知语法返回错误。
func ParseMermaid(src string) (*MermaidDoc, error) {
	lines, err := preprocessMermaidLines(src)
	if err != nil {
		return nil, err
	}
	header, body := splitMermaidHead(lines)
	kind, dir, err := mermaidHead(header)
	if err != nil {
		return nil, err
	}
	switch kind {
	case MermaidFlowchart, MermaidState:
		fg, err := parseFlow(kind, dir, body, false)
		if err != nil {
			return nil, err
		}
		if len(fg.nodes) == 0 {
			return nil, fmt.Errorf("%s has no nodes", kind)
		}
		return &MermaidDoc{Kind: kind, Flow: fg}, nil
	case MermaidSequence:
		sd, err := parseSequenceDiagram(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidSequence, Seq: sd}, nil
	case MermaidClass:
		cd, err := parseClassDiagram(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidClass, Class: cd}, nil
	case MermaidPie:
		pc, err := parsePieChart(header, body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidPie, Pie: pc}, nil
	case MermaidGantt:
		gc, err := parseGanttChart(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidGantt, Gantt: gc}, nil
	case MermaidER:
		er, err := parseERDiagram(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidER, ER: er}, nil
	default:
		return nil, fmt.Errorf("unsupported mermaid diagram type %q", kind)
	}
}

// isThemeIndependentMermaid 检查首条有效头行是否属于绘制期动态取色的流程图或状态图。
func isThemeIndependentMermaid(src string) bool {
	if len(src) > 65536 {
		return false
	}
	rest := src
	for len(rest) > 0 {
		line, next, found := strings.Cut(rest, "\n")
		if found {
			rest = next
		} else {
			rest = ""
		}
		t := strings.TrimSpace(line)
		if isIgnoredMermaidLine(t) {
			continue
		}
		header, _ := splitMermaidHead([]string{t})
		kind, _, err := mermaidHead(header)
		return err == nil && (kind == MermaidFlowchart || kind == MermaidState)
	}
	return false
}

// RenderMermaid 执行「先 Parse 后 Render」离线排版并经 400 条 LRU 缓存（含负缓存）返回结果：
// 流程图与状态图给出可直接绘制的 FlowScene（缓存键与主题无关），其余类型给出按主题着色的 SVG。
func RenderMermaid(src string, p theme.Palette) (MermaidResult, error) {
	var pal MermaidPalette
	var cacheKey string
	if isThemeIndependentMermaid(src) {
		cacheKey = "flow:" + src
	} else {
		pal = PaletteFromTheme(p)
		cacheKey = fmt.Sprintf("m:%d:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s",
			pal.DarkKey,
			pal.Surface, pal.Card, pal.Subtle, pal.Text, pal.Muted, pal.Border, pal.Edge,
			pal.Series[0], pal.Series[1], pal.Series[2], pal.Series[3], pal.Series[4],
			src)
	}
	if val, err, hit := defaultMermaidCache.Get(cacheKey); hit {
		return val, err
	}
	res, err := renderMermaidBuiltin(src, pal)
	defaultMermaidCache.Put(cacheKey, res, err)
	return res, err
}

func renderMermaidBuiltin(src string, pal MermaidPalette) (MermaidResult, error) {
	doc, err := ParseMermaid(src)
	if err != nil {
		return MermaidResult{}, err
	}
	var raw string
	var w, h float64
	switch doc.Kind {
	case MermaidFlowchart, MermaidState:
		scene := newFlowScene(doc.Flow)
		return MermaidResult{Width: scene.Width, Height: scene.Height, Kind: doc.Kind, Flow: scene}, nil
	case MermaidSequence:
		raw, w, h = renderSequenceSVG(doc.Seq, pal)
	case MermaidClass:
		raw, w, h = renderClassSVG(doc.Class, pal)
	case MermaidPie:
		raw, w, h = renderPieSVG(doc.Pie, pal)
	case MermaidGantt:
		raw, w, h = renderGanttSVG(doc.Gantt, pal)
	case MermaidER:
		raw, w, h = renderClassSVG(doc.ER.cd, pal)
	default:
		return MermaidResult{}, fmt.Errorf("unsupported mermaid kind %q", doc.Kind)
	}
	parsed, err := ui.ParseSVG([]byte(raw))
	if err != nil {
		return MermaidResult{}, fmt.Errorf("parse mermaid svg: %w", err)
	}
	tiles, err := splitMermaidTiles(raw, w, h)
	if err != nil {
		return MermaidResult{}, err
	}
	return MermaidResult{
		SVG: parsed, RawSVG: raw, Width: float32(w), Height: float32(h), Kind: doc.Kind, Tiles: tiles,
	}, nil
}
