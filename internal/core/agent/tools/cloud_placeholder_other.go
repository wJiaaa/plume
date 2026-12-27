//go:build !darwin

// 其他平台不使用 macOS 的磁盘块占位判据。
package tools

import "os"

func isCloudPlaceholderFile(os.FileInfo) bool { return false }
