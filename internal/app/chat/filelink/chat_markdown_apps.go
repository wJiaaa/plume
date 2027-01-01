// chat_markdown_apps.go 缓存系统默认编辑器与浏览器名称，避免菜单构建阻塞主线程。
package filelink

import (
	"sync"

	"github.com/egoist/mygo"
)

const markdownDefaultAppCacheLimit = 32

type markdownDefaultAppCache struct {
	mu      sync.Mutex
	names   map[string]string
	loading map[string]bool
}

var markdownDefaultApps markdownDefaultAppCache

// MarkdownDefaultAppName 从内存缓存读取系统默认打开应用名称；未命中时在后台异步预热缓存。
func MarkdownDefaultAppName(rawURL string) string {
	markdownDefaultApps.mu.Lock()
	if markdownDefaultApps.names == nil {
		markdownDefaultApps.names = make(map[string]string)
	}
	if name, ok := markdownDefaultApps.names[rawURL]; ok {
		markdownDefaultApps.mu.Unlock()
		return name
	}
	if markdownDefaultApps.loading == nil {
		markdownDefaultApps.loading = make(map[string]bool)
	}
	if !markdownDefaultApps.loading[rawURL] {
		markdownDefaultApps.loading[rawURL] = true
		go loadMarkdownDefaultAppName(rawURL)
	}
	markdownDefaultApps.mu.Unlock()
	return ""
}

func loadMarkdownDefaultAppName(rawURL string) {
	app, err := mygo.Shell.DefaultApp(rawURL)
	name := ""
	if err == nil {
		name = app.Name
	}
	markdownDefaultApps.mu.Lock()
	delete(markdownDefaultApps.loading, rawURL)
	if len(markdownDefaultApps.names) >= markdownDefaultAppCacheLimit {
		for key := range markdownDefaultApps.names {
			delete(markdownDefaultApps.names, key)
			break
		}
	}
	markdownDefaultApps.names[rawURL] = name
	markdownDefaultApps.mu.Unlock()
}
