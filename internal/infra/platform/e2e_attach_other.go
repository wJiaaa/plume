//go:build !e2e

// e2e_attach_other.go 在正式构建下恒返回空字符串，不影响系统文件选择框行为。
package platform

// E2EAttachFilePath 在非 e2e 构建下恒返回空串。
func E2EAttachFilePath() string { return "" }
