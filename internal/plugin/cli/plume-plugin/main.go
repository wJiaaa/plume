// plume-plugin 是 Plume 原生 Go 插件开发者命令行工具的独立构建入口。
package main

import (
	"os"

	plugincli "plume/internal/plugin/cli"
)

func main() {
	os.Exit(plugincli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
