// cards.go 定义单词卡片的内容与复习进度：逐张标记认识与否，不认识的可以单独再练一轮。
package quiz

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// 卡片内容问题的稳定诊断码。
const (
	ProblemDeckEmpty = "cards_empty"
	ProblemCardFace  = "cards_empty_face"
	ProblemCardTwice = "cards_duplicate"
	ProblemCardSound = "cards_no_pronunciation"
)

// Card 是一张正反两面的卡片；Sub 为音标或读音，Class 为词性，Translation 为例句的译文。
type Card struct {
	Front, Sub, Class, Back, Example, Translation string
}

// foreignWord 匹配单个小写英文单词；缩写、代码标识符和词组不算。
var foreignWord = regexp.MustCompile(`^[a-z]+(?:[-'’][a-z]+)*$`)

// Meaning 返回带词性的释义。
func (c Card) Meaning() string {
	if c.Class == "" || strings.HasPrefix(c.Back, c.Class) {
		return c.Back
	}
	return c.Class + " " + c.Back
}

// silent 报告这张卡片是用中文学英文单词，却没有给音标。
func (c Card) silent() bool {
	return c.Sub == "" && foreignWord.MatchString(c.Front) && strings.ContainsFunc(c.Back, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

// hideAnswer 把写进读音栏的年代、释义等答案挪到背面：正面只留要回忆的词和它的读音，否则不翻面就看到答案了。
func (c Card) hideAnswer() Card {
	prev := ' '
	answer := strings.ContainsFunc(c.Sub, func(r rune) bool {
		bare := unicode.IsDigit(r) && !unicode.IsLetter(prev) // 拼音的声调数字紧跟字母，不算
		prev = r
		return bare || unicode.Is(unicode.Han, r)
	})
	switch {
	case !answer:
		return c
	case c.Back == "":
		c.Back = c.Sub
	case c.Example == "":
		c.Back, c.Example = c.Sub, c.Back
	default:
		c.Back = c.Sub + "\n" + c.Back
	}
	c.Sub = ""
	return c
}

// Deck 是一组卡片。
type Deck struct {
	Title string
	Cards []Card
}

// DeckProgress 是可持久化的复习进度；Round 为空表示正在过整组卡片。
type DeckProgress struct {
	Marks   map[string]bool `json:"marks,omitempty"` // 卡片下标 -> 是否认识
	Round   []int           `json:"round,omitempty"`
	Pos     int             `json:"pos,omitempty"`
	Flipped bool            `json:"flipped,omitempty"`
}

// Started 报告用户是否已经标记过卡片。
func (p DeckProgress) Started() bool { return len(p.Marks) > 0 }

// NewDeck 去掉空白与两面都空的卡片，并返回内容问题诊断码。
func NewDeck(title string, cards []Card) (Deck, []string) {
	d := Deck{Title: strings.TrimSpace(title)}
	var problems []string
	add := func(code string) {
		if !slices.Contains(problems, code) {
			problems = append(problems, code)
		}
	}
	seen := make(map[string]bool, len(cards))
	for _, c := range cards {
		for _, field := range []*string{&c.Front, &c.Sub, &c.Class, &c.Back, &c.Example, &c.Translation} {
			*field = strings.TrimSpace(*field)
		}
		c = c.hideAnswer()
		if c.Front == "" || c.Back == "" {
			add(ProblemCardFace)
			if c.Front == "" {
				continue
			}
		}
		if c.silent() {
			add(ProblemCardSound)
		}
		if seen[c.Front] {
			add(ProblemCardTwice)
		}
		seen[c.Front] = true
		d.Cards = append(d.Cards, c)
	}
	if len(d.Cards) == 0 {
		problems = []string{ProblemDeckEmpty}
	}
	return d, problems
}

// round 返回本轮要过的卡片下标，已不存在的卡片会被跳过。
func (d Deck) round(p DeckProgress) []int {
	if len(p.Round) == 0 {
		all := make([]int, len(d.Cards))
		for i := range all {
			all[i] = i
		}
		return all
	}
	return slices.DeleteFunc(slices.Clone(p.Round), func(i int) bool { return i < 0 || i >= len(d.Cards) })
}

// Current 返回当前卡片下标与它在本轮中的位置；本轮已经过完时 ok 为 false。
func (d Deck) Current(p DeckProgress) (idx, pos, count int, ok bool) {
	round := d.round(p)
	if p.Pos < 0 || p.Pos >= len(round) {
		return 0, len(round), len(round), false
	}
	return round[p.Pos], p.Pos, len(round), true
}

// Flip 返回翻到另一面后的进度。
func (p DeckProgress) Flip() DeckProgress {
	p.Flipped = !p.Flipped
	return p
}

// Mark 记下当前卡片是否认识并换到下一张。
func (d Deck) Mark(p DeckProgress, known bool) DeckProgress {
	idx, _, _, ok := d.Current(p)
	if !ok {
		return p
	}
	marks := maps.Clone(p.Marks)
	if marks == nil {
		marks = map[string]bool{}
	}
	marks[questionKey(idx)] = known
	return DeckProgress{Marks: marks, Round: slices.Clone(p.Round), Pos: p.Pos + 1}
}

// Unknown 返回标记为不认识的卡片下标。
func (d Deck) Unknown(p DeckProgress) []int {
	var out []int
	for i := range d.Cards {
		if known, marked := p.Marks[questionKey(i)]; marked && !known {
			out = append(out, i)
		}
	}
	return out
}

// Known 返回标记为认识的卡片数量。
func (d Deck) Known(p DeckProgress) int {
	n := 0
	for i := range d.Cards {
		if p.Marks[questionKey(i)] {
			n++
		}
	}
	return n
}

// Again 只留下不认识的卡片再练一轮，已经认识的保持不变。
func (d Deck) Again(p DeckProgress) DeckProgress {
	return DeckProgress{Marks: maps.Clone(p.Marks), Round: d.Unknown(p)}
}
