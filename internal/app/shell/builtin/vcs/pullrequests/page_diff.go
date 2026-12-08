// page_diff.go 渲染拉取请求独立「代码」Tab：紧凑统计栏（文件数、增删、全部展开/收起、统一/分栏与换行）及无外框文件 Diff 手风琴流。
package pullrequests

import (
	"fmt"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state/kit"

	"plume/internal/infra/locales"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildPRDiffSection(
	pal theme.Palette,
	m locales.Messages,
	prKey string,
	diff forge.PRDiff,
	paneWidth float32,
	reduced bool,
) {
	ui.Column().Key("pr-diff-sec-"+prKey).Style(
		s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Width(s.Fill), s.Background(pal.Shell),
	).Children(func() {
		if len(diff.Files) == 0 {
			ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Padding(theme.Space24), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(m.PrNoDiff()).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint))
			})
			return
		}

		totalAdded, totalRemoved := 0, 0
		anyExpanded := false
		for _, f := range diff.Files {
			totalAdded += f.Added
			totalRemoved += f.Removed
			if p.diffOpenFiles[diffFileKey(prKey, f.Path)] {
				anyExpanded = true
			}
		}

		canSplit := paneWidth == 0 || paneWidth >= diffstream.SplitMinWidth
		fileCount := diff.TotalFiles
		if fileCount == 0 {
			fileCount = len(diff.Files)
		}

		// 顶部紧凑统计栏（对齐 .plume-pr-code-count：无外框底色）
		ui.Row().Key("pr-diff-tb-"+prKey).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(0, theme.Space16, theme.Space6, theme.Space16),
			s.Gap(theme.Space8), s.Align(s.Center),
		).Children(func() {
			ui.Text(m.PrMetaFiles(fileCount)).Style(
				s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
				s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true),
			)
			if totalAdded > 0 || totalRemoved > 0 {
				display.DiffStat(pal, totalAdded, totalRemoved, theme.FontLabel, 5, false, false)
			}
			ui.Spacer()
			if canSplit {
				sel := 0
				if p.diffSplit {
					sel = 1
				}
				opts := []form.SegmentedOption{
					{Label: m.GitDiffUnified(), Tooltip: m.GitDiffUnified(), Icon: icons.Rows3, IconSize: 12, IconOnly: true},
					{Label: m.GitDiffSplit(), Tooltip: m.GitDiffSplit(), Icon: icons.Columns, IconSize: 12, IconOnly: true},
				}
				form.SegmentedOptions(pal, "pr-diff-layout-"+prKey, ui.NewSignal(sel), opts, true, reduced, func(next int) {
					p.diffSplit = next == 1
					p.bumpPage()
				})
			}
			action.IconButton(pal, action.IconSpec{
				Key:        "pr-diff-wrap-" + prKey,
				Icon:       icons.WrapText,
				Label:      m.PreviewWrapTooltip(),
				Tooltip:    m.PreviewWrapTooltip(),
				Size:       22,
				IconSize:   12.5,
				Radius:     pal.RSM,
				Active:     p.diffWrap,
				ShrinkZero: true,
				OnClick: func() {
					p.diffWrap = !p.diffWrap
					p.bumpPage()
				},
			})
			toggleLabel := m.GitDiffExpandAll()
			if anyExpanded {
				toggleLabel = m.GitDiffCollapseAll()
			}
			action.Button(pal, action.ButtonSpec{
				Key:   "pr-diff-toggle-all-" + prKey,
				Label: toggleLabel,
				Tone:  action.ToneGhost,
				Size:  action.SizeXS,
				OnClick: func() {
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
					p.bumpPage()
				},
			})
		})

		if diff.TruncatedFiles {
			ui.Box().Style(s.NoShrink(true), s.Width(s.Fill), s.Padding(0, theme.Space16, theme.Space8, theme.Space16)).Children(func() {
				feedback.Banner(pal, feedback.BannerSpec{
					Key:   "pr-diff-trunc-files-" + prKey,
					Tone:  feedback.BannerWarning,
					Icon:  icons.TriangleAlert,
					Title: m.PrDiffTruncatedFiles(len(diff.Files), diff.TotalFiles),
				})
			})
		}

		layout.NativeScroll(pal, "pr-code-scroll-"+prKey, kit.EnsureScroll(&p.codeScroll), layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    2,
			BottomInset: 10,
		}, func() {
			ui.Column().Key("pr-code-body-"+prKey).Style(s.Width(s.Fill), s.Padding(0, theme.Space8, theme.Space16, theme.Space8)).Children(func() {
				for idx, file := range diff.Files {
					f := file
					fk := diffFileKey(prKey, f.Path)
					isOpen := p.diffOpenFiles[fk]
					ds := p.diffStates[fk]

					look := icons.FileLookFor(filepath.Base(f.Path), false, false)
					badge, badgeCol := prDiffStatusLook(f.Status, pal)

					diffstream.FileItem(pal, diffstream.FileItemSpec{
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
							if p.app != nil && p.app.Host.WriteClipboardText != nil {
								p.app.Host.WriteClipboardText(path)
							}
						},
						OnToggle: func() {
							if p.diffOpenFiles[fk] {
								delete(p.diffOpenFiles, fk)
							} else {
								p.diffOpenFiles[fk] = true
								if _, ok := p.diffStates[fk]; !ok && !f.Binary && f.Patch != "" {
									p.diffStates[fk] = buildPREditorDiffState(f)
								}
							}
							p.bumpPage()
						},
						Body: func() {
							p.buildPRDiffFileBody(pal, m, fk, f, ds, canSplit && p.diffSplit, p.diffWrap)
						},
					})
				}
			})
		})
	})
}

