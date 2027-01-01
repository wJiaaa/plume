// Package shell 是 Plume 桌面端应用主壳层（ADR-0005），作为唯一组合根负责应用启动退出、主窗装配与跨模块依赖注入。
// 本包仅被根目录 main.go 调用，内部组合 state/panel/settings/desktop/sidebar/chat 垂直原子域与 pluginops/* 宿主，生产文件严格 ≤ 20。
// run.go 负责桌面端主进程的启动编排、单实例锁、存储/插件初始化、协议注册、主窗口创建与停机收尾。
package shell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatfilelink "plume/internal/app/chat/filelink"
	deskbridge "plume/internal/app/desktop/bridge"
	deskweb "plume/internal/app/desktop/bridge/web"
	deskmedia "plume/internal/app/desktop/media"
	deskonboarding "plume/internal/app/desktop/onboarding"
	introhost "plume/internal/app/desktop/onboarding/foxintro"
	setproviders "plume/internal/app/settings/providers"
	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands/market"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	_ "plume/internal/infra/platform/shadercache" // Windows：在各界面包编译着色器之前放好随包的字节码
	"plume/internal/infra/storage/applog"
	"plume/internal/infra/storage/jsonstore"
	pluginruntime "plume/internal/plugin/runtime"
)

// Run 启动 Plume 桌面端主进程：完成单实例检测、数据目录与偏好加载、SQLite 会话库打开、
// 插件初始化、原生主窗口构建并阻塞运行 MyGo 事件循环直到应用退出。
func Run() {
	if handled, code := tryRunUtilityCLI(os.Args[1:], os.Stdout, os.Stderr); handled {
		if code != 0 {
			os.Exit(code)
		}
		return
	}
	configureRuntimeMemory()
	// E2E 真实桌面验收静默模式：不进 Dock、不抢前台焦点，仅在显式配置 PLUME_FOX_INTRO_QUIET=1 时生效。
	introQuiet := envTruthyShell(os.Getenv("PLUME_FOX_INTRO_QUIET"))
	if introQuiet {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
	deepLinks := deskbridge.NewDeepLinkBuffer()
	defer deepLinks.Close()
	// 正常启动启用单实例锁，重复启动时唤醒已有窗口；设了 PLUME_MYGO_HOME（隔离验证/测试实例）时不互锁，
	// 也不触发更新首启/回滚判定，避免隔离试跑干扰真实应用的更新标记。
	if os.Getenv("PLUME_MYGO_HOME") == "" {
		if !mygo.App.RequestSingleInstanceLock() {
			return
		}
		// 因为偏好加载、会话库打开/迁移与插件初始化均在 App.Run 之前执行且可能失败退出，
		// 所以先调用 JudgeStart 判定更新后首启状态，防止坏版本在进入 App.Run 前崩溃而无法自动回滚。
		mygo.Updater.JudgeStart()
	}

	dataDir, err := resolveDataDir()
	if err != nil {
		log.Fatal(err)
	}
	if hostLog, logErr := applog.Open(dataDir, applog.DefaultMaxBytes); logErr == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, hostLog.StandardWriter()))
		defer func() { _ = hostLog.Close() }()
	}
	var crashLog *os.File
	rebindCrashOutput := func() {
		next, crashErr := applog.EnableCrashOutput(dataDir)
		if crashErr != nil {
			log.Printf("enable crash output warning: %v", crashErr)
			return
		}
		if crashLog != nil {
			// 旧句柄已由新的 debug.SetCrashOutput 接管，关闭以防句柄泄漏；忽略关闭错误。
			_ = crashLog.Close()
		}
		crashLog = next
	}
	defer func() {
		if crashLog != nil {
			// 进程退出收尾关闭崩溃日志文件句柄，忽略关闭错误。
			_ = crashLog.Close()
		}
	}()
	// 因为早期配置、数据库与插件初始化阶段也可能发生致命崩溃，所以先在 App.Run 之前启用崩溃日志。
	rebindCrashOutput()
	prefs, prefsErr := stateprefs.LoadPreferences(dataDir)
	// 必须在 mygo 初始化 CoreText 引擎之前写入应用域 AppleFontSmoothing，重启后的新偏好才能在首帧生效。
	platform.ApplyMacFontSmoothing(prefs.FontSmoothingEnabled())
	mygo.Theme.SetSource(mygo.ThemeSource(prefs.Theme))
	introhost.Prewarm(prefs)

	store, storeErr := openStore(dataDir)
	if storeErr != nil {
		// 会话库无法打开或 PRAGMA user_version 高于当前版本时，弹窗说明并安全退出，绝不改写磁盘库文件。
		mygo.App.WhenReady(func() {
			// 因为 mygo.App.Run 内部会调用 logCrashes 覆盖 debug.SetCrashOutput 到系统默认 PathLogs/crash.log，
			// 所以这里在 WhenReady 开头重设回 <dataDir>/logs/crash.log。
			rebindCrashOutput()
			mygo.Dialog.Error(locales.SessionDBFatalTitle(), storeErr.Error())
			mygo.App.Quit()
		})
		_ = mygo.App.Run()
		os.Exit(1)
	}
	// 最先注册 defer store.Close()，按 LIFO 最后关闭 SQLite，确保内置/外部插件与写盘队列全部排空后再关库。
	defer store.Close()
	a := newApp(dataDir, store, prefs, nil)
	// 新 3D 像素狐狸开场接替旧液态玻璃开始页，首次启动不再自动打开旧开始页。
	// 生产启动先声明异步 UI 模式，防止内置插件在主窗绑定前把 UI 回调内联到后台协程执行。
	a.RT.ExpectAsyncDispatch()
	appearancehost.SyncNativeAppearance(&a.App)
	if runtime.GOOS == "darwin" {
		a.Host.SetFontSmoothing = platform.ApplyMacFontSmoothing
	}
	appCtx, cancelApp := context.WithCancel(context.Background())
	pluginRT := pluginruntime.NewWithOptions(dataDir, a.RT.Dispatch, func(id string) bool {
		return a.RT.Config().IsPluginEnabled(id, true)
	})
	pluginRT.SetInitialExternalMCPGrants(func(id string) bool {
		return a.RT.Config().IsPluginExternalMCPGranted(id)
	})
	a.pluginRT.Store(pluginRT)
	a.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(a.PluginSurfaces.SetSurfaces)
	builtinInitErr := a.bootstrapBuiltinPlugins(pluginRT, dataDir)
	if builtinInitErr == nil {
		_, builtinInitErr = a.wirePluginRuntimeV2(pluginRT, store)
	}
	if builtinInitErr != nil {
		// 插件装配失败时撤销该实例，桌面主窗仍可显示错误并处理普通会话。
		log.Printf("builtin plugins init error: %v", builtinInitErr)
		a.SetErrorText(cmp.Or(a.ErrorText(), builtinInitErr.Error()))
		a.pluginRT.Store(nil)
		a.PluginSurfaces.SetActionCallback(nil)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := pluginRT.Close(ctx); err != nil {
			log.Printf("plugin runtime close warning: %v", err)
		}
		cancel()
		a.rollbackPluginUIManager(pluginRT)
		a.nativeWeb.Close()
		pluginRT = nil
	}
	linkBundledPluginCLI(dataDir)
	loadStartupLists(a, dataDir)
	if provErr := setproviders.LoadProviders(&a.App, &a.settings.providers); provErr != nil && a.ErrorText() == "" {
		a.SetErrorText(provErr.Error())
	}
	a.wirePluginProviders(pluginRT)
	if prefsErr != nil {
		a.SetErrorText(prefsErr.Error())
	}
	if err := store.SettleStaleCompactionRuns(context.Background()); err != nil {
		log.Printf("settle stale compaction runs warning: %v", err)
	}
	if err := store.UnsteerAll(context.Background()); err != nil {
		log.Printf("unsteer stale queue items warning: %v", err)
	}
	sessions, err := store.List(context.Background())
	if err != nil {
		a.SetErrorText(err.Error())
	} else {
		a.ReplaceSessionList(sessions)
		a.syncPermissionChoicesAsync()
		turnhost.PruneStartupPresetsAsync(a.RT, sessions)
		if pc := a.nativeWeb.PanelCtrl(); pc != nil {
			pc.PruneTabsAsync(sessions)
		}
	}
	// 先由 Runtime 关闭插件并排空写队列，最后关闭 SQLite。
	defer a.close()
	defer cancelApp()

	mygo.App.WhenReady(func() {
		// 因为 mygo.App.Run 内部会调用 logCrashes 覆盖 debug.SetCrashOutput 到系统默认 PathLogs/crash.log，
		// 所以这里在 WhenReady 开头重新绑定回 <dataDir>/logs/crash.log 并释放早期句柄。
		rebindCrashOutput()
		e2eHidden := os.Getenv("PLUME_E2E_HIDDEN") == "1"
		playIntro := introhost.DecideAndPrepare(&a.App, deepLinks.HasPending())
		// 开场期间主窗口先藏着，由开场在合适的时机显示。
		keepHidden := e2eHidden || playIntro
		options := mygo.WindowOptions{
			Title:          "Plume",
			Width:          deskonboarding.DefaultMainWindowWidth,
			Height:         deskonboarding.DefaultMainWindowHeight,
			MinWidth:       760,
			MinHeight:      500,
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: int(kit.MainToolbarHeight),
			// 打开在上次关掉的位置；无历史记录时居中。
			StateKey: "main",
			Hidden:   keepHidden,
			Content:  ui.View(a.view),
		}
		placeMain := deskonboarding.PrepareMainWindowPlacement(&options, playIntro)
		// Linux 沿用 TitleBarHidden；MyGo beta.17（#4684）起隐藏标题栏在 Linux 同样按 TitleBarHeight 居中并自动缩放窗口控制按钮图标。
		if runtime.GOOS == "darwin" {
			// MyGo beta.14 起隐藏标题栏会在 macOS 自动按 TitleBarHeight 垂直居中红绿灯并沿用原生水平缩进。
			options.TitleBarStyle = mygo.TitleBarHiddenInset
		} else if runtime.GOOS == "windows" {
			// Windows 使用自绘三枚原生风控制钮，保留 TitleBarHidden + HideWindowButtons（严禁改为 Frameless），
			// 同时建窗期启用 AutoHideMenuBar 避免按 Alt 误弹原生菜单栏。
			options.HideWindowButtons = true
			options.AutoHideMenuBar = true
		}
		vibrancyPlan := deskbridge.PrepareMainWindowVibrancy(&options, prefs.VibrancyEnabled(), keepHidden)
		deskweb.RegisterProtocols()
		win := mygo.NewWindow(options)
		// 因为 placeMain 调用 win.Bounds()/SetBounds() 在未隐藏建窗或改尺寸时会立即触发 settleShow 并同步挂载首帧视图，
		// 所以先完成主窗句柄、调度器、Steward 与面板作用域初始化，再执行归位与桌面桥接。
		a.mainWin.Store(win)
		a.RT.BindDispatch(win.Update)
		if builtinInitErr != nil {
			a.PushToast(ui.Toast{
				Title: locales.BuiltinPluginsInitFailedToast(builtinInitErr.Error()),
				Type:  "error",
			})
		}
		a.warnAlwaysAllowLoadFailure()
		// 窗口就绪后立即拉取一次 Steward 状态，防止窗口创建前发生的代管切换丢失。
		a.steward.SyncBannerFromRuntime()
		a.panelCtrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID})
		placeMain(win)
		_ = deskbridge.SetupDesktopBridge(win, &a.App, &a.desktop.bridge, pluginRT, deepLinks)
		deskbridge.BindMainWindowVibrancy(win, &a.App, vibrancyPlan)
		if playIntro {
			a.startFoxIntro(win, false, introQuiet || e2eHidden)
		}
		deskmedia.GarbageCollectMediaAsync(&a.App)
		deskmedia.PruneOrphanScratchAsync(&a.App)
		if pluginRT != nil {
			pluginRT.StartAsync(appCtx)
			pluginsDir := filepath.Join(dataDir, "plugins")
			localPluginsDir := filepath.Join(dataDir, "local-plugins")
			communityPluginsDir := filepath.Join(dataDir, "community-plugins")
			if mkErr := os.MkdirAll(pluginsDir, 0o700); mkErr != nil {
				log.Printf("create plugins dir warning: %v", mkErr)
			}
			if mkErr := os.MkdirAll(localPluginsDir, 0o700); mkErr != nil {
				log.Printf("create local-plugins dir warning: %v", mkErr)
			}
			if mkErr := os.MkdirAll(communityPluginsDir, 0o700); mkErr != nil {
				log.Printf("create community-plugins dir warning: %v", mkErr)
			}
			watchDirs := append(
				[]string{pluginsDir, localPluginsDir, communityPluginsDir},
				filepath.SplitList(os.Getenv("PLUME_PLUGIN_PATHS"))...,
			)
			pluginRT.WatchPluginDirs(appCtx, watchDirs, func() {
				a.RT.Dispatch(func() {
					turnhost.InvalidateExtensionsHubCache(&a.App)
				})
			})
		}
		if a.RT.Ext.MarketManager != nil && a.RT.Ext.MarketStore != nil {
			autoUpd := market.NewAutoUpdater(market.AutoUpdaterConfig{
				Manager:       a.RT.Ext.MarketManager,
				Store:         a.RT.Ext.MarketStore,
				Interval:      market.DefaultAutoUpdateInterval,
				RetryInterval: market.DefaultAutoUpdateRetryInterval,
				Enabled:       a.Prefs.MarketAutoUpdateEnabled(),
				IsIdle:        func() bool { return turnhost.IsAppIdleOnUI(appCtx, &a.App) },
				OnChecked: func(snap market.CatalogSnapshot, _ int) {
					a.RT.Dispatch(func() {
						turnhost.SyncMarketUpdateCheckResult(&a.App, &a.turnHost, snap)
					})
				},
			})
			a.RT.Ext.MarketAutoUpdater = autoUpd
			autoUpd.Start(appCtx)
		}
		go sandbox.PrimeLoginEnv(false)
		// 在主线程提取前几个常用工作区目录后交由后台单协程按序预热，减少冷启动首次点开会话时的索引等待与重排。
		chatfilelink.MarkdownWorkspaceIndexes.PrewarmRootsAsync(
			appCtx,
			collectStartupWorkspaceCWDs(a.Projects(), a.Sessions, startupPrewarmWorkspaceLimit),
		)
		setproviders.StartModelCatalogSync(&a.App, &a.settings.providers, appCtx)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

