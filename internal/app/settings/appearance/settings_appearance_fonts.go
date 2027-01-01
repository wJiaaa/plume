// settings_appearance_fonts.go 管理 UI 字体与代码字体偏好、withHanFallback 中文回退链、本机等宽字体异步探测及外观设置行。
package appearance

import (
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
)

const defaultSystemMonoStack = `ui-monospace, "SF Mono", Menlo, "Cascadia Mono", Consolas, monospace`

type codeFontOption struct {
	label     string
	useSystem bool
	family    string // 空表示系统等宽
	stack     string
}

var builtinCodeFontOptions = []codeFontOption{
	{useSystem: true, stack: defaultSystemMonoStack},
	{label: "JetBrains Mono", family: "JetBrains Mono", stack: `"JetBrains Mono", ui-monospace, Menlo, monospace`},
	{label: "SF Mono", family: "SF Mono", stack: `"SF Mono", ui-monospace, Menlo, monospace`},
	{label: "Menlo", family: "Menlo", stack: `Menlo, ui-monospace, monospace`},
	{label: "Monaco", family: "Monaco", stack: `Monaco, ui-monospace, monospace`},
	{label: "Fira Code", family: "Fira Code", stack: `"Fira Code", ui-monospace, Menlo, monospace`},
	{label: "Cascadia Code", family: "Cascadia Code", stack: `"Cascadia Code", ui-monospace, Consolas, monospace`},
	{label: "Source Code Pro", family: "Source Code Pro", stack: `"Source Code Pro", ui-monospace, Menlo, monospace`},
	{label: "IBM Plex Mono", family: "IBM Plex Mono", stack: `"IBM Plex Mono", ui-monospace, Menlo, monospace`},
	{label: "Roboto Mono", family: "Roboto Mono", stack: `"Roboto Mono", ui-monospace, Menlo, monospace`},
	{label: "Consolas", family: "Consolas", stack: `Consolas, ui-monospace, monospace`},
}

