// section_references.go 实现环境卡片输出区的「引用」（references）分节，展示去重后的文件芯片与图片缩略图并支持分批展开。
package environment

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	refPreviewLimit          = 8
	refChipGap       float32 = 5
	refChipIconSize  float32 = 12
	refThumbWidth    float32 = 52
	refThumbHeight   float32 = 38
	refThumbIconSize float32 = 14
)

// DedupeReferences 按首次出现顺序对文件引用（按 Path）与图片引用（按 Key）去重，并丢弃路径或键为空的无效项。
func DedupeReferences(files []ReferenceFile, images []ReferenceImage) ([]ReferenceFile, []ReferenceImage) {
	var outFiles []ReferenceFile
	if len(files) > 0 {
		seenFiles := make(map[string]struct{}, len(files))
		outFiles = make([]ReferenceFile, 0, len(files))
		for _, f := range files {
			path := strings.TrimSpace(f.Path)
			if path == "" {
				continue
			}
			if _, exists := seenFiles[path]; exists {
				continue
			}
			seenFiles[path] = struct{}{}
			name := strings.TrimSpace(f.Name)
			if name == "" {
				name = filepath.Base(path)
			}
			outFiles = append(outFiles, ReferenceFile{Name: name, Path: path})
		}
	}

	var outImages []ReferenceImage
	if len(images) > 0 {
		seenImages := make(map[string]struct{}, len(images))
		outImages = make([]ReferenceImage, 0, len(images))
		for _, img := range images {
			key := strings.TrimSpace(img.Key)
			if key == "" {
				continue
			}
			if _, exists := seenImages[key]; exists {
				continue
			}
			seenImages[key] = struct{}{}
			outImages = append(outImages, ReferenceImage{Key: key, Bitmap: img.Bitmap})
		}
	}
	return outFiles, outImages
}

// BuildReferencesSection 构建环境卡片「引用」分区快照（PlaceOutput, Order 90）：
// 无任何有效文件或图片引用时隐藏内容并保留菜单元数据；有内容时按文件芯片行 + 图片缩略图条展示，
// 默认每类最多显示 8 项并在超限时提供「还有 N 项」一键展开入口。
func BuildReferencesSection(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) SectionSnapshot {
	snap := SectionSnapshot{
		ID:        SectionReferences,
		Place:     PlaceOutput,
		Order:     90,
		Label:     m.EnvSectionReferences(),
		ShowCount: true,
	}
	if st == nil {
		return snap
	}
	files, images := DedupeReferences(host.RefFiles, host.RefImages)
	total := len(files) + len(images)
	if total == 0 {
		return snap
	}

	snap.HasContent = true
	snap.ItemCount = total
	snap.Render = func(c *ui.Context, p theme.Palette) {
		visibleFiles := files
		visibleImages := images
		if !st.AllReferences {
			if len(visibleFiles) > refPreviewLimit {
				visibleFiles = visibleFiles[:refPreviewLimit]
			}
			if len(visibleImages) > refPreviewLimit {
				visibleImages = visibleImages[:refPreviewLimit]
			}
		}
		remaining := max(0, len(files)-refPreviewLimit) + max(0, len(images)-refPreviewLimit)

		ui.Column(c.Key("env-refs-body")).FillWidth().AlignItems(ui.Start).
			Padding(theme.Space4, theme.Space10, theme.Space2, theme.Space10).
			Gap(theme.Space6).Children(func() {
			if len(visibleFiles) > 0 {
				renderReferenceFilesRow(c, p, visibleFiles, host.OnOpenFile)
			}
			if len(visibleImages) > 0 {
				renderReferenceImagesRow(c, p, m, visibleImages, host.OnOpenImage)
			}
			if !st.AllReferences && remaining > 0 {
				renderReferenceMoreButton(c, p, m.EnvMoreItems(remaining), st)
			}
		})
	}
	return snap
}

