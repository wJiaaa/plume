// about_release_notes.go 为「设置 › 关于」页渲染当前版本常驻更新说明与多语 Markdown 主题样式。
package storage

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func aboutNotesMarkdownTheme(p theme.Palette) *markdown.Theme {
	winTh := ui.LightTheme()
	if p.DarkMix >= 0.5 {
		winTh = ui.DarkTheme()
	}
	th := markdown.DefaultTheme(winTh)
	th.FontSize = 12.5
	th.LineHeight = 1.55
	th.Text = p.InkMuted
	th.Strong = p.Ink
	th.StrongWeight = int(theme.WeightSemibold)
	th.Muted = p.InkFaint
	th.Link = p.Accent
	inlineSurf := markdownstyle.ResolveCompactInlineSurface(p)
	th.Code = inlineSurf.Foreground
	th.CodeBackground = inlineSurf.Background
	th.HideCodeBackground = inlineSurf.HideBackground
	th.CodePaddingX = inlineSurf.PaddingX
	th.CodeRadius = inlineSurf.Radius
	th.CodeRadiusExplicit = inlineSurf.RadiusExplicit
	th.CodeSize = 0.88
	th.InlineCodeMargin = inlineSurf.Margin
	th.InlineCodeInheritBold = inlineSurf.InheritBold
	th.BlockSpacing = 0.55
	th.ItemSpacing = 0.3
	th.ListIndent = 1.35
	th.QuoteBar = p.Line
	th.QuoteBarWidth = 2
	th.QuoteText = p.InkMuted
	th.Rule = p.LineSoft
	th.CodeBlockBackground = p.Card
	th.CodeBlockBorder = p.LineSoft
	th.Headings = [6]markdown.HeadingStyle{
		{Size: 1.12, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.7, Bottom: 0.3, LineHeight: 1.35},
		{Size: 1.06, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.65, Bottom: 0.25, LineHeight: 1.35},
		{Size: 1.0, Weight: int(theme.WeightSemibold), Color: p.Ink, Top: 0.55, Bottom: 0.2, LineHeight: 1.35},
		{Size: 1.0, Weight: int(theme.WeightMedium), Color: p.Ink, Top: 0.45, Bottom: 0.15, LineHeight: 1.35},
		{Size: 0.96, Weight: int(theme.WeightMedium), Color: p.InkMuted, Top: 0.4, Bottom: 0.15, LineHeight: 1.35},
		{Size: 0.94, Weight: int(theme.WeightMedium), Color: p.InkMuted, Top: 0.35, Bottom: 0.15, LineHeight: 1.35},
	}
	return th
}

func (a *view) buildAboutNotesMarkdown(key, body string) {
	r := theme.Reader()
	var onLink func(string)
	if a.host.OpenURL != nil {
		openURL := a.host.OpenURL
		onLink = func(raw string) { _ = openURL(raw, "", true) }
	}
	opts := &markdown.Options{
		Theme:  func() *markdown.Theme { return aboutNotesMarkdownTheme(r.Get()) },
		OnLink: onLink,
	}
	ui.Box().Key(key).Style(s.Width(s.Fill)).Children(func() {
		markdown.View(body, opts)
	})
}

func (a *view) buildCurrentVersionNotesSection(curVersion string) {
	cleanVer := strings.TrimPrefix(strings.TrimSpace(curVersion), "v")
	c := ui.Current()
	table.SectionBlock(func() string {
		return locales.SettingsAboutCurrentNotesSection(cleanVer)
	}, nil, func() {
		ui.DynamicOn(c.Locale, func(loc string) {
			notes := ota.CurrentVersionReleaseNotes(curVersion, loc)
			if notes == "" {
				return
			}
			ui.Column().Key("about-current-release-notes").Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(6)).Children(func() {
				a.buildAboutNotesMarkdown("about-current-release-notes-md", notes)
			})
		})
	})
}
