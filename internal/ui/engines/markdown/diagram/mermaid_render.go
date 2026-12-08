// mermaid_render.go 实现 Mermaid 严格安全清洗（securityLevel: strict）、7 类图表统一 Parse 入口、
// 由 theme.Palette + p.DarkMix 派生的 11 色调色板与 400 条 LRU 缓存渲染入口。
package diagram

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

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

// PaletteFromTheme 从 Plume 语义色板与连续 DarkMix 派生 11 色 Mermaid 调色板，零硬编码 #hex、零 p.Dark 硬切。
func PaletteFromTheme(p theme.Palette) MermaidPalette {
	mix := p.DarkMix
	if mix < 0 {
		mix = 0
	}
	if mix > 1 {
		mix = 1
	}
	surface := p.Card.Alpha(theme.Lerp(0.55, 0.42, mix))
	card := p.Float
	if !card.IsSet() || card.A == 0 {
		card = p.Card
	}
	subtle := p.Ink.Alpha(theme.Lerp(0.035, 0.055, mix))
	edge := p.InkMuted.Alpha(theme.Lerp(0.75, 0.80, mix))

	soften := theme.Lerp(0.12, 0.16, mix)
	s0 := p.Accent.MixOklab(p.Ink, soften)
	s1 := p.Ok.MixOklab(p.Ink, soften)
	s2 := p.Violet.MixOklab(p.Ink, soften)
	s3 := p.Warning.MixOklab(p.Ink, soften)
	s4 := p.Danger.MixOklab(p.Ink, soften)

	return MermaidPalette{
		Surface: cssRGBA(surface),
		Card:    cssRGBA(card),
		Subtle:  cssRGBA(subtle),
		Text:    cssRGBA(p.Ink),
		Muted:   cssRGBA(p.InkMuted),
		Border:  cssRGBA(p.Line),
		Edge:    cssRGBA(edge),
		Series:  [5]string{cssRGBA(s0), cssRGBA(s1), cssRGBA(s2), cssRGBA(s3), cssRGBA(s4)},
		DarkKey: int(math.Round(float64(mix) * 20)),
	}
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
		if t == "" || strings.HasPrefix(t, "%%") || reUnsafeDirective.MatchString(t) {
			continue
		}
		if strings.HasPrefix(t, "classDef ") || strings.HasPrefix(t, "style ") || strings.HasPrefix(t, "linkStyle ") {
			continue
		}
		lines = append(lines, t)
	}
	if len(lines) == 0 {
		return nil, errors.New("empty mermaid diagram")
	}
	return lines, nil
}

// ParseMermaid 先对源码做严格安全清洗与结构校验，再构建完整图表 AST；残缺或未知语法返回错误。
func ParseMermaid(src string) (*MermaidDoc, error) {
	lines, err := preprocessMermaidLines(src)
	if err != nil {
		return nil, err
	}
	header := lines[0]
	fields := strings.Fields(header)
	if len(fields) == 0 {
		return nil, errors.New("missing mermaid diagram header")
	}
	head, body := fields[0], lines[1:]

	switch {
	case head == "flowchart" || head == "graph":
		dir := "TD"
		if len(fields) >= 2 {
			d := strings.ToUpper(fields[1])
			switch d {
			case "TD", "TB", "LR", "RL", "BT":
				dir = d
			default:
				return nil, fmt.Errorf("unsupported flowchart direction %q", fields[1])
			}
		}
		fg, err := parseFlowchart(dir, body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidFlowchart, Flow: fg}, nil
	case head == "sequenceDiagram":
		sd, err := parseSequenceDiagram(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidSequence, Seq: sd}, nil
	case head == "stateDiagram" || head == "stateDiagram-v2":
		fg, err := parseStateDiagram(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidState, Flow: fg}, nil
	case head == "classDiagram":
		cd, err := parseClassDiagram(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidClass, Class: cd}, nil
	case head == "pie":
		pc, err := parsePieChart(header, body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidPie, Pie: pc}, nil
	case head == "gantt":
		gc, err := parseGanttChart(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidGantt, Gantt: gc}, nil
	case head == "erDiagram":
		er, err := parseERDiagram(body)
		if err != nil {
			return nil, err
		}
		return &MermaidDoc{Kind: MermaidER, ER: er}, nil
	default:
		return nil, fmt.Errorf("unsupported mermaid diagram type %q", head)
	}
}

// RenderMermaid 执行「先 Parse 后 Render」离线矢量排版并经 400 条 LRU 缓存（含负缓存）输出 ui.ParseSVG 结果。
func RenderMermaid(src string, p theme.Palette) (MermaidResult, error) {
	pal := PaletteFromTheme(p)
	cacheKey := fmt.Sprintf("m:%d:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s:%s",
		pal.DarkKey,
		pal.Surface, pal.Card, pal.Subtle, pal.Text, pal.Muted, pal.Border, pal.Edge,
		pal.Series[0], pal.Series[1], pal.Series[2], pal.Series[3], pal.Series[4],
		src)
	if val, err, hit := defaultMermaidCache.Get(cacheKey); hit {
		return val, err
	}
	if ext := currentExternalRenderer(); ext != nil {
		if res, handled, err := ext.RenderMermaid(src, pal); handled {
			defaultMermaidCache.Put(cacheKey, res, err)
			return res, err
		}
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
		raw, w, h = renderFlowSVG(doc.Flow, pal)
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
	return MermaidResult{SVG: parsed, RawSVG: raw, Width: float32(w), Height: float32(h), Kind: doc.Kind}, nil
}
