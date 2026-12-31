// image_diff.go 提供零业务依赖的并排/单侧图片视觉 Diff 渲染组件（非图或无法解码时回落显示二进制大小）。
package diffstream

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ImageDiffMode 控制图片 Diff 的版式：并排、仅改动后（added/untracked）或仅改动前（deleted）。
type ImageDiffMode uint8

const (
	// ImageDiffSideBySide 并排展示改动前与改动后两张图片。
	ImageDiffSideBySide ImageDiffMode = iota
	// ImageDiffAfterOnly 仅展示改动后图片（用于 added / untracked）。
	ImageDiffAfterOnly
	// ImageDiffBeforeOnly 仅展示改动前图片（用于 deleted）。
	ImageDiffBeforeOnly
)

// ImageDiffSpec 描述单个图片 Diff 视图的位图、尺寸、字节体量、单侧超限标记与本地化标签。
type ImageDiffSpec struct {
	Key                string
	Mode               ImageDiffMode
	OldBmp             *ui.Bitmap
	NewBmp             *ui.Bitmap
	OldWidth           int
	OldHeight          int
	NewWidth           int
	NewHeight          int
	OldSizeBytes       int64
	NewSizeBytes       int64
	OldTooLarge        bool
	NewTooLarge        bool
	BeforeLabel        func() string
	AfterLabel         func() string
	EmptyLabel         func() string
	TooLargeLabel      func() string
	BinaryFallbackText func() string
}

// ImageDiff 渲染图片视觉 Diff：按 Mode 决定单侧或并排卡片；单侧超限时显示 TooLargeLabel，双侧均无有效位图且非超限时回落为二进制大小提示。
func ImageDiff(spec ImageDiffSpec) {
	r := theme.Reader()
	hasOld := spec.OldBmp != nil
	hasNew := spec.NewBmp != nil
	if !hasOld && !hasNew && !spec.OldTooLarge && !spec.NewTooLarge {
		fallbackFn := spec.BinaryFallbackText
		if fallbackFn == nil {
			fallbackFn = func() string { return "" }
		}
		ui.Box().Key(spec.Key+"-bin-fallback").Style(s.Width(s.Fill), s.Padding(14, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(fallbackFn).Style(s.FontSize(12.5), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
		})
		return
	}

	beforeLbl := func() string {
		if spec.BeforeLabel != nil {
			if txt := spec.BeforeLabel(); txt != "" {
				return txt
			}
		}
		return "Before"
	}
	afterLbl := func() string {
		if spec.AfterLabel != nil {
			if txt := spec.AfterLabel(); txt != "" {
				return txt
			}
		}
		return "After"
	}
	emptyLbl := func() string {
		if spec.EmptyLabel != nil {
			if txt := spec.EmptyLabel(); txt != "" {
				return txt
			}
		}
		return "—"
	}
	tooLargeLbl := func() string {
		if spec.TooLargeLabel != nil {
			if txt := spec.TooLargeLabel(); txt != "" {
				return txt
			}
		}
		return emptyLbl()
	}
	okAccent := func(cur theme.Palette) s.Color { return cur.Ok }
	dangerAccent := func(cur theme.Palette) s.Color { return cur.Danger }

	ui.Box().Key(spec.Key).Style(s.Width(s.Fill), s.Padding(12), s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.CodeBg }))).Children(func() {
		switch spec.Mode {
		case ImageDiffAfterOnly:
			buildImageDiffCard(r, imageDiffCardSpec{
				key: spec.Key + "-after", title: afterLbl, bmp: spec.NewBmp,
				w: spec.NewWidth, h: spec.NewHeight, sizeBytes: spec.NewSizeBytes,
				tooLarge: spec.NewTooLarge, emptyLabel: emptyLbl, tooLargeLabel: tooLargeLbl, accentOf: okAccent,
			})
		case ImageDiffBeforeOnly:
			buildImageDiffCard(r, imageDiffCardSpec{
				key: spec.Key + "-before", title: beforeLbl, bmp: spec.OldBmp,
				w: spec.OldWidth, h: spec.OldHeight, sizeBytes: spec.OldSizeBytes,
				tooLarge: spec.OldTooLarge, emptyLabel: emptyLbl, tooLargeLabel: tooLargeLbl, accentOf: dangerAccent,
			})
		default:
			ui.Row().Key(spec.Key+"-pair").Style(s.Width(s.Fill), s.Gap(10), s.Wrap(true), s.Align(s.Stretch)).Children(func() {
				ui.Column().Key(spec.Key+"-col-old").Style(s.Grow(1), s.Basis(180), s.MinWidth(140)).Children(func() {
					buildImageDiffCard(r, imageDiffCardSpec{
						key: spec.Key + "-before", title: beforeLbl, bmp: spec.OldBmp,
						w: spec.OldWidth, h: spec.OldHeight, sizeBytes: spec.OldSizeBytes,
						tooLarge: spec.OldTooLarge, emptyLabel: emptyLbl, tooLargeLabel: tooLargeLbl, accentOf: dangerAccent,
					})
				})
				ui.Column().Key(spec.Key+"-col-new").Style(s.Grow(1), s.Basis(180), s.MinWidth(140)).Children(func() {
					buildImageDiffCard(r, imageDiffCardSpec{
						key: spec.Key + "-after", title: afterLbl, bmp: spec.NewBmp,
						w: spec.NewWidth, h: spec.NewHeight, sizeBytes: spec.NewSizeBytes,
						tooLarge: spec.NewTooLarge, emptyLabel: emptyLbl, tooLargeLabel: tooLargeLbl, accentOf: okAccent,
					})
				})
			})
		}
	})
}

