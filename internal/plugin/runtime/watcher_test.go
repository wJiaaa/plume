package pluginruntime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchPluginDirsTriggersDebouncedRefresh(t *testing.T) {
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rt := New(dataDir, func(fn func()) { fn() })
	t.Cleanup(func() { _ = rt.Close(context.Background()) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	refreshedCh := make(chan struct{}, 4)
	rt.WatchPluginDirs(ctx, []string{pluginsDir}, func() {
		select {
		case refreshedCh <- struct{}{}:
		default:
		}
	})

	// 写入一个新插件子目录触发文件系统事件，应经防抖合批自动触发 Host.Refresh。
	sub := filepath.Join(pluginsDir, "demo.hotreload")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "manifest.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case <-refreshedCh:
		cat := rt.Host().List()
		found := false
		for _, p := range cat.Plugins {
			if p.ID == "demo.hotreload" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("热重载刷新目录中未发现 demo.hotreload：%+v", cat.Plugins)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待插件目录热重载事件超时")
	}
}

func TestWatchPluginDirsTrackedByLifecycleWGAndExitsOnClose(t *testing.T) {
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rt := New(dataDir, func(fn func()) { fn() })
	rt.WatchPluginDirs(context.Background(), []string{pluginsDir}, nil)

	// Runtime.Close 必须通过 serviceLifecycleWG 干净收敛并退出全部监听与防抖协程。
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("Runtime.Close failed: %v", err)
	}
	done := make(chan struct{})
	go func() {
		rt.lifecycle.serviceLifecycleWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("serviceLifecycleWG did not settle after Runtime.Close")
	}
}
