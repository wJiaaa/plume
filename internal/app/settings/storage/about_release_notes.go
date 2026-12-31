// about_release_notes.go 为「设置 › 关于」页渲染当前版本常驻更新说明与多语 Markdown 视图。
package storage

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/molecules/table"
)

func (a *view) buildAboutNotesMarkdown(key, body string) {
	var onLink func(string)
	if a.host.OpenURL != nil {
		openURL := a.host.OpenURL
		onLink = func(raw string) { _ = openURL(raw, "", true) }
	}
	kit.BuildReleaseNotesMarkdown(key, body, onLink)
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
