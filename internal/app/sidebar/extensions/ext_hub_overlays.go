// ext_hub_overlays.go 渲染「扩展 / 插件市场」中心页的全部顶层浮层弹窗（含本地插件上传审阅与 Steward 确认）
// 及插件详情合成、回调构建与面包屑解析等辅助函数。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildHubOverlays 渲染扩展中心页的全部顶层模态弹窗与二次确认框（含本地上传审阅与 Steward 授权，零 PressedOutside 冲突）。
func BuildHubOverlays(p theme.Palette, st *stateext.HubState, host HubHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	sig, _ := extmarket.AcquireHubSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.SyncFromState)
	lbl, ic, reduced := host.Labels.Resolve(), host.Icons.Resolve(), host.Reduced || p.Reduced

	buildSkillTrashConfirm(p, st, sig, host, lbl, ic)
	buildSkillEditorDialog(p, st, sig, host, lbl, ic)
	buildDeleteServerConfirm(p, st, sig, host, lbl, ic)
	buildServerEditorDialog(p, st, sig, host, lbl, ic, reduced)
	extmarket.BuildLocalUploadReviewDialog(p, st, confirmLocalUploadCallback(host))
	extmarket.BuildStewardConfirmDialog(p, st, host.OnClaimSteward)
}

func buildSkillTrashConfirm(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, lbl Labels, ic Icons) {
	ui.Show(sig.TrashOpen, func() {
		target := st.TrashTarget
		if target == nil {
			return
		}
		overlay.ConfirmDialog(p, overlay.ConfirmDialogSpec{
			BackdropKey: "ext-skill-trash-backdrop", DialogKey: "ext-skill-trash-dialog",
			Label: lbl.SkillTrashTitle, Width: 420, Icon: ic.Trash, IconColor: p.Danger,
			Title:     fmt.Sprintf("将技能「%s」移至废纸篓？", target.Name),
			Detail:    lbl.SkillTrashDetail + "\n路径：" + target.Path,
			CancelKey: "ext-skill-trash-cancel", CancelLabel: lbl.Cancel,
			ConfirmKey: "ext-skill-trash-confirm", ConfirmLabel: lbl.SkillTrashConfirm,
			ConfirmTone: overlay.DialogToneDanger,
			OnCancel:    func() { st.CloseTrashConfirm(); sig.SyncFromState() },
			OnConfirm: func() {
				path, name := target.Path, target.Name
				st.CloseTrashConfirm()
				if host.OnTrashSkill != nil {
					if err := host.OnTrashSkill(path); err != nil {
						st.ActionError = err.Error()
						sig.SyncFromState()
						return
					}
					st.ActionError, st.ActionNotice = "", fmt.Sprintf("已将技能「%s」移至废纸篓。", name)
				}
				sig.SyncFromState()
			},
		})
	})
}

