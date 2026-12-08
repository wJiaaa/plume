// aliases.go 透传 syntax、tail 与 spans 原子子包的公开类型与函数，保持 markdown 引擎外部 API 零破坏。
package markdown

import (
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/spans"
	"plume/internal/ui/engines/markdown/syntax"
	"plume/internal/ui/engines/markdown/tail"
)

// BlockKindMask 返回指定 parser.Kind 集合对应的 Options.BlockKinds 位掩码。
func BlockKindMask(kinds ...parser.Kind) uint32 {
	var mask uint32
	for _, k := range kinds {
		if k >= 0 && k < 32 {
			mask |= 1 << uint(k)
		}
	}
	return mask
}

type (
	Theme         = syntax.Theme
	Color         = syntax.Color
	HeadingStyle  = syntax.HeadingStyle
	Reveal        = syntax.Reveal
	RevealUnit    = syntax.RevealUnit
	InlineObject  = syntax.InlineObject
	HTMLAlign     = syntax.HTMLAlign
	HTMLContainer = syntax.HTMLContainer
	HTMLDetails   = syntax.HTMLDetails
	revealState   = syntax.RevealState
	revealMark    = syntax.RevealMark
	para          = spans.Para
	piece         = spans.Piece
	spanStyle     = spans.Style
	spanBuilder   = spans.Builder
	runMark       = spans.RunMark
	mathObject    = spans.MathObject
)

const (
	ByWord          = syntax.ByWord
	ByCharacter     = syntax.ByCharacter
	BySentence      = syntax.BySentence
	ByLine          = syntax.ByLine
	ByParagraph     = syntax.ByParagraph
	AtOnce          = syntax.AtOnce
	HTMLAlignNone   = syntax.HTMLAlignNone
	HTMLAlignLeft   = syntax.HTMLAlignLeft
	HTMLAlignCenter = syntax.HTMLAlignCenter
	HTMLAlignRight  = syntax.HTMLAlignRight
	linkIconJoiner  = spans.LinkIconJoiner
)

var (
	DefaultTheme         = syntax.DefaultTheme
	DefaultReveal        = syntax.DefaultReveal
	ParseHTMLContainer   = syntax.ParseHTMLContainer
	ParseHTMLDetails     = syntax.ParseHTMLDetails
	IsPlausibleFileCode  = syntax.IsPlausibleFileCode
	SplitFilePathAndLine = syntax.SplitFilePathAndLine
	FormatPathWithLine   = syntax.FormatPathWithLine

	resolve            = syntax.Resolve
	stringsForLocale   = syntax.StringsForLocale
	alertIcon          = syntax.AlertIcon
	codeLanguage       = syntax.CodeLanguage
	linePad            = syntax.LinePad
	isEscapable        = syntax.IsEscapable
	isAlnum            = syntax.IsAlnum
	completeStreamTail = tail.CompleteStreamTail
	codeStart          = spans.CodeStart
	itoa               = spans.Itoa
	imagesOnly         = spans.ImagesOnly
	stripEmoji         = spans.StripEmoji
	appendCodeSpan     = spans.AppendCodeSpan
	chunkFading        = spans.ChunkFading
)
