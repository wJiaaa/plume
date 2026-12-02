//go:build !windows

// panel_terminal_env_other.go 为非 Windows 平台提供空环境变量覆盖钩子（POSIX 终端自带登录 shell 环境）。
package main

func freshTerminalEnv() []string {
	return nil
}
