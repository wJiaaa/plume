// settings_overlay_motion.go 管理设置页弹窗的空闲预热、尺寸/导航响应式布局、外部插件动态分组导航、生命周期清理与子浮层嵌套判定。
package dialog

import (
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/storage"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	settingsOverlayEpsilon        = kit.DialogOverlayEpsilon
	externalSettingsSectionPrefix = "ext-settings:"
)

// settingsSectionOrder 返回设置页导航项的线性顺序索引，用于推导上下切换时的方向感知偏移。
func settingsSectionOrder(sec statenav.SettingsSectionID) int {
	idx := 0
	for _, group := range SettingsNavGroups {
		for _, item := range group.Items {
			if item.ID == sec {
				return idx
			}
			idx++
		}
	}
	if strings.HasPrefix(string(sec), externalSettingsSectionPrefix) {
		return 1000
	}
	return -1
}

// settingsSectionSwitchDir 比较前后两个设置页在左侧导航栏中的位置：下切返回 +1，上切返回 -1，同页返回 0。
func settingsSectionSwitchDir(prev, next statenav.SettingsSectionID) int {
	if prev == next {
		return 0
	}
	prevIdx := settingsSectionOrder(prev)
	nextIdx := settingsSectionOrder(next)
	if prevIdx >= 0 && nextIdx >= 0 && prevIdx != nextIdx {
		if nextIdx < prevIdx {
			return -1
		}
		return 1
	}
	return 1
}

// settingsSectionSwitchDirFor 结合当前已加载的外部插件设置页顺序推导上下切换方向，消除多插件页同序号错判。
func (a *view) settingsSectionSwitchDirFor(prev, next statenav.SettingsSectionID) int {
	if prev == next {
		return 0
	}
	orderOf := func(sec statenav.SettingsSectionID) int {
		if strings.HasPrefix(string(sec), externalSettingsSectionPrefix) {
			pid := strings.TrimPrefix(string(sec), externalSettingsSectionPrefix)
			for i, entry := range a.externalSettingsNavEntries("") {
				if entry.PluginID == pid {
					return 1000 + i
				}
			}
			return 1000
		}
		return settingsSectionOrder(sec)
	}
	prevIdx := orderOf(prev)
	nextIdx := orderOf(next)
	if prevIdx >= 0 && nextIdx >= 0 && prevIdx != nextIdx {
		if nextIdx < prevIdx {
			return -1
		}
		return 1
	}
	return 1
}

// isHTMLWebViewSettingsSection 判定目标设置页是否由外置隔离 HTML WebView（OpHole）承载。
// 仅对真实 HTML 设置槽位抑制外层 LiveOpacity/LivePose 避免干扰 OpHole，原生与 TSX 设置页保留统一滑入转场。
func (a *view) isHTMLWebViewSettingsSection(sec statenav.SettingsSectionID) bool {
	pid, ok := strings.CutPrefix(string(sec), externalSettingsSectionPrefix)
	if !ok || pid == "" {
		return false
	}
	p := a.pluginSlots()
	return p != nil && p.IsHTMLSettings != nil && p.IsHTMLSettings(pid)
}

// settingsPrewarmDelay 让预热避开启动期的加载帧，又早于用户通常第一次打开设置的时机。
const settingsPrewarmDelay = 3 * time.Second

// useSettingsPrewarm 在关闭态延迟触发一次不可见的单帧预挂载，提前热身文本排版与字形缓存；
// 用户提前打开设置或作用域清理时立即取消定时器；若外部静默改写了 SettingsOpen 却未发信号，触发 onLateOpen 补齐同步。
func useSettingsPrewarm(openReader, rawOpen func() bool, doneFlag *bool, onLateOpen func()) ui.Reader[bool] {
	c := ui.Current()
	prewarmSig := ui.NewSignal(false)
	done := func() bool { return doneFlag != nil && *doneFlag }
	markDone := func() {
		if doneFlag != nil {
			*doneFlag = true
		}
	}
	isRawOpen := func() bool {
		if rawOpen != nil && rawOpen() {
			return true
		}
		return ui.Untrack(openReader)
	}
	if isRawOpen() {
		markDone()
	}
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	if !done() {
		cancel = c.After(settingsPrewarmDelay, func() {
			cancel = nil
			if done() {
				return
			}
			markDone()
			if isRawOpen() {
				if onLateOpen != nil {
					onLateOpen()
				}
				return
			}
			prewarmSig.Set(true)
			c.Post(func() { prewarmSig.Set(false) })
		})
	}
	ui.Watch(openReader, func(nextOpen, _ bool) {
		if nextOpen {
			markDone()
			stop()
			if prewarmSig.Peek() {
				prewarmSig.Set(false)
			}
		}
	})
	return prewarmSig
}

