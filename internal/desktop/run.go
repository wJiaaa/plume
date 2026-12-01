package desktop

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/magpie"
	"plume/internal/prefs"
	"plume/internal/session"
	"plume/internal/ui/shell"
)

// Run 装配数据目录、偏好、会话库、Magpie 登记与凭据监听，并运行主窗口事件循环。
func Run() error {
	dataDir, err := resolveDataDir()
	if err != nil {
		return err
	}
	rawPrefs, prefsErr := prefs.Load(dataDir)
	initialPrefs := shell.NormalizePreferences(rawPrefs)
	mygo.Theme.SetSource(mygo.ThemeSource(initialPrefs.Theme))

	// 后台送回主线程的更新都在窗口开出来之后：读网关与插件发现均在开窗之后才起，写偏好要先有人在窗口里改了什么。
	var window *mygo.Window
	update := func(fn func()) {
		if window != nil {
			window.Update(fn)
		}
	}
	plugins := newPluginRuntime(dataDir, update)
	defer func() { _ = plugins.close(context.Background()) }()

	var (
		initialErr string
		sessions   []session.Summary
		bridge     *gatewayBridge
		backend    shell.Backend
	)
	if prefsErr != nil {
		initialErr = prefsErr.Error()
	}
	store, storeErr := openStore(dataDir)
	if storeErr != nil {
		initialErr = storeErr.Error()
	} else {
		defer store.Close()
		list, err := store.List(context.Background())
		if err != nil {
			initialErr = err.Error()
		}
		sessions = list
		bridge = newGatewayBridge(store, anthropicModel)
		backend = bridge
	}
	if err := magpie.Setup(dataDir); err != nil {
		initialErr = "写不了 Magpie 用的 Agent 插件文件夹：" + err.Error()
	}

	a := shell.New(shell.Options{
		DataDir:        dataDir,
		AgentDir:       magpie.AgentDir(dataDir),
		InitialPrefs:   initialPrefs,
		InitialError:   initialErr,
		Sessions:       sessions,
		Backend:        backend,
		Update:         update,
		OnPluginAction: plugins.onAction,
	})
	plugins.attachShell(a)
	defer a.Close()

	mygo.App.WhenReady(func() {
		options := mygo.WindowOptions{
			Title:          shell.AppName,
			Width:          1240,
			Height:         760,
			MinWidth:       760,
			MinHeight:      500,
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: int(shell.MainToolbarHeight),
			// 打开在上次关掉的位置。
			StateKey: "main",
			Content:  ui.View(a.View),
		}
		if runtime.GOOS == "darwin" {
			options.TitleBarStyle = mygo.TitleBarHiddenInset
			options.TrafficLightPosition = &mygo.Point{X: 16, Y: 13}
		}
		window = mygo.NewWindow(options)
		go watchGateway(dataDir, window.Update, bridge, a)
		plugins.startAsync(context.Background())
	})
	return mygo.App.Run()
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