const (
	startupPrewarmWorkspaceLimit = 4
	// defaultDesktopGCPercent 将桌面端默认 GOGC 从 100 收紧至 50，避免常规堆保留约 2 倍峰值内存。
	defaultDesktopGCPercent = 50
	// defaultDesktopMemoryLimit 为桌面端主进程设置 512 MiB 软内存上限，配合回收压低后台驻留足迹。
	defaultDesktopMemoryLimit int64 = 512 << 20
)

// configureRuntimeMemory 在未显式配置 GOGC/GOMEMLIMIT 环境变量时设置桌面端默认 Go 内存回收参数，
// 保留环境变量覆盖能力以便性能压测或故障排查。
func configureRuntimeMemory() {
	if strings.TrimSpace(os.Getenv("GOGC")) == "" {
		debug.SetGCPercent(defaultDesktopGCPercent)
	}
	if strings.TrimSpace(os.Getenv("GOMEMLIMIT")) == "" {
		debug.SetMemoryLimit(defaultDesktopMemoryLimit)
	}
}

// warnAlwaysAllowLoadFailure 在主窗就绪后检查本机永久授权文件加载结果，失败时记录日志并弹出告警。
func (a *app) warnAlwaysAllowLoadFailure() {
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.AlwaysAllow == nil {
		return
	}
	if loadErr := a.RT.Data.AlwaysAllow.LoadErr(); loadErr != nil {
		log.Printf("plume: load always_allow.json failed: %v", loadErr)
		a.PushToast(ui.Toast{
			Title: locales.AlwaysAllowLoadFailedToast(loadErr.Error()),
			Type:  "warning",
		})
	}
}

