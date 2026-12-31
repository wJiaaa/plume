//go:build !windows

// build_cache_unix.go 为工作区沙箱准备可写的构建缓存，让 go build、npm install 等日常命令不必离开沙箱。
package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// buildCacheEnv 返回把常用工具缓存指向私有临时目录的环境变量；目录不可信时返回空，沿用工具默认位置。
//
// 不直接放开用户原有的缓存目录：不可信项目可以往里塞编译结果，影响用户的其他项目。
func buildCacheEnv() map[string]string {
	root := buildCacheRoot()
	if root == "" {
		return nil
	}
	return map[string]string{
		"GOCACHE":               filepath.Join(root, "go"),
		"npm_config_cache":      filepath.Join(root, "npm"),
		"BUN_INSTALL_CACHE_DIR": filepath.Join(root, "bun"),
	}
}

// buildCacheRoot 创建并校验缓存根目录：必须是真实目录、属于当前用户且别人不可访问。
func buildCacheRoot() string {
	uid := os.Getuid()
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("plume-build-cache-%d", uid))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return ""
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid {
		return ""
	}
	return dir
}