func (a *view) deactivateAllSettingsSections() {
	a.uiState().SettingsGeneralActive = false
	a.host.closeAlwaysAllow()
	a.deactivateDefaultModelsSettings()
	a.deactivateCommandsSettings()
	a.deactivatePersonalizationSettings()
	a.deactivateMotionSettings()
	a.deactivateReadingSettings()
	a.deactivateStreamingSettings()
	a.deactivateScriptsSettings()
	a.deactivateExtSettings()
	a.deactivatePluginsSettings()
	if a.host != nil && a.host.Appearance != nil {
		a.host.Appearance.CloseTransientOverlays()
	}
	if a.host != nil && a.host.Storage != nil {
		a.host.Storage.CloseTransientOverlays()
	}
}

func (a *view) activateGeneralSection(inBuild bool) {
	uiSt := a.uiState()
	if uiSt.SettingsGeneralActive {
		return
	}
	// 仅在刚切入常规页（或重开设置页）时失效缓存，避免滚动/悬停每帧触发系统 XPC 或项目配置盘扫描。
	uiSt.SettingsGeneralActive = true
	a.app.Settings.OpenAtLoginLoaded = false
	uiSt.ProjectLayers.Loaded = false
	// 非构建期激活（切换分组或重新打开设置）时立即刷新并经 SetOpenAtLogin 对齐信号，
	// 防止离开常规页后外部修改系统登录项导致 openAtLoginSig 滞留旧值。
	if !inBuild && a.app.Host.SetOpenAtLogin != nil && a.host.IsOpenAtLogin != nil {
		a.app.Settings.SetOpenAtLogin(a.host.IsOpenAtLogin())
	}
}

func (a *view) syncSectionLifecycle(open bool, sec statenav.SettingsSectionID, inBuild bool) {
	if open && sec == statenav.SecGeneral {
		a.activateGeneralSection(inBuild)
	} else {
		a.uiState().SettingsGeneralActive = false
		a.host.closeAlwaysAllow()
	}
	if !open || sec != statenav.SecDefaultModels {
		a.deactivateDefaultModelsSettings()
	}
	if !open || sec != statenav.SecCommands {
		a.deactivateCommandsSettings()
	}
	if !open || sec != statenav.SecPersonalization {
		a.deactivatePersonalizationSettings()
	}
	if !open || sec != statenav.SecMotion {
		a.deactivateMotionSettings()
	}
	if !open || sec != statenav.SecReading {
		a.deactivateReadingSettings()
	}
	if !open || sec != statenav.SecStreaming {
		a.deactivateStreamingSettings()
	}
	if !open || sec != statenav.SecScripts {
		a.deactivateScriptsSettings()
	}
	if !open || (sec != statenav.SecWebSearch && sec != statenav.SecMemory) {
		a.deactivateExtSettings()
	}
	if !open || !isPluginSettingsSection(sec) {
		a.deactivatePluginsSettings()
	}
	a.syncSectionOverlaysAndStorage(open, sec, inBuild)
}

func (a *view) syncSectionOverlaysAndStorage(open bool, sec statenav.SettingsSectionID, inBuild bool) {
	if !inBuild && a.host != nil {
		if (!open || sec != statenav.SecAppearance) && a.host.Appearance != nil {
			a.host.Appearance.CloseTransientOverlays()
		}
		if (!open || sec != statenav.SecStorage) && a.host.Storage != nil {
			a.host.Storage.CloseTransientOverlays()
		}
	}
	storageSt := a.storageState()
	if open && sec == statenav.SecStorage && !storageSt.StorageLoaded && !storageSt.StorageLoading {
		storage.RefreshStorageInfo(a.app, a.host.storageHost())
	}
}

