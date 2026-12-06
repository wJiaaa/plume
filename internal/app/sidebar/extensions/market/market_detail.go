// market_detail.go 实现 Electron 1:1 风格的插件/技能合集/连接器详情页（居中 760px）：
// 头部 56px 彩底标记、运行时/协议/权限与 observe: all 醒目徽标、安装/更新/卸载/配置入口、
// Steward 独占代管确认开关、「试试这样问」快捷提示词以及支持本地安全相对图片的 README 正文。
package market

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DetailCallbacks 定义详情页交互回调与已安装插件运行态元信息注入。
type DetailCallbacks struct {
	OnBack                func()
	OnInstall             func(entry coremarket.Entry)
	OnUninstall           func(entry coremarket.Entry)
	OnUninstallLocal      func()
	OnGoToInstalled       func(tab stateext.HubTab)
	OnTryPrompt           func(prompt string)
	OnOpenURL             func(rawURL string)
	PluginDir             string
	Runtime               string
	ObserveScope          string
	ManageScope           string
	ExtraPermissions      []string
	StewardActivePluginID string
	StewardDisplayName    string
	HasSettings           bool
	OnClaimSteward        func(pluginID string) error
	OnStopSteward         func()
	OnOpenPluginSettings  func(pluginID string)
	BuildInlineSettings   func(c *ui.Context, p theme.Palette) bool
}

// SafeReadmeImageLoader 构造受控的本地插件 README 相对路径图片加载器：
// 严格经 coremarket.ResolveSafeReadmeImage 校验路径边界、禁止软链、限制格式与 5MiB 上限后解码为原生图像。
func SafeReadmeImageLoader(pluginDir string) func(rawURL string) (ui.ImageSource, error) {
	dir := strings.TrimSpace(pluginDir)
	if dir == "" {
		return nil
	}
	return func(rawURL string) (ui.ImageSource, error) {
		rel := strings.TrimSpace(rawURL)
		if rel == "" || strings.Contains(rel, "://") || strings.HasPrefix(rel, "data:") {
			return nil, os.ErrNotExist
		}
		if idx := strings.IndexAny(rel, "?#"); idx >= 0 {
			rel = rel[:idx]
		}
		raw, mimeType, err := coremarket.ResolveSafeReadmeImage(dir, rel)
		if err != nil {
			return nil, err
		}
		if mimeType == "image/svg+xml" {
			return ui.ParseSVG(raw)
		}
		return ui.DecodeBitmap(raw)
	}
}

// BuildDetailView 渲染单个市场条目的居中 760px 详情视图。
func BuildDetailView(
	c *ui.Context, p theme.Palette, st *stateext.HubState,
	entry coremarket.Entry, readme string, loadingReadme bool, readmeErr string,
	otherLabel string, cb DetailCallbacks,
) {
	snap := st.Market.Catalog
	installedItem, installed := snap.IsInstalled(entry.ID)
	outdated := snap.IsOutdated(entry)
	busy := st.Market.BusyEntryID == entry.ID
	pluginDir := strings.TrimSpace(cb.PluginDir)
	if pluginDir == "" {
		pluginDir = strings.TrimSpace(installedItem.Dir)
	}
	effectivelyInstalled := installed || pluginDir != ""

	ui.Column(c.Key("market-detail-center")).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Column(c.Key("market-detail-body")).FillWidth().MaxWidth(760).
			Padding(theme.Space20, 0, theme.Space32, 0).Gap(theme.Space20).Children(func() {
			ui.Row(c.Key("market-detail-head")).FillWidth().AlignItems(ui.Start).Gap(theme.Space16).Children(func() {
				logo := st.Market.IconForEntryOrID(entry.ID, pluginDir, entry.IconURL)
				BuildEntryIcon(c, p, entry.Name, logo, 56, p.RCard, false)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						ui.Text(c, entry.Name).FontSize(marketFontHeading).FontWeight(theme.WeightSemibold).
							TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
						buildDetailActionRow(c, p, entry, installed, effectivelyInstalled, outdated, busy, cb)
					})
					if desc := strings.TrimSpace(entry.Description); desc != "" {
						ui.Text(c, desc).FontSize(marketFontLabel).LineHeight(1.5).TextColor(p.InkMuted)
					}
					buildDetailMetaBadges(c, p, entry, installedItem, installed, otherLabel, cb)
				})
			})

			buildDetailPermissionsSection(c, p, entry, cb)
			if effectivelyInstalled && entry.CanDirectInstall() {
				buildDetailInstalledBar(c, p, st, entry, cb)
			}
			if entry.Kind == coremarket.KindPlugin && detailHasManageSessions(entry, cb.ManageScope) {
				buildDetailStewardSection(c, p, st, entry, effectivelyInstalled, cb)
			}
			if installed && len(entry.Prompts) > 0 && cb.OnTryPrompt != nil {
				buildDetailPromptsSection(c, p, entry, cb.OnTryPrompt)
			}
			buildDetailReadmeSection(c, p, entry, pluginDir, readme, loadingReadme, readmeErr, cb.OnOpenURL)
		})
	})
}