func buildSkillEditorDialog(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, lbl Labels, ic Icons) {
	ui.Show(sig.SkillEditorOpen, func() {
		ed := &st.SkillEditor
		ui.Watch(sig.SkillEditorFocus.Get, func(cur, _ string) { ed.FocusField = cur })
		isContentFocused := func() bool { return sig.SkillEditorFocus.Peek() == "content" }

		overlay.ModalDialog(p, overlay.ModalDialogSpec{
			BackdropKey: "ext-skill-ed-backdrop", DialogKey: "ext-skill-ed-dialog",
			Label: lbl.SkillEditTitle, Width: stateext.SkillEditorWidth,
			BlockCloseFunc: sig.SkillEditorSaving.Peek, BlockEscapeFunc: isContentFocused,
			OnClose: func() { ed.Close(); sig.SyncFromState() },
			Body: func() {
				shell := ui.Column().Key("ext-skill-ed-shell").
					Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(theme.Space20), style.Gap(theme.Space12))
				shell.OnShortcut(0, ui.KeyEscape, func() {
					if sig.SkillEditorFocus.Peek() == "content" {
						ed.FocusField = "dialog"
						sig.SkillEditorFocus.Set("dialog")
					}
				})
				shell.Children(func() {
					// 使用与文本域平级的零尺寸焦点锚点，确保设 FocusBind("dialog") 时焦点真正离开文本域而非停留在子孙节点。
					ui.Box().Key("ext-skill-ed-focus-anchor").Style(style.Position(style.Absolute), style.Width(0), style.Height(0)).FocusBind(sig.SkillEditorFocus, "dialog")
					ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Gap(theme.Space8)).Children(func() {
						ui.Icon(ic.Edit).Style(style.Width(16), style.Height(16), style.TextColor(p.InkMuted), style.NoShrink(true))
						ui.Textf("%s · %s", lbl.SkillEditTitle, ed.SkillName).Style(style.FontSize(theme.FontH2), style.FontWeight(style.Weight(theme.WeightSemibold)), style.TextColor(p.Ink))
					})
					ui.Text(ed.SkillPath).Style(style.Font("monospace"), style.FontSize(theme.FontLabel), style.TextColor(p.InkFaint), style.SingleLine(true))
					ui.Box().Key("ext-skill-ed-box").Style(
						style.Width(style.Fill), style.Grow(1), style.MinHeight(220),
						style.Padding(theme.Space8, theme.Space10), style.Radius(p.RBtn), style.Background(p.Input),
						style.BorderWidth(1), style.BorderColor(p.Line),
						style.Hover(style.BorderColor(p.InkFaint.Alpha(0.55))),
						style.FocusWithin(style.BorderColor(p.Accent.Alpha(0.55))),
						theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
					).Children(func() {
						ui.TextAreaBase(sig.SkillEditorContent).
							OnChange(func() { ed.Content = sig.SkillEditorContent.Peek(); ed.Error = ""; sig.SkillEditorError.Set("") }).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEscape {
									ed.FocusField = "dialog"
									sig.SkillEditorFocus.Set("dialog")
									return true
								}
								return false
							}).
							Key("ext-skill-ed-content").Ref(&ed.ContentHandle).FocusBind(sig.SkillEditorFocus, "content").
							Style(style.Width(style.Fill), style.MinHeight(200), style.MaxHeight(340), style.Font("monospace"), style.FontSize(theme.FontControl), style.LineHeight(1.45), style.TextColor(p.Ink)).
							Label(lbl.SkillEditTitle).ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					})
					ui.Show(func() bool { return sig.SkillEditorError.Get() != "" }, func() {
						ui.Text(sig.SkillEditorError).Style(style.FontSize(theme.FontCaption), style.TextColor(p.Danger))
					})
					ui.Dynamic(func() {
						saving := sig.SkillEditorSaving.Get()
						empty := strings.TrimSpace(sig.SkillEditorContent.Get()) == ""
						ui.Row().Key("ext-skill-ed-footer").Style(style.Width(style.Fill), style.NoShrink(true), style.Justify(style.End), style.Gap(theme.Space8)).Children(func() {
							overlay.DialogActionButton(p, "ext-skill-ed-cancel", lbl.Cancel, overlay.DialogToneSecondary, saving, func() { ed.Close(); sig.SyncFromState() })
							overlay.DialogActionButton(p, "ext-skill-ed-save", lbl.Save, overlay.DialogTonePrimary, saving || empty, func() {
								ed.Content = sig.SkillEditorContent.Peek()
								if host.OnSaveSkillFile == nil {
									ed.Close()
									sig.SyncFromState()
									return
								}
								ed.Saving = true
								sig.SkillEditorSaving.Set(true)
								err := host.OnSaveSkillFile(ed.SkillPath, ed.Content)
								ed.Saving = false
								sig.SkillEditorSaving.Set(false)
								if err != nil {
									ed.Error = err.Error()
									sig.SkillEditorError.Set(ed.Error)
									return
								}
								st.ActionError, st.ActionNotice = "", fmt.Sprintf("已保存技能「%s」。", ed.SkillName)
								ed.Close()
								sig.SyncFromState()
							})
						})
					})
				})
			},
		})
	})
}

func buildDeleteServerConfirm(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, lbl Labels, ic Icons) {
	ui.Show(sig.DeleteServerOpen, func() {
		target := st.DeleteServerTarget
		if target == nil {
			return
		}
		overlay.ConfirmDialog(p, overlay.ConfirmDialogSpec{
			BackdropKey: "ext-srv-del-backdrop", DialogKey: "ext-srv-del-dialog",
			Label: lbl.ConnectorDeleteTitle, Width: 420, Icon: ic.Trash, IconColor: p.Danger,
			Title: fmt.Sprintf("删除连接器「%s」？", target.Name), Detail: lbl.ConnectorDeleteDesc,
			CancelKey: "ext-srv-del-cancel", CancelLabel: lbl.Cancel,
			ConfirmKey: "ext-srv-del-confirm", ConfirmLabel: lbl.Delete, ConfirmTone: overlay.DialogToneDanger,
			OnCancel: func() { st.CloseDeleteServerConfirm(); sig.SyncFromState() },
			OnConfirm: func() {
				id, name := target.ID, target.Name
				st.CloseDeleteServerConfirm()
				if host.OnDeleteServer != nil {
					if err := host.OnDeleteServer(id); err != nil {
						st.ActionError = err.Error()
						sig.SyncFromState()
						return
					}
					st.ActionError, st.ActionNotice = "", fmt.Sprintf("已删除连接器「%s」。", name)
				}
				sig.SyncFromState()
			},
		})
	})
}

