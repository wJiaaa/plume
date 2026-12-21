// path_text.go 提供路径的显示写法：家目录写成 ~，太长时省略中间，保住开头和末尾的项目目录名。
package display

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var homeDir = sync.OnceValue(func() string {
	h, _ := os.UserHomeDir()
	return h
})

// ShortPath 返回路径的显示写法：家目录前缀写成 ~；limit 大于 0 且超出时按字数省略中间，开头留约四成，其余给末尾。
func ShortPath(p string, limit int) string {
	if home := homeDir(); home != "" && strings.HasPrefix(p, home) {
		if rel := strings.TrimPrefix(p, home); rel == "" || strings.HasPrefix(rel, string(filepath.Separator)) {
			p = "~" + rel
		}
	}
	r := []rune(p)
	if limit < 8 || len(r) <= limit {
		return p
	}
	head := limit * 2 / 5
	return string(r[:head]) + "…" + string(r[len(r)-(limit-head-1):])
}