type imageDiffCardSpec struct {
	key           string
	title         func() string
	bmp           *ui.Bitmap
	w, h          int
	sizeBytes     int64
	tooLarge      bool
	emptyLabel    func() string
	tooLargeLabel func() string
	accentOf      func(theme.Palette) s.Color
}

func buildImageDiffCard(r ui.Reader[theme.Palette], card imageDiffCardSpec) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Column().Key(card.key).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			accent := card.accentOf(cur)
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(cur.Shell.MixOklab(cur.Card, 0.55)),
				s.BorderColor(accent.Alpha(theme.Lerp(0.32, 0.42, cur.DarkMix))),
			)
		}),
	).Children(func() {
		ui.Row().Key(card.key+"-hd").Style(
			s.Width(s.Fill), s.Height(28), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Background(card.accentOf(cur).Alpha(theme.Lerp(0.06, 0.10, cur.DarkMix))),
					s.BorderColor(cur.LineSoft),
				)
			}),
		).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(theme.ColorOf(r, card.accentOf)), s.NoShrink(true))
			ui.Text(card.title).Style(
				s.FontSize(11.5),
				s.FontWeight(500),
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
				s.NoShrink(true),
			)
			ui.Spacer().Style(s.MinWidth(4))
			if meta := formatImageDiffMeta(card.w, card.h, card.sizeBytes); meta != "" {
				ui.Text(meta).Style(s.Font("monospace"), s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
			}
		})

		ui.Box().Key(card.key+"-stage").Style(s.Width(s.Fill), s.MinHeight(96), s.Padding(10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			if card.bmp == nil {
				placeholder := card.emptyLabel
				if card.tooLarge {
					placeholder = card.tooLargeLabel
				}
				ui.Text(placeholder).Style(s.FontSize(12), s.TextColor(inkFaint))
				return
			}
			ui.Image(card.bmp).Fit(ui.Contain).Style(s.MaxWidth(s.Percent(100)), s.MaxHeight(240))
		})
	})
}

func formatImageDiffMeta(w, h int, sizeBytes int64) string {
	var dim string
	if w > 0 && h > 0 {
		dim = fmt.Sprintf("%d×%d", w, h)
	}
	var sz string
	if sizeBytes > 0 {
		sz = formatDiffByteSize(sizeBytes)
	}
	switch {
	case dim != "" && sz != "":
		return dim + " · " + sz
	case dim != "":
		return dim
	default:
		return sz
	}
}

func formatDiffByteSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