func detailCallbacksFor(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, entry coremarket.Entry) extmarket.DetailCallbacks {
	meta := host.pluginMeta()[entry.ID]
	info, _ := lookupPluginDetailInfo(host, entry.ID)
	src, hasSrc := findPluginSource(host.pluginSources(), entry.ID)
	pluginDir := firstNonEmpty(meta.Dir, info.Dir, src.Dir)
	hasInlineSettings := meta.HasInlineSettings || info.HasInlineSettings
	cb := extmarket.DetailCallbacks{
		OnBack:      func() { st.Market.CloseDetail(); sig.SyncFromState() },
		OnInstall:   host.OnInstallMarketEntry,
		OnUninstall: host.OnUninstallMarketEntry,
		OnGoToInstalled: func(tab stateext.HubTab) {
			st.SetTab(tab)
			st.Market.SetFilter(tab, stateext.FilterInstalled)
			sig.SyncFromState()
		},
		OnTryPrompt:  host.OnTryMarketPrompt,
		OnOpenURL:    host.OnOpenURL,
		PluginDir:    pluginDir,
		ActiveOrigin: src.Origin,
		ActiveOriginFunc: func() coremarket.PluginOrigin {
			if curSrc, ok := findPluginSource(host.pluginSources(), entry.ID); ok {
				return curSrc.Origin
			}
			return ""
		},
		Runtime:                firstNonEmpty(meta.Runtime, info.Runtime, entry.Runtime),
		ObserveScope:           firstNonEmpty(meta.Observe, info.Observe),
		ManageScope:            firstNonEmpty(meta.Manage, info.Manage),
		ExtraPermissions:       mergeUniqueStrings(meta.Capabilities, info.Permissions),
		StewardActiveFunc:      host.stewardActiveID,
		StewardDisplayNameFunc: host.stewardDisplayName,
		ReadmeFunc: func() (string, bool, string) {
			return lookupDetailReadme(st, entry), st.Market.ReadmeLoading == entry.ID, st.Market.ReadmeError
		},
		HasSettings:          meta.HasSettings || hasInlineSettings || info.HasSettings,
		OnClaimSteward:       host.OnClaimSteward,
		OnStopSteward:        host.OnStopSteward,
		OnOpenPluginSettings: host.OnOpenPluginSettings,
	}
	if hasSrc && src.Origin == coremarket.OriginLocal && host.OnUninstallLocalPlugin != nil {
		id := entry.ID
		cb.OnUninstallLocal = func() {
			if err := host.OnUninstallLocalPlugin(id); err != nil {
				st.ActionError = err.Error()
				sig.SyncFromState()
				return
			}
			st.Market.CloseDetail()
			sig.SyncFromState()
		}
	}
	if hasInlineSettings && host.BuildPluginInlineSettings != nil {
		id := entry.ID
		cb.BuildInlineSettings = func(pal theme.Palette) bool { return host.BuildPluginInlineSettings(id, pal) }
	}
	return cb
}

func connectorScopeLabel(item stateext.ConnectorItem) string {
	switch item.Config.ManagedBy {
	case mcp.ManagedByExternal:
		if lbl := strings.TrimSpace(item.ExternalLabel); lbl != "" {
			return lbl + " 资源库"
		}
		return "Magpie 资源库"
	case mcp.ManagedByPlugin:
		if item.Config.Plugin != "" {
			return "插件 · " + item.Config.Plugin
		}
		return "插件托管"
	default:
		if item.Config.Scope == store.ScopeProject {
			return "项目级"
		}
		return "用户级"
	}
}

func confirmLocalUploadCallback(host HubHost) func(extmarket.LocalUploadApproval) error {
	if host.OnConfirmLocalUpload != nil {
		return host.OnConfirmLocalUpload
	}
	if host.OnInstallLocalPlugin != nil {
		return func(approval extmarket.LocalUploadApproval) error { return host.OnInstallLocalPlugin(approval.Dir) }
	}
	return nil
}

func buildHubNotices(p theme.Palette, _ *stateext.HubState, sig *extmarket.HubSignals, ic Icons) {
	render := func(boxKey, bannerKey string, tone feedback.BannerTone, icon *ui.SVG, textSig *ui.Signal[string]) {
		ui.Show(func() bool { return strings.TrimSpace(textSig.Get()) != "" }, func() {
			ui.Dynamic(func() {
				if msg := strings.TrimSpace(textSig.Get()); msg != "" {
					ui.Box().Key(boxKey).Style(style.Width(style.Fill), style.Padding(theme.Space12, 0, 0, 0)).Children(func() {
						feedback.Banner(p, feedback.BannerSpec{Key: bannerKey, Tone: tone, Icon: icon, Detail: msg})
					})
				}
			})
		})
	}
	render("ext-hub-err", "ext-hub-err-banner", feedback.BannerDanger, ic.Alert, sig.ActionError)
	render("ext-hub-note", "ext-hub-note-banner", feedback.BannerInfo, ic.Check, sig.ActionNotice)
}

