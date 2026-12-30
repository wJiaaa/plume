// memory.go 渲染本地记忆弹窗：左栏分组列表与撤销条，右侧阅读区与原地编辑，入口为 buildMemoryDialog。
package knowledge

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	memoryDialogWidth  = float32(920)
	memoryDialogHeight = float32(600)
	memoryNavWidth     = float32(288)
)

func buildMemoryDialog(ctl *Controller, host Host, target Target) {
	ms := newMemorySession(host, target.CWD)
	// 视图构建期不能写信号，读盘结果必须等这一帧结束后再回来。
	ms.ctx.Post(func() {
		if ms.alive() {
			ms.load()
		}
	})
	requestClose := func() { ms.guard(ctl.Close) }

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "know-memory-backdrop",
		DialogKey:   "know-memory-dialog",
		Label:       locales.KnowMemTitle,
		Width:       memoryDialogWidth,
		OnClose:     requestClose,
		// 编辑时 Esc 只退出编辑；内容改过则先原地确认。
		OnEscape: func() bool {
			if !ms.editing.Peek() {
				return false
			}
			ms.guard(func() {})
			return true
		},
		Body: func() {
			winSize := ms.ctx.Size()
			body := ui.Row().Key("know-memory-body").Style(
				s.Width(s.Fill), s.Align(s.Stretch),
				s.Height(func() s.Length {
					return s.Px(max(float32(240), min(memoryDialogHeight, winSize.Get().Height-theme.Space32)))
				}),
			)
			body.OverlayShortcut(0, ui.KeyDown, func() { ms.step(1) })
			body.OverlayShortcut(0, ui.KeyUp, func() { ms.step(-1) })
			body.Children(func() {
				buildMemoryNav(ms, func() {
					ms.guard(func() {
						ctl.Close()
						if host.OpenMemorySettings != nil {
							host.OpenMemorySettings()
						}
					})
				})
				buildMemoryPage(ms, requestClose)
			})
		},
	})
}

// memoryRow 是列表的一行：分组标题或一条记忆。
type memoryRow struct {
	Header bool
	First  bool // 是否为列表里的第一个分组标题
	User   bool
	Item   memoryItem
}

func (m memoryRow) key() string {
	if !m.Header {
		return m.Item.Key
	}
	if m.User {
		return "header-user"
	}
	return "header-project"
}

func (ms *memorySession) listRows() []memoryRow {
	_ = ms.rev.Get()
	rows := make([]memoryRow, 0, len(ms.items)+2)
	for i, it := range ms.items {
		user := it.Kind == memoryUser
		if i == 0 || user != (ms.items[i-1].Kind == memoryUser) {
			rows = append(rows, memoryRow{Header: true, First: i == 0, User: user})
		}
		rows = append(rows, memoryRow{User: user, Item: it})
	}
	return rows
}

func navColor(cur theme.Palette) s.Color { return cur.SettingsNav }

// buildMemoryNav 渲染左栏：标题、分组列表、撤销条与自动记忆状态。与右侧阅读区靠底色区分，不画分隔线。
func buildMemoryNav(ms *memorySession, onSettings func()) {
	r := theme.Reader()
	ui.Column().Key("know-memory-nav").Style(
		s.Width(memoryNavWidth), s.NoShrink(true), s.Height(s.Fill), s.Background(theme.ColorOf(r, navColor)),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space4), s.Padding(theme.Space20, theme.Space24, theme.Space12, theme.Space24)).Children(func() {
			ui.Text(locales.KnowMemTitle).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
			ui.Text(locales.KnowMemSubtitle).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(theme.ColorOf(r, faint)))
		})
		rows := ui.NewMemoFunc(ms.listRows, slices.Equal)
		layout.NativeScroll("know-memory-list", nil, layout.NativeScrollOptions{
			ShowBarOnHover: true, EdgeFadeColor: theme.ColorOf(r, navColor),
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2), s.Padding(0, theme.Space12, theme.Space16, theme.Space12)).Children(func() {
				ui.For(rows, memoryRow.key, func(row memoryRow) {
					if row.Header {
						buildMemoryGroupTitle(r, row.User, row.First)
						return
					}
					buildMemoryListItem(ms, r, row.Item)
				})
			})
		})
		buildMemoryNotice(ms, r)
		ui.Row().Style(
			s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space4),
			s.Padding(theme.Space12, theme.Space24, theme.Space20, theme.Space24),
		).Children(func() {
			ui.Text(func() string {
				if ms.autoOn.Get() {
					return locales.KnowMemAutoOn()
				}
				return locales.KnowMemAutoOff()
			}).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, faint)), s.NoShrink(true))
			buildLink("know-memory-settings", locales.KnowMemOpenSettings, false, onSettings)
		})
	})
}

func buildMemoryGroupTitle(r ui.Reader[theme.Palette], user, first bool) {
	label, top := locales.KnowMemGroupProject, theme.Space8
	if user {
		label = locales.KnowMemGroupUser
	}
	if !first {
		top = theme.Space20
	}
	ui.Text(label).Style(
		s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(r, faint)),
		s.Padding(top, theme.Space12, theme.Space6, theme.Space12),
	)
}

