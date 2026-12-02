// providers_catalog.go 管理模型目录的启动加载、每小时后台同步，以及设置页「立即更新」的异步执行。
package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"plume/internal/llm"
)

// startModelCatalogSync 先换上缓存的目录，启动后拉一次、之后每小时一次（对齐 Electron agent.ts）；ctx 取消即停。
func (a *app) startModelCatalogSync(ctx context.Context) {
	cacheFile := llm.CatalogCachePath(a.dataDir)
	llm.LoadCachedCatalog(cacheFile)
	client := a.catalogHTTPClient()
	update := a.update
	go func() {
		ticker := time.NewTicker(llm.CatalogSyncInterval)
		defer ticker.Stop()
		for {
			res := llm.SyncCatalog(ctx, cacheFile, client)
			if res.Error != "" {
				log.Printf("model catalog sync failed: %s", res.Error)
			}
			if res.Status == llm.CatalogUpdated {
				// 目录换了：设置页的目录状态行与搜索结果要重画。
				update(func() {})
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// updateModelCatalogNow 是设置页的「立即更新」：同一时间只跑一次，结果写在目录状态行上。
func (a *app) updateModelCatalogNow() {
	st := &a.settingsModels
	if st.updatingCatalog {
		return
	}
	st.updatingCatalog = true
	st.catalogResult = nil
	cacheFile := llm.CatalogCachePath(a.dataDir)
	client := a.catalogHTTPClient()
	update := a.update
	go func() {
		// SyncCatalog 自带 30 秒超时，这个协程一定会结束。
		res := llm.SyncCatalog(context.Background(), cacheFile, client)
		update(func() {
			a.settingsModels.updatingCatalog = false
			a.settingsModels.catalogResult = &res
		})
	}()
}

// catalogHTTPClient 复用设置页的出站客户端：测试里注入的替身同时接管供应商请求与目录拉取。
func (a *app) catalogHTTPClient() *http.Client {
	if a.providerHTTPClient != nil {
		return a.providerHTTPClient
	}
	return http.DefaultClient
}