func (p *Plugin) buildPRDiffFileBody(
	pal theme.Palette,
	m locales.Messages,
	fk string,
	f forge.DiffFile,
	ds *editor.DiffState,
	useSplit, wrap bool,
) {
	ui.Column().Key("pr-df-body-"+fk).Style(s.Width(s.Fill), s.Background(pal.CodeBg)).Children(func() {
		if f.TruncatedLines {
			ui.Box().Style(
				s.Width(s.Fill), s.Padding(theme.Space6, theme.Space12),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
			).Children(func() {
				ui.Text(m.PrDiffTruncatedLines()).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.Warning))
			})
		}
		switch {
		case f.Binary:
			ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(m.GitDiffBinary()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint))
			})
		case ds != nil:
			if useSplit && f.Status != 'A' && f.Status != 'D' {
				ds.Layout = editor.DiffSplit
			} else {
				ds.Layout = editor.DiffUnified
			}
			ds.Wrap = wrap
			if p.shellHost.PlumeEditorTheme != nil {
				ds.Theme = p.shellHost.PlumeEditorTheme(pal, pal.CodeBg)
			}
			codeFont := "monospace"
			codeSize := float32(12.5)
			codeLH := float32(1.45)
			if p.app != nil {
				codeFont = p.app.ResolvedCodeFont()
				codeSize = p.app.Prefs.CodeFontSizeValue()
				codeLH = p.app.Prefs.CodeLineHeightValue()
			}
			ds.Font = editor.Font{Family: codeFont, Size: codeSize}
			ds.LineHeight = codeLH
			if ds.FitContent {
				editor.DiffView(kit.IsolatedDiffState(ds)).Key("pr-dv-" + fk).Style(s.Width(s.Fill))
			} else {
				ui.Box().Key("pr-dv-box-"+fk).Style(s.Width(s.Fill), s.Height(360), s.Overflow(s.Clip)).Children(func() {
					editor.DiffView(kit.IsolatedDiffState(ds)).Key("pr-dv-"+fk).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}
		default:
			ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(m.GitDiffNoLineDiff()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint))
			})
		}
	})
}

func prDiffStatusLook(st byte, pal theme.Palette) (string, s.Color) {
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
