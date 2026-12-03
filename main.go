// main.go 是 Plume 桌面端极薄进程入口，负责将启动控制权委托给 internal/app。
// 按 ADR-0004 架构约定，仓库根目录仅保留本文件与 e2e 构建标签桩 automation_e2e.go。
package main

import "plume/internal/app"

func main() {
	app.Run()
}