func buildDetailPromptsSection(c *ui.Context, p theme.Palette, entry coremarket.Entry, onTry func(string)) {
	ui.Column(c.Key("market-detail-prompts")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Text(c, "试试这样问").FontSize(marketFontDetail).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
		for i, pr := range entry.Prompts {
			promptText := strings.TrimSpace(pr)
			if promptText == "" {
				continue
			}
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("market-detail-prompt-%s-%d", entry.ID, i))).
				FillWidth().Padding(theme.Space10, theme.Space12+2).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(promptText)
			bg := p.Card
			if btn.Hovered() {
				bg = p.CardHover
			}
			p.Hover(btn.Background(bg).Border(1, p.LineSoft))
			btn.OnClick(func() { onTry(promptText) })
			btn.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, icons.Sparkles).Size(14, 14).TextColor(p.Accent).Shrink(0)
					ui.Text(c, promptText).FontSize(marketFontLabel).TextColor(p.Ink).Grow(1).MinWidth(0)
				})
			})
		}
	})
}

func buildDetailReadmeSection(
	c *ui.Context, p theme.Palette, entry coremarket.Entry, pluginDir string,
	readme string, loadingReadme bool, readmeErr string, onOpenURL func(string),
) {
	ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
	readmeCol := ui.Column(c.Key("market-detail-readme-" + entry.ID)).FillWidth().Gap(theme.Space8)
	mdHolder := ui.Local(readmeCol, "market-md-opts", func() struct {
		opts      markdown.Options
		onOpen    func(string)
		pluginDir string
	} {
		return struct {
			opts      markdown.Options
			onOpen    func(string)
			pluginDir string
		}{}
	})
	mdHolder.onOpen = onOpenURL
	mdHolder.opts.ImageScope = entry.ID + "@" + entry.Version + "@" + pluginDir
	if mdHolder.pluginDir != pluginDir || (pluginDir != "" && mdHolder.opts.LoadImage == nil) {
		mdHolder.pluginDir = pluginDir
		mdHolder.opts.LoadImage = SafeReadmeImageLoader(pluginDir)
	}
	if mdHolder.opts.OnLink == nil {
		mdHolder.opts.OnLink = func(raw string) {
			if mdHolder.onOpen != nil {
				mdHolder.onOpen(raw)
			}
		}
	}
	readmeCol.Children(func() {
		if loadingReadme && strings.TrimSpace(readme) == "" {
			ui.Text(c, "正在加载详细介绍…").FontSize(marketFontDetail).TextColor(p.InkFaint)
			return
		}
		if strings.TrimSpace(readmeErr) != "" && strings.TrimSpace(readme) == "" {
			ui.Text(c, "读取 README 失败："+readmeErr).FontSize(marketFontDetail).TextColor(p.InkFaint)
			return
		}
		body := strings.TrimSpace(readme)
		if body == "" {
			body = strings.TrimSpace(entry.Description)
		}
		if body == "" {
			ui.Text(c, "该条目未提供更多介绍。").FontSize(marketFontDetail).TextColor(p.InkFaint)
			return
		}
		markdown.View(c, body, &mdHolder.opts)
	})
}