func buildMemoryListItem(ms *memorySession, r ui.Reader[theme.Palette], it memoryItem) {
	label := func() string {
		if it.Kind == memorySummary {
			return it.Kind.label()
		}
		return it.Title
	}
	active := func() bool { return ms.sel.Get() == it.Key }
	box := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: "know-memory-item-" + it.Key, Label: label, Tone: primitive.ToneBare, Radius: primitive.RadiusBtn,
		Height: theme.HeightForm, FillWidth: true, ShrinkZero: true, Padding: s.Padding(0, theme.Space12),
		Align: s.Center, Justify: s.Start, Selected: active,
		ExtraStyle: []s.Attr{theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			if active() {
				return s.Background(cur.SettingsNavActive)
			}
			return s.Of(s.Background(s.Transparent), s.Hover(s.Background(cur.SettingsNavHover)))
		})},
		OnClick: func() {
			if ms.sel.Peek() != it.Key {
				ms.guard(func() { ms.sel.Set(it.Key) })
			}
		},
		Children: func(primitive.InteractiveState) {
			ui.Text(label).Style(
				s.FontSize(theme.FontControl), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				s.FontWeight(theme.WeightRegular), s.When(active, s.FontWeight(theme.WeightMedium)),
				s.TextColor(func() s.Color {
					if active() {
						return s.Palette.Text
					}
					return s.Palette.TextMuted
				}),
			)
		},
	})
	first := true
	ui.Watch(active, func(on, _ bool) {
		// 首次挂载时列表还没有布局，不滚动；之后用方向键或撤销选中时才带到可见处。
		if first {
			first = false
			return
		}
		if on {
			box.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
}

func buildMemoryNotice(ms *memorySession, r ui.Reader[theme.Palette]) {
	ui.DynamicOn(ms.notice.Get, func(n memoryNotice) {
		if n == noticeNone {
			return
		}
		text := locales.KnowMemRestored
		if n == noticeDeleted {
			text = locales.KnowMemDeleted
		}
		ui.Row().Key("know-memory-notice").Role(ui.RoleStatus).Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(0, theme.Space12),
		).Children(func() {
			ui.Row().Style(
				s.Grow(1), s.MinWidth(0), s.MinHeight(theme.HeightLG), s.Align(s.Center), s.Gap(theme.Space12), s.Padding(theme.Space8, theme.Space12),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.Background(cur.SettingsNavActive)) }),
			).Children(func() {
				ui.Text(text).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
				if n == noticeDeleted {
					buildLink("know-memory-undo", locales.KnowMemUndo, false, func() { ms.guard(ms.undoDelete) })
				}
			})
		})
	})
}

// buildMemoryPage 渲染右侧阅读区：顶部一行来源、时间与操作，下面直接排正文，不再套框。
func buildMemoryPage(ms *memorySession, onClose func()) {
	r := theme.Reader()
	ui.Column().Key("know-memory-page").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(theme.ColorOf(r, pageColor))).Children(func() {
		type pageKey struct {
			key     string
			editing bool
			loaded  bool
			failed  bool
			rev     uint64
		}
		ui.DynamicOn(func() pageKey {
			return pageKey{
				key: ms.sel.Get(), editing: ms.editing.Get(), loaded: ms.loaded.Get(),
				failed: ms.problem.Get() == memoryLoadFailed, rev: ms.rev.Get(),
			}
		}, func(k pageKey) {
			it := ui.Untrack(ms.selected)
			hasItem := k.loaded && k.key != ""
			ui.Row().Key("know-memory-bar").Style(
				s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space4),
				s.Padding(theme.Space16, theme.Space16, 0, theme.Space32),
			).Children(func() {
				if hasItem {
					buildMemoryMeta(r, it)
				}
				ui.Spacer()
				if hasItem && !k.editing {
					action.IconButton(action.IconSpec{
						Key: "know-memory-edit", Icon: icons.PenLine, Label: locales.KnowEdit,
						Tone: action.IconToneMuted, Size: theme.HeightMD, IconSize: 15, Disabled: ms.busy.Get, OnClick: ms.startEdit,
					})
					action.IconButton(action.IconSpec{
						Key: "know-memory-delete", Icon: icons.Trash2, Label: locales.CommonDelete,
						Tone: action.IconToneDangerHover, Size: theme.HeightMD, IconSize: 15, Disabled: ms.busy.Get, OnClick: ms.deleteSelected,
					})
				}
				buildCloseButton(onClose)
			})
			switch {
			case k.failed && !k.loaded:
				buildMemoryPlaceholder(r, locales.KnowErrLoad, nil)
			case !k.loaded:
			case !hasItem:
				buildMemoryPlaceholder(r, locales.KnowMemEmptyTitle, locales.KnowMemEmptyDetail)
			case k.editing:
				buildMemoryEditor(ms)
			default:
				buildMemoryReader(ms, r, it)
			}
		})
	})
}

