// word_numbering.go 处理 Word 的多级编号：解析 numbering.xml、从段落和样式里找编号、按模板拼出「第一章」「1.1」这样的序号。
// 预览和给模型的文字共用这一份规则，核心入口为 ParseWordLists。
package ooxml

import (
	"bytes"
	"encoding/xml"
	"slices"
	"strconv"
	"strings"
)

// maxWordListLevel 是 Word 的最深编号级别（从 0 数）。
const maxWordListLevel = 8

// WordListRef 是段落或样式上直接写的编号；没写级别时由编号定义里挂着的样式决定。
type WordListRef struct {
	set      bool
	numID    string
	levelSet bool
	level    int
}

func (r WordListRef) mergeOver(base WordListRef) WordListRef {
	if !r.set {
		return base
	}
	out := base
	out.set = true
	if r.numID != "" {
		out.numID = r.numID
	}
	if r.levelSet {
		out.levelSet, out.level = true, r.level
	}
	return out
}

// active 说明这一段确实带编号；编号写成 0 是「取消样式里带的编号」。
func (r WordListRef) active() bool {
	return r.set && r.numID != "0"
}

// ApplyToken 读入段落属性里和编号有关的标签，其他标签不理会。
func (r *WordListRef) ApplyToken(t xml.StartElement) {
	switch t.Name.Local {
	case "numPr":
		r.set = true
	case "ilvl":
		if lv, ok := ParseIntAttr(t.Attr, "val"); ok && lv >= 0 {
			r.levelSet, r.level = true, min(lv, maxWordListLevel)
		}
	case "numId":
		r.numID = AttrVal(t.Attr, "val")
	}
}

type wordListLevel struct {
	numFmt     string
	text       string // 编号模板，如「第%1章」「%1.%2」
	textSet    bool
	start      int
	legal      bool   // 上级编号一律按阿拉伯数字代入
	styleID    string // 挂在这一级上的段落样式
	restart    int    // 用到第几级（从 1 数）就重新数，0 表示从不
	restartSet bool   // 没写明 restart 时，任何上级出现都重新数
}

// wordList 是一套编号定义。几个列表引用同一套定义时共用计数，所以计数放在这里。
type wordList struct {
	levels  map[int]wordListLevel
	counter [maxWordListLevel + 1]int
	started [maxWordListLevel + 1]bool
}

// wordListInstance 是正文里引用的一个编号，可以改写某几级的起始值或格式。
type wordListInstance struct {
	list      *wordList
	starts    map[int]int  // 改写的起始值
	pending   map[int]bool // 改写了起始值、还没用到过的级别：第一次用到时从头数，不接着前一个列表
	overrides map[int]wordListLevel
}

func (in *wordListInstance) levelDef(level int) (wordListLevel, bool) {
	def, ok := in.overrides[level]
	if !ok {
		def, ok = in.list.levels[level]
	}
	if start, set := in.starts[level]; set {
		def.start = start
	}
	return def, ok
}

// wordListStyle 是一个段落样式里和编号有关的部分。
type wordListStyle struct {
	basedOn string
	ref     WordListRef
}

// WordLists 是一份 Word 文档的编号定义和当前计数；为 nil 时按没有编号定义处理。
type WordLists struct {
	lists  map[string]*wordListInstance // 编号 -> 定义与计数
	styles map[string]wordListStyle
}

// ParseWordLists 读入 numbering.xml 和 styles.xml，两者都可以为空。
func ParseWordLists(numberingXML, stylesXML []byte) *WordLists {
	w := &WordLists{lists: map[string]*wordListInstance{}, styles: map[string]wordListStyle{}}
	w.parseNumberingXML(numberingXML)
	w.parseStylesXML(stylesXML)
	return w
}

func (w *WordLists) parseStylesXML(data []byte) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var id string
	var cur wordListStyle
	inPPr := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "style":
				id, cur = AttrVal(t.Attr, "styleId"), wordListStyle{}
			case "basedOn":
				cur.basedOn = AttrVal(t.Attr, "val")
			case "pPr":
				inPPr = true
			default:
				if inPPr {
					cur.ref.ApplyToken(t)
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "pPr":
				inPPr = false
			case "style":
				if id != "" {
					w.styles[id] = cur
				}
			}
		}
	}
}