func buildDetailActionRow(
	c *ui.Context, p theme.Palette, entry coremarket.Entry,
	installed, effectivelyInstalled, outdated, busy bool, cb DetailCallbacks,
) {
	ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
		if !installed {
			if effectivelyInstalled {
				if cb.OnUninstallLocal != nil {
					action.Button(c, p, action.ButtonSpec{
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
				action.Button(c, p, action.ButtonSpec{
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
			action.Button(c, p, action.ButtonSpec{
				Key: "market-detail-update", Label: lbl, Tone: action.ToneAccent, Size: action.SizeXL, Disabled: busy,
				OnClick: func() {
					if cb.OnInstall != nil {
						cb.OnInstall(entry)
					}
				},
			})
		}
		action.Button(c, p, action.ButtonSpec{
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
	c *ui.Context, p theme.Palette, entry coremarket.Entry,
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
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space6).Padding(theme.Space2, 0, 0, 0).Children(func() {
		if entry.Author != "" {
			display.Badge(c, p, display.BadgeSpec{Text: entry.Author, Tone: display.BadgeNeutral})
		}
		ver := entry.Version
		if installed && installedItem.Version != "" {
			ver = installedItem.Version
		}
		if ver != "" {
			display.Badge(c, p, display.BadgeSpec{Text: "v" + ver, Tone: display.BadgeNeutral, Outlined: true})
		}
		if rtLbl := RuntimeDisplayLabel(rt); rtLbl != "" {
			display.Badge(c, p, display.BadgeSpec{Key: "market-detail-runtime", Text: rtLbl, Tone: display.BadgeInfo})
		}
		if protoVer > 0 {
			display.Badge(c, p, display.BadgeSpec{Key: "market-detail-protocol", Text: fmt.Sprintf("Protocol v%d", protoVer), Tone: display.BadgeNeutral, Outlined: true})
		}
		if cat := strings.TrimSpace(entry.Category); cat != "" && cat != coremarket.UnfiledCategory {
			display.Badge(c, p, display.BadgeSpec{Text: cat, Tone: display.BadgeInfo})
		} else if entry.Category == coremarket.UnfiledCategory && otherLabel != "" {
			display.Badge(c, p, display.BadgeSpec{Text: otherLabel, Tone: display.BadgeNeutral})
		}
		if entry.License != "" {
			display.Badge(c, p, display.BadgeSpec{Text: entry.License, Tone: display.BadgeNeutral, Outlined: true})
		}
		if hp := strings.TrimSpace(entry.Homepage); hp != "" && cb.OnOpenURL != nil {
			action.Button(c, p, action.ButtonSpec{
				Key: "market-detail-homepage", Label: "主页", Icon: icons.ArrowUpRight,
				Tone: action.ToneGhost, Size: action.SizeSM,
				OnClick: func() { cb.OnOpenURL(hp) },
			})
		}
	})
}

func buildDetailPermissionsSection(c *ui.Context, p theme.Palette, entry coremarket.Entry, cb DetailCallbacks) {
	observeAll := detailHasObserveAll(entry, cb.ObserveScope)
	seen := map[string]struct{}{}
	perms := make([]string, 0, len(entry.Permissions)+len(cb.ExtraPermissions))
	for _, raw := range append(append([]string(nil), entry.Permissions...), cb.ExtraPermissions...) {
		if s := strings.TrimSpace(raw); s != "" {
			if _, dup := seen[s]; !dup {
				seen[s] = struct{}{}
				perms = append(perms, s)
			}
		}
	}
	if !observeAll && len(perms) == 0 {
		return
	}
	ui.Column(c.Key("market-detail-perms")).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space6).
		Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, "权限声明").FontSize(marketFontDetail).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if observeAll {
				display.Badge(c, p, display.BadgeSpec{Key: "market-detail-observe-all", Text: "可观察全部会话（observe: all）", Tone: display.BadgeWarning, Dot: true})
			}
			shown, extra := perms, 0
			if len(shown) > 8 {
				extra, shown = len(shown)-8, shown[:8]
			}
			for i, perm := range shown {
				display.Badge(c, p, display.BadgeSpec{Key: fmt.Sprintf("market-detail-perm-%d", i), Text: perm, Tone: display.BadgeNeutral, Outlined: true, FontSize: theme.FontMicro})
			}
			if extra > 0 {
				display.Badge(c, p, display.BadgeSpec{Text: fmt.Sprintf("+%d", extra), Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
			}
		})
		if observeAll {
			ui.Text(c, "注意：该插件声明了 observe: all，启用后可订阅并读取所有会话事件与内容。").FontSize(theme.FontCaption).TextColor(p.Warning)
		}
	})
}

func buildDetailInstalledBar(c *ui.Context, p theme.Palette, st *stateext.HubState, entry coremarket.Entry, cb DetailCallbacks) {
	targetTab, targetLabel := stateext.TabSkills, "前往 技能 › 已安装 管理"
	switch entry.Kind {
	case coremarket.KindConnector:
		targetTab, targetLabel = stateext.TabConnectors, "前往 连接器 › 已安装 配置密钥与工具"
	case coremarket.KindPlugin:
		targetTab, targetLabel = stateext.TabPlugins, "前往 插件 › 已安装 管理"
	}
	expanded := cb.HasSettings && cb.BuildInlineSettings != nil && st.InlineSettingsOpen[entry.ID]
	ui.Column(c.Key("market-detail-manage-bar")).FillWidth().Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().Padding(theme.Space10, theme.Space12).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.CheckCircle).Size(14, 14).TextColor(p.Ok).Shrink(0)
			ui.Text(c, "已安装到本地").FontSize(marketFontLabel).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ui.Spacer(c)
			if cb.HasSettings && cb.BuildInlineSettings != nil {
				lbl := "展开配置"
				if expanded {
					lbl = "收起配置"
				}
				action.Button(c, p, action.ButtonSpec{
					Key: "market-detail-inline-settings", Label: lbl, Icon: icons.Sliders, Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() { st.ToggleInlineSettings(entry.ID) },
				})
			}
			if cb.HasSettings && cb.OnOpenPluginSettings != nil {
				action.Button(c, p, action.ButtonSpec{
					Key: "market-detail-open-settings", Label: "配置插件", Icon: icons.Settings, Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() { cb.OnOpenPluginSettings(entry.ID) },
				})
			}
			if cb.OnGoToInstalled != nil {
				action.Button(c, p, action.ButtonSpec{
					Key: "market-detail-goto-installed", Label: targetLabel, Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() { cb.OnGoToInstalled(targetTab) },
				})
			}
		})
		if expanded {
			ui.Column(c.Key("market-detail-settings-body")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).
				BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				cb.BuildInlineSettings(c, p)
			})
		}
	})
}
