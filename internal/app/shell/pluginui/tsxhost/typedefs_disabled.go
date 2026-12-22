//go:build mygo_noinspector

// typedefs_disabled.go 在裁剪 inspector 的发布构建中为 .d.ts 导出入口提供零开销降级。
package tsxhost

import "errors"

// ErrTypeDefsUnavailable 表示当前以 mygo_noinspector 发布标签编译，不含类型声明生成器。
var ErrTypeDefsUnavailable = errors.New("tsx type definitions generator is disabled in release builds")

// WritePluginTypeDefs 在发布构建中返回 ErrTypeDefsUnavailable。
func WritePluginTypeDefs(_ string) error {
	return ErrTypeDefsUnavailable
}

// GeneratePluginTypeDefs 在发布构建中返回 ErrTypeDefsUnavailable。
func GeneratePluginTypeDefs() (string, error) {
	return "", ErrTypeDefsUnavailable
}