// styleChain 返回样式自己和它逐级继承的样式名，自己在前；最多 12 级，遇到循环就停。
func (w *WordLists) styleChain(styleID string) []string {
	if w == nil {
		return nil
	}
	var chain []string
	for id := styleID; id != "" && len(chain) < 12 && !slices.Contains(chain, id); {
		def, ok := w.styles[id]
		if !ok {
			break
		}
		chain = append(chain, id)
		id = def.basedOn
	}
	return chain
}

type wordNumberingParser struct {
	lists    map[string]*wordList
	listOf   map[string]string // 编号 -> 定义
	owner    map[string]string // 列表样式名 -> 写着各级格式的定义
	linked   map[string]string // 只写了列表样式名的定义 -> 样式名
	nums     map[string]*wordListInstance
	curList  string
	curNum   string
	override int
	level    int
	def      wordListLevel
}

func (w *WordLists) parseNumberingXML(data []byte) {
	p := &wordNumberingParser{
		lists:    map[string]*wordList{},
		listOf:   map[string]string{},
		owner:    map[string]string{},
		linked:   map[string]string{},
		nums:     map[string]*wordListInstance{},
		override: -1,
		level:    -1,
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			p.onStart(t)
		case xml.EndElement:
			p.onEnd(t.Name.Local)
		}
	}
	for numID, inst := range p.nums {
		listID := p.listOf[numID]
		if owner := p.owner[p.linked[listID]]; owner != "" {
			listID = owner
		}
		if inst.list = p.lists[listID]; inst.list != nil {
			w.lists[numID] = inst
		}
	}
}

func (p *wordNumberingParser) onStart(t xml.StartElement) {
	val := AttrVal(t.Attr, "val")
	switch t.Name.Local {
	case "abstractNum":
		p.curList = AttrVal(t.Attr, "abstractNumId")
		p.lists[p.curList] = &wordList{levels: map[int]wordListLevel{}}
	case "styleLink":
		p.owner[val] = p.curList
	case "numStyleLink":
		p.linked[p.curList] = val
	case "num":
		p.curNum = AttrVal(t.Attr, "numId")
		p.nums[p.curNum] = &wordListInstance{
			starts:    map[int]int{},
			pending:   map[int]bool{},
			overrides: map[int]wordListLevel{},
		}
	case "abstractNumId":
		if p.curNum != "" {
			p.listOf[p.curNum] = val
		}
	case "lvlOverride":
		p.override = -1
		if lv, ok := ParseIntAttr(t.Attr, "ilvl"); ok && lv >= 0 && lv <= maxWordListLevel && p.curNum != "" {
			p.override = lv
		}
	case "startOverride":
		if n, err := strconv.Atoi(val); err == nil && n >= 0 && p.override >= 0 {
			inst := p.nums[p.curNum]
			inst.starts[p.override], inst.pending[p.override] = n, true
		}
	case "lvl":
		p.level = -1
		if lv, ok := ParseIntAttr(t.Attr, "ilvl"); ok && lv >= 0 && lv <= maxWordListLevel {
			p.level, p.def = lv, wordListLevel{start: 1}
		}
	default:
		if p.level >= 0 {
			p.def.applyToken(t.Name.Local, val, !IsOff(t.Attr))
		}
	}
}

func (l *wordListLevel) applyToken(local, val string, on bool) {
	switch local {
	case "numFmt":
		l.numFmt = strings.ToLower(strings.TrimSpace(val))
	case "lvlText":
		l.text, l.textSet = val, true
	case "start":
		if n, err := strconv.Atoi(val); err == nil && n >= 0 {
			l.start = n
		}
	case "lvlRestart":
		if n, err := strconv.Atoi(val); err == nil && n >= 0 {
			l.restart, l.restartSet = n, true
		}
	case "isLgl":
		l.legal = on
	case "pStyle":
		l.styleID = val
	}
}

