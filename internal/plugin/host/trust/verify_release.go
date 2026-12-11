//go:build !plumeplugindev

// verify_release.go 在默认生产构建下强制关闭未签名外部插件开发调试开关。
package trust

const devUnsignedBuildEnabled = false