// collectStartupWorkspaceCWDs 按最近活跃顶层会话优先、已登记项目补齐的顺序提取去重后的启动预热工作区目录。
func collectStartupWorkspaceCWDs(projects []project.Project, sessions []session.Summary, limit int) []string {
	if limit <= 0 {
		return nil
	}
	out := make([]string, 0, limit)
	seen := make(map[string]struct{}, limit)
	add := func(raw string) bool {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return false
		}
		clean := filepath.Clean(trimmed)
		if _, dup := seen[clean]; dup {
			return false
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
		return len(out) >= limit
	}
	for _, s := range sessions {
		if s.Archived || s.IsChild() {
			continue
		}
		if add(s.CWD) {
			return out
		}
	}
	for _, p := range projects {
		if add(p.Path) {
			return out
		}
	}
	return out
}

// linkBundledPluginCLI 在应用启动时将随安装包附带的 plume-plugin 二进制幂等链接至 <DataDir>/bin/plume-plugin。
func linkBundledPluginCLI(dataDir string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cliName := "plume-plugin"
	if runtime.GOOS == "windows" {
		cliName += ".exe"
	}
	candidate := filepath.Join(filepath.Dir(exe), cliName)
	if info, statErr := os.Stat(candidate); statErr != nil || info.IsDir() {
		return
	}
	if _, linkErr := platform.EnsureCLILink(dataDir, candidate); linkErr != nil {
		log.Printf("plume-plugin cli link warning: %v", linkErr)
	}
}

