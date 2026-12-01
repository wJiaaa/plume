// 设置弹窗「模型」「存储」与「关于」页面（含内嵌 M3 品牌标志加载）。
package main

import (
	"fmt"
	"math"
	"runtime"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/assets"
	"plume/internal/magpie"
)

func (a *app) buildModelsPage(c *ui.Context, p palette) {
	agentDir := magpie.AgentDir(a.dataDir)
	a.settingsSectionBlock(c, "Magpie", p, func() {
		a.settingsRow(c, "连接状态", "模型都来自 Magpie 的网关：Magpie 在 Agent 页换了模型或改了网关，Plume 当场跟上", p, func() {
			text, color := "未连接", p.inkFaint
			switch {
			case a.gatewayError != "":
				text, color = "读不了网关配置", p.danger
			case a.gateway.Connected:
				text, color = fmt.Sprintf("已连接 · %d 个模型", len(a.gateway.Models)), p.ok
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				statusDot(c, 7, color, false)
				ui.Text(c, text).FontSize(12.5).TextColor(color).SingleLine()
			})
		})
		if a.gatewayError != "" {
			ui.Row(c).FillWidth().Padding(0, 16, 14, 16).Children(func() {
				ui.Text(c, a.gatewayError).FontSize(12).TextColor(p.danger).Selectable()
			})
		}
		a.settingsRow(c, "Agent 插件文件夹", agentDir, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsButton(c, "copy-agent-dir", "复制路径", p, func() {
					mygo.Clipboard.WriteText(agentDir)
					a.pushToast(ui.Toast{Title: "已复制路径", Type: "success"})
				})
				a.settingsButton(c, "show-agent-dir", "在访达中显示", p, func() { mygo.Shell.ShowItemInFolder(agentDir) })
			})
		})
		ui.Column(c).FillWidth().Padding(14, 16).Gap(4).Children(func() {
			ui.Text(c, "怎么连接").FontSize(13.5).FontWeight(500).TextColor(p.ink)
			ui.Text(c, "1. 打开 Magpie 的「设置 → 插件」，添加上面这个文件夹。").FontSize(12.5).TextColor(p.inkMuted)
			ui.Text(c, "2. 在 Magpie 的 Agent 页给「Plume (mygo)」选一个模型。").FontSize(12.5).TextColor(p.inkMuted)
		})
	})
	if _, ok := a.activeModel(); !ok {
		return
	}
	a.settingsSectionBlock(c, "模型", p, func() {
		a.settingsRow(c, "当前模型", "新对话和输入框用这个；和输入框共用一份模型菜单", p, func() {
			a.buildSettingsModelSelect(c, p)
		})
		for _, model := range a.models {
			detail := model.modelID
			if model.window != "" {
				detail += " · " + model.window + " 上下文"
			}
			if model.id == "magpie/"+a.gateway.DefaultModel {
				detail += " · Magpie 给 Plume 选的"
			}
			a.settingsRow(c, model.name, detail, p, func() {})
		}
	})
}

func formatBytes(n int64) string {
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (a *app) buildStoragePage(c *ui.Context, p palette) {
	stats := a.storageStats
	summary := "读取中…"
	if a.storageLoaded {
		summary = fmt.Sprintf("%s · %d 个会话（其中 %d 个已归档）· %d 条消息",
			formatBytes(stats.SizeBytes), stats.SessionCount, stats.ArchivedCount, stats.MessageCount)
	}
	a.settingsSectionBlock(c, "会话记录", p, func() {
		a.settingsRow(c, "本地数据库", stats.Path, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsButton(c, "storage-refresh", "刷新", p, a.refreshStorageInfo)
				if stats.Path != "" {
					a.settingsButton(c, "storage-reveal", "在访达中显示", p, func() { mygo.Shell.ShowItemInFolder(stats.Path) })
				}
			})
		})
		a.settingsRow(c, "当前占用", summary, p, func() {
			a.settingsButton(c, "storage-export-all", "导出全部 (SQLite)", p, a.exportAllSQLite)
		})
	})

	a.settingsSectionBlock(c, "清理旧会话", p, func() {
		a.settingsRow(c, "按最后更新时间清理", "永久删除早于所选时间段的会话及其消息，操作不可撤销", p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsDangerButton(c, "purge-90d", "清理 90 天前", p, func() { a.purgeSessionsOlderThan(90) })
				a.settingsDangerButton(c, "purge-30d", "清理 30 天前", p, func() { a.purgeSessionsOlderThan(30) })
				a.settingsDangerButton(c, "purge-7d", "清理 7 天前", p, func() { a.purgeSessionsOlderThan(7) })
			})
		})
	})
}

