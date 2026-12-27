//go:build darwin

// macOS 文本读写前检查云端占位文件，避免触发阻塞下载。
package tools

import (
	"os"
	"syscall"
)

func isCloudPlaceholderFile(info os.FileInfo) bool {
	// shortcut: 稀疏文件也可能没有分配磁盘块，需精确区分时改用云服务商元数据。
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && info.Size() > 0 && st.Blocks == 0
}
