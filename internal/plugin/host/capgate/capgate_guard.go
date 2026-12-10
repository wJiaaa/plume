// capgate_guard.go 提供插件能力调用边界共用的上下文取消错误映射（ContextError）与单节点符号链接拒绝原语（RejectSymlinkNode）。
package capgate

import (
	"context"
	"errors"
	"os"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// ContextError 将已终止的能力调用上下文映射为结构化 *pluginapi.Error；ctx 为 nil 或尚未结束时返回 nil。
// context.DeadlineExceeded 映射为 CodeDeadlineExceeded，其余终止原因（含 context.Canceled）统一映射为 CodeCancelled。
func ContextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability call deadline exceeded")
	}
	return pluginapi.NewError(pluginapi.CodeCancelled, "capability call cancelled")
}

// RejectSymlinkNode 使用 os.Lstat 检验单个路径节点是否为符号链接（不遍历祖先目录）。
// 目标不存在（os.ErrNotExist）或为普通文件/目录等非符号链接节点时返回 nil；
// 命中符号链接返回 CodePermissionDenied，其余 Lstat 错误返回 CodeHandlerError。
func RejectSymlinkNode(p string) error {
	info, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return pluginapi.NewError(pluginapi.CodeHandlerError, "stat path failed: "+err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing symlink target")
	}
	return nil
}
