// market_detail.go 实现 Electron 1:1 风格的插件/技能合集/连接器详情页（居中 760px）：
// 头部 56px 彩底标记、版本/作者/分类/许可证元信息、安装/更新/卸载/去已安装按钮、
// 「试试这样问」快捷提示词以及原生 Markdown 渲染的 README 正文。
package market

import (
	"fmt"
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

// DetailCallbacks 定义详情页交互回调。
type DetailCallbacks struct {
	OnBack          func()
	OnInstall       func(entry coremarket.Entry)
	OnUninstall     func(entry coremarket.Entry)
	OnGoToInstalled func(tab stateext.HubTab)
	OnTryPrompt     func(prompt string)
	OnOpenURL       func(rawURL string)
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

	ui.Column(c.Key("market-detail-center")).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Column(c.Key("market-detail-body")).FillWidth().MaxWidth(760).
			Padding(theme.Space20, 0, theme.Space32, 0).Gap(theme.Space20).Children(func() {
			// 1. 头部：56px 真实 PNG Logo 或彩底标记 + 名称、简介、作者/版本/标签与动作按钮。
			ui.Row(c.Key("market-detail-head")).FillWidth().AlignItems(ui.Start).Gap(theme.Space16).Children(func() {
				var logo *ui.Bitmap
				if st.Market.Icons != nil {
					logo = st.Market.Icons[entry.IconURL]
				}
				BuildEntryIcon(c, p, entry.Name, logo, 56, p.RCard, false)

				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						ui.Text(c, entry.Name).FontSize(marketFontHeading).FontWeight(theme.WeightSemibold).
							TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
						buildDetailActionRow(c, p, entry, installed, outdated, busy, cb)
					})
					if desc := strings.TrimSpace(entry.Description); desc != "" {
						ui.Text(c, desc).FontSize(marketFontLabel).LineHeight(1.5).TextColor(p.InkMuted)
					}
					buildDetailMetaBadges(c, p, entry, installedItem, installed, otherLabel, cb.OnOpenURL)
				})
			})

			// 2. 已安装条目的「前往已安装管理」快捷卡片。
			if installed && entry.CanDirectInstall() {
				targetTab := stateext.TabSkills
				targetLabel := "前往 技能 › 已安装 管理"
				switch entry.Kind {
				case coremarket.KindConnector:
					targetTab = stateext.TabConnectors
					targetLabel = "前往 连接器 › 已安装 配置密钥与工具"
				case coremarket.KindPlugin:
					targetTab = stateext.TabPlugins
					targetLabel = "前往 插件 › 已安装 管理"
				}
				ui.Row(c.Key("market-detail-manage-bar")).FillWidth().Padding(theme.Space10, theme.Space12).
					Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).
					AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
					ui.Icon(c, icons.CheckCircle).Size(14, 14).TextColor(p.Ok).Shrink(0)
					ui.Text(c, "已安装到本地").FontSize(marketFontLabel).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					ui.Spacer(c)
					action.Button(c, p, action.ButtonSpec{
						Key: "market-detail-goto-installed", Label: targetLabel, Tone: action.ToneOutline, Size: action.SizeSM,
						OnClick: func() {
							if cb.OnGoToInstalled != nil {
								cb.OnGoToInstalled(targetTab)
							}
						},
					})
				})
			}

			// 4. 「试试这样问」快捷提示词（已安装且有默认提示词时展示）。
			if installed && len(entry.Prompts) > 0 && cb.OnTryPrompt != nil {
				ui.Column(c.Key("market-detail-prompts")).FillWidth().Gap(theme.Space8).Children(func() {
					ui.Text(c, "试试这样问").FontSize(marketFontDetail).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
					for i, pr := range entry.Prompts {
						promptText := strings.TrimSpace(pr)
						if promptText == "" {
							continue
						}
						btn := ui.ButtonBase(c.Key(fmt.Sprintf("market-detail-prompt-%s-%d", entry.ID, i))).
							FillWidth().Padding(theme.Space10, theme.Space12+2).Radius(p.RBtn).
							Cursor(ui.CursorPointer).Label(promptText)
						bg := p.Card
						if btn.Hovered() {
							bg = p.CardHover
						}
						p.Hover(btn.Background(bg).Border(1, p.LineSoft))
						btn.OnClick(func() { cb.OnTryPrompt(promptText) })
						btn.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
								ui.Icon(c, icons.Sparkles).Size(14, 14).TextColor(p.Accent).Shrink(0)
								ui.Text(c, promptText).FontSize(marketFontLabel).TextColor(p.Ink).Grow(1).MinWidth(0)
							})
						})
					}
				})
			}

			// 5. README 介绍正文（Markdown 原生渲染，按条目持久化 Options 并隔离 ImageScope）。
			ui.Box(c).FillWidth().Height(1).Background(p.LineSoft)
			readmeCol := ui.Column(c.Key("market-detail-readme-" + entry.ID)).FillWidth().Gap(theme.Space8)
			mdHolder := ui.Local(readmeCol, "market-md-opts", func() struct {
				opts   markdown.Options
				onOpen func(string)
			} {
				return struct {
					opts   markdown.Options
					onOpen func(string)
				}{}
			})
			mdHolder.onOpen = cb.OnOpenURL
			mdHolder.opts.ImageScope = entry.ID + "@" + entry.Version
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
		})
	})
}

func buildDetailActionRow(
	c *ui.Context, p theme.Palette, entry coremarket.Entry,
	installed, outdated, busy bool, cb DetailCallbacks,
) {
	ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
		if !installed {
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
	onOpenURL func(string),
) {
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
		if cat := strings.TrimSpace(entry.Category); cat != "" && cat != coremarket.UnfiledCategory {
			display.Badge(c, p, display.BadgeSpec{Text: cat, Tone: display.BadgeInfo})
		} else if entry.Category == coremarket.UnfiledCategory && otherLabel != "" {
			display.Badge(c, p, display.BadgeSpec{Text: otherLabel, Tone: display.BadgeNeutral})
		}
		if entry.License != "" {
			display.Badge(c, p, display.BadgeSpec{Text: entry.License, Tone: display.BadgeNeutral, Outlined: true})
		}
		if hp := strings.TrimSpace(entry.Homepage); hp != "" && onOpenURL != nil {
			action.Button(c, p, action.ButtonSpec{
				Key: "market-detail-homepage", Label: "主页", Icon: icons.ArrowUpRight,
				Tone: action.ToneGhost, Size: action.SizeSM,
				OnClick: func() { onOpenURL(hp) },
			})
		}
	})
}
