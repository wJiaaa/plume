// pdf_layout.go 按文字在页面上的位置拼接内容流里的文字：明显换到另一行才换行，留了空隙才补空格。
package doctext

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxPDFStateDepth = 256 // 图形状态最多嵌套保存的层数

	// 以下都是字号的倍数。
	pdfLineShift    = 0.5  // 垂直方向离开基线这么远就算换行（上下标通常只移 0.3 左右）
	pdfWordGap      = 0.14 // 字宽确切时，空隙超过它就补空格
	pdfLooseWordGap = 0.3  // 字宽靠估算时放宽，免得把一个词拆开
	pdfWideWordGap  = 0.5  // 两个汉字之间的空隙多半是两端对齐撑开的，更宽才算分隔
	pdfJumpBack     = 2    // 往回跳这么多，说明不是接着写
)

// pdfMatrix 是 PDF 的 [a b c d e f] 变换。
type pdfMatrix [6]float64

var pdfIdentity = pdfMatrix{1, 0, 0, 1, 0, 0}

// then 返回先做 m 再做 n 的变换。
func (m pdfMatrix) then(n pdfMatrix) pdfMatrix {
	return pdfMatrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

type pdfTextState struct {
	ctm                                          pdfMatrix
	font                                         *pdfFont
	size, charSpace, wordSpace, stretch, leading float64
}

// pdfTextReader 执行内容流里和文字有关的指令。
type pdfTextReader struct {
	fonts   map[string]*pdfFont
	state   pdfTextState
	saved   []pdfTextState
	unsaved int // 超过深度上限、没有保存的层数
	tm, tlm pdfMatrix
	moved   bool // 上一段文字之后重新定过位

	markDepth int // 标记内容嵌套层数
	spanDepth int // 正在生效的 ActualText 所在层数，0 表示没有
	spanText  string

	out pdfTextWriter
}

// extractTextFromContentStream 抽取一页内容流里的文字。
func extractTextFromContentStream(stream []byte, fonts map[string]*pdfFont) string {
	r := &pdfTextReader{fonts: fonts, tm: pdfIdentity, tlm: pdfIdentity}
	r.state = pdfTextState{ctm: pdfIdentity, stretch: 1}
	lx := pdfLexer{b: stream}
	var args []pdfOperand
	for {
		op, arg, ok := lx.next()
		if !ok {
			return r.out.b.String()
		}
		if op != "" {
			if !r.graphicsOp(op, args) && !r.positionOp(op, args) {
				r.contentOp(op, args)
			}
			args = args[:0]
			continue
		}
		if len(args) == maxPDFOperands {
			args = append(args[:0], args[maxPDFOperands/2:]...)
		}
		args = append(args, arg)
	}
}

// pdfNumbers 取末尾 n 个数字操作数，不够或不是数字返回 false。
func pdfNumbers(args []pdfOperand, n int) ([]float64, bool) {
	if len(args) < n {
		return nil, false
	}
	out := make([]float64, n)
	for i, arg := range args[len(args)-n:] {
		if arg.kind != pdfOperandNumber {
			return nil, false
		}
		out[i] = arg.num
	}
	return out, true
}

// graphicsOp 处理坐标系的保存、恢复和变换，以及文字参数。
func (r *pdfTextReader) graphicsOp(op string, args []pdfOperand) bool {
	switch op {
	case "q":
		if len(r.saved) < maxPDFStateDepth {
			r.saved = append(r.saved, r.state)
		} else {
			r.unsaved++
		}
		return true
	case "Q":
		if r.unsaved > 0 {
			r.unsaved--
		} else if n := len(r.saved); n > 0 {
			r.state, r.saved = r.saved[n-1], r.saved[:n-1]
			r.moved = true
		}
		return true
	case "cm":
		if v, ok := pdfNumbers(args, 6); ok {
			r.state.ctm = pdfMatrix(v).then(r.state.ctm)
			r.moved = true
		}
		return true
	case "Tf":
		if len(args) >= 2 && args[len(args)-2].kind == pdfOperandName {
			r.state.font = r.fonts[string(args[len(args)-2].text)]
			r.state.size = args[len(args)-1].num
		}
		return true
	}
	v, ok := pdfNumbers(args, 1)
	if !ok {
		return false
	}
	switch op {
	case "Tc":
		r.state.charSpace = v[0]
	case "Tw":
		r.state.wordSpace = v[0]
	case "Tz":
		r.state.stretch = v[0] / 100
	case "TL":
		r.state.leading = v[0]
	default:
		return false
	}
	return true
}

// positionOp 处理文字位置的移动。
func (r *pdfTextReader) positionOp(op string, args []pdfOperand) bool {
	switch op {
	case "BT":
		r.setLine(pdfIdentity)
	case "Tm":
		if v, ok := pdfNumbers(args, 6); ok {
			r.setLine(pdfMatrix(v))
		}
	case "Td", "TD":
		if v, ok := pdfNumbers(args, 2); ok {
			if op == "TD" {
				r.state.leading = -v[1]
			}
			r.setLine(pdfMatrix{1, 0, 0, 1, v[0], v[1]}.then(r.tlm))
		}
	case "T*":
		r.nextLine()
	default:
		return false
	}
	return true
}

func (r *pdfTextReader) setLine(m pdfMatrix) {
	r.tm, r.tlm, r.moved = m, m, true
}

// nextLine 是文件里写明的换行，不看位移大小。
func (r *pdfTextReader) nextLine() {
	r.setLine(pdfMatrix{1, 0, 0, 1, 0, -r.state.leading}.then(r.tlm))
	r.out.breakLine = true
}

// contentOp 处理显示文字和标记内容。
func (r *pdfTextReader) contentOp(op string, args []pdfOperand) {
	switch op {
	case "Tj", "'", "\"":
		if op != "Tj" {
			r.nextLine()
		}
		if v, ok := pdfNumbers(args[:max(len(args)-1, 0)], 2); ok && op == "\"" {
			r.state.wordSpace, r.state.charSpace = v[0], v[1]
		}
		if n := len(args); n > 0 && args[n-1].kind == pdfOperandString {
			r.show(args[n-1].text)
		}
	case "TJ":
		if n := len(args); n > 0 && args[n-1].kind == pdfOperandArray {
			for _, item := range args[n-1].items {
				if item.kind == pdfOperandString {
					r.show(item.text)
				} else {
					r.shift(-item.num / 1000 * r.state.size * r.state.stretch)
				}
			}
		}
	case "BMC", "BDC":
		r.markDepth++
		if n := len(args); n > 0 && r.spanDepth == 0 && len(args[n-1].text) > 0 && args[n-1].kind == pdfOperandDict {
			r.spanDepth, r.spanText = r.markDepth, decodePDFTextString(args[n-1].text)
		}
	case "EMC":
		if r.markDepth == r.spanDepth {
			r.spanDepth, r.spanText = 0, ""
		}
		r.markDepth = max(r.markDepth-1, 0)
	}
}

func (r *pdfTextReader) shift(dx float64) {
	r.tm = pdfMatrix{1, 0, 0, 1, dx, 0}.then(r.tm)
}

// show 输出一段文字并把笔位往后移。标了 ActualText 的只输出一次那份真实文字，字形本身的编码不可信。
func (r *pdfTextReader) show(raw []byte) {
	st := &r.state
	text := st.font.decode(raw)
	width, count, exact := st.font.advance(raw, text)
	spacing := float64(count) * st.charSpace
	if st.font == nil || !st.font.composite {
		spacing += float64(strings.Count(string(raw), " ")) * st.wordSpace
	}
	from := r.tm.then(st.ctm)
	r.shift((width*st.size + spacing) * st.stretch)
	to := r.tm.then(st.ctm)
	if r.spanDepth > 0 {
		if r.spanText == "" { // 真实文字已经输出过，剩下的字形只占位置
			r.out.last.x1, r.out.last.y1, r.moved = to[4], to[5], false
			return
		}
		text, r.spanText = r.spanText, ""
	}

	along, up := math.Hypot(from[0], from[1]), math.Hypot(from[2], from[3])
	if along == 0 {
		return
	}
	r.out.add(pdfRun{
		text: text,
		x0:   from[4], y0: from[5], x1: to[4], y1: to[5],
		ux: from[0] / along, uy: from[1] / along,
		em:    math.Abs(st.size * st.stretch * along),
		high:  math.Abs(st.size * up),
		exact: exact,
	}, r.moved)
	r.moved = false
}

// pdfRun 是一次显示的文字及其基线在页面上的起止位置。
type pdfRun struct {
	text           string
	x0, y0, x1, y1 float64
	ux, uy         float64 // 书写方向的单位向量
	em, high       float64 // 沿书写方向和垂直方向的字号
	exact          bool    // 终点由文件给的字宽算出，不是估算
}

type pdfTextWriter struct {
	b         strings.Builder
	last      pdfRun
	started   bool
	breakLine bool
}

func (w *pdfTextWriter) add(run pdfRun, moved bool) {
	if run.text == "" {
		return
	}
	if w.started {
		w.b.WriteString(w.separator(run, moved))
	}
	w.b.WriteString(run.text)
	w.last, w.started, w.breakLine = run, true, false
}

// separator 按两段文字的相对位置决定中间补换行、空格还是什么都不补。
func (w *pdfTextWriter) separator(run pdfRun, moved bool) string {
	last := w.last
	drift := math.Abs((run.y0-last.y0)*last.ux - (run.x0-last.x0)*last.uy)
	gap := (run.x0-last.x1)*last.ux + (run.y0-last.y1)*last.uy
	em, high := math.Max(run.em, last.em), math.Max(run.high, last.high)
	jumpedBack := gap < -pdfJumpBack*em
	turned := run.ux*last.ux+run.uy*last.uy < 0.9
	if w.breakLine || turned || drift > pdfLineShift*high || (jumpedBack && drift > 0.05*high) {
		return "\n"
	}

	prev, _ := utf8.DecodeLastRuneInString(last.text)
	next, _ := utf8.DecodeRuneInString(run.text)
	if unicode.IsSpace(prev) || unicode.IsSpace(next) {
		return ""
	}
	limit := pdfWordGap
	switch {
	case isWidePDFRune(prev) && isWidePDFRune(next):
		limit = pdfWideWordGap
	case moved && !last.exact:
		limit = pdfLooseWordGap
	}
	if jumpedBack || gap > limit*run.em {
		return " "
	}
	return ""
}