func (p *wordNumberingParser) onEnd(local string) {
	switch local {
	case "lvl":
		if p.level < 0 {
			return
		}
		if p.override >= 0 {
			p.nums[p.curNum].overrides[p.level] = p.def
		} else if list := p.lists[p.curList]; list != nil {
			list.levels[p.level] = p.def
		}
		p.level = -1
	case "lvlOverride":
		p.override = -1
	case "abstractNum":
		p.curList = ""
	case "num":
		p.curNum = ""
	}
}

// WordListPlace 是一个段落最终采用的编号和级别。
type WordListPlace struct {
	Active bool // 为 false 时这一段不带编号
	Level  int
	numID  string
}

// Place 合并段落直接写的编号和它的样式里带的编号；没写级别时看编号定义的哪一级挂着这个样式。
func (w *WordLists) Place(styleID string, direct WordListRef) WordListPlace {
	chain := w.styleChain(styleID)
	var ref WordListRef
	for i := len(chain) - 1; i >= 0; i-- {
		ref = w.styles[chain[i]].ref.mergeOver(ref)
	}
	ref = direct.mergeOver(ref)
	if !ref.active() {
		return WordListPlace{}
	}
	place := WordListPlace{Active: true, Level: ref.level, numID: ref.numID}
	if w == nil || w.lists[ref.numID] == nil || direct.levelSet {
		return place
	}
	inst := w.lists[ref.numID]
	for _, id := range chain {
		for lv := 0; lv <= maxWordListLevel; lv++ {
			if lvl, ok := inst.levelDef(lv); ok && lvl.styleID == id {
				place.Level = lv
				return place
			}
		}
	}
	return place
}

// Next 给这一段计一个数并返回序号文字；第二个返回值说明它是数字编号而不是圆点。每个带编号的段落按出现顺序只能调用一次。
func (w *WordLists) Next(place WordListPlace) (string, bool) {
	level := min(max(0, place.Level), maxWordListLevel)
	bullets := []string{"•", "◦", "▪"}
	if w == nil {
		return bullets[0], false
	}
	inst := w.lists[place.numID]
	if inst == nil {
		return bullets[level%len(bullets)], false
	}
	def, ok := inst.levelDef(level)
	if !ok || def.numFmt == "" || def.numFmt == "bullet" {
		return bullets[level%len(bullets)], false
	}
	inst.count(level, def)
	if !def.textSet {
		def.text = "%" + strconv.Itoa(level+1) + "."
	}
	return inst.fill(def), true
}

func (in *wordListInstance) count(level int, def wordListLevel) {
	list := in.list
	if list.started[level] && !in.pending[level] {
		list.counter[level]++
	} else {
		list.counter[level] = def.start
	}
	delete(in.pending, level)
	list.started[level] = true
	for lower := level + 1; lower <= maxWordListLevel; lower++ {
		sub, _ := in.levelDef(lower)
		if !sub.restartSet || level < sub.restart {
			list.started[lower] = false
		}
	}
}

// fill 把模板里的 %1 到 %9 换成各级当前的数。
func (in *wordListInstance) fill(def wordListLevel) string {
	var b strings.Builder
	for i := 0; i < len(def.text); i++ {
		c := def.text[i]
		if c != '%' || i+1 >= len(def.text) || def.text[i+1] < '1' || def.text[i+1] > '9' {
			b.WriteByte(c)
			continue
		}
		i++
		ref := int(def.text[i] - '1')
		refDef, ok := in.levelDef(ref)
		if !ok {
			continue
		}
		if def.legal {
			refDef.numFmt = "decimal"
		}
		b.WriteString(in.ordinal(ref, refDef))
	}
	return b.String()
}

func (in *wordListInstance) ordinal(level int, def wordListLevel) string {
	n := in.list.counter[level]
	if !in.list.started[level] {
		n = def.start // 上级还没出现过，按它的起始值显示
	}
	if def.numFmt == "none" {
		return ""
	}
	return FormatListOrdinal(def.numFmt, n)
}
