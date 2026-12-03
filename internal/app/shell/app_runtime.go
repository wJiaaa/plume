// app_runtime.go 负责插件面渲染桥接、Toast、主题/毛玻璃外观控制、网关与当前模型切换。
package shell

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskbridge "plume/internal/app/desktop/bridge"
	deskwin "plume/internal/app/desktop/windows"
	setdialog "plume/internal/app/settings/dialog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *app) buildPluginSurfaces(c *ui.Context, p theme.Palette) {
	if a.PluginSurfaces == nil || !a.PluginSurfaces.HasSurfaces() {
		return
	}
	a.PluginSurfaces.BuildDock(c, p)
}

func (a *app) hasAnyOverlayOpen() bool {
	return deskbridge.HasModalBackdropOpen(&a.App) || a.HasSessionOverlay() || a.ProjectMenu != nil ||
		a.SessionList.ProjectSortMenuOpen || a.ProjectPickerOpen || a.BranchMenuOpen || a.PermMenuOpen || a.ModelMenuOpen ||
		a.NotifyMenuOpen || a.ContextMenuOpen || a.ThinkingMenuOpen || a.PanelAddMenuOpen ||
		a.QuotePreviewID != "" || a.Ac.Open || a.EnvCard.HasOpenMenu()
}

// onMainWindowFocused 在主窗口重获焦点时失效外部命令缓存，并在命令设置页打开时立即重扫磁盘。
func (a *app) onMainWindowFocused() {
	a.Ac.ExtCacheAt = time.Time{}
	a.Ac.CachedItemsValid = false
	if a.SettingsOpen && a.SettingsSection == state.SecCommands {
		setdialog.RefreshSettingsCommands(&a.App, true)
	}
}

// setGateway 换上 Magpie 写进来的网关，挑出输入框用的模型：
// Magpie 接入切换模型前先记住并持久化原非 Magpie 默认模型；断开时保留上次 MagpieDefault 记忆并优先恢复 PreMagpieModel。
func (a *app) setGateway(gateway magpie.Gateway) {
	wasMagpieModel := strings.HasPrefix(a.Prefs.Model, "magpie/")
	a.Gateway = gateway
	if gateway.Connected && gateway.IsEnabled() && gateway.DefaultModel != "" && gateway.DefaultModel != a.Prefs.MagpieDefault {
		if prev := setproviders.ParseModelRefString(a.Prefs.Model); prev.ProviderID != "" && prev.ProviderID != state.MagpieVirtualProviderID {
			a.MagpieFallback.RememberBeforeMagpie(prev)
			a.Prefs.PreMagpieModel = prev.ProviderID + "/" + prev.ModelID
		}
		a.Prefs.MagpieDefault = gateway.DefaultModel
		a.Prefs.Model = "magpie/" + gateway.DefaultModel
		a.SavePreferences()
	}
	if !gateway.Connected {
		setproviders.RebuildModels(&a.App)
		if wasMagpieModel {
			setproviders.RestorePreMagpieModel(&a.App)
		}
		chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
		return
	}
	setproviders.RebuildModels(&a.App)
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
}

// resolvedDarkTarget 返回本帧目标明暗：显式固定为浅色/深色时当帧零等待生效（不等 macOS AppKit 异步 KVO 回调），
// 跟随系统时读取原生窗口主题 c.Theme().Dark。
func (a *app) resolvedDarkTarget(c *ui.Context) bool {
	switch mygo.ThemeSource(a.Prefs.Theme) {
	case mygo.ThemeDark:
		return true
	case mygo.ThemeLight:
		return false
	default:
		return c.Theme().Dark
	}
}

// setThemeSource 统一所有明暗主题切换入口：写入偏好、通知原生外观并同步刷新所有独立弹出窗口。
func (a *app) setThemeSource(source mygo.ThemeSource) {
	a.Prefs.Theme = string(source)
	if a.ApplyThemeSource != nil {
		a.ApplyThemeSource(source)
	}
	a.SavePreferences()
	deskwin.NotifyPopoutWindows(&a.App)
}

// setWindowVibrancy 切换窗口毛玻璃并落盘偏好；底层窗口经 setVibrancy 钩子同步系统材质。
func (a *app) setWindowVibrancy(on bool) {
	if a.Prefs.Vibrancy != nil && *a.Prefs.Vibrancy == on {
		return
	}
	v := on
	a.Prefs.Vibrancy = &v
	a.SavePreferences()
	if a.SetVibrancy != nil {
		a.SetVibrancy(on)
	}
}

// setFontSmoothingPreference 切换 macOS 字体平滑偏好、同步应用域 NSUserDefaults 并提示重启生效。
func (a *app) setFontSmoothingPreference(on bool, restartToast string) {
	if a.Prefs.FontSmoothingEnabled() == on {
		return
	}
	v := on
	a.Prefs.FontSmoothing = &v
	a.SavePreferences()
	if a.SetFontSmoothing != nil {
		a.SetFontSmoothing(on)
	}
	if restartToast != "" {
		a.PushToast(ui.Toast{Title: restartToast})
	}
}

// submitQueueDB 按 FIFO 顺序串行执行队列写库任务，杜绝并发 Enqueue/Remove/Move 乱序导致已发消息复活。
func (a *app) submitQueueDB(fn func()) {
	if fn == nil {
		return
	}
	if a.QueueDBCond == nil {
		go fn()
		return
	}
	a.QueueDBMu.Lock()
	if a.QueueDBClosed {
		a.QueueDBMu.Unlock()
		return
	}
	a.QueueDBTasks = append(a.QueueDBTasks, fn)
	a.QueueDBCond.Signal()
	a.QueueDBMu.Unlock()
}

func (a *app) runQueueDBLoop() {
	defer close(a.QueueDBDone)
	for {
		a.QueueDBMu.Lock()
		for len(a.QueueDBTasks) == 0 && !a.QueueDBClosed {
			a.QueueDBCond.Wait()
		}
		if len(a.QueueDBTasks) == 0 && a.QueueDBClosed {
			a.QueueDBMu.Unlock()
			return
		}
		fn := a.QueueDBTasks[0]
		a.QueueDBTasks[0] = nil
		a.QueueDBTasks = a.QueueDBTasks[1:]
		a.QueueDBMu.Unlock()
		fn()
	}
}

func (a *app) closeQueueDBWriter() {
	if a.QueueDBCond == nil {
		return
	}
	a.QueueDBMu.Lock()
	if !a.QueueDBClosed {
		a.QueueDBClosed = true
		a.QueueDBCond.Signal()
	}
	a.QueueDBMu.Unlock()
	<-a.QueueDBDone
}

func (a *app) removeQueueItemDB(sid, itemID string) {
	if sid == "" || a.Store == nil {
		return
	}
	store, update := a.Store, a.Update
	a.submitQueueDB(func() {
		if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
			update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
		}
	})
}

func (a *app) persistQueueItem(view *state.SessionView, item session.QueueItem, prependSteps int) {
	if view.Id == "" || a.Store == nil {
		return
	}
	store, update, sid := a.Store, a.Update, view.Id
	a.submitQueueDB(func() {
		saved, err := store.Enqueue(context.Background(), sid, item)
		if err == nil && prependSteps > 0 {
			err = store.MoveQueueItem(context.Background(), sid, saved.ID, -prependSteps)
		}
		if update == nil {
			return
		}
		update(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"})
				return
			}
			for i := range view.Queue {
				if view.Queue[i].ID == item.ID {
					view.Queue[i] = saved
					break
				}
			}
		})
	})
}