func (a *view) externalSettingsNavEntries(locale string) []stateplugins.SettingsNavEntry {
	if p := a.pluginSlots(); p != nil && p.SettingsNavEntries != nil {
		return p.SettingsNavEntries(locales.In(locale))
	}
	return nil
}

func (a *view) externalSettingsNavByGroup(locale string) map[string][]stateplugins.SettingsNavEntry {
	entries := a.externalSettingsNavEntries(locale)
	if len(entries) == 0 {
		return nil
	}
	grouped := make(map[string][]stateplugins.SettingsNavEntry, len(entries))
	for _, entry := range entries {
		grouped[entry.GroupID] = append(grouped[entry.GroupID], entry)
	}
	return grouped
}

func (a *view) findExternalSettingsNavEntry(locale, pluginID string) (stateplugins.SettingsNavEntry, bool) {
	for _, entry := range a.externalSettingsNavEntries(locale) {
		if entry.PluginID == pluginID && pluginID != "" {
			return entry, true
		}
	}
	return stateplugins.SettingsNavEntry{}, false
}

func (a *view) buildSettingsNav(winSize ui.Reader[ui.Size]) {
	c := ui.Current()
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	type navKey struct {
		metrics settingsNavMetrics
		extSig  uint64
	}
	ui.DynamicOn(func() navKey {
		_ = a.app.PluginsSignals().WatchCatalog()
		extSig := uint64(0)
		for _, e := range a.externalSettingsNavEntries("") {
			extSig = kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(extSig, e.GroupID), e.SectionID), e.PluginID)
		}
		return navKey{
			metrics: computeSettingsNavMetrics(winSize.Get().Width),
			extSig:  extSig,
		}
	}, func(nk navKey) {
		dynByGroup := a.externalSettingsNavByGroup("")
		navWidth, padX, padTop := float32(240), theme.Space16, theme.Space4
		if nk.metrics.compact {
			navWidth, padX, padTop = 56, theme.Space8, theme.Space12
		} else if nk.metrics.tight {
			navWidth, padX = 168, theme.Space10
		}
		renderNavItem := func(id statenav.SettingsSectionID, label func() string, icon *ui.SVG) {
			isSel := func() bool {
				return a.app.Settings.WatchSection() == id
			}
			hovered := ui.NewSignal(false)
			iconColor := func() s.Color {
				cur := r.Get()
				if isSel() {
					return cur.Accent
				}
				return cur.IconMuted
			}
			spec := primitive.ClickableBoxSpec{
				Key:              "snav-" + string(id),
				Label:            label,
				Tone:             primitive.ToneBare,
				Radius:           primitive.RadiusBtn,
				FillWidth:        true,
				Height:           theme.HeightForm,
				PressScale:       theme.PressScaleDown,
				Active:           isSel,
				DisableFocusRing: true,
				ExtraStyle: []s.Attr{
					s.Overflow(s.Clip),
					s.Dynamic(func() s.Attr {
						cur := r.Get()
						if isSel() {
							return s.Of(
								s.Background(cur.SettingsNavActive),
								theme.PillShadowAttr(cur.DarkMix),
							)
						}
						return s.Of(
							s.Background(s.RGBA(0, 0, 0, 0)),
							s.Hover(s.Background(cur.SettingsNavHover)),
						)
					}),
					// 因为左侧设置导航的选中态需要与右侧页面内容同帧切齐，避免 MyGo Colors 样式过渡在切页后滞后或双亮残影，
					// 这里通过 ClickableBox 受控按压单轨叠加 ButtonTransitionSpec 与 Lucide Animated 悬停部件微动效。
					theme.MotionAttr(motion.ButtonTransitionSpec()),
				},
				OnHover: func(in bool) { hovered.Set(in) },
				OnClick: func() {
					if !a.app.Settings.SettingsOpen {
						return
					}
					if a.app.Settings.SettingsSection != id {
						a.switchSettingsSection(id)
					} else if id == statenav.SecPlugins && a.pluginsState().InDetail() {
						a.closePluginDetail()
					}
				},
				Children: func(_ primitive.InteractiveState) {
					if nk.metrics.compact {
						ui.Box().Style(s.TextColor(iconColor), s.NoShrink(true)).Children(func() {
							action.AnimatedIcon("snav-ic-"+string(id), icon, 16, s.Color{}, hovered)
						})
						return
					}
					ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Box().Style(s.TextColor(iconColor), s.NoShrink(true)).Children(func() {
							action.AnimatedIcon("snav-ic-"+string(id), icon, 16, s.Color{}, hovered)
						})
						ui.Text(label).Style(
							s.FontSize(a.app.Prefs.FontSizeValue),
							s.TextColor(func() s.Color {
								cur := r.Get()
								if isSel() {
									return cur.Ink
								}
								return cur.InkMuted
							}),
							s.FontWeight(theme.WeightRegular), s.When(isSel, s.FontWeight(theme.WeightMedium)),
							s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
						)
					})
				},
			}
			if nk.metrics.compact {
				spec.Align = s.Center
				spec.Justify = s.Center
			} else {
				spec.Padding = s.Padding(0, theme.Space10)
			}
			if nk.metrics.compact || nk.metrics.tight {
				spec.Tooltip = label
			}
			btn := primitive.ClickableBox(spec)
			if ui.Untrack(isSel) && a.app.Settings.SettingsOpen {
				btn.AutoFocus()
			}
		}
		ui.Column().Key("settings-nav").Style(
			s.Width(navWidth), s.NoShrink(true), s.Height(s.Fill),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Background(cur.SettingsNav)
			}),
		).Children(func() {
			layout.NativeScroll("settings-nav-scroll", nil, layout.NativeScrollOptions{
				TopInset: 4, BottomInset: func() float32 { return 4 },
			}, func() {
				ui.Column().Style(s.Padding(padTop, padX, theme.Space16, padX), s.Gap(theme.Space8)).Children(func() {
					for _, group := range SettingsNavGroups {
						groupTitle := group.Title
						ui.Column().Key("sgrp-" + group.ID).Style(s.Gap(1)).Children(func() {
							if !nk.metrics.compact {
								ui.Text(func() string { return groupTitle(locales.In(c.Locale())) }).Style(
									s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium),
									s.LetterSpacing(0.35), s.LineHeight(1.4),
									s.TextColor(inkFaint), s.Padding(theme.Space12, theme.Space10, theme.Space6, theme.Space10),
								)
							}
							for _, item := range group.Items {
								itemLabel := item.Label
								renderNavItem(item.ID, func() string { return itemLabel(locales.In(c.Locale())) }, item.Icon)
							}
							for _, rawEntry := range dynByGroup[group.ID] {
								entry := rawEntry
								pluginID := entry.PluginID
								fallbackTitle := entry.Title
								renderNavItem(statenav.SettingsSectionID(entry.SectionID), func() string {
									if cur, found := a.findExternalSettingsNavEntry(c.Locale(), pluginID); found && cur.Title != "" {
										return cur.Title
									}
									return fallbackTitle
								}, entry.Icon)
							}
						})
					}
				})
			})
		})
	})
}

