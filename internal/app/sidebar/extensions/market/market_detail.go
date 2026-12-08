// market_detail.go 实现 Electron 1:1 风格的插件/技能合集/连接器详情页（居中 760px）：
// 头部 56px 彩底标记、运行时/协议/权限与 observe: all 醒目徽标、安装/更新/卸载/配置入口、
// Steward 独占代管确认开关、「试试这样问」快捷提示词以及支持本地安全相对图片的 README 正文。
package market

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DetailCallbacks 定义详情页交互回调与已安装插件运行态元信息注入。
type DetailCallbacks struct {
	OnBack                 func()
	OnInstall              func(entry coremarket.Entry)
	OnUninstall            func(entry coremarket.Entry)
	OnUninstallLocal       func()
	OnGoToInstalled        func(tab stateext.HubTab)
	OnTryPrompt            func(prompt string)
	OnOpenURL              func(rawURL string)
	PluginDir              string
	ActiveOrigin           coremarket.PluginOrigin
	ActiveOriginFunc       func() coremarket.PluginOrigin
	Runtime                string
	ObserveScope           string
	ManageScope            string
	ExtraPermissions       []string
	StewardActivePluginID  string
	StewardActiveFunc      func() string
	StewardDisplayName     string
	StewardDisplayNameFunc func() string
	ReadmeFunc             func() (body string, loading bool, errText string)
	HasSettings            bool
	OnClaimSteward         func(pluginID string) error
	OnStopSteward          func()
	OnOpenPluginSettings   func(pluginID string)
	BuildInlineSettings    func(p theme.Palette) bool
}

func (cb DetailCallbacks) activeOrigin() coremarket.PluginOrigin {
	if cb.ActiveOriginFunc != nil {
		return cb.ActiveOriginFunc()
	}
	return cb.ActiveOrigin
}

// BuildDetailView 渲染单个市场条目的居中 760px 详情视图。
func BuildDetailView(
	p theme.Palette, st *stateext.HubState,
	entry coremarket.Entry, readme string, loadingReadme bool, readmeErr string,
	otherLabel string, cb DetailCallbacks,
) {
	if st == nil {
		return
	}
	sig, _ := AcquireHubSignals(st)
	snap := st.Market.Catalog
	installedItem, installed := snap.IsInstalled(entry.ID)
	activeOrigin := cb.activeOrigin()
	pluginDir := strings.TrimSpace(cb.PluginDir)
	if pluginDir == "" {
		pluginDir = strings.TrimSpace(installedItem.Dir)
	}
	effectivelyInstalled := installed || pluginDir != "" || activeOrigin != ""

	ui.Column().Key("market-detail-center").Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
		ui.Column().Key("market-detail-body").Style(style.Width(style.Fill), style.MaxWidth(760), style.Padding(theme.Space20, 0, theme.Space32, 0), style.Gap(theme.Space20)).Children(func() {
			ui.Row().Key("market-detail-head").Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(theme.Space16)).Children(func() {
				logo := st.Market.IconForEntryOrID(entry.ID, pluginDir, entry.IconURL)
				BuildEntryIcon(p, entry.Name, logo, 56, p.RCard, false)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(theme.Space6)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space8)).Children(func() {
						ui.Text(entry.Name).Style(style.FontSize(marketFontHeading), style.FontWeight(style.Weight(theme.WeightSemibold)), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						ui.Dynamic(func() {
							_ = sig.Rev.Get()
							curSnap := st.Market.Catalog
							curItem, curInstalled := curSnap.IsInstalled(entry.ID)
							curOrigin := cb.activeOrigin()
							curDir := strings.TrimSpace(cb.PluginDir)
							if curDir == "" {
								curDir = strings.TrimSpace(curItem.Dir)
							}
							marketActive := curOrigin == "" || curOrigin == coremarket.OriginMarket
							outdated := curInstalled && marketActive && curSnap.IsOutdated(entry)
							buildDetailActionRow(p, entry, curInstalled, curInstalled || curDir != "" || curOrigin != "", outdated, st.Market.BusyEntryID == entry.ID, curOrigin, cb)
						})
					})
					if desc := strings.TrimSpace(entry.Description); desc != "" {
						ui.Text(desc).Style(style.FontSize(marketFontLabel), style.LineHeight(1.5), style.TextColor(p.InkMuted))
					}
					buildDetailMetaBadges(p, entry, installedItem, installed, otherLabel, cb)
				})
			})

			buildDetailPermissionsSection(p, entry, cb)
			if effectivelyInstalled && entry.CanDirectInstall() {
				buildDetailInstalledBar(p, st, sig, entry, activeOrigin, cb)
			}
			if entry.Kind == coremarket.KindPlugin && detailHasManageSessions(entry, cb.ManageScope) {
				buildDetailStewardSection(p, st, sig, entry, effectivelyInstalled, cb)
			}
			if effectivelyInstalled && len(entry.Prompts) > 0 && cb.OnTryPrompt != nil {
				buildDetailPromptsSection(p, entry, cb.OnTryPrompt)
			}
			buildDetailReadmeSection(p, sig, entry, pluginDir, readme, loadingReadme, readmeErr, cb.ReadmeFunc, cb.OnOpenURL)
		})
	})
}

