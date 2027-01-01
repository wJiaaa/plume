// watcher.go 负责基于 mygo.WatchFiles 监听插件目录变更并经防抖合批自动驱动 Host.Refresh 热重载，
// 以及向桌面壳层安全桥接独占 Steward 会话代管控制状态。
package pluginruntime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const watchDebounceDelay = 200 * time.Millisecond

// StewardState 返回宿主当前的独占代管会话状态快照。
func (rt *Runtime) StewardState() pluginapi.StewardControlState {
	if rt == nil || rt.host == nil {
		return pluginapi.StewardControlState{}
	}
	return rt.host.StewardState()
}

// ClaimSteward 授权指定插件独占管理会话（需已启用并声明 session.manage 能力）。
func (rt *Runtime) ClaimSteward(pluginID string) (pluginapi.StewardControlState, error) {
	if rt == nil || rt.host == nil {
		return pluginapi.StewardControlState{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin runtime unavailable")
	}
	return rt.host.ClaimSteward(pluginID)
}

// StopSteward 立即收回当前所有插件的会话代管权。
func (rt *Runtime) StopSteward() pluginapi.StewardControlState {
	if rt == nil || rt.host == nil {
		return pluginapi.StewardControlState{}
	}
	return rt.host.StopSteward()
}

// SetStewardCallback 绑定 Steward 状态变更回调。
func (rt *Runtime) SetStewardCallback(fn func(pluginapi.StewardControlState)) {
	if rt == nil || rt.host == nil {
		return
	}
	rt.host.SetStewardCallback(fn)
}

// SetStewardSummaryCallback 向壳层以纯标量形式回传 Steward 状态，避免壳层新增任何协议包依赖。
func (rt *Runtime) SetStewardSummaryCallback(fn func(active bool, pluginID, displayName string)) {
	if fn == nil {
		rt.SetStewardCallback(nil)
		return
	}
	rt.SetStewardCallback(func(st pluginapi.StewardControlState) {
		fn(st.Active, st.PluginID, st.DisplayName)
	})
}

// WatchPluginDirs 监听给定的插件目录集合（如 <DataDir>/plugins、<DataDir>/community-plugins、<DataDir>/local-plugins 与 PLUME_PLUGIN_PATHS），
// 检测到文件变动后经 200ms 防抖合批触发 Host.Refresh 并回调 onRefreshed。
// 目录不存在时自动跳过；当 ctx 取消或 Runtime 关闭时干净退出所有监听协程。
func (rt *Runtime) WatchPluginDirs(ctx context.Context, dirs []string, onRefreshed func()) {
	if rt == nil || rt.host == nil {
		return
	}
	validDirs := collectWatchDirs(dirs)
	if len(validDirs) == 0 {
		return
	}
	if ctx == nil {
		ctx = rt.lifecycle.baseCtx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// 将外部 ctx 与 Runtime 自身 baseCtx 绑定，确保独立调用 Runtime.Close 必定终止全部 watcher 协程。
	watchCtx, cancelWatch := context.WithCancel(ctx)
	var stopAfter func() bool
	if rt.lifecycle.baseCtx != nil {
		stopAfter = context.AfterFunc(rt.lifecycle.baseCtx, cancelWatch)
	}
	cleanupWatch := func() {
		cancelWatch()
		if stopAfter != nil {
			stopAfter()
		}
	}

	triggerCh := make(chan struct{}, 1)
	var wg sync.WaitGroup
	if rt.startDirWatchers(watchCtx, validDirs, triggerCh, &wg) == 0 {
		cleanupWatch()
		return
	}
	// 纳管防抖与文件监听协程至 serviceLifecycleWG，确保 Runtime.Close 严格等其全部退出。
	if !rt.lifecycle.tryAddServiceWorker() {
		cleanupWatch()
		wg.Wait()
		return
	}

	go func() {
		defer rt.lifecycle.serviceLifecycleWG.Done()
		defer func() {
			cleanupWatch()
			wg.Wait()
		}()
		rt.runWatchDebounceLoop(watchCtx, triggerCh, onRefreshed)
	}()
}

func collectWatchDirs(dirs []string) []string {
	seen := make(map[string]struct{}, len(dirs))
	var validDirs []string
	for _, d := range dirs {
		clean := strings.TrimSpace(d)
		if clean == "" {
			continue
		}
		clean = filepath.Clean(clean)
		if _, dup := seen[clean]; dup {
			continue
		}
		info, err := os.Stat(clean)
		if err != nil || !info.IsDir() {
			continue
		}
		seen[clean] = struct{}{}
		validDirs = append(validDirs, clean)
	}
	return validDirs
}

func (rt *Runtime) startDirWatchers(
	watchCtx context.Context,
	validDirs []string,
	triggerCh chan<- struct{},
	wg *sync.WaitGroup,
) int {
	signalChange := func() {
		select {
		case triggerCh <- struct{}{}:
		default:
		}
	}
	started := 0
	for _, dir := range validDirs {
		watcher, err := mygo.WatchFiles(watchCtx, dir, mygo.FileWatchOptions{Recursive: true})
		if err != nil {
			rt.reportError("watch:"+dir, err)
			continue
		}
		started++
		wg.Add(1)
		go func(w *mygo.FileWatcher) {
			defer wg.Done()
			defer func() { _ = w.Close() }()
			for {
				events, err := w.Next(watchCtx)
				if err != nil {
					return
				}
				if len(events) > 0 {
					signalChange()
				}
			}
		}(watcher)
	}
	return started
}

func (rt *Runtime) runWatchDebounceLoop(watchCtx context.Context, triggerCh <-chan struct{}, onRefreshed func()) {
	var timer *time.Timer
	var timerC <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-watchCtx.Done():
			return
		case <-triggerCh:
			if timer == nil {
				timer = time.NewTimer(watchDebounceDelay)
				timerC = timer.C
				continue
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(watchDebounceDelay)
		case <-timerC:
			timer = nil
			timerC = nil
			if watchCtx.Err() != nil {
				return
			}
			if err := rt.syncAfterHostUpdate(func() error {
				_, err := rt.host.Refresh(watchCtx)
				return err
			}); err != nil {
				rt.reportError("hot-reload", err)
				continue
			}
			if onRefreshed != nil {
				onRefreshed()
			}
		}
	}
}
