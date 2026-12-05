// page_diff.go 复用 internal/ui/molecules/diffstream 与 editor.DiffView 展示拉取请求文件变更（含 300×4000 截断提示）。
package pullrequests

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildPRDiffSection(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	prKey string,
	diff forge.PRDiff,
	paneWidth float32,
	reduced bool,
) {
	ui.Column(c.Key("pr-diff-sec-"+prKey)).FillWidth().Radius(pal.RCard).
		Border(1, pal.LineSoft).Background(pal.Shell).Clip().Children(func() {
		if len(diff.Files) == 0 {
			ui.Box(c).FillWidth().Padding(theme.Space16).Center().Children(func() {
				ui.Text(c, m.PrNoDiff()).FontSize(theme.FontSmall).TextColor(pal.InkFaint)
			})
			return
		}

		totalAdded, totalRemoved := 0, 0
		anyExpanded := false
		p.uiMu.Lock()
		split := p.diffSplit
		wrap := p.diffWrap
		for _, f := range diff.Files {
			totalAdded += f.Added
			totalRemoved += f.Removed
			if p.diffOpenFiles[diffFileKey(prKey, f.Path)] {
				anyExpanded = true
			}
		}
		p.uiMu.Unlock()

		canSplit := paneWidth == 0 || paneWidth >= diffstream.SplitMinWidth
		diffstream.Toolbar(c, pal, diffstream.ToolbarSpec{
			Key:            "pr-diff-tb-" + prKey,
			FileCountText:  fmt.Sprintf("%s (%d)", m.PrSectionDiff(), diff.TotalFiles),
			TotalAdded:     totalAdded,
			TotalRemoved:   totalRemoved,
			AnyExpanded:    anyExpanded,
			CanSplit:       canSplit,
			Split:          split,
			Wrap:           wrap,
			Reduced:        reduced,
			ExpandAllTip:   m.GitDiffExpandAll(),
			CollapseAllTip: m.GitDiffCollapseAll(),
			UnifiedLabel:   m.GitDiffUnified(),
			SplitLabel:     m.GitDiffSplit(),
			WrapTip:        m.PreviewWrapTooltip(),
			OnToggleAll: func() {
				p.uiMu.Lock()
				nextOpen := !anyExpanded
				for _, f := range diff.Files {
					fk := diffFileKey(prKey, f.Path)
					if nextOpen {
						p.diffOpenFiles[fk] = true
						if _, ok := p.diffStates[fk]; !ok && !f.Binary && f.Patch != "" {
							p.diffStates[fk] = buildPREditorDiffState(f)
						}
					} else {
						delete(p.diffOpenFiles, fk)
					}
				}
				p.uiMu.Unlock()
				c.Invalidate()
			},
			OnSplitChange: func(v bool) {
				p.uiMu.Lock()
				p.diffSplit = v
				p.uiMu.Unlock()
				c.Invalidate()
			},
			OnWrapToggle: func() {
				p.uiMu.Lock()
				p.diffWrap = !p.diffWrap
				p.uiMu.Unlock()
				c.Invalidate()
			},
		})

		if diff.TruncatedFiles {
			ui.Box(c).FillWidth().Padding(theme.Space8, theme.Space12).Children(func() {
				feedback.Banner(c, pal, feedback.BannerSpec{
					Key:   "pr-diff-trunc-files-" + prKey,
					Tone:  feedback.BannerWarning,
					Icon:  icons.TriangleAlert,
					Title: m.PrDiffTruncatedFiles(len(diff.Files), diff.TotalFiles),
				})
			})
		}

		for idx, file := range diff.Files {
			f := file
			fk := diffFileKey(prKey, f.Path)
			p.uiMu.Lock()
			isOpen := p.diffOpenFiles[fk]
			ds := p.diffStates[fk]
			p.uiMu.Unlock()

			look := icons.FileLookFor(filepath.Base(f.Path), false, false)
			badge, badgeCol := prDiffStatusLook(f.Status, pal)

			diffstream.FileItem(c, pal, diffstream.FileItemSpec{
				Key:         fmt.Sprintf("pr-df-%s-%d", prKey, idx),
				Path:        f.Path,
				Icon:        look.Icon,
				IconColor:   look.Color(pal.DarkMix),
				Added:       f.Added,
				Removed:     f.Removed,
				StatusBadge: badge,
				StatusColor: badgeCol,
				Deleted:     f.Status == 'D',
				Open:        isOpen,
				ShowDir:     true,
				CopyTip:     m.GitDiffCopyPath(),
				CopiedTip:   m.GitDiffCopiedPath(),
				OnCopy: func(path string) {
					if p.app != nil && p.app.WriteClipboardText != nil {
						p.app.WriteClipboardText(path)
					}
				},
				OnToggle: func() {
					p.uiMu.Lock()
					if p.diffOpenFiles[fk] {
						delete(p.diffOpenFiles, fk)
					} else {
						p.diffOpenFiles[fk] = true
						if _, ok := p.diffStates[fk]; !ok && !f.Binary && f.Patch != "" {
							p.diffStates[fk] = buildPREditorDiffState(f)
						}
					}
					p.uiMu.Unlock()
					c.Invalidate()
				},
				Body: func() {
					p.buildPRDiffFileBody(c, pal, m, fk, f, ds, canSplit && split, wrap)
				},
			})
		}
	})
}