func buildDetailActionRow(
	p theme.Palette, entry coremarket.Entry,
	installed, effectivelyInstalled, outdated, busy bool, activeOrigin coremarket.PluginOrigin, cb DetailCallbacks,
) {
	ui.Row().Style(style.Align(style.Center), style.Gap(theme.Space6), style.NoShrink(true)).Children(func() {
		nonMarketActive := activeOrigin != "" && activeOrigin != coremarket.OriginMarket
		if !installed || nonMarketActive {
			if effectivelyInstalled {
				if cb.OnUninstallLocal != nil && (!nonMarketActive || activeOrigin == coremarket.OriginLocal) {
					action.Button(p, action.ButtonSpec{
						Key: "market-detail-uninstall-local", Label: "卸载本地版", Icon: icons.Trash2,
						Tone: action.ToneDangerOutline, Size: action.SizeXL, Disabled: busy,
						OnClick: cb.OnUninstallLocal,
					})
				}
				return
			}
			if entry.CanDirectInstall() {
				lbl := "安装"
				if busy {
					lbl = "安装中…"
				}
				action.Button(p, action.ButtonSpec{
					Key: "market-detail-install", Label: lbl, Icon: icons.Download,
					Tone: action.TonePrimary, Size: action.SizeXL, Disabled: busy,
					OnClick: func() {
						if cb.OnInstall != nil {
							cb.OnInstall(entry)
						}
					},
				})
			}
			return
		}
		if outdated && entry.CanDirectInstall() {
			lbl := "更新到 v" + entry.Version
			if busy {
				lbl = "更新中…"
			}
			action.Button(p, action.ButtonSpec{
				Key: "market-detail-update", Label: lbl, Tone: action.ToneAccent, Size: action.SizeXL, Disabled: busy,
				OnClick: func() {
					if cb.OnInstall != nil {
						cb.OnInstall(entry)
					}
				},
			})
		}
		action.Button(p, action.ButtonSpec{
			Key: "market-detail-uninstall", Label: "卸载", Icon: icons.Trash2,
			Tone: action.ToneDangerOutline, Size: action.SizeXL, Disabled: busy,
			OnClick: func() {
				if cb.OnUninstall != nil {
					cb.OnUninstall(entry)
				}
			},
		})
	})
}

func buildDetailMetaBadges(
	p theme.Palette, entry coremarket.Entry,
	installedItem coremarket.InstalledItem, installed bool, otherLabel string,
	cb DetailCallbacks,
) {
	rt := strings.TrimSpace(entry.Runtime)
	if rt == "" {
		rt = strings.TrimSpace(cb.Runtime)
	}
	protoVer := entry.ProtocolVersion
	if protoVer <= 0 && entry.Kind == coremarket.KindPlugin && rt != "" {
		protoVer = coremarket.ProtocolVersionV2
	}
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(theme.Space6), style.Padding(theme.Space2, 0, 0, 0)).Children(func() {
		if entry.Author != "" {
			display.Badge(p, display.BadgeSpec{Text: entry.Author, Tone: display.BadgeNeutral})
		}
		ver := entry.Version
		if installed && installedItem.Version != "" {
			ver = installedItem.Version
		}
		if ver != "" {
			display.Badge(p, display.BadgeSpec{Text: "v" + ver, Tone: display.BadgeNeutral, Outlined: true})
		}
		if rtLbl := RuntimeDisplayLabel(rt); rtLbl != "" {
			display.Badge(p, display.BadgeSpec{Key: "market-detail-runtime", Text: rtLbl, Tone: display.BadgeInfo})
		}
		if protoVer > 0 {
			display.Badge(p, display.BadgeSpec{Key: "market-detail-protocol", Text: fmt.Sprintf("Protocol v%d", protoVer), Tone: display.BadgeNeutral, Outlined: true})
		}
		if cat := strings.TrimSpace(entry.Category); cat != "" && cat != coremarket.UnfiledCategory {
			display.Badge(p, display.BadgeSpec{Text: cat, Tone: display.BadgeInfo})
		} else if entry.Category == coremarket.UnfiledCategory && otherLabel != "" {
			display.Badge(p, display.BadgeSpec{Text: otherLabel, Tone: display.BadgeNeutral})
		}
		if entry.License != "" {
			display.Badge(p, display.BadgeSpec{Text: entry.License, Tone: display.BadgeNeutral, Outlined: true})
		}
		if hp := strings.TrimSpace(entry.Homepage); hp != "" && cb.OnOpenURL != nil {
			action.Button(p, action.ButtonSpec{
				Key: "market-detail-homepage", Label: "主页", Icon: icons.ArrowUpRight,
				Tone: action.ToneGhost, Size: action.SizeSM,
				OnClick: func() { cb.OnOpenURL(hp) },
			})
		}
	})
}

