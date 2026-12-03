// run.go 负责桌面端主进程的启动编排、单实例锁、存储/插件/网关初始化、主窗口创建与后台监听拉起。
package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/platform"
	"plume/internal/pluginruntime"
	"plume/internal/project"
	"plume/internal/session"
)

// Run 启动 Plume 桌面端主进程：完成单实例检测、数据目录与偏好加载、SQLite 会话库打开、
// 插件与网关初始化、原生主窗口构建并阻塞运行 MyGo 事件循环直到应用退出。
func Run() {
	// 正常启动启用单实例锁，重复启动时唤醒已有窗口；设了 PLUME_MYGO_HOME（隔离验证/测试实例）时不互锁。
	if os.Getenv("PLUME_MYGO_HOME") == "" && !mygo.App.RequestSingleInstanceLock() {
		return
	}

	dataDir, err := resolveDataDir()
	if err != nil {
		log.Fatal(err)
	}
	prefs, prefsErr := loadPreferences(dataDir)
	// 必须在 mygo 初始化 CoreText 引擎之前写入应用域 AppleFontSmoothing，重启后的新偏好才能在首帧生效。
	platform.ApplyMacFontSmoothing(prefs.fontSmoothingEnabled())
	mygo.Theme.SetSource(mygo.ThemeSource(prefs.Theme))

	// 后台送回主线程的更新都在窗口开出来之后；通过 atomic.Pointer 消除启动早期并发读写竞态。
	var window atomic.Pointer[mygo.Window]
	update := func(fn func()) {
		if w := window.Load(); w != nil {
			w.Update(fn)
		}
	}
	store, storeErr := openStore(dataDir)
	if storeErr != nil {
		// 会话库无法打开或 PRAGMA user_version 高于当前版本时，弹窗说明并安全退出，绝不改写磁盘库文件。
		mygo.App.WhenReady(func() {
			mygo.Dialog.Error(locales.SessionDBFatalTitle(), storeErr.Error())
			mygo.App.Quit()
		})
		_ = mygo.App.Run()
		os.Exit(1)
	}
	a := newApp(dataDir, store, prefs, update)
	if runtime.GOOS == "darwin" {
		a.setFontSmoothing = platform.ApplyMacFontSmoothing
	}
	appCtx, cancelApp := context.WithCancel(context.Background())
	pluginRT := pluginruntime.New(dataDir, update)
	a.pluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(a.pluginSurfaces.SetSurfaces)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if closeErr := pluginRT.Close(ctx); closeErr != nil {
			log.Printf("plugin runtime close warning: %v", closeErr)
		}
	}()
	if projects, projErr := project.Load(dataDir); projErr != nil {
		a.errorText = projErr.Error()
	} else {
		a.projects = projects
	}
	if err := magpie.Setup(dataDir); err != nil {
		a.errorText = locales.ErrorMagpieSetup(err.Error())
	}
	if provErr := a.bootstrapProvidersAndGateway(); provErr != nil && a.errorText == "" {
		a.errorText = provErr.Error()
	}
	if prefsErr != nil {
		a.errorText = prefsErr.Error()
	}
	defer store.Close()
	sessions, err := store.List(context.Background())
	if err != nil {
		a.errorText = err.Error()
	}
	a.sessions = sessions
	// LIFO 清理顺序：先取消全局监听与后台任务、刷完偏好/项目写盘，再关闭 SQLite 与插件运行时。
	defer a.close()
	defer cancelApp()

	mygo.App.WhenReady(func() {
		options := mygo.WindowOptions{
			Title:          "Plume",
			Width:          1240,
			Height:         760,
			MinWidth:       760,
			MinHeight:      500,
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: int(nativeHeaderHeight),
			// 打开在上次关掉的位置。
			StateKey: "main",
			Content:  ui.View(a.view),
		}
		if runtime.GOOS == "darwin" {
			options.TitleBarStyle = mygo.TitleBarHiddenInset
			options.TitleBarHeight = int(mainToolbarHeight)
			options.TrafficLightPosition = &mygo.Point{X: 16, Y: 13}
			if prefs.vibrancyEnabled() {
				options.Vibrancy = mygo.VibrancyUnderWindow
			}
		} else if runtime.GOOS == "windows" {
			// Windows 使用自绘三枚原生风控制钮，支持设置/弹窗遮罩打开时同步压暗按钮。
			options.HideWindowButtons = true
		}
		win := mygo.NewWindow(options)
		window.Store(win)
		if runtime.GOOS == "darwin" {
			a.setVibrancy = func(on bool) {
				if on {
					win.SetVibrancy(mygo.VibrancyUnderWindow)
					return
				}
				win.SetVibrancy(mygo.VibrancyNone)
			}
		}
		a.restoreSessionPanelState("")
		_ = setupDesktopBridge(win, a, pluginRT)
		a.garbageCollectMediaAsync()
		a.pruneOrphanScratchAsync()
		pluginRT.StartAsync(appCtx)
		go watchGateway(appCtx, dataDir, win.Update, a)
		a.startModelCatalogSync(appCtx)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// resolveDataDir 是数据目录：`~/.plume-mygo`，设了 PLUME_MYGO_HOME 就用它（验证时用一个临时目录，不碰真实数据）。
// 不读旧 Plume 的 `~/.plume`。
func resolveDataDir() (string, error) {
	dataDir := os.Getenv("PLUME_MYGO_HOME")
	if dataDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dataDir = filepath.Join(home, ".plume-mygo")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	return dataDir, nil
}

func openStore(dataDir string) (*session.Store, error) {
	sessionsDir := filepath.Join(dataDir, "sessions")
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		return nil, err
	}
	return session.Open(context.Background(), filepath.Join(sessionsDir, "sessions.db"))
}

// watchGateway 每秒看一眼 credentials.json，变了就重读：Magpie 在 Agent 页换模型、改网关，下一轮就用上。
// 读不了、读不懂时保留上一次读到的网关，原因显示在设置的模型页。
func watchGateway(ctx context.Context, dataDir string, update func(fn func()), a *app) {
	path := magpie.CredentialsPath(dataDir)
	var seen os.FileInfo
	poll := func() {
		info, err := os.Stat(path)
		changed := err == nil && (seen == nil || !info.ModTime().Equal(seen.ModTime()) || info.Size() != seen.Size())
		if changed || (err != nil && seen != nil) {
			seen = info
			gateway, readErr := magpie.Read(dataDir)
			update(func() {
				if readErr != nil {
					a.gatewayError = readErr.Error()
					return
				}
				a.gatewayError = ""
				a.setGateway(gateway)
			})
		}
	}
	poll()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll()
		}
	}
}
