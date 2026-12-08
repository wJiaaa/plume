// chat_markdown_apps.go 缓存系统默认编辑器与浏览器名称，避免菜单构建阻塞主线程。
package filelink

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const markdownDefaultAppCacheLimit = 32

type markdownDefaultAppCache struct {
	mu      sync.Mutex
	names   map[string]string
	loading map[string]bool
}

var markdownDefaultApps markdownDefaultAppCache

func MarkdownDefaultAppName(rawURL string, ctx *ui.Context) string {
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
		go loadMarkdownDefaultAppName(rawURL, ctx)
	}
	markdownDefaultApps.mu.Unlock()
	return ""
}

func loadMarkdownDefaultAppName(rawURL string, ctx *ui.Context) {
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
	if ctx != nil {
		ctx.Post(func() {})
	}
}