func resolveBreadcrumbLeaf(st *stateext.HubState, host HubHost) string {
	if focused := strings.TrimSpace(st.Market.FocusedEntryID); focused != "" {
		if entry, ok := resolveDetailEntry(st, host, focused); ok && strings.TrimSpace(entry.Name) != "" {
			return entry.Name
		}
		return focused
	}
	if st.DrillCollectionID != "" {
		for _, col := range host.skillResult().Collections {
			if col.ID == st.DrillCollectionID {
				return firstNonEmpty(col.Label, col.ID)
			}
		}
		return st.DrillCollectionID
	}
	return ""
}

// resolveDetailEntry 优先从在线市场目录查找条目；未命中时从已发现本地/开发插件来源与元数据合成 coremarket.Entry。
func resolveDetailEntry(st *stateext.HubState, host HubHost, focusedID string) (coremarket.Entry, bool) {
	if entry, ok := st.Market.Catalog.FindEntry(focusedID); ok {
		return entry, true
	}
	_, hasSrc := findPluginSource(host.pluginSources(), focusedID)
	meta, hasMeta := host.pluginMeta()[focusedID]
	info, hasInfo := lookupPluginDetailInfo(host, focusedID)
	inst, hasInst := st.Market.Catalog.IsInstalled(focusedID)
	if !hasSrc && !hasMeta && !hasInfo && !hasInst {
		return coremarket.Entry{}, false
	}
	kind := coremarket.KindPlugin
	if !hasSrc && !hasMeta && !hasInfo && inst.Kind != "" {
		kind = inst.Kind
	}
	rt := firstNonEmpty(info.Runtime, meta.Runtime)
	proto := info.ProtocolVersion
	if proto <= 0 && kind == coremarket.KindPlugin && (rt != "" || hasSrc || hasMeta || hasInfo) {
		proto = coremarket.ProtocolVersionV2
	}
	return coremarket.Entry{
		ID: focusedID, Kind: kind,
		Name:        firstNonEmpty(info.Name, inst.Name, focusedID),
		Description: firstNonEmpty(info.Description, inst.Description),
		Version:     firstNonEmpty(info.Version, inst.Version),
		Author:      firstNonEmpty(info.Author, inst.Author),
		Homepage:    strings.TrimSpace(info.Homepage),
		License:     strings.TrimSpace(info.License),
		Runtime:     rt, ProtocolVersion: proto,
		Permissions: mergeUniqueStrings(info.Permissions, meta.Capabilities),
	}, true
}

func lookupDetailReadme(st *stateext.HubState, entry coremarket.Entry) string {
	if st == nil {
		return ""
	}
	if body := st.Market.Readmes[entry.ID+"@"+entry.Version]; body != "" {
		return body
	}
	if entry.Version != "" {
		return st.Market.Readmes[entry.ID+"@"]
	}
	return ""
}

func lookupPluginDetailInfo(host HubHost, id string) (PluginDetailInfo, bool) {
	if host.PluginDetailMeta == nil || strings.TrimSpace(id) == "" {
		return PluginDetailInfo{}, false
	}
	return host.PluginDetailMeta(id)
}

func findPluginSource(sources []coremarket.ResolvedPluginSource, id string) (coremarket.ResolvedPluginSource, bool) {
	for _, src := range sources {
		if src.ID == id {
			return src, true
		}
	}
	return coremarket.ResolvedPluginSource{}, false
}

func catalogCallbacksForTab(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, kind coremarket.Kind, colsFn func() int) extmarket.CatalogCallbacks {
	return extmarket.CatalogCallbacks{
		ColsFunc:          colsFn,
		PluginSourcesFunc: host.pluginSources,
		PluginMetaFunc:    host.pluginMeta,
		EntriesFunc: func() []coremarket.Entry {
			_ = sig.Rev.Get()
			return coremarket.EntriesByKind(st.Market.Catalog.Entries, kind)
		},
		OnOpenDetail: func(entry coremarket.Entry) {
			st.Market.OpenDetail(entry.ID)
			if host.OnLoadMarketReadme != nil {
				host.OnLoadMarketReadme(entry)
			}
			sig.SyncFromState()
		},
		OnInstall:   host.OnInstallMarketEntry,
		OnBrowseAll: func() { st.Market.SetFilter(st.ActiveTab, stateext.FilterAll); sig.SyncFromState() },
	}
}
