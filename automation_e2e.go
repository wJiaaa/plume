//go:build e2e

package main

// 端到端验证用：带 -tags e2e 构建、设了 MYGO_AUTOMATION 时，外部进程（测试脚本、agent）能经这个 socket
// 读窗口里的元素、输入、截图。正常构建和发布版不带它。
import _ "github.com/egoist/mygo/plugins/automation"