// hasSettingsChildOverlay 返回当前是否有叠加在设置弹窗之上的子弹窗或浮层，避免外侧点击/Escape 误关设置。
func (a *view) hasSettingsChildOverlay() bool {
	return a.hasSettingsChildOverlayMode(false)
}

func (a *view) hasSettingsChildOverlayMode(blockingOnly bool) bool {
	if a == nil || a.app == nil {
		return false
	}
	win := a.app.MainWindow()
	cf := &win.Confirms
	sec := a.app.Settings.WatchSection()
	if _ = win.WatchAnyPanePopoverOpen(); win.HasAnyPaneModelMenuOpen() {
		return true
	}
	switch sec {
	case statenav.SecGeneral:
		if a.host.alwaysAllowOpen() {
			return true
		}
	case statenav.SecModels:
		if a.host.providersHost().WatchHasOverlay() {
			return true
		}
	case statenav.SecCommands:
		if a.commandsState().HasChildOverlay() {
			return true
		}
	case statenav.SecPersonalization:
		if a.personalizationState().HasChildOverlay() {
			return true
		}
	case statenav.SecMotion:
		if a.motionState().HasInternalOverlay() {
			return true
		}
	case statenav.SecScripts:
		if a.scriptsState().WatchHasChildOverlay() {
			return true
		}
	default:
		if a.hasExtSettingsChildOverlayFor(sec, blockingOnly) {
			return true
		}
	}
	if a.host.HasPluginModalOpen != nil {
		_ = a.app.PluginsSignals().WatchUIMount()
		if a.host.HasPluginModalOpen() {
			return true
		}
	}
	return win.WatchSessionDialog() ||
		a.app.WatchProjectDialog() ||
		a.host.storageHost().WatchHasChildOverlay() ||
		cf.WatchStorageConfirmOpen() ||
		cf.WatchTerminalClose() != nil ||
		cf.WatchTerminalRename() != nil ||
		cf.WatchFilesConfirmOpen() ||
		cf.WatchModelSwitch() != nil ||
		cf.WatchBypass() != nil ||
		cf.WatchRevert() != nil ||
		a.app.RetryConfirmationInWindow(cf.WatchRetry(), "") ||
		win.Lightbox.WatchOpen() ||
		a.host.appearanceHost().WatchHasChildOverlay()
}

