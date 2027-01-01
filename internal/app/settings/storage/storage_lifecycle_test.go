// storage_lifecycle_test.go 验证存储统计刷新的调度器缺失复位与运行时关闭拒启防护。
package storage

import (
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
)

func TestRefreshStorageInfoResetsLoadingWithoutDispatchOrAfterClose(t *testing.T) {
	store := openStorageTestStore(t)

	// 1. RT 非空但未绑定调度器时必须立即复位 StorageLoading，绝不卡死在加载态。
	rtUnbound := state.NewRuntime(state.RuntimeOptions{
		DataDir: t.TempDir(),
		Store:   store,
	})
	defer rtUnbound.Close(time.Second, nil, nil)
	aUnbound := &state.App{
		DataDir: t.TempDir(),
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
		RT:      rtUnbound,
	}
	host := &Host{}
	st := host.State()
	RefreshStorageInfo(aUnbound, host)
	if st.StorageLoading {
		t.Fatal("未绑定可用调度器时 RefreshStorageInfo 必须立即复位 StorageLoading")
	}

	// 2. Runtime 已进入关停阶段（TrySpawn 返回 false）时同样必须立即复位 StorageLoading 且不 panic。
	rtClosed := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Store:    store,
		Dispatch: func(func()) {},
	})
	rtClosed.Close(time.Second, nil, nil)
	aClosed := &state.App{
		DataDir: t.TempDir(),
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
		RT:      rtClosed,
	}
	hostClosed := &Host{}
	stClosed := hostClosed.State()
	stClosed.StorageLoading = true
	RefreshStorageInfo(aClosed, hostClosed)
	if stClosed.StorageLoading {
		t.Fatal("Runtime 已关停时 RefreshStorageInfo 必须复位 StorageLoading")
	}
}
