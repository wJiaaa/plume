// bwrap.go 拼装 Linux bubblewrap 的挂载参数，语义对齐 macOS Seatbelt：全盘只读，只放开工作区与临时目录。
package sandbox

import (
	"path"
	"strings"
)

// BwrapSpec 描述一次 bubblewrap 隔离；路径一律用 POSIX 绝对路径，便于在任意平台上核对参数。
type BwrapSpec struct {
	WorkspaceWrite bool     // false 时全盘只读
	WorkspaceRoot  string   // 可写的工作区根目录
	TempDir        string   // 宿主临时目录，与 /tmp 一并可写
	DataDir        string   // Plume 数据目录，除 ScratchDirs 外保持只读
	ScratchDirs    []string // 额外可写目录
	ReadOnlyPaths  []string // 落在可写范围内时重新锁为只读的路径（凭据、Shell 启动文件、git 控制文件）
	PinnedDirs     []string // 可写但不许被移走替换的目录
}

// BwrapArgs 返回 `--` 之前的 bubblewrap 参数；后出现的挂载覆盖先出现的，所以先放开、再回锁。
func BwrapArgs(spec BwrapSpec) []string {
	args := []string{
		"--unshare-all", "--share-net", "--die-with-parent", "--new-session",
		"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc",
	}
	if !spec.WorkspaceWrite {
		return args
	}
	var writable []string
	allow := func(flag, raw string) {
		p := cleanPOSIXAbs(raw)
		if p == "" || p == "/" {
			return
		}
		for _, done := range writable {
			if done == p {
				return
			}
		}
		writable = append(writable, p)
		args = append(args, flag, p, p)
	}
	allow("--bind", "/tmp")
	if tmp := cleanPOSIXAbs(spec.TempDir); !withinPOSIX("/tmp", tmp) {
		allow("--bind-try", tmp)
	}
	allow("--bind", spec.WorkspaceRoot)
	for _, dir := range spec.ScratchDirs {
		allow("--bind-try", dir)
	}
	for _, dir := range spec.PinnedDirs {
		// 把目录挂到自己身上，它就成了挂载点，沙箱里不能改名或删除后换一个新的。
		if p := cleanPOSIXAbs(dir); p != "" {
			args = append(args, "--bind", p, p)
		}
	}

	dataDir := cleanPOSIXAbs(spec.DataDir)
	if dataDir == "/" {
		dataDir = ""
	}
	if dataDir != "" {
		args = append(args, "--ro-bind-try", dataDir, dataDir)
	}
	for _, raw := range spec.ReadOnlyPaths {
		p := cleanPOSIXAbs(raw)
		for _, root := range writable {
			if p != "" && (withinPOSIX(root, p) || withinPOSIX(p, root)) {
				args = append(args, "--ro-bind-try", p, p)
				break
			}
		}
	}
	for _, dir := range spec.ScratchDirs {
		if p := cleanPOSIXAbs(dir); p != dataDir && withinPOSIX(dataDir, p) {
			args = append(args, "--bind-try", p, p)
		}
	}
	return args
}

func cleanPOSIXAbs(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if !strings.HasPrefix(s, "/") {
		return ""
	}
	return path.Clean(s)
}

func withinPOSIX(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	return base == target || base == "/" || strings.HasPrefix(target, base+"/")
}