func buildDetailPermissionsSection(p theme.Palette, entry coremarket.Entry, cb DetailCallbacks) {
	observeAll := detailHasObserveAll(entry, cb.ObserveScope)
	seen := map[string]struct{}{}
	perms := make([]string, 0, len(entry.Permissions)+len(cb.ExtraPermissions))
	for _, raw := range append(append([]string(nil), entry.Permissions...), cb.ExtraPermissions...) {
		if perm := strings.TrimSpace(raw); perm != "" {
			if _, dup := seen[perm]; !dup {
				seen[perm] = struct{}{}
				perms = append(perms, perm)
			}
		}
	}
	if !observeAll && len(perms) == 0 {
		return
	}
	ui.Column().Key("market-detail-perms").Style(style.Width(style.Fill), style.Padding(theme.Space10, theme.Space12), style.Gap(theme.Space6), style.Radius(p.RBtn), style.Background(p.Card), style.BorderWidth(1), style.BorderColor(p.LineSoft)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(theme.Space6)).Children(func() {
			ui.Text("权限声明").Style(style.FontSize(marketFontDetail), style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(p.Ink))
			if observeAll {
				display.Badge(p, display.BadgeSpec{Key: "market-detail-observe-all", Text: "可观察全部会话（observe: all）", Tone: display.BadgeWarning, Dot: true})
			}
			shown, extra := perms, 0
			if len(shown) > 8 {
				extra, shown = len(shown)-8, shown[:8]
			}
			for i, perm := range shown {
				display.Badge(p, display.BadgeSpec{Key: fmt.Sprintf("market-detail-perm-%d", i), Text: perm, Tone: display.BadgeNeutral, Outlined: true, FontSize: theme.FontMicro})
			}
			if extra > 0 {
				display.Badge(p, display.BadgeSpec{Text: fmt.Sprintf("+%d", extra), Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
			}
		})
		if observeAll {
			ui.Text("注意：该插件声明了 observe: all，启用后可订阅并读取所有会话事件与内容。").Style(style.FontSize(theme.FontCaption), style.TextColor(p.Warning))
		}
	})
}

func buildDetailInstalledBar(p theme.Palette, st *stateext.HubState, sig *HubSignals, entry coremarket.Entry, activeOrigin coremarket.PluginOrigin, cb DetailCallbacks) {
	targetTab, targetLabel := stateext.TabSkills, "前往 技能 › 已安装 管理"
	switch entry.Kind {
	case coremarket.KindConnector:
		targetTab, targetLabel = stateext.TabConnectors, "前往 连接器 › 已安装 配置密钥与工具"
	case coremarket.KindPlugin:
		targetTab, targetLabel = stateext.TabPlugins, "前往 插件 › 已安装 管理"
	}
	expandedFn := func() bool {
		_ = sig.Rev.Get()
		return cb.HasSettings && cb.BuildInlineSettings != nil && st.InlineSettingsOpen[entry.ID]
	}
	statusColor := p.Ok
	if activeOrigin != "" && activeOrigin != coremarket.OriginMarket {
		statusColor = p.Accent
	}

	ui.Column().Key("market-detail-manage-bar").Style(style.Width(style.Fill), style.Radius(p.RBtn), style.Background(p.Card), style.BorderWidth(1), style.BorderColor(p.LineSoft)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(theme.Space10, theme.Space12), style.Align(style.Center), style.Gap(theme.Space8)).Children(func() {
			ui.Icon(icons.CheckCircle).Style(style.Width(14), style.Height(14), style.TextColor(statusColor), style.NoShrink(true))
			ui.Text(DetailInstalledBannerText(activeOrigin)).Style(style.FontSize(marketFontLabel), style.FontWeight(style.Weight(theme.WeightMedium)), style.TextColor(p.Ink))
			ui.Spacer()
			if cb.HasSettings && cb.BuildInlineSettings != nil {
				ui.Dynamic(func() {
					lbl := "展开配置"
					if expandedFn() {
						lbl = "收起配置"
					}
					action.Button(p, action.ButtonSpec{
						Key: "market-detail-inline-settings", Label: lbl, Icon: icons.Sliders, Tone: action.ToneOutline, Size: action.SizeSM,
						OnClick: func() { st.ToggleInlineSettings(entry.ID); sig.SyncFromState() },
					})
				})
			}
			if cb.HasSettings && cb.OnOpenPluginSettings != nil {
				action.Button(p, action.ButtonSpec{
					Key: "market-detail-open-settings", Label: "配置插件", Icon: icons.Settings, Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() { cb.OnOpenPluginSettings(entry.ID) },
				})
			}
			if cb.OnGoToInstalled != nil {
				action.Button(p, action.ButtonSpec{
					Key: "market-detail-goto-installed", Label: targetLabel, Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() { cb.OnGoToInstalled(targetTab) },
				})
			}
		})
		ui.Show(expandedFn, func() {
			ui.Column().Key("market-detail-settings-body").Style(style.Width(style.Fill), style.Padding(theme.Space12, theme.Space16), style.Gap(theme.Space8), style.BorderColor(p.LineSoft), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				cb.BuildInlineSettings(p)
			})
		})
	})
}
