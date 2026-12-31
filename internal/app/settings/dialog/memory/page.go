// page.go 渲染「设置 › 个性化 › 记忆」页面壳层：标题栏、全局开关卡片、
// 用户全局记忆区（含新增输入条与 USER_MEMORY.md），并组合按主仓归属的项目记忆区。
package memory

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// BuildMemoryPage 渲染「设置 › 个性化 › 记忆」管理页主体内容（弹窗与浮层由 BuildMemoryOverlays 挂载）。
func BuildMemoryPage(st *State, host Host) {
	if st == nil {
		return
	}
	st.mount(host)
	ic := host.Icons.Resolve()
	r := theme.Reader()
	themeReduced := theme.ReducedOf(r)
	reducedFn := func() bool { return host.Reduced || themeReduced() }

	ui.Watch(st.focusSig.Get, func(next, _ string) {
		st.FocusField = next
	})

	ui.Column().Key("memory-settings-page").Style(s.Width(s.Fill), s.Gap(theme.Space20)).Children(func() {
		table.PageHeader(table.PageHeaderSpec{
			Key:      "memory-header",
			Icon:     ic.Brain,
			Title:    locales.MemTitle,
			Subtitle: locales.MemSubtitle,
			Actions: func() {
				action.IconButton(action.IconSpec{
					Key:      "memory-refresh-btn",
					Icon:     ic.Refresh,
					Label:    locales.MemRefresh,
					Tooltip:  locales.MemRefresh,
					Size:     theme.HeightMD,
					IconSize: 13.5,
					Tone:     action.IconToneMuted,
					OnClick: func() {
						st.ActionError = ""
						Reload(st, host)
					},
				})
			},
		})

		buildSwitchesCard(r, st, host)

		type memErrBannerKey struct {
			loadErr   string
			actionErr string
		}
		ui.DynamicOn(func() memErrBannerKey {
			_ = st.pageRev.Get()
			return memErrBannerKey{loadErr: st.LoadError, actionErr: st.ActionError}
		}, func(ek memErrBannerKey) {
			if ek.loadErr != "" {
				feedback.Banner(feedback.BannerSpec{
					Key:    "memory-load-error",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: func() string { return ek.loadErr },
				})
			}
			if ek.actionErr != "" {
				feedback.Banner(feedback.BannerSpec{
					Key:    "memory-action-error",
					Tone:   feedback.BannerDanger,
					Icon:   ic.Alert,
					Detail: func() string { return ek.actionErr },
				})
			}
		})

		buildUserMemorySection(r, st, host, ic)
		buildProjectMemorySection(r, st, host, ic, reducedFn)
	})
}

func buildUserMemorySection(r ui.Reader[theme.Palette], st *State, host Host, ic Icons) {
	userPath := ""
	if host.Store != nil {
		userPath = host.Store.UserMemoryFilePath()
	}

	ui.Column().Key("memory-user-section").Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		table.SectionHeader(locales.MemUserSectionTitle, nil)

		ui.Column().Key("memory-user-card").Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
			table.SectionCardStyle(r),
		).Children(func() {
			buildAddUserMemoryBar(r, st, host, ic)
			ui.DynamicOn(st.pageRev.Get, func(uint64) {
				userPrompted := userLatestPromptedAt(st.UserEntries)
				userEntriesLen := len(st.UserEntries)
				buildMemoryFileRow(r, memoryRowSpec{
					Key:            "memory-file-user",
					Icon:           ic.Book,
					Title:          locales.MemUserFileTitle,
					Badge:          locales.MemUserFileBadge,
					BadgeTone:      display.BadgeInfo,
					StatusText:     func() string { return locales.MemEntriesCount(userEntriesLen) },
					Path:           userPath,
					LastPromptedAt: userPrompted,
					ClearDisabled:  len(st.UserEntries) == 0,
					OnView: func() {
						st.setPreview(&PreviewFile{
							Kind:           "user",
							Title:          locales.MemUserFileTitle(),
							Badge:          locales.MemUserFileBadge(),
							Path:           userPath,
							Content:        formatUserMemoryContent(st.UserEntries),
							LastPromptedAt: userPrompted,
						})
					},
					OnClear: func() {
						st.setClearTarget(&ClearTarget{
							Kind:        ClearKindUserAll,
							Title:       locales.MemClearUserTitle(),
							Detail:      locales.MemClearUserDetail(len(st.UserEntries)),
							ConfirmText: locales.MemConfirmDelete(),
						})
					},
				}, ic)
			})
		})
	})
}

func buildAddUserMemoryBar(r ui.Reader[theme.Palette], st *State, host Host, ic Icons) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key("memory-add-user-bar").Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Key("memory-add-user-box").Style(
			s.Grow(1), s.MinWidth(0), s.Height(theme.HeightForm), s.Padding(0, theme.Space10),
			s.Align(s.Center), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
					s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
					s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
					motion.SanitizeSpec(motion.FieldFocusSpec(), cur.Animating),
				)
			}),
		).Children(func() {
			ti := ui.TextInputBase(st.newUserDraftSig).
				Placeholder(locales.MemAddUserPlaceholder).
				OnChange(func() {
					st.NewUserDraft = st.newUserDraftSig.Peek()
					if st.ActionError != "" {
						st.ActionError = ""
						st.notifyPage()
					}
				}).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.FocusField = ""
						st.focusSig.Set("")
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						_ = AddUserMemory(st, host) // 错误写入 st.ActionError 横幅。
						return true
					}
					return false
				})
			ti.Key("memory-add-user-in").
				Ref(&st.NewUserHandle).
				FocusBind(st.focusSig, "new-user-memory").
				Label(locales.MemAddUserAction).
				Style(s.PlaceholderColor(inkFaint), s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0)).
				ContextMenu(theme.EditContextMenu)
		})

		emptyDraft := ui.NewMemo(func() bool { return strings.TrimSpace(st.newUserDraftSig.Get()) == "" })
		ui.DynamicOn(emptyDraft.Get, func(isEmpty bool) {
			action.Button(action.ButtonSpec{
				Key:      "memory-add-user-btn",
				Label:    locales.MemAddUserAction,
				Icon:     ic.Plus,
				Tone:     action.ToneOutline,
				Size:     action.SizeMD,
				Disabled: func() bool { return isEmpty },
				OnClick: func() {
					_ = AddUserMemory(st, host) // 错误写入 st.ActionError 横幅。
				},
			})
		})
	})
}