func archivedSessionsSignature(sessions []session.Summary, projects []project.Project, query, projectFilter string) uint64 {
	h := uint64(14695981039346656037)
	h = kit.FnvMixUint64(kit.FnvMixUint64(kit.FnvMixString(kit.FnvMixString(h, query), projectFilter), uint64(len(sessions))), uint64(len(projects)))
	for i := range projects {
		h = kit.FnvMixString(kit.FnvMixString(h, projects[i].ID), projects[i].Name)
	}
	for i := range sessions {
		sess := &sessions[i]
		if !sess.Archived {
			continue
		}
		h = kit.FnvMixString(h, sess.ID)
		h = kit.FnvMixString(h, sess.Title)
		h = kit.FnvMixString(h, sess.ProjectID)
		h = kit.FnvMixBool(h, sess.Pinned)
		h = kit.FnvMixUint64(h, uint64(sess.MessageCount))
		h = kit.FnvMixUint64(h, uint64(sess.UpdatedAt))
	}
	return h
}

func (a *view) archivedGroupKeyFor(sess session.Summary) string {
	if sess.ProjectID != "" {
		if pr, _ := a.app.FindProject(sess.ProjectID); pr != nil {
			return pr.ID
		}
	}
	return archivedLooseGroupKey
}

func (a *view) archivedSessionsCached(query, projectFilter string) (int, []session.Summary) {
	st := a.storageState()
	sig := archivedSessionsSignature(a.app.Sessions, a.app.Projects, query, projectFilter)
	if st.ArchivedCacheValid && st.ArchivedCacheSig == sig && st.ArchivedCacheCount == len(a.app.Sessions) {
		return st.ArchivedAllCount, st.ArchivedFiltered
	}
	allArchived := make([]session.Summary, 0)
	for _, sess := range a.app.Sessions {
		if sess.Archived {
			allArchived = append(allArchived, sess)
		}
	}
	sort.SliceStable(allArchived, func(i, j int) bool { return allArchived[i].UpdatedAt > allArchived[j].UpdatedAt })
	matched := make([]session.Summary, 0, len(allArchived))
	for _, sess := range allArchived {
		if projectFilter != "" && a.archivedGroupKeyFor(sess) != projectFilter {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(sess.Title), query) {
			continue
		}
		matched = append(matched, sess)
	}
	st.ArchivedCacheValid = true
	st.ArchivedCacheSig = sig
	st.ArchivedCacheCount = len(a.app.Sessions)
	st.ArchivedAllCount, st.ArchivedFiltered = len(allArchived), matched
	return st.ArchivedAllCount, st.ArchivedFiltered
}

func (a *view) buildArchivedGroups(items []session.Summary) []archivedProjectGroup {
	byKey := map[string][]session.Summary{}
	for _, sess := range items {
		k := a.archivedGroupKeyFor(sess)
		byKey[k] = append(byKey[k], sess)
	}
	var groups []archivedProjectGroup
	for _, pr := range a.app.Projects {
		if list := byKey[pr.ID]; len(list) > 0 {
			groups = append(groups, archivedProjectGroup{key: pr.ID, label: pr.Name, sessions: list})
			delete(byKey, pr.ID)
		}
	}
	if list := byKey[archivedLooseGroupKey]; len(list) > 0 {
		groups = append(groups, archivedProjectGroup{key: archivedLooseGroupKey, sessions: list})
	}
	return groups
}