var (
	aboutBrandLogoOnce sync.Once
	aboutBrandLogo     *ui.Bitmap
)

func aboutBrandLogoBitmap() *ui.Bitmap {
	aboutBrandLogoOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG()); err == nil {
			aboutBrandLogo = bmp
		}
	})
	return aboutBrandLogo
}

func (a *app) buildAboutPage(c *ui.Context, p palette) {
	statusDesc := fmt.Sprintf("v%s (mygo 原生版)", a.appVersionString())
	switch a.upd.status {
	case updateChecking:
		statusDesc += " · 正在检查更新…"
	case updateUpToDate:
		statusDesc += " · 已是最新版本"
	case updateAvailable:
		statusDesc += fmt.Sprintf(" · 发现新版本 v%s", a.upd.version)
	case updateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		statusDesc += fmt.Sprintf(" · 正在下载 v%s（%d%%）", a.upd.version, pct)
	case updateReady:
		statusDesc += fmt.Sprintf(" · v%s 已下载就绪，重启后生效", a.upd.version)
	case updateUnsupported:
		statusDesc += " · 当前构建未启用自动更新"
	case updateError:
		statusDesc += " · 检查或下载失败"
	}

	a.settingsSectionBlock(c, "Plume", p, func() {
		ui.Row(c.Key("about-brand-row")).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
			if logo := aboutBrandLogoBitmap(); logo != nil {
				ui.Image(c.Key("about-brand-logo"), logo).Size(36, 36).Radius(p.rBtn).Fit(ui.Contain).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "Plume").FontSize(14.5).FontWeight(600).TextColor(p.ink)
				ui.Text(c, "原生 AI 工作台 · MyGo").FontSize(12).TextColor(p.inkFaint)
			})
		})
		a.settingsRow(c, "版本与更新", statusDesc, p, func() {
			switch a.upd.status {
			case updateChecking:
				a.settingsButton(c, "update-checking", "检查中…", p, func() {})
			case updateAvailable:
				a.settingsButton(c, "update-install", "下载并安装", p, a.installPendingUpdate)
			case updateDownloading:
				a.settingsButton(c, "update-cancel", "取消下载", p, func() {
					if a.upd.cancel != nil {
						a.upd.cancel()
					}
				})
			case updateReady:
				a.settingsButton(c, "update-relaunch", "立即重启", p, a.relaunchForUpdate)
			default:
				a.settingsButton(c, "update-check", "检查更新", p, func() { a.checkForUpdates(true) })
			}
		})

		if a.upd.status == updateDownloading {
			ratio := a.updateProgressRatio()
			ui.Box(c.Key("update-progress-track")).FillWidth().Height(4).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, p.lineSoft, 2)
				if ratio > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, p.accent, 2)
				}
			})
		}
		if a.upd.status == updateError && a.upd.errText != "" {
			ui.Text(c, a.upd.errText).FontSize(12).TextColor(p.danger)
		}
		if a.upd.notes != "" && (a.upd.status == updateAvailable || a.upd.status == updateDownloading || a.upd.status == updateReady) {
			ui.Column(c.Key("update-notes")).FillWidth().Padding(10, 12).Gap(4).Radius(p.rBtn).
				Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Text(c, fmt.Sprintf("v%s 更新内容", a.upd.version)).FontSize(12.5).FontWeight(600).TextColor(p.ink)
				ui.Text(c, a.upd.notes).FontSize(12).LineHeight(1.5).TextColor(p.inkMuted)
			})
		}

		freqHours := []int{0, 1, 6, 12, 24}
		freqLabels := []string{"仅手动", "1 小时", "6 小时", "12 小时", "24 小时"}
		curHours := a.prefs.updateCheckHours()
		freqIdx := 2
		for i, h := range freqHours {
			if h == curHours {
				freqIdx = i
				break
			}
		}
		a.settingsRow(c, "自动检查更新频率", "后台定期检查新版本并在活动栏底部提示", p, func() {
			if plumeSegmented(c, "set-update-freq", &freqIdx, freqLabels, false, a.reduceMotion(c), p) {
				a.prefs.UpdateCheckHours = intPtr(freqHours[freqIdx])
				a.savePreferences()
			}
		})

		a.settingsRow(c, "运行环境", fmt.Sprintf("%s · %s/%s · MyGo v0.10.0", runtime.Version(), runtime.GOOS, runtime.GOARCH), p, func() {})
		a.settingsRow(c, "数据目录", a.dataDir, p, func() {
			a.settingsButton(c, "show-data-dir", "在访达中显示", p, func() { mygo.Shell.ShowItemInFolder(a.dataDir) })
		})
	})
}
