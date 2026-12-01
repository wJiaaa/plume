package agent

import (
	"fmt"
	"runtime"
	"strings"
	"time"
)

// BuildSystemPrompt 构造基础系统提示词，并拼入已注册钩子提供的附加章节。
func BuildSystemPrompt(cwd string, extraRoots []string, mode PermissionMode, hasTools bool, hooks []Hook) string {
	var sections []string
	sections = append(sections, "你是 Plume 的编程与桌面智能助手，简洁、准确、基于实际读取到的证据作答。")

	var envLines []string
	envLines = append(envLines, fmt.Sprintf("- 当前日期：%s", time.Now().Format("2006-01-02")))
	envLines = append(envLines, fmt.Sprintf("- 运行平台：%s/%s", runtime.GOOS, runtime.GOARCH))
	if cwd != "" {
		envLines = append(envLines, fmt.Sprintf("- 当前工作目录：%s", cwd))
	}
	if len(extraRoots) > 0 {
		envLines = append(envLines, fmt.Sprintf("- 项目额外可读源目录：%s", strings.Join(extraRoots, ", ")))
	}
	envLines = append(envLines, fmt.Sprintf("- 当前权限模式：%s", permissionPromptDesc(mode)))
	sections = append(sections, "## 环境\n"+strings.Join(envLines, "\n"))

	if hasTools {
		sections = append(sections, `## 工具使用约定
- 优先使用专用文件工具（read、ls、glob、grep、edit、write），只在运行测试、构建、git 或专用工具无法覆盖时使用 bash。
- 修改文件前先 read 确认上下文，优先使用 edit 做精确局部修改而非整文件覆写。
- 若 bash 因沙箱限制被拒绝且确实需要写工作区外路径或调用受限系统服务，可向用户说明原因后带 escalate=true 重新申请。
- 不要编造未实际读取或未实际运行过的命令输出与文件内容。`)
	}

	for _, h := range hooks {
		if h.SystemPrompt == nil {
			continue
		}
		if extra := strings.TrimSpace(h.SystemPrompt(cwd, extraRoots)); extra != "" {
			sections = append(sections, extra)
		}
	}
	return strings.Join(sections, "\n\n")
}

func permissionPromptDesc(mode PermissionMode) string {
	switch NormalizePermissionMode(mode) {
	case PermissionAsk:
		return "请求批准（改文件与非只读命令需用户批准，命令在只读沙箱中运行）"
	case PermissionFull:
		return "完全访问（直接执行，仅修改 Plume 数据目录与密钥需确认）"
	default:
		return "帮我批准（工作区内常规读写与命令自动执行，命令在工作区写沙箱中运行，风险操作与提权需用户确认）"
	}
}