func renderReferenceFilesRow(c *ui.Context, p theme.Palette, files []ReferenceFile, onOpenFile func(string)) {
	ui.Row(c.Key("env-refs-files")).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
		for i, file := range files {
			f := file
			chip := ui.ButtonBase(c.Key("env-ref-file-"+strconv.Itoa(i))).
				Height(theme.HeightSM).MaxWidthPercent(100).MinWidth(0).
				Padding(0, theme.Space8, 0, theme.Space6).Gap(refChipGap).
				AlignItems(ui.Center).Radius(p.RSM).
				Cursor(ui.CursorPointer).Label(f.Name).Tooltip(f.Path)

			bg := p.CardHover
			fg := p.InkMuted
			if chip.Pressed() || chip.Hovered() {
				bg = p.Elevated
				fg = p.Ink
			}
			p.Hover(chip.Background(bg))
			chip.OnClick(func() {
				if onOpenFile != nil {
					onOpenFile(f.Path)
				}
			})
			chip.Children(func() {
				ui.Icon(c, icons.File).Size(refChipIconSize, refChipIconSize).TextColor(p.InkFaint).Shrink(0)
				p.Hover(ui.Text(c, f.Name).FontSize(theme.FontCaption).TextColor(fg).
					SingleLine().Ellipsis("…").Shrink(1).MinWidth(0))
			})
		}
	})
}

func renderReferenceImagesRow(c *ui.Context, p theme.Palette, m locales.Messages, images []ReferenceImage, onOpenImage func(int)) {
	prefix := m.EnvSectionReferences()
	ui.Row(c.Key("env-refs-images")).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
		for i, img := range images {
			imgIdx := i
			label := prefix + " " + strconv.Itoa(imgIdx+1)
			tile := ui.ButtonBase(c.Key("env-ref-img-"+strconv.Itoa(imgIdx))).
				Size(refThumbWidth, refThumbHeight).Radius(p.RSM).
				Border(1, p.LineFloat).Background(p.Card).Clip().Center().
				Cursor(ui.CursorPointer).Label(label)
			if tile.Hovered() {
				tile.Opacity(0.92)
			}
			tile.OnClick(func() {
				if onOpenImage != nil {
					onOpenImage(imgIdx)
				}
			})
			tile.Children(func() {
				if img.Bitmap != nil {
					ui.Image(c, img.Bitmap).Fill().Fit(ui.Cover)
				} else {
					ui.Icon(c, icons.Image).Size(refThumbIconSize, refThumbIconSize).TextColor(p.InkFaint)
				}
			})
		}
	})
}

func renderReferenceMoreButton(c *ui.Context, p theme.Palette, label string, st *State) {
	btn := ui.ButtonBase(c.Key("env-refs-more")).
		Height(theme.HeightSM).Padding(0, theme.Space6).Radius(p.RSM).
		Background(ui.Transparent).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(label)
	fg := p.InkFaint
	if btn.Hovered() || btn.Pressed() {
		fg = p.InkMuted
	}
	btn.OnClick(func() {
		st.AllReferences = true
	})
	btn.Children(func() {
		p.Hover(ui.Text(c, label).FontSize(theme.FontCaption).TextColor(fg).SingleLine())
	})
}

// BuildPlansSection 构建环境卡片输出区「计划」分节（PlaceOutput, Order 80），列出本会话已批准落盘的计划文件。
func BuildPlansSection(c *ui.Context, p theme.Palette, m locales.Messages, _ *State, host Host) SectionSnapshot {
	snap := SectionSnapshot{
		ID:        SectionPlans,
		Place:     PlaceOutput,
		Order:     80,
		Label:     m.EnvSectionPlans(),
		ShowCount: true,
	}
	if len(host.ApprovedPlans) == 0 {
		return snap
	}
	plans := host.ApprovedPlans
	snap.HasContent = true
	snap.ItemCount = len(plans)
	snap.Render = func(c *ui.Context, p theme.Palette) {
		ui.Column(c.Key("env-plans-list")).FillWidth().Gap(4).Children(func() {
			for i, item := range plans {
				pl := item
				lbl := strings.TrimSpace(pl.Title)
				if lbl == "" {
					lbl = filepath.Base(pl.FilePath)
				}
				btn := ui.ButtonBase(c.Key("env-plan-"+strconv.Itoa(i))).FillWidth().Height(theme.HeightSM).
					Padding(0, theme.Space6).Radius(p.RSM).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).Label(lbl).Tooltip(pl.FilePath)
				bg := p.Card
				if btn.Hovered() {
					bg = p.CardHover
				}
				p.Hover(btn.Background(bg).Border(1, p.LineSoft)).Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, icons.FileText).Size(refChipIconSize, refChipIconSize).TextColor(p.Accent).Shrink(0)
						ui.Text(c, lbl).FontSize(theme.FontCaption).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
					})
				})
				btn.OnClick(func() {
					if host.OnOpenPlan != nil {
						host.OnOpenPlan(pl)
					}
				})
			}
		})
	}
	return snap
}