func buildMemoryPlaceholder(r ui.Reader[theme.Palette], title, detail func() string) {
	ui.Column().Key("know-memory-empty").Style(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space6), s.Padding(0, theme.Space32, theme.Space32, theme.Space32),
	).Children(func() {
		ui.Icon(icons.Brain).Style(s.Width(28), s.Height(28), s.Margin(0, 0, theme.Space10, 0), s.TextColor(theme.ColorOf(r, faint)))
		ui.Text(title).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
		if detail != nil {
			ui.Text(detail).Style(s.FontSize(theme.FontSmall), s.TextColor(theme.ColorOf(r, faint)))
		}
	})
}

func buildMemoryMeta(r ui.Reader[theme.Palette], it memoryItem) {
	now := time.Now()
	at := time.UnixMilli(it.UpdatedAt).Local()
	ui.Text(func() string {
		switch {
		case it.UpdatedAt <= 0:
			return it.Kind.label()
		case at.Year() == now.Year():
			return it.Kind.label() + " · " + locales.KnowMemSavedThisYear(at)
		default:
			return it.Kind.label() + " · " + locales.KnowMemSavedWithYear(at)
		}
	}).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, faint)), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
}

func buildMemoryReader(ms *memorySession, r ui.Reader[theme.Palette], it memoryItem) {
	headline, rest := splitHeadline(it.Content)
	layout.NativeScroll("know-memory-content", nil, layout.NativeScrollOptions{
		ShowBarOnHover: true, TopInset: 4, BottomInset: func() float32 { return 4 },
		EdgeFadeColor: theme.ColorOf(r, pageColor),
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Padding(theme.Space20, theme.Space32, theme.Space32, theme.Space32)).Children(func() {
			if headline != "" {
				ui.Text(headline).Key("know-memory-headline").Style(
					s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.6), s.TextColor(s.Palette.Text),
				).Selectable()
			}
			if rest != "" {
				markdown.View(rest, memoryMarkdownOptions(r)).Key("know-memory-md")
			}
			buildMemoryProblem(ms)
		})
	})
}

func buildMemoryEditor(ms *memorySession) {
	ui.Column().Key("know-memory-editor").Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(theme.Space16), s.Padding(theme.Space16, theme.Space32, theme.Space24, theme.Space32),
	).Children(func() {
		buildSoftEditor(form.TextAreaSpec{
			InputKey: "know-memory-input", Label: locales.KnowEdit, Value: ms.draft, Height: 120, FontSize: theme.FontBody,
			AutoFocus: true, OnTextKey: saveOnCmdS(ms.saveEdit),
		}).Style(s.Grow(1), s.Shrink(1), s.MinHeight(0))
		ui.Row().Key("know-memory-editor-footer").Style(
			s.Width(s.Fill), s.NoShrink(true), s.MinHeight(theme.HeightLG), s.Align(s.Center), s.Gap(theme.Space8),
		).Children(func() {
			ui.DynamicOn(ms.pendingOn.Get, func(asking bool) {
				if asking {
					buildUnsavedBar(ms.discard, ms.keepEditing)
					return
				}
				buildMemoryProblem(ms)
				action.Button(action.ButtonSpec{Key: "know-memory-cancel", Label: locales.CommonCancel, Tone: action.ToneSecondary, Size: action.SizeXL, OnClick: ms.stopEdit})
				action.Button(action.ButtonSpec{
					Key: "know-memory-save", Label: locales.CommonSave, Tone: action.TonePrimary, Size: action.SizeXL, OnClick: ms.saveEdit,
					Disabled: func() bool { return ms.busy.Get() || ms.draft.Get() == ms.selected().Content },
				})
			})
		})
	})
}

func buildMemoryProblem(ms *memorySession) {
	ui.Text(func() string { return ms.problem.Get().text() }).Style(
		s.FontSize(theme.FontSmall), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0),
	)
}

func memoryMarkdownOptions(r ui.Reader[theme.Palette]) *markdown.Options {
	return &markdown.Options{
		HardBreaks: true,
		Theme: func() *markdown.Theme {
			cur := r.Get()
			return &markdown.Theme{
				FontSize: theme.FontBody, LineHeight: 1.75, CodeFont: "monospace", CodeLineHeight: 1.5,
				Text: cur.Ink, Muted: cur.InkMuted, Link: cur.Accent, Strong: cur.Ink,
				StrongWeight: int(theme.WeightSemibold), Deleted: cur.InkMuted,
				Code: cur.Ink, CodeBackground: cur.Ink.Alpha(theme.Lerp(0.05, 0.075, cur.DarkMix)), CodeSize: 0.9,
				CodePaddingX: 5, CodeRadius: 5.5, InlineCodeMargin: 0.22,
				BlockSpacing: 0.8, ItemSpacing: 0.3, QuoteBar: cur.Line, QuoteText: cur.InkMuted, QuoteBarWidth: 2,
				Rule: cur.LineSoft, CodeBlockBackground: cur.Card, CodeBlockBorder: s.Transparent,
				CodeBlockRadius: cur.RBtn, CodeBlockPadding: 0.9, TableBorder: cur.LineSoft, TableHeader: cur.Card,
			}
		},
	}
}
