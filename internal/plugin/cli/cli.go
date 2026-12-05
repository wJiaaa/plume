// Package plugincli 实现纯 Go 原生插件开发者命令行工具（plume-plugin），
// 覆盖 init / check / test / build / sign / pack / install / dev / link 全生命周期子命令，
// 零 cgo、零 GUI 依赖、不依赖 Node.js。
package plugincli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DefaultSDKVersion 是 plume-plugin build 写入 dist/build.json 的默认 SDK 语义版本。
const DefaultSDKVersion = "1.1.0"

// Run 解析并执行 plume-plugin CLI 子命令，返回标准进程退出码（0 表示成功）。
func Run(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	cmd := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]

	var err error
	switch cmd {
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	case "init":
		err = cmdInit(rest, stdout)
	case "check":
		err = cmdCheck(rest, stdout)
	case "test":
		err = cmdTest(rest, stdout, stderr)
	case "build":
		err = cmdBuild(rest, stdout, stderr)
	case "sign":
		err = cmdSign(rest, stdout)
	case "pack":
		err = cmdPack(rest, stdout, stderr)
	case "install":
		err = cmdInstall(rest, stdout)
	case "dev":
		err = cmdDev(rest, stdout, stderr)
	case "link":
		err = cmdLink(rest, stdout)
	default:
		fmt.Fprintf(stderr, "plume-plugin: 未知子命令 %q\n\n", cmd)
		printUsage(stderr)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "plume-plugin %s: %v\n", cmd, err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "用法: plume-plugin <command> [options]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "子命令:")
	fmt.Fprintln(w, "  init <dir>     初始化原生 Go 插件项目脚手架（go.mod / main.go / manifest.json / README.md）")
	fmt.Fprintln(w, "  check [dir]    严格校验 manifest.json、二进制 SHA-256、dist/build.json 与 manifest.sig")
	fmt.Fprintln(w, "  test [dir]     运行插件 Go 单元测试（GOWORK=off）")
	fmt.Fprintln(w, "  build [dir]    零 cgo 构建目标平台二进制、回写 SHA-256 并生成 dist/build.json")
	fmt.Fprintln(w, "  sign [dir]     使用 Ed25519 私钥生成 manifest.sig（支持 --gen-key 生成开发密钥对）")
	fmt.Fprintln(w, "  pack [dir]     打包纯 Go tar.gz 发行产物至 release/<id>/ 并输出校验摘要")
	fmt.Fprintln(w, "  install [dir]  安装到本地 <DataDir>/local-plugins/<id> 目录")
	fmt.Fprintln(w, "  dev [dir]      构建并安装到本地目录以配合 Plume 热重载调试")
	fmt.Fprintln(w, "  link [dir]     在 <DataDir>/bin 生成 plume-plugin 命令包装并输出开发路径指引")
}

func defaultPlumeDataDir() string {
	if env := strings.TrimSpace(os.Getenv("PLUME_MYGO_HOME")); env != "" {
		return filepath.Clean(env)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".plume-mygo"
	}
	return filepath.Join(home, ".plume-mygo")
}
