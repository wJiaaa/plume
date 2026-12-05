// image_diff.go 提供零业务依赖的并排/单侧图片视觉 Diff 渲染组件（非图或无法解码时回落显示二进制大小）。
package diffstream

import (
	"fmt"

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

// ImageDiffSpec 描述单个图片 Diff 视图的位图、尺寸、字节体量与本地化标签。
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
	BeforeLabel        string
	AfterLabel         string
	EmptyLabel         string
	BinaryFallbackText string
}

// ImageDiff 渲染图片视觉 Diff：按 Mode 决定单侧或并排卡片，若无有效位图则回落为二进制大小提示。
func ImageDiff(c *ui.Context, p theme.Palette, spec ImageDiffSpec) {
	hasOld := spec.OldBmp != nil
	hasNew := spec.NewBmp != nil
	if !hasOld && !hasNew {
		ui.Box(c.Key(spec.Key+"-bin-fallback")).FillWidth().Padding(14, 12).Center().Children(func() {
			ui.Text(c, spec.BinaryFallbackText).FontSize(12.5).TextColor(p.InkFaint)
		})
		return
	}

	beforeLbl := spec.BeforeLabel
	if beforeLbl == "" {
		beforeLbl = "Before"
	}
	afterLbl := spec.AfterLabel
	if afterLbl == "" {
		afterLbl = "After"
	}
	emptyLbl := spec.EmptyLabel
	if emptyLbl == "" {
		emptyLbl = "—"
	}

	ui.Box(c.Key(spec.Key)).FillWidth().Padding(12).Background(p.CodeBg).Children(func() {
		switch spec.Mode {
		case ImageDiffAfterOnly:
			buildImageDiffCard(c, p, spec.Key+"-after", afterLbl, spec.NewBmp, spec.NewWidth, spec.NewHeight, spec.NewSizeBytes, emptyLbl, p.Ok)
		case ImageDiffBeforeOnly:
			buildImageDiffCard(c, p, spec.Key+"-before", beforeLbl, spec.OldBmp, spec.OldWidth, spec.OldHeight, spec.OldSizeBytes, emptyLbl, p.Danger)
		default:
			ui.Row(c.Key(spec.Key + "-pair")).FillWidth().Gap(10).Wrap().AlignItems(ui.Stretch).Children(func() {
				ui.Column(c.Key(spec.Key + "-col-old")).Grow(1).Basis(180).MinWidth(140).Children(func() {
					buildImageDiffCard(c, p, spec.Key+"-before", beforeLbl, spec.OldBmp, spec.OldWidth, spec.OldHeight, spec.OldSizeBytes, emptyLbl, p.Danger)
				})
				ui.Column(c.Key(spec.Key + "-col-new")).Grow(1).Basis(180).MinWidth(140).Children(func() {
					buildImageDiffCard(c, p, spec.Key+"-after", afterLbl, spec.NewBmp, spec.NewWidth, spec.NewHeight, spec.NewSizeBytes, emptyLbl, p.Ok)
				})
			})
		}
	})
}

func buildImageDiffCard(c *ui.Context, p theme.Palette, key, title string, bmp *ui.Bitmap, w, h int, sizeBytes int64, emptyLabel string, accent ui.Color) {
	frameBg := p.Shell.MixOklab(p.Card, 0.55)
	borderCol := accent.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix))
	ui.Column(c.Key(key)).FillWidth().Radius(p.RBtn).Background(frameBg).Border(1, borderCol).Clip().Children(func() {
		ui.Row(c.Key(key+"-hd")).FillWidth().Height(28).Padding(0, 10).Gap(6).AlignItems(ui.Center).
			Background(accent.Alpha(theme.Lerp(0.06, 0.10, p.DarkMix))).
			BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(accent).Shrink(0)
			ui.Text(c, title).FontSize(11.5).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(0)
			ui.Spacer(c).MinWidth(4)
			meta := formatImageDiffMeta(w, h, sizeBytes)
			if meta != "" {
				ui.Text(c, meta).Font("monospace").FontSize(11).FontFeatures("tnum").
					TextColor(p.InkFaint).SingleLine().Shrink(0)
			}
		})

		ui.Box(c.Key(key + "-stage")).FillWidth().MinHeight(96).Padding(10).Center().Children(func() {
			if bmp == nil {
				ui.Text(c, emptyLabel).FontSize(12).TextColor(p.InkFaint)
				return
			}
			ui.Image(c, bmp).MaxWidthPercent(100).MaxHeight(240).Fit(ui.Contain)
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
