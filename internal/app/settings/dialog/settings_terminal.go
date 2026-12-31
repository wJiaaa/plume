// settings_terminal.go 渲染常规设置页的「内置终端」精简偏好分组（默认 Shell、macOS OptionAsAlt、光标样式/闪烁与选中即复制）。
package dialog

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
)

var terminalCursorValues = []string{
	prefs.TerminalCursorBlock,
	prefs.TerminalCursorBar,
	prefs.TerminalCursorUnderline,
}

type terminalShellChoice struct {
	Value string
	Title string
}

func (a *view) buildTerminalSettingsSection() {
	table.SectionBlock(locales.SettingsGeneralTerminalGroup, nil, func() {
		a.buildTerminalShellRow()
		a.buildTerminalCursorStyleRow()
		a.buildBoolSettingRowIcon(icons.Sparkles, "set-terminal-cursor-blink",
			locales.SettingsTerminalCursorBlinkTitle, locales.SettingsTerminalCursorBlinkDetail,
			a.app.Prefs.TerminalCursorBlinkEnabled, func(on bool) {
				a.app.Prefs.SetTerminalCursorBlink(prefs.BoolPtr(on))
				a.app.SavePreferences()
				a.app.NotifyPopoutWindows()
			},
		)
		a.buildBoolSettingRowIcon(icons.Copy, "set-terminal-copy-on-select",
			locales.SettingsTerminalCopyOnSelectTitle, locales.SettingsTerminalCopyOnSelectDetail,
			a.app.Prefs.TerminalCopyOnSelect, func(on bool) {
				a.app.Prefs.SetTerminalCopyOnSelect(on)
				a.app.SavePreferences()
				a.app.NotifyPopoutWindows()
			},
		)
		if runtime.GOOS == "darwin" {
			a.buildBoolSettingRowIcon(icons.Sliders, "set-terminal-option-as-alt",
				locales.SettingsTerminalOptionAsAltTitle, locales.SettingsTerminalOptionAsAltDetail,
				a.app.Prefs.TerminalOptionAsAlt, func(on bool) {
					a.app.Prefs.SetTerminalOptionAsAlt(on)
					a.app.SavePreferences()
					a.app.NotifyPopoutWindows()
				},
			)
		}
	})
}

func (a *view) buildTerminalShellRow() {
	c := ui.Current()
	applyShell := func(val string) {
		a.app.Prefs.SetTerminalShell(val)
		a.app.SavePreferences()
		a.app.NotifyPopoutWindows()
	}
	table.SettingRow(icons.SquareTerminal, locales.SettingsTerminalShellTitle, locales.SettingsTerminalShellDetail, func() {
		form.SelectMenu(form.SelectMenuSpec{
			Select: form.SelectSpec{
				Key: "set-terminal-shell",
				Value: func() string {
					cur := a.app.Prefs.TerminalShell()
					if cur == "" {
						return locales.In(c.Locale()).SettingsTerminalShellAuto()
					}
					return terminalShellOptionTitle(cur)
				},
				Width: 212,
			},
			Options: func() []form.SelectOption {
				loc := locales.In(locales.ActiveLocale())
				cur := ui.Untrack(a.app.Prefs.TerminalShell)
				choices := detectTerminalShellChoicesFor(runtime.GOOS, exec.LookPath, isExecutableFile)
				opts := make([]form.SelectOption, 0, len(choices)+4)
				opts = append(opts, form.SelectOption{
					Key:      "auto",
					Title:    loc.SettingsTerminalShellAuto(),
					Selected: cur == "",
					OnClick:  func() { applyShell("") },
				})
				matched := cur == ""
				if len(choices) > 0 || !matched {
					opts = append(opts, form.SelectOption{Separator: true})
				}
				for _, ch := range choices {
					item := ch
					selected := sameShellPref(cur, item.Value)
					if selected {
						matched = true
					}
					opts = append(opts, form.SelectOption{
						Key:      "sh-" + item.Value,
						Title:    item.Title,
						Selected: selected,
						OnClick:  func() { applyShell(item.Value) },
					})
				}
				if !matched {
					opts = append(opts, form.SelectOption{
						Key:      "sh-custom",
						Title:    terminalShellOptionTitle(cur),
						Selected: true,
						OnClick:  func() { applyShell(cur) },
					})
				}
				return opts
			},
		}).Label(locales.SettingsTerminalShellTitle)
	})
}

func (a *view) buildTerminalCursorStyleRow() {
	resolveIdx := func(raw string) int {
		for i, v := range terminalCursorValues {
			if v == raw {
				return i
			}
		}
		return 0
	}
	selSig := kit.WatchDerivedSignal(func() int {
		return resolveIdx(a.app.Prefs.ResolvedTerminalCursorStyle())
	})
	table.SettingRow(icons.Terminal, locales.SettingsTerminalCursorStyleTitle, locales.SettingsTerminalCursorStyleDetail, func() {
		form.SegmentedOptions("set-terminal-cursor-style", selSig, []form.SegmentedOption{
			{Label: locales.SettingsTerminalCursorBlock},
			{Label: locales.SettingsTerminalCursorBar},
			{Label: locales.SettingsTerminalCursorUnderline},
		}, false, func(idx int) {
			if idx < 0 || idx >= len(terminalCursorValues) {
				return
			}
			a.app.Prefs.SetTerminalCursorStyle(terminalCursorValues[idx])
			a.app.SavePreferences()
			a.app.NotifyPopoutWindows()
		})
	})
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

func detectTerminalShellChoicesFor(
	goos string,
	lookPath func(string) (string, error),
	exists func(string) bool,
) []terminalShellChoice {
	seen := map[string]bool{}
	var out []terminalShellChoice
	add := func(value string) {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return
		}
		key := trimmed
		if goos == "windows" {
			key = strings.ToLower(trimmed)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, terminalShellChoice{
			Value: trimmed,
			Title: terminalShellOptionTitle(trimmed),
		})
	}
	if goos == "windows" {
		for _, cand := range []string{"pwsh.exe", "powershell.exe", "cmd.exe", "bash.exe"} {
			if lookPath != nil {
				if found, err := lookPath(cand); err == nil && found != "" {
					add(found)
				}
			}
		}
		return out
	}

	unixPaths := []string{
		"/bin/zsh",
		"/bin/bash",
		"/opt/homebrew/bin/fish",
		"/usr/local/bin/fish",
		"/usr/bin/fish",
		"/bin/sh",
	}
	for _, p := range unixPaths {
		if exists != nil && exists(p) {
			add(p)
		}
	}
	for _, name := range []string{"zsh", "bash", "fish", "pwsh"} {
		if lookPath != nil {
			if found, err := lookPath(name); err == nil && found != "" {
				add(found)
			}
		}
	}
	return out
}

func terminalShellOptionTitle(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(trimmed, `\`, "/")), ".exe"))
	switch base {
	case "zsh":
		return "Zsh (" + trimmed + ")"
	case "bash":
		return "Bash (" + trimmed + ")"
	case "fish":
		return "Fish (" + trimmed + ")"
	case "sh":
		return "sh (" + trimmed + ")"
	case "pwsh":
		return "PowerShell 7 (" + trimmed + ")"
	case "powershell":
		return "Windows PowerShell (" + trimmed + ")"
	case "cmd":
		return "cmd.exe (" + trimmed + ")"
	default:
		return trimmed
	}
}

func sameShellPref(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}