func (p *Plugin) buildPRDiffFileBody(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	fk string,
	f forge.DiffFile,
	ds *editor.DiffState,
	useSplit, wrap bool,
) {
	ui.Column(c.Key("pr-df-body-" + fk)).FillWidth().Background(pal.CodeBg).Children(func() {
		if f.TruncatedLines {
			ui.Box(c).FillWidth().Padding(theme.Space6, theme.Space12).BorderWidth(0, 0, 1, 0).
				BorderColor(pal.LineSoft).Children(func() {
				ui.Text(c, m.PrDiffTruncatedLines()).FontSize(11.5).TextColor(pal.Warning)
			})
		}
		switch {
		case f.Binary:
			ui.Box(c).FillWidth().Padding(theme.Space12).Center().Children(func() {
				ui.Text(c, m.GitDiffBinary()).FontSize(theme.FontCaption).TextColor(pal.InkFaint)
			})
		case ds != nil:
			if useSplit && f.Status != 'A' && f.Status != 'D' {
				ds.Layout = editor.DiffSplit
			} else {
				ds.Layout = editor.DiffUnified
			}
			ds.Wrap = wrap
			if p.app != nil && p.app.Bus.PlumeEditorTheme != nil {
				ds.Theme = p.app.Bus.PlumeEditorTheme(pal, pal.CodeBg)
			}
			codeFont := "monospace"
			codeSize := float32(12.5)
			codeLH := float32(1.45)
			if p.app != nil {
				codeFont = p.app.ResolvedCodeFont()
				codeSize = p.app.Prefs.CodeFontSizeValue()
				codeLH = p.app.Prefs.CodeLineHeightValue()
			}
			ds.Font = ui.Font{Family: codeFont, Size: codeSize}
			ds.LineHeight = codeLH
			if ds.FitContent {
				editor.DiffView(c.Key("pr-dv-"+fk), ds).FillWidth()
			} else {
				ui.Box(c.Key("pr-dv-box-" + fk)).FillWidth().Height(360).Clip().Children(func() {
					editor.DiffView(c.Key("pr-dv-"+fk), ds).Fill()
				})
			}
		default:
			ui.Box(c).FillWidth().Padding(theme.Space12).Center().Children(func() {
				ui.Text(c, m.GitDiffNoLineDiff()).FontSize(theme.FontCaption).TextColor(pal.InkFaint)
			})
		}
	})
}

func prDiffStatusLook(st byte, pal theme.Palette) (string, ui.Color) {
	switch st {
	case 'A':
		return "A", pal.Ok
	case 'D':
		return "D", pal.Danger
	case 'R':
		return "R", pal.Violet
	default:
		return "M", pal.Accent
	}
}
