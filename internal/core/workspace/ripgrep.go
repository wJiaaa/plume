// ripgrep.go 提供工作区共用的 ripgrep 二进制安全探测、进程组隐藏控制台命令构建、
// 标准检索参数生成与 rg --json 事件解析原语，供 Agent tools 与文件树面板统一复用。
package workspace

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"plume/internal/infra/platform"
)

// RipgrepArgsSpec 描述单次 rg 内容检索的筛选、分页与失败重试选项。
type RipgrepArgsSpec struct {
	Pattern         string
	Root            string
	Glob            string
	OutputMode      string
	FileType        string
	CaseInsensitive bool
	Multiline       bool
	Limit           int
	Offset          int
	FixedStrings    bool
	NoIgnore        bool
	SingleThread    bool
	Hidden          bool
	NoRequireGit    bool
	ExtraGlobs      []string
}

// FindRipgrepBinary 按优先级查找可信 rg 可执行文件：PLUME_RIPGREP -> 随包二进制目录 -> 系统 PATH。
// 自动拒绝位于当前工作区、额外根目录、允许读路径或临时区内的不可信二进制，防止恶意仓库劫持。
func FindRipgrepBinary(scope Scope) string {
	if envBin := strings.TrimSpace(os.Getenv("PLUME_RIPGREP")); envBin != "" {
		if info, err := os.Stat(envBin); err == nil && !info.IsDir() {
			return envBin
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, name := range []string{"rg", "rg.exe"} {
			cand := filepath.Join(dir, name)
			if info, serr := os.Stat(cand); serr == nil && !info.IsDir() {
				return cand
			}
		}
	}
	// PATH 中相对目录与工作区可控范围内的可执行文件均不可信，软链按真实目标判定。
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		found, err := exec.LookPath(filepath.Join(dir, "rg"))
		if err != nil {
			continue
		}
		canon := Canonical(found)
		if isUntrustedRipgrepPath(scope, canon) {
			continue
		}
		return canon
	}
	return ""
}

func isUntrustedRipgrepPath(scope Scope, canon string) bool {
	if WithinOrIs(scope.CWD, canon) || IsAllowedReadPath(scope.AllowedPaths, canon) || IsScratchPath(scope.ScratchDirs, canon) {
		return true
	}
	for _, extra := range scope.ExtraRoots {
		if WithinOrIs(extra, canon) {
			return true
		}
	}
	return false
}

// BuildRipgrepCommand 构造带进程组隔离与 Windows 隐藏控制台配置的 rg 子进程命令。
func BuildRipgrepCommand(ctx context.Context, rgBin string, rgArgs []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, rgBin, rgArgs...)
	// 因为 Plume 在 Windows 下以 GUI 子系统运行，直接拉起控制台程序 rg.exe 会弹出终端窗口，
	// 所以统一套用进程组隔离与隐藏控制台配置，同时确保提前达到上限取消时回收整棵子进程树。
	platform.ConfigureProcessGroup(cmd)
	return cmd
}

// BuildRipgrepArgs 生成不读取用户配置的 rg 检索参数，模式与路径始终置于选项分隔符 "--" 之后。
func BuildRipgrepArgs(spec RipgrepArgsSpec) []string {
	args := []string{"--no-config", "--crlf", "--no-heading", "--color", "never"}
	switch spec.OutputMode {
	case "files_with_matches":
		args = append(args, "--files-with-matches")
	case "count":
		args = append(args, "--count", "--with-filename")
	default:
		args = append(args, "--json")
		if spec.Offset == 0 && spec.Limit > 0 {
			args = append(args, "--max-count", strconv.Itoa(spec.Limit))
		}
	}
	if spec.CaseInsensitive {
		args = append(args, "-i")
	}
	if spec.Multiline {
		args = append(args, "-U", "--multiline-dotall")
	}
	if spec.FileType != "" {
		args = append(args, "--type", spec.FileType)
	}
	if spec.FixedStrings {
		args = append(args, "--fixed-strings")
	}
	if spec.Hidden {
		args = append(args, "--hidden")
	}
	if spec.NoRequireGit {
		args = append(args, "--no-require-git")
	}
	if spec.NoIgnore {
		args = append(args, "--no-ignore")
	}
	if spec.SingleThread {
		args = append(args, "-j", "1")
	}
	if strings.TrimSpace(spec.Glob) != "" {
		args = append(args, "--glob", spec.Glob)
	}
	for _, g := range spec.ExtraGlobs {
		if strings.TrimSpace(g) != "" {
			args = append(args, "--glob", g)
		}
	}
	// 显式分页时固定遍历顺序，避免并行输出让相邻两页重复或漏项。
	if spec.Offset > 0 || (spec.Limit > 0 && spec.Limit < 200) {
		args = append(args, "--sort", "path")
	}
	return append(args, "--glob", "!.git", "--", spec.Pattern, spec.Root)
}

// BuildRipgrepFilesArgs 生成用于高速列举工作区文件的 rg --files 参数，支持排除目录 glob。
func BuildRipgrepFilesArgs(root string, excludeDirs []string) []string {
	args := []string{"--no-config", "--files", "--hidden", "--no-require-git", "--color", "never", "--glob", "!.git"}
	for _, dir := range excludeDirs {
		if trimmed := strings.TrimSpace(dir); trimmed != "" {
			args = append(args, "--glob", "!"+trimmed)
		}
	}
	return append(args, "--", root)
}

// ParseRipgrepJSONMatch 解析 rg --json 的单行 match 事件，返回绝对路径、行号、行文本与命中字节区间。
func ParseRipgrepJSONMatch(raw, root string) (absPath string, lineNo int, lineText string, spans [][2]int, ok bool) {
	var ev struct {
		Type string `json:"type"`
		Data struct {
			Path struct {
				Text string `json:"text"`
			} `json:"path"`
			LineNumber int `json:"line_number"`
			Lines      struct {
				Text  string `json:"text"`
				Bytes []byte `json:"bytes"`
			} `json:"lines"`
			Submatches []struct {
				Start int `json:"start"`
				End   int `json:"end"`
			} `json:"submatches"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(raw), &ev) != nil || ev.Type != "match" {
		return "", 0, "", nil, false
	}
	abs := ev.Data.Path.Text
	// rg 用 bytes 字段表示非 UTF-8 路径，不能把缺失的 text 当作已获批的根目录。
	if abs == "" {
		return "", 0, "", nil, false
	}
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	rawLine := ev.Data.Lines.Text
	if rawLine == "" && len(ev.Data.Lines.Bytes) > 0 {
		rawLine = strings.ToValidUTF8(string(ev.Data.Lines.Bytes), "\uFFFD")
	}
	lineText = strings.TrimRight(rawLine, "\r\n")
	spans = make([][2]int, 0, len(ev.Data.Submatches))
	for _, sm := range ev.Data.Submatches {
		spans = append(spans, [2]int{sm.Start, sm.End})
	}
	return abs, ev.Data.LineNumber, lineText, spans, true
}