// resolveDataDir 解析运行数据目录（优先 PLUME_MYGO_HOME，默认 ~/.plume-mygo）。
func resolveDataDir() (string, error) {
	dataDir := os.Getenv("PLUME_MYGO_HOME")
	if dataDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dataDir = filepath.Join(home, ".plume-mygo")
	}
	return dataDir, os.MkdirAll(dataDir, 0o700)
}

func openStore(dataDir string) (*session.Store, error) {
	sessionsDir := filepath.Join(dataDir, "sessions")
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		return nil, err
	}
	return session.Open(context.Background(), filepath.Join(sessionsDir, "sessions.db"))
}

// shutdownPluginsAndDevices 按「插件运行时 → UI 挂载管理器 → 设备宿主服务」唯一顺序幂等收尾，
// 保证 PluginLease 撤销时设备服务尚存活，随后再统一销毁残留视图与设备句柄。
func (a *app) shutdownPluginsAndDevices(ctx context.Context) error {
	if a == nil {
		return nil
	}
	// 先冻结并同步刷出当前有效浏览器标签快照，避免随后关闭服务清空标签池时把 tabs.json 写空。
	a.nativeWeb.FreezeTabsPersistence()
	var closeErr error
	if rt := a.pluginRT.Load(); rt != nil {
		closeErr = rt.Close(ctx)
	}
	if unreg := a.unregPluginV2.Swap(nil); unreg != nil {
		(*unreg)()
	}
	if a.pluginUIMgr != nil {
		a.pluginUIMgr.Close()
	}
	a.closeDeviceServices()
	return closeErr
}