func collapseSpaces(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func localMonoFontStack(family string) string {
	return fmt.Sprintf(`"%s", ui-monospace, Menlo, "PingFang SC", monospace`, family)
}

// ensureMonoFontsProbed 仅触发一次后台系统字体探测，绝不在渲染帧主线程同步调用 ui.FontFamilies()。
func (a *view) ensureMonoFontsProbed() {
	st := a.fontsState()
	if st.ProbeStarted {
		return
	}
	st.ProbeStarted = true
	if a.app.RT == nil {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		// 无主线程派发回调（如无头单测）时不在后台协程直接写状态，避免与渲染帧竞态。
		return
	}
	go func() {
		fams := ui.FontFamilies()
		all := make(map[string]bool, len(fams))
		presetNames := make(map[string]bool, len(builtinCodeFontOptions))
		for _, opt := range builtinCodeFontOptions {
			if opt.family != "" {
				presetNames[strings.ToLower(opt.family)] = true
			}
		}
		var extras []string
		seenExtra := map[string]bool{}
		for _, fam := range fams {
			name := strings.TrimSpace(fam.Name)
			if name == "" || strings.Contains(name, `"`) {
				continue
			}
			lower := strings.ToLower(name)
			all[lower] = true
			if fam.Monospaced && !presetNames[lower] && !seenExtra[lower] {
				seenExtra[lower] = true
				extras = append(extras, name)
			}
		}
		sort.Strings(extras)
		update(func() {
			st.AllFamilies = all
			st.ExtraMono = extras
			st.SetProbed(true)
		})
	}()
}

func (a *view) codeFontAvailable(opt codeFontOption) bool {
	st := a.fontsState()
	if opt.family == "" || !st.Probed {
		return true
	}
	return st.AllFamilies[strings.ToLower(opt.family)]
}

func (a *view) matchCodeFontOption(stack string) (codeFontOption, bool) {
	norm := collapseSpaces(stack)
	if norm == "" || norm == collapseSpaces(defaultSystemMonoStack) {
		return builtinCodeFontOptions[0], true
	}
	for _, opt := range builtinCodeFontOptions {
		if collapseSpaces(opt.stack) == norm {
			return opt, true
		}
	}
	for _, fam := range a.fontsState().ExtraMono {
		st := localMonoFontStack(fam)
		if collapseSpaces(st) == norm {
			return codeFontOption{label: fam, family: fam, stack: st}, true
		}
	}
	return codeFontOption{}, false
}

func (a *view) codeFontMenuOptions(curOpt codeFontOption, matched bool) []codeFontOption {
	extraMono := a.fontsState().ExtraMono
	out := make([]codeFontOption, 0, len(builtinCodeFontOptions)+len(extraMono))
	for _, opt := range builtinCodeFontOptions {
		if a.codeFontAvailable(opt) || (matched && opt.stack == curOpt.stack) {
			out = append(out, opt)
		}
	}
	for _, fam := range extraMono {
		out = append(out, codeFontOption{label: fam, family: fam, stack: localMonoFontStack(fam)})
	}
	return out
}

func (a *view) buildUIFontRow(darkMemo *ui.Memo[bool]) {
	st := a.fontsState()
	readSaved := func() string { return a.app.Prefs.UiFontStackFor(darkMemo.Peek()) }
	if !st.UiFontEditing {
		st.UiFontDraft = ui.Untrack(readSaved)
	}
	draftSig := ui.NewSignal(st.UiFontDraft)
	type uiFontSyncKey struct {
		dark     bool
		prefs    stateprefs.AppearanceModeSnap
		draftRev uint64
	}
	firstSync := true
	ui.Watch(func() uiFontSyncKey {
		return uiFontSyncKey{
			dark:     darkMemo.Get(),
			prefs:    a.app.Prefs.AppearanceModeSnap(),
			draftRev: st.WatchDraftRev(),
		}
	}, func(_, _ uiFontSyncKey) {
		if firstSync {
			firstSync = false
			return
		}
		if st.UiFontEditing {
			return
		}
		saved := ui.Untrack(readSaved)
		st.UiFontDraft = saved
		if draftSig.Peek() != saved {
			draftSig.Set(saved)
		}
	})

	table.SettingRow(icons.Type, locales.SettingsAppearanceUIFontTitle, nil, func() {
		ui.Box().Style(s.Width(280)).Children(func() {
			_, input := form.TextField(form.TextFieldSpec{
				BoxKey:      "set-uifont-box",
				InputKey:    "set-uifont",
				Value:       draftSig,
				Label:       locales.SettingsAppearanceUIFontTitle,
				Placeholder: locales.SettingsAppearanceUIFontPlaceholder,
				Ref:         &st.UiFontHandle,
				OnChange: func(v string) {
					st.UiFontDraft = v
					st.UiFontEditing = true
					sanitized := stateprefs.SanitizeFontStack(v)
					if darkMemo.Peek() {
						a.app.Prefs.SetDarkUIFont(sanitized)
					} else {
						a.app.Prefs.SetLightUIFont(sanitized)
					}
					a.savePreferences()
				},
			})
			input.OnFocus(func(focused bool) {
				if !focused && st.UiFontEditing {
					st.UiFontEditing = false
					saved := ui.Untrack(readSaved)
					st.UiFontDraft = saved
					if draftSig.Peek() != saved {
						draftSig.Set(saved)
					}
				}
			})
		})
	})
}

func (a *view) buildCodeFontRows() {
	a.ensureMonoFontsProbed()
	st := a.fontsState()

	optionLabel := func(opt codeFontOption) string {
		name := opt.label
		if opt.useSystem {
			name = locales.SettingsCodeFontSystem()
		}
		if !a.codeFontAvailable(opt) {
			return locales.SettingsCodeFontNotInstalled(name)
		}
		return name
	}

	table.SettingRow(nil, locales.SettingsCodeFontTitle, locales.SettingsCodeFontDetail, func() {
		form.SelectMenu(form.SelectMenuSpec{
			Select: form.SelectSpec{
				Key: "set-code-font",
				Value: func() string {
					_ = st.WatchProbed()
					customOpen := st.WatchCodeCustomOpen()
					savedRaw := a.app.Prefs.CodeFontRaw()
					matchedOpt, matched := a.matchCodeFontOption(savedRaw)
					showCustom := customOpen || (savedRaw != "" && !matched)
					if !showCustom && matched {
						return optionLabel(matchedOpt)
					}
					return locales.SettingsCodeFontCustom()
				},
				Width: 210,
			},
			Options: func() []form.SelectOption {
				savedRaw := ui.Untrack(a.app.Prefs.CodeFontRaw)
				matchedOpt, matched := a.matchCodeFontOption(savedRaw)
				showCustom := st.CodeCustomOpen || (savedRaw != "" && !matched)
				options := a.codeFontMenuOptions(matchedOpt, matched)
				opts := make([]form.SelectOption, 0, len(options)+2)
				for _, item := range options {
					choice := item
					checked := !showCustom && matched && choice.stack == matchedOpt.stack
					opts = append(opts, form.SelectOption{
						Title:    optionLabel(choice),
						Selected: checked,
						OnClick: func() {
							st.SetCodeCustomOpen(false)
							st.CodeFontEditing = false
							if choice.useSystem {
								a.app.Prefs.SetCodeFont("")
							} else {
								a.app.Prefs.SetCodeFont(choice.stack)
							}
							a.savePreferences()
						},
					})
				}
				opts = append(opts, form.SelectOption{Separator: true})
				opts = append(opts, form.SelectOption{
					Key: "custom", Title: locales.SettingsCodeFontCustom(), Selected: showCustom,
					OnClick: func() {
						st.CodeFontDraft = ui.Untrack(a.app.Prefs.CodeFontRaw)
						st.SetCodeCustomOpen(true)
					},
				})
				return opts
			},
		}).Label(locales.SettingsCodeFontTitle)
	})

	showCustomSig := kit.WatchDerivedSignal(func() bool {
		customOpen := st.WatchCodeCustomOpen()
		savedRaw := a.app.Prefs.CodeFontRaw()
		_, matched := a.matchCodeFontOption(savedRaw)
		return customOpen || (savedRaw != "" && !matched)
	})
	ui.Show(showCustomSig, func() {
		if !st.CodeFontEditing {
			st.CodeFontDraft = ui.Untrack(a.app.Prefs.CodeFontRaw)
		}
		draftSig := ui.NewSignal(st.CodeFontDraft)
		type codeFontSyncKey struct {
			saved    string
			draftRev uint64
		}
		firstSync := true
		ui.Watch(func() codeFontSyncKey {
			return codeFontSyncKey{saved: a.app.Prefs.CodeFontRaw(), draftRev: st.WatchDraftRev()}
		}, func(next, _ codeFontSyncKey) {
			if firstSync {
				firstSync = false
				return
			}
			if st.CodeFontEditing {
				return
			}
			st.CodeFontDraft = next.saved
			if draftSig.Peek() != next.saved {
				draftSig.Set(next.saved)
			}
		})
		table.SettingRow(nil, locales.SettingsCodeFontCustomStackTitle, locales.SettingsCodeFontCustomStackDetail, func() {
			ui.Box().Style(s.Width(280)).Children(func() {
				_, input := form.TextField(form.TextFieldSpec{
					BoxKey:      "set-codefont-custom-box",
					InputKey:    "set-codefont-custom",
					Value:       draftSig,
					Label:       locales.SettingsCodeFontCustomStackTitle,
					Placeholder: func() string { return `"Fira Code", ui-monospace, Menlo, monospace` },
					Ref:         &st.CodeFontHandle,
					OnChange: func(v string) {
						st.CodeFontDraft = v
						st.CodeFontEditing = true
						st.SetCodeCustomOpen(true)
						a.app.Prefs.SetCodeFont(stateprefs.SanitizeFontStack(v))
						a.savePreferences()
					},
				})
				input.Style(s.Font("monospace"))
				input.OnFocus(func(focused bool) {
					if !focused && st.CodeFontEditing {
						st.CodeFontEditing = false
						saved := ui.Untrack(a.app.Prefs.CodeFontRaw)
						st.CodeFontDraft = saved
						if draftSig.Peek() != saved {
							draftSig.Set(saved)
						}
					}
				})
			})
		})
	})
}
