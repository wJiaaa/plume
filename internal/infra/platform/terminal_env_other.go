//go:build !windows

// terminal_env_other.go 在非 Windows 平台复用默认继承环境。
package platform

// FreshTerminalEnv 在非 Windows 平台返回 nil，沿用当前进程环境。
func FreshTerminalEnv() []string { return nil }