// tryRunUtilityCLI 在启动原生窗口与单实例锁前拦截无头开发者子参数（如 --emit-tsx-types），
// 使 Makefile 与插件开发者可直接基于宿主真实绑定生成 TypeScript 声明文件。
func tryRunUtilityCLI(args []string, stdout, stderr io.Writer) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	first := strings.TrimSpace(args[0])
	outPath := ""
	switch {
	case first == "--emit-tsx-types":
		if len(args) > 1 {
			outPath = strings.TrimSpace(args[1])
		}
	case strings.HasPrefix(first, "--emit-tsx-types="):
		outPath = strings.TrimSpace(strings.TrimPrefix(first, "--emit-tsx-types="))
	default:
		return false, 0
	}
	if outPath == "" || outPath == "-" {
		dts, err := pluginui.GenerateTSXPluginTypeDefs()
		if err != nil {
			fmt.Fprintf(stderr, "emit tsx types failed: %v\n", err)
			return true, 1
		}
		_, _ = io.WriteString(stdout, dts)
		return true, 0
	}
	if dir := filepath.Dir(outPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(stderr, "create tsx types dir failed: %v\n", err)
			return true, 1
		}
	}
	if err := pluginui.WriteTSXPluginTypeDefs(outPath); err != nil {
		fmt.Fprintf(stderr, "write tsx types failed: %v\n", err)
		return true, 1
	}
	fmt.Fprintf(stdout, "OK  wrote tsx plugin type definitions to %s\n", outPath)
	return true, 0
}

// loadStartupLists 在启动阶段加载项目与逻辑分组列表；若读盘失败且原文件未被隔离备份，则登记写盘阻断防覆写。
func loadStartupLists(a *app, dataDir string) {
	if projects, projErr := project.Load(dataDir); projErr != nil {
		a.SetErrorText(projErr.Error())
		if shouldBlockListSaveAfterLoadErr(projErr, filepath.Join(dataDir, "projects.json")) {
			a.RT.Data.BlockProjectSave(projErr)
		}
	} else {
		a.ReplaceProjects(projects)
	}
	if groups, grpErr := session.LoadGroups(dataDir); grpErr != nil {
		if a.ErrorText() == "" {
			a.SetErrorText(grpErr.Error())
		}
		if shouldBlockListSaveAfterLoadErr(grpErr, filepath.Join(dataDir, "session_groups.json")) {
			a.RT.Data.BlockGroupSave(grpErr)
		}
	} else {
		a.SessionList.Groups.Items = groups
	}
}

// shouldBlockListSaveAfterLoadErr 报告列表文件加载失败后原文件是否仍停留在磁盘上（非损坏 I/O 错或损坏隔离失败），
// 此时必须阻断后续写盘，严禁用空内存列表覆写尚未留证的原文件。
func shouldBlockListSaveAfterLoadErr(loadErr error, path string) bool {
	if !errors.Is(loadErr, jsonstore.ErrCorruptData) {
		return true
	}
	_, statErr := os.Stat(path)
	return !errors.Is(statErr, os.ErrNotExist)
}
