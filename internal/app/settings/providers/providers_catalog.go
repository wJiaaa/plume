// providers_catalog.go 管理模型目录的启动加载、每小时后台同步，以及设置页「立即更新」的异步执行。
package providers

import (
	"context"
	"log"
	"net/http"
	"time"

	"plume/internal/core/llm/catalog"
)

// startModelCatalogSync 先换上缓存的目录，启动后拉一次、之后每小时一次（对齐 Electron agent.ts）；ctx 取消即停。
func (a *view) startModelCatalogSync(ctx context.Context) {
	rt := a.app.RT
	if rt == nil || !rt.HasDispatch() {
		return
	}
	cacheFile := catalog.CatalogCachePath(a.app.DataDir)
	catalog.LoadCachedCatalog(cacheFile)
	client := a.catalogHTTPClient()
	rt.TrySpawn(func() {
		ticker := time.NewTicker(catalog.CatalogSyncInterval)
		defer ticker.Stop()
		for {
			res := catalog.SyncCatalog(ctx, cacheFile, client)
			if res.Error != "" {
				log.Printf("model catalog sync failed: %s", res.Error)
			}
			if res.Status == catalog.CatalogUpdated && ctx.Err() == nil {
				// 目录换了：设置页的目录状态行与搜索结果要重画。
				rt.Dispatch(func() { a.modelsState().BumpCatalogRev() })
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

// updateModelCatalogNow 是设置页的「立即更新」：同一时间只跑一次，结果写在目录状态行上。
func (a *view) updateModelCatalogNow() {
	st := a.modelsState()
	rt := a.app.RT
	if rt == nil || !rt.HasDispatch() {
		if st.UpdatingCatalog {
			st.UpdatingCatalog = false
			st.BumpCatalogRev()
		}
		return
	}
	if st.UpdatingCatalog {
		return
	}
	st.UpdatingCatalog = true
	st.CatalogResult = nil
	st.BumpCatalogRev()
	cacheFile := catalog.CatalogCachePath(a.app.DataDir)
	client := a.catalogHTTPClient()
	parentCtx := rt.LifeContext()
	if !rt.TrySpawn(func() {
		res := catalog.SyncCatalog(parentCtx, cacheFile, client)
		if parentCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			st.UpdatingCatalog = false
			st.CatalogResult = &res
			st.BumpCatalogRev()
		})
	}) {
		st.UpdatingCatalog = false
		st.BumpCatalogRev()
	}
}

// catalogHTTPClient 复用设置页的出站客户端：测试里注入的替身同时接管供应商请求与目录拉取。
func (a *view) catalogHTTPClient() *http.Client {
	if client := a.app.ProviderHTTPClient; client != nil {
		return client
	}
	return http.DefaultClient
}
